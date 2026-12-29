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

func (s *Server) hostGet(w http.ResponseWriter, r *http.Request) {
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
	s.submit(w, r, "host settings "+h.Node, func(ctx context.Context) error { return s.Svc.B.SetHostSettings(ctx, h) })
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
