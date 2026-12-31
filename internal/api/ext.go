package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"hvcm/internal/backend"
	"hvcm/internal/service"
)

func (s *Server) volumeCreate(w http.ResponseWriter, r *http.Request) {
	var v backend.VolumeSpec
	if err := decode(r, &v); err != nil {
		writeErr(w, err)
		return
	}
	if v.Resiliency == "" {
		v.Resiliency = "Mirror"
	}
	if v.FileSystem == "" {
		v.FileSystem = "CSVFS_ReFS"
	}
	if err := v.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "create volume "+v.Name, func(ctx context.Context) error { return s.Svc.B.CreateVolume(ctx, v) }, service.SecCSVs, service.SecTopo)
}

func (s *Server) volumeResize(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   string `json:"name"`
		SizeGB int64  `json:"sizeGB"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := backend.ValidateResize(in.Name, in.SizeGB); err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, fmt.Sprintf("resize volume %s to %d GB", in.Name, in.SizeGB), func(ctx context.Context) error { return s.Svc.B.ResizeVolume(ctx, in.Name, in.SizeGB) }, service.SecCSVs, service.SecTopo)
}

func (s *Server) volumeDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       string `json:"name"`
		Confirm    string `json:"confirm"`
		DeleteData bool   `json:"deleteData"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := backend.ValidateVolumeTarget(in.Name); err != nil {
		writeErr(w, err)
		return
	}
	if in.Confirm != in.Name {
		writeErr(w, fmt.Errorf("type the volume name to confirm: %w", backend.ErrConflict))
		return
	}
	s.submitSecs(w, r, fmt.Sprintf("delete volume %s (delete files: %t)", in.Name, in.DeleteData), func(ctx context.Context) error { return s.Svc.B.DeleteVolume(ctx, in.Name, in.DeleteData) }, service.SecCSVs, service.SecTopo)
}

func (s *Server) storageMaintain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
		Name   string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := backend.ValidateMaintenance(in.Action, in.Name); err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "storage "+in.Action+" "+in.Name, func(ctx context.Context) error { return s.Svc.B.MaintainStorage(ctx, in.Action, in.Name) }, service.SecCSVs, service.SecTopo)
}

func (s *Server) nodeAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	node := r.PathValue("node")
	s.submitSecs(w, r, "node "+in.Action+" "+node, func(ctx context.Context) error { return s.Svc.B.NodeAction(ctx, node, in.Action) }, vmSections...)
}

func (s *Server) csvMove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		Node string `json:"node"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "move volume "+in.Name+" -> "+in.Node, func(ctx context.Context) error { return s.Svc.B.MoveCSV(ctx, in.Name, in.Node) }, service.SecCSVs, service.SecTopo)
}

func (s *Server) diskLocate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, fmt.Sprintf("disk LED %v: %s", in.On, in.ID), func(ctx context.Context) error { return s.Svc.B.LocateDisk(ctx, in.ID, in.On) }, service.SecTopo)
}

// listedHost returns the settings gathered with the node list. Just after a save the list can
// still hold the old values, so it is not used then.
func (s *Server) listedHost(node string) *backend.HostSettings {
	if t, ok := s.hostSaved.Load(node); ok && time.Since(t.(time.Time)) < time.Minute {
		return nil
	}
	var nodes []backend.Node
	if json.Unmarshal(s.Svc.Live(service.SecNodes), &nodes) != nil {
		return nil
	}
	for _, n := range nodes {
		if n.Name == node {
			return n.Cfg
		}
	}
	return nil
}

func (s *Server) hostGet(w http.ResponseWriter, r *http.Request) {
	if c := s.listedHost(r.PathValue("node")); c != nil {
		writeJSON(w, http.StatusOK, c)
		return
	}
	h, err := s.Svc.B.HostSettings(r.Context(), r.PathValue("node"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) hostSet(w http.ResponseWriter, r *http.Request) {
	var h backend.HostSettings
	if err := decode(r, &h); err != nil {
		writeErr(w, err)
		return
	}
	h.Node = r.PathValue("node")
	if err := h.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	s.submit(w, r, "host settings "+h.Node, func(ctx context.Context) error {
		s.hostSaved.Store(h.Node, time.Now())
		defer func() { s.hostSaved.Store(h.Node, time.Now()) }()
		return s.Svc.B.SetHostSettings(ctx, h)
	})
}

func (s *Server) vmSettingsGet(w http.ResponseWriter, r *http.Request) {
	hint := s.vmHint(r)
	if c := hint.Cfg; c != nil && r.URL.Query().Get("live") == "" {
		writeJSON(w, http.StatusOK, backend.VMSettings{ID: hint.ID, Name: hint.Name, Node: hint.Node, State: hint.State, CPUCount: hint.CPUCount,
			StartupMB: c.StartupMB, DynamicMemory: c.DynamicMemory, MinMB: c.MinMB, MaxMB: c.MaxMB, Notes: c.Notes, AutoStart: c.AutoStart, AutoStop: c.AutoStop})
		return
	}
	v, err := s.Svc.B.VMSettings(backend.WithVMHint(r.Context(), hint), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) vmSettingsSet(w http.ResponseWriter, r *http.Request) {
	var v backend.VMSettings
	if err := decode(r, &v); err != nil {
		writeErr(w, err)
		return
	}
	if err := v.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	hint := s.vmHint(r)
	s.submit(w, r, "vm settings "+id, func(ctx context.Context) error {
		return s.Svc.B.SetVMSettings(backend.WithVMHint(ctx, hint), id, v)
	})
}

// vmPerf collapses concurrent polls into one remote query and reuses a result for a few seconds.
func (s *Server) vmPerf(w http.ResponseWriter, r *http.Request) {
	s.perfMu.Lock()
	defer s.perfMu.Unlock()
	if time.Since(s.perfAt) > 4*time.Second || s.perf == nil {
		v, err := s.Svc.B.VMPerf(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		if v == nil {
			v = []backend.VMPerf{}
		}
		backend.EnrichNetworks(v, s.sdnCached(r.Context(), backend.KindVirtualNetworks), s.sdnCached(r.Context(), backend.KindLogicalNetworks), s.sdnCached(r.Context(), backend.KindNetworkIfaces))
		s.perf, s.perfAt = v, time.Now()
	}
	writeJSON(w, http.StatusOK, s.perf)
}

func (s *Server) browse(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("all") == "1" {
		isos, err := s.Svc.B.FindISOs(r.Context(), r.PathValue("node"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if isos == nil {
			isos = []backend.FileEntry{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": isos})
		return
	}
	l, err := s.Svc.B.BrowseFiles(r.Context(), r.PathValue("node"), r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if l.Entries == nil {
		l.Entries = []backend.FileEntry{}
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) tree(w http.ResponseWriter, r *http.Request) {
	t, err := s.Svc.B.Tree(r.Context(), r.PathValue("node"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) vmConfigGet(w http.ResponseWriter, r *http.Request) {
	v, err := s.Svc.B.VMConfig(backend.WithVMHint(r.Context(), s.vmHint(r)), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) vmConfigSet(w http.ResponseWriter, r *http.Request) {
	var c backend.VMChange
	err := decode(r, &c)
	if err == nil {
		err = c.Validate()
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	hint := s.vmHint(r)
	s.submit(w, r, "vm settings "+hint.Name, func(ctx context.Context) error {
		return s.Svc.B.ChangeVM(backend.WithVMHint(ctx, hint), id, c)
	})
}

func (s *Server) netAdapters(w http.ResponseWriter, r *http.Request) {
	a, err := s.Svc.B.NetAdapters(r.Context(), r.PathValue("node"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if a == nil {
		a = []backend.NetAdapter{}
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) vswitchCreate(w http.ResponseWriter, r *http.Request) {
	var v backend.VSwitchSpec
	if err := decode(r, &v); err != nil {
		writeErr(w, err)
		return
	}
	if err := v.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "create vswitch "+v.Name, func(ctx context.Context) error { return s.Svc.B.CreateVSwitch(ctx, v) }, service.SecVSw)
}

func (s *Server) vswitchDelete(w http.ResponseWriter, r *http.Request) {
	node, name := r.PathValue("node"), r.PathValue("name")
	s.submitSecs(w, r, "delete vswitch "+name, func(ctx context.Context) error { return s.Svc.B.DeleteVSwitch(ctx, node, name) }, service.SecVSw)
}

// sdnCached returns the cached Network Controller resources of a kind, or nil when unavailable.
func (s *Server) sdnCached(ctx context.Context, kind string) []backend.Resource {
	raw, err := s.Svc.Section(ctx, service.SDNSection(kind))
	if err != nil {
		return nil
	}
	var l []backend.Resource
	_ = json.Unmarshal(raw, &l)
	return l
}

func (s *Server) vmAddDisk(w http.ResponseWriter, r *http.Request) {
	var d backend.DiskSpec
	if err := decode(r, &d); err != nil {
		writeErr(w, err)
		return
	}
	if err := d.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	hint := s.vmHint(r)
	s.submitSecs(w, r, fmt.Sprintf("add disk %dGB to %s", d.SizeGB, id), func(ctx context.Context) error {
		return s.Svc.B.AddVMDisk(backend.WithVMHint(ctx, hint), id, d)
	}, vmSections...)
	s.perfMu.Lock()
	s.perfAt = time.Time{}
	s.perfMu.Unlock()
}
