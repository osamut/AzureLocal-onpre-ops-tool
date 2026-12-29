package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"hvcm/internal/backend"
)

// consistencyGet returns what each layer holds; the browser compares them. It changes nothing.
func (s *Server) consistencyGet(w http.ResponseWriter, r *http.Request) {
	h, ok := s.Svc.B.(backend.ConsistencyHost)
	if !ok || s.Az == nil {
		writeErr(w, fmt.Errorf("%w: この接続では整合性チェックはできません", backend.ErrBadRequest))
		return
	}
	node, err := h.ConsistencyData(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	var names struct {
		Nodes []struct{ N string }    `json:"nodes"`
		HCI   []struct{ Name string } `json:"hci"`
	}
	if err := json.Unmarshal(node, &names); err != nil {
		writeErr(w, fmt.Errorf("decode node data: %w", err))
		return
	}
	nodes := []string{}
	for _, n := range names.Nodes {
		nodes = append(nodes, n.N)
	}
	cluster := ""
	if len(names.HCI) > 0 {
		cluster = names.HCI[0].Name
	}
	if a, ok := s.Svc.B.(backend.AzureHost); ok && cluster == "" {
		cluster = a.HostAccess().Cluster
	}
	// Azure is read after the cluster, so a resource created in between is not reported as missing.
	az, err := s.Az.Consistency(r.Context(), cluster, nodes)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: Azure の情報を取得できないため判定できません: %v", backend.ErrBadRequest, err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"azure": az, "node": node})
}
