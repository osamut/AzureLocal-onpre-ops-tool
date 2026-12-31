package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"hvcm/internal/backend"
)

type countingBackend struct {
	*backend.Mock
	vmCalls int32
}

func (c *countingBackend) VMs(ctx context.Context) ([]backend.VM, error) {
	atomic.AddInt32(&c.vmCalls, 1)
	return c.Mock.VMs(ctx)
}

func TestSnapshotCachedAndComplete(t *testing.T) {
	cb := &countingBackend{Mock: backend.NewMock()}
	s := New(cb, time.Minute)
	snap := s.Snapshot(context.Background())
	if len(snap.Errors) != 0 || len(snap.Data) != len(Sections()) {
		t.Fatalf("snapshot incomplete: %v %d", snap.Errors, len(snap.Data))
	}
	s.Snapshot(context.Background())
	if cb.vmCalls != 1 {
		t.Fatalf("vms fetched %d times, want 1", cb.vmCalls)
	}
}

func TestRefreshPublishesOnlyChanges(t *testing.T) {
	m := backend.NewMock()
	s := New(m, time.Minute)
	ctx := context.Background()
	s.Refresh(ctx)
	ch, cancel := s.Subscribe()
	defer cancel()
	for i := 0; i < len(Sections()); i++ { // initial state replay
		<-ch
	}
	s.cache.InvalidateAll()
	if changed := s.Refresh(ctx); len(changed) != 0 {
		t.Fatalf("unexpected changes %v", changed)
	}
	m.VMPower(ctx, "vm-01", "stop")
	s.cache.InvalidateAll()
	changed := s.Refresh(ctx)
	// a VM's power state also shows in its cluster role
	if len(changed) != 2 || changed[0] != SecVMs || changed[1] != SecRoles {
		t.Fatalf("changed = %v", changed)
	}
	select {
	case ev := <-ch:
		var vms []backend.VM
		json.Unmarshal(ev.Data, &vms)
		if ev.Section != SecVMs || vms[0].State != "Off" {
			t.Fatalf("bad event %v", ev.Section)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
}

func TestJobs(t *testing.T) {
	j := NewJobs()
	done := make(chan struct{})
	id := j.Submit("ok", func(context.Context) error { return nil }, func() { close(done) })
	<-done
	time.Sleep(10 * time.Millisecond)
	if got, _ := j.Get(id); got.Status != "done" {
		t.Fatalf("status %s", got.Status)
	}
	done2 := make(chan struct{})
	id = j.Submit("bad", func(context.Context) error { return context.Canceled }, func() { close(done2) })
	<-done2
	if got, _ := j.Get(id); got.Status != "failed" || got.Error == "" {
		t.Fatalf("job %+v", got)
	}
}

type unconfigured struct {
	*countingBackend
	ok bool
}

func (u *unconfigured) Configured() bool     { return u.ok }
func (u *unconfigured) SetConfigured(v bool) { u.ok = v }

func TestNotConfiguredSkipsBackend(t *testing.T) {
	u := &unconfigured{countingBackend: &countingBackend{Mock: backend.NewMock()}}
	s := New(u, time.Minute)
	if snap := s.Snapshot(context.Background()); len(snap.Data) != 0 || len(snap.Errors) != len(Sections()) {
		t.Fatalf("expected every section to fail while unconfigured: %v", snap)
	}
	if u.vmCalls != 0 {
		t.Fatal("backend was called before configuration")
	}
	u.ok = true
	s.Reset("")
	if snap := s.Snapshot(context.Background()); len(snap.Errors) != 0 {
		t.Fatalf("errors after configuring: %v", snap.Errors)
	}
}

func TestPersistLoadsStaleThenClearsOnFreshData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	b, _ := json.Marshal(diskCache{Key: "c|h|u", Data: map[string]json.RawMessage{SecVMs: json.RawMessage(`[{"name":"old"}]`)}})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(backend.NewMock(), time.Minute)
	s.SetPersist(path, "c|h|u")
	if c := s.Cached(); c == nil || string(c.Data[SecVMs]) != `[{"name":"old"}]` {
		t.Fatalf("cache not loaded: %v", c)
	}
	ch, cancel := s.Subscribe()
	defer cancel()
	sawStale := false
	for len(ch) > 0 {
		if ev := <-ch; ev.Section == MetaSection && string(ev.Data) == `{"stale":true}` {
			sawStale = true
		}
	}
	if !sawStale {
		t.Fatal("stale meta not sent on subscribe")
	}
	s.Refresh(context.Background())
	if s.stale {
		t.Fatal("still stale after live refresh")
	}
}

func TestPersistIgnoresOtherTargetAndResetKeepsSameKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	b, _ := json.Marshal(diskCache{Key: "other", Data: map[string]json.RawMessage{SecVMs: json.RawMessage(`[]`)}})
	_ = os.WriteFile(path, b, 0o600)
	s := New(backend.NewMock(), time.Minute)
	s.SetPersist(path, "c|h|u")
	if s.Cached() != nil {
		t.Fatal("cache of another target must not be used")
	}
	s.Refresh(context.Background())
	s.Reset("c|h|u")
	if s.Cached() == nil || !s.stale {
		t.Fatal("same-key reset must keep data and mark it stale")
	}
	s.Reset("other-cluster")
	if s.Cached() != nil {
		t.Fatal("different key must drop data")
	}
}
