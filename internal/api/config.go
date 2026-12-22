package api

import (
	"context"
	"net/http"
	"time"

	"hvcm/internal/backend"
)

type configView struct {
	backend.Config
	Configurable  bool `json:"configurable"`
	HasPassword   bool `json:"hasPassword"`
	HasNCPassword bool `json:"hasNcPassword"`
	Ready         bool `json:"configured"`
}

func (s *Server) view() configView {
	if c, ok := s.Svc.B.(backend.Configurable); ok {
		ready := true
		if r, ok := s.Svc.B.(backend.Readiness); ok {
			ready = r.Configured()
		}
		v := configView{Config: c.Config(), Configurable: true, HasPassword: c.HasPassword(), Ready: ready}
		if n, ok := s.Svc.B.(interface{ HasNCPassword() bool }); ok {
			v.HasNCPassword = n.HasNCPassword()
		}
		return v
	}
	return configView{Config: backend.Config{Backend: "mock", SDN: true, DNS: true, DNSServer: "DC01"}}
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.view())
}

func (s *Server) putConfig(w http.ResponseWriter, r *http.Request) {
	c, ok := s.Svc.B.(backend.Configurable)
	if !ok {
		writeErr(w, backend.ErrBadRequest)
		return
	}
	var in struct {
		backend.Config
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := c.SetConfig(in.Config, in.Password); err != nil {
		writeErr(w, err)
		return
	}
	if s.ConfigPath != "" {
		if err := backend.SaveConfig(s.ConfigPath, c.Config()); err != nil {
			writeErr(w, err)
			return
		}
	}
	s.Svc.Reset(c.Config().CacheKey())
	s.Svc.Invalidate()
	writeJSON(w, http.StatusOK, s.view())
}

// testConfig probes the current settings: cluster nodes and Network Controller.
func (s *Server) testConfig(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res := map[string]any{"cluster": map[string]any{"ok": true}, "nc": map[string]any{"ok": true}}
	nodes, err := s.Svc.B.Nodes(ctx)
	if err != nil {
		res["cluster"] = map[string]any{"ok": false, "error": err.Error()}
	} else {
		res["cluster"] = map[string]any{"ok": true, "nodes": len(nodes)}
	}
	if x, ok := s.Svc.B.(backend.Extras); ok {
		if c, ok := s.Svc.B.(backend.Configurable); ok && c.Config().DNS {
			if d, err := x.DNSInfo(ctx); err != nil {
				res["dns"] = map[string]any{"ok": false, "error": err.Error()}
			} else {
				res["dns"] = map[string]any{"ok": true, "zones": len(d.Zones), "records": len(d.Records)}
			}
		}
	}
	if c, ok := s.Svc.B.(backend.Configurable); ok && !c.Config().SDN {
		delete(res, "nc")
		writeJSON(w, http.StatusOK, res)
		return
	}
	st, err := s.Svc.B.NCStatus(ctx)
	switch {
	case err != nil:
		res["nc"] = map[string]any{"ok": false, "error": err.Error()}
	case st.State == "NotConfigured":
		res["nc"] = map[string]any{"ok": false, "error": "NC URI not set"}
	default:
		res["nc"] = map[string]any{"ok": true, "state": st.State, "nodes": len(st.Nodes)}
	}
	writeJSON(w, http.StatusOK, res)
}
