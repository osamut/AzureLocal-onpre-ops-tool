// Package service adds caching, parallel fan-out, change detection and async jobs on top of a Backend.
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"

	"hvcm/internal/backend"
	"hvcm/internal/cache"
)

const (
	SecNodes = "nodes"
	SecVMs   = "vms"
	SecCSVs  = "csvs"
	SecVSw   = "vswitches"
	SecNC    = "nc"
	SecTopo  = "topology"
	SecRoles = "roles"
	SecDNS   = "dns"
	secSDN   = "sdn/"
)

// Sections lists every section included in a snapshot.
func Sections() []string {
	s := []string{SecNodes, SecVMs, SecCSVs, SecVSw, SecNC, SecTopo, SecRoles, SecDNS}
	for _, k := range backend.SDNKinds {
		s = append(s, secSDN+k)
	}
	return s
}

// sdnOn reports whether SDN sections are collected. Backends that cannot be configured (mock) always have SDN.
func (s *Service) sdnOn() bool {
	if c, ok := s.B.(backend.Configurable); ok {
		cfg := c.Config()
		return cfg.SDN && cfg.NCURI != ""
	}
	return true
}

// dnsOn reports whether the DNS section is collected. Backends that cannot be configured (mock) always have it.
func (s *Service) dnsOn() bool {
	if c, ok := s.B.(backend.Configurable); ok {
		cfg := c.Config()
		return cfg.DNS && cfg.DNSServer != ""
	}
	return true
}

// sections lists the sections to collect now: without SDN the Network Controller and its resources are skipped.
func (s *Service) sections() []string {
	all := Sections()
	sdn, dns := s.sdnOn(), s.dnsOn()
	if sdn && dns {
		return all
	}
	out := all[:0:0]
	for _, x := range all {
		if (!sdn && (x == SecNC || strings.HasPrefix(x, secSDN))) || (!dns && x == SecDNS) {
			continue
		}
		{
			out = append(out, x)
		}
	}
	return out
}

func SDNSection(kind string) string { return secSDN + kind }

type Event struct {
	Section string          `json:"section"`
	Data    json.RawMessage `json:"data"`
}

type Snapshot struct {
	Data   map[string]json.RawMessage `json:"data"`
	Errors map[string]string          `json:"errors,omitempty"`
}

type Service struct {
	B   backend.Backend
	TTL time.Duration

	cache *cache.Cache

	mu    sync.Mutex
	all   bool
	dirty map[string]bool
	last  map[string]json.RawMessage
	subs  map[chan Event]struct{}
	kick  chan struct{}
	Jobs  *Jobs

	// Persistent snapshot cache: the last data survives restarts and reconnects so lists appear
	// immediately (marked stale) while the first live refresh is still running.
	persist string
	key     string
	stale   bool
	saveT   *time.Timer
	fresh   map[string]bool
}

func New(b backend.Backend, ttl time.Duration) *Service {
	return &Service{B: b, TTL: ttl, cache: cache.New(), last: map[string]json.RawMessage{},
		subs: map[chan Event]struct{}{}, kick: make(chan struct{}, 1), Jobs: NewJobs()}
}

func (s *Service) ready() bool {
	r, ok := s.B.(backend.Readiness)
	return !ok || r.Configured()
}

// MetaSection is the pseudo section carrying {"stale":bool}: true while the shown data comes from the cache.
const MetaSection = "_meta"

type diskCache struct {
	Key   string                     `json:"key"`
	Saved time.Time                  `json:"saved"`
	Data  map[string]json.RawMessage `json:"data"`
}

// SetPersist enables the on-disk cache. Data saved for the same key (cluster/host/user) is loaded
// right away and marked stale until the first fresh refresh completes.
func (s *Service) SetPersist(path, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.persist, s.key = path, key
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var dc diskCache
	if json.Unmarshal(b, &dc) != nil || dc.Key != key || len(dc.Data) == 0 {
		return
	}
	for sec, d := range dc.Data {
		s.last[sec] = d
	}
	s.stale = true
}

// saveLocked schedules a debounced write of the published data. Callers hold s.mu.
func (s *Service) saveLocked() {
	if s.persist == "" || s.saveT != nil {
		return
	}
	s.saveT = time.AfterFunc(2*time.Second, func() {
		s.mu.Lock()
		s.saveT = nil
		dc := diskCache{Key: s.key, Saved: time.Now(), Data: make(map[string]json.RawMessage, len(s.last))}
		for k, v := range s.last {
			dc.Data[k] = v
		}
		path := s.persist
		s.mu.Unlock()
		b, err := json.Marshal(dc)
		if err != nil {
			return
		}
		if os.WriteFile(path+".tmp", b, 0o600) == nil {
			_ = os.Rename(path+".tmp", path)
		}
	})
}

// setStaleLocked updates the stale flag and tells subscribers. Callers hold s.mu.
func (s *Service) setStaleLocked(v bool) {
	if s.stale == v {
		return
	}
	s.stale = v
	ev := s.metaLocked()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Service) metaLocked() Event {
	d, _ := json.Marshal(map[string]bool{"stale": s.stale})
	return Event{Section: MetaSection, Data: d}
}

// Live returns the last published data of a section, or nil while it is only the copy from the
// persistent cache. It never calls the backend.
func (s *Service) Live(section string) json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale {
		return nil
	}
	return s.last[section]
}

// Reset prepares for changed connection settings. Published data is kept (shown as stale) when key
// is unchanged, so a reconnect to the same cluster fills the lists instantly; otherwise it is dropped.
func (s *Service) Reset(key string) {
	s.cache.InvalidateAll()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fresh = nil
	if key != "" && key == s.key && len(s.last) > 0 {
		s.setStaleLocked(true)
		return
	}
	s.key = key
	s.last = map[string]json.RawMessage{}
	s.setStaleLocked(false)
	s.saveLocked()
}
func (s *Service) load(ctx context.Context, section string) (any, error) {
	if !s.ready() {
		return nil, backend.ErrNotConfigured
	}
	if (section == SecNC || strings.HasPrefix(section, secSDN)) && !s.sdnOn() {
		return nil, backend.ErrNotFound
	}
	if section == SecRoles || section == SecDNS {
		x, ok := s.B.(backend.Extras)
		if !ok || (section == SecDNS && !s.dnsOn()) {
			return nil, backend.ErrNotFound
		}
		if section == SecRoles {
			return x.ClusterRoles(ctx)
		}
		return x.DNSInfo(ctx)
	}
	switch section {
	case SecNodes:
		return s.B.Nodes(ctx)
	case SecVMs:
		return s.B.VMs(ctx)
	case SecCSVs:
		return s.B.CSVs(ctx)
	case SecVSw:
		return s.B.VSwitches(ctx)
	case SecNC:
		return s.B.NCStatus(ctx)
	case SecTopo:
		return s.B.Topology(ctx)
	}
	if len(section) > len(secSDN) && section[:len(secSDN)] == secSDN {
		return s.B.SDNList(ctx, section[len(secSDN):])
	}
	return nil, backend.ErrNotFound
}

const topoTTL = 30 * time.Second

// Section returns one cached section as JSON.
func (s *Service) Section(ctx context.Context, section string) (json.RawMessage, error) {
	ttl := s.TTL
	if section == SecTopo && ttl < topoTTL {
		ttl = topoTTL // slow to collect and rarely changes
	}
	return cache.Get(s.cache, section, ttl, func() (json.RawMessage, error) {
		v, err := s.load(ctx, section)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
}

// Snapshot fetches all sections in parallel.
func (s *Service) Snapshot(ctx context.Context) Snapshot {
	return s.snapshotOf(ctx, s.sections())
}

func (s *Service) snapshotOf(ctx context.Context, secs []string) Snapshot {
	snap := Snapshot{Data: map[string]json.RawMessage{}, Errors: map[string]string{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, sec := range secs {
		wg.Add(1)
		go func(sec string) {
			defer wg.Done()
			d, err := s.Section(ctx, sec)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				snap.Errors[sec] = err.Error()
			} else {
				snap.Data[sec] = d
			}
		}(sec)
	}
	wg.Wait()
	return snap
}

// Subscribe returns a channel receiving the current state followed by changes.
func (s *Service) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	s.mu.Lock()
	for sec, d := range s.last {
		ch <- Event{Section: sec, Data: d}
	}
	if s.stale {
		ch <- s.metaLocked()
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// Refresh polls all sections and publishes the ones that changed. It returns the changed section names.
func (s *Service) Refresh(ctx context.Context) []string {
	return s.refreshOf(ctx, s.sections())
}

// publish stores the section and notifies subscribers when it changed.
func (s *Service) publish(sec string, d json.RawMessage) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sec == SecNodes || sec == SecVMs {
		s.markFreshLocked(sec)
	}
	if bytes.Equal(s.last[sec], d) {
		return false
	}
	s.last[sec] = d
	s.saveLocked()
	for ch := range s.subs {
		select {
		case ch <- Event{Section: sec, Data: d}:
		default: // slow consumer: drop; it will receive the next change or reconnect
		}
	}
	return true
}

// markFreshLocked clears the stale flag once both host and VM lists were loaded live.
func (s *Service) markFreshLocked(sec string) {
	if s.fresh == nil {
		s.fresh = map[string]bool{}
	}
	s.fresh[sec] = true
	if s.fresh[SecNodes] && s.fresh[SecVMs] {
		s.setStaleLocked(false)
	}
}

// Cached returns the last published data without touching the backend (nil if nothing is loaded yet).
func (s *Service) Cached() *Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.last) == 0 {
		return nil
	}
	snap := Snapshot{Data: make(map[string]json.RawMessage, len(s.last))}
	for k, v := range s.last {
		snap.Data[k] = v
	}
	return &snap
}

// refreshOf loads the sections and publishes each one as soon as it arrives. The list sections
// (nodes, VMs, CSVs) go first and alone so the UI fills quickly; the slower ones follow with limited concurrency.
func (s *Service) refreshOf(ctx context.Context, secs []string) []string {
	var primary, rest []string
	for _, sec := range secs {
		if sec == SecNodes || sec == SecVMs || sec == SecCSVs {
			primary = append(primary, sec)
		} else {
			rest = append(rest, sec)
		}
	}
	var mu sync.Mutex
	var changed []string
	run := func(list []string, limit int) {
		sem := make(chan struct{}, limit)
		var wg sync.WaitGroup
		for _, sec := range list {
			wg.Add(1)
			sem <- struct{}{}
			go func(sec string) {
				defer wg.Done()
				defer func() { <-sem }()
				d, err := s.Section(ctx, sec)
				if err != nil {
					return
				}
				if s.publish(sec, d) {
					mu.Lock()
					changed = append(changed, sec)
					mu.Unlock()
				}
			}(sec)
		}
		wg.Wait()
	}
	run(primary, len(primary)+1)
	run(rest, 3)
	return changed
}

// Invalidate expires cached data and requests an immediate refresh.
func (s *Service) Invalidate() {
	s.cache.InvalidateAll()
	s.mu.Lock()
	s.all = true
	s.mu.Unlock()
	s.wake()
}

// InvalidateSections expires only the given sections and refreshes just those, which is much
// faster than a full refresh after an operation with a known scope.
func (s *Service) InvalidateSections(secs ...string) {
	s.cache.Invalidate(secs...)
	s.mu.Lock()
	if s.dirty == nil {
		s.dirty = map[string]bool{}
	}
	for _, sec := range secs {
		s.dirty[sec] = true
	}
	s.mu.Unlock()
	s.wake()
}

func (s *Service) wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// takeDirty returns the sections to refresh after a kick (nil = everything).
func (s *Service) takeDirty() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, dirty := s.all, s.dirty
	s.all, s.dirty = false, nil
	if all || len(dirty) == 0 {
		return nil
	}
	secs := make([]string, 0, len(dirty))
	for sec := range dirty {
		secs = append(secs, sec)
	}
	return secs
}

// Run polls until ctx is cancelled.
func (s *Service) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	s.Refresh(ctx)
	for {
		var secs []string
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kick:
			secs = s.takeDirty()
		}
		if secs != nil {
			s.cache.Invalidate(secs...)
			s.refreshOf(ctx, secs)
			continue
		}
		s.cache.InvalidateAll()
		s.Refresh(ctx)
	}
}
