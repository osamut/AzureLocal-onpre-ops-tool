package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"hvcm/internal/azure"
	"hvcm/internal/backend"
)

func (s *Server) mocScan(ctx context.Context) (backend.MocHost, []backend.MocLeftover, error) {
	h, ok := s.Svc.B.(backend.MocHost)
	if !ok || s.Az == nil {
		return nil, nil, fmt.Errorf("%w: この接続では MOC の確認はできません", backend.ErrBadRequest)
	}
	// Azure is read after MOC, so a resource created in between is not reported as a leftover.
	st, err := h.MocState(ctx)
	if err != nil {
		return nil, nil, err
	}
	machines, nics, disks, err := s.Az.Named(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: Azure の一覧を取得できないため判定できません: %v", backend.ErrBadRequest, err)
	}
	names := func(items []azure.Item) []backend.AzureName {
		out := []backend.AzureName{}
		for _, i := range items {
			out = append(out, backend.AzureName{Name: i.Name, ResourceGroup: i.ResourceGroup})
		}
		return out
	}
	return h, backend.FindMocLeftovers(st, backend.AzureNames{SubscriptionID: s.Az.Config().Subscription,
		Machines: names(machines), NICs: names(nics), Disks: names(disks)}), nil
}

func (s *Server) mocGet(w http.ResponseWriter, r *http.Request) {
	_, items, err := s.mocScan(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// mocDelete removes only the selected records that a fresh scan still judges deletable.
func (s *Server) mocDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items        []backend.MocRecord `json:"items"`
		Acknowledged bool                `json:"acknowledged"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if !in.Acknowledged || len(in.Items) == 0 {
		writeErr(w, fmt.Errorf("%w: 削除する記録の選択と確認が必要です", backend.ErrBadRequest))
		return
	}
	if s.Hyd != nil && s.Hyd.Active() != "" {
		writeErr(w, fmt.Errorf("%w: ハイドレーションの実行中は削除できません", backend.ErrConflict))
		return
	}
	h, items, err := s.mocScan(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	selected := []backend.MocRecord{}
	for _, want := range in.Items {
		i := slices.IndexFunc(items, func(l backend.MocLeftover) bool {
			return l.Kind == want.Kind && l.Name == want.Name && l.Deletable
		})
		if i < 0 {
			writeErr(w, fmt.Errorf("%w: %s は削除できる状態ではありません。もう一度確認してください", backend.ErrConflict, want.Name))
			return
		}
		selected = append(selected, items[i].MocRecord)
	}
	order := map[string]int{backend.MocVM: 0, backend.MocNIC: 1, backend.MocDisk: 2}
	slices.SortStableFunc(selected, func(a, b backend.MocRecord) int { return order[a.Kind] - order[b.Kind] })
	type result struct {
		Name  string `json:"name"`
		Error string `json:"error,omitempty"`
	}
	results := []result{}
	for _, rec := range selected {
		res, state, detail := result{Name: rec.Name}, "ok", ""
		if err := h.MocRemove(r.Context(), rec); err != nil {
			res.Error = backend.RedactText(err.Error())
			state, detail = "error", res.Error
		}
		results = append(results, res)
		if s.OpLog != nil {
			s.OpLog.Add(backend.OpRecord{Time: time.Now(), Operator: osUser, Client: r.RemoteAddr, Result: state, Error: detail,
				Op: "MOC の残った記録を削除: " + rec.Kind + " " + rec.Name + " " + rec.Path})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
