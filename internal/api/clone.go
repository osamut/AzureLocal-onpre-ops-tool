package api

import (
	"context"
	"net/http"

	"hvcm/internal/backend"
)

func (s *Server) vmClone(w http.ResponseWriter, r *http.Request) {
	var spec backend.CloneSpec
	if err := decode(r, &spec); err != nil {
		writeErr(w, err)
		return
	}
	if err := spec.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	hint := s.vmHint(r)
	s.submit(w, r, "clone "+hint.Name+" -> "+spec.Name, func(ctx context.Context) error {
		return s.Svc.B.CloneVM(backend.WithVMHint(ctx, hint), id, spec)
	})
}

func (s *Server) vmUnclustered(w http.ResponseWriter, r *http.Request) {
	v, err := s.Svc.B.UnclusteredVMs(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) vmRegister(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Node string `json:"node"`
		ID   string `json:"id"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.submit(w, r, "cluster registration "+in.ID+" on "+in.Node, func(ctx context.Context) error {
		return s.Svc.B.RegisterVM(ctx, in.Node, in.ID)
	})
}
