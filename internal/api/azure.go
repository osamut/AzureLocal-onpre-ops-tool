package api

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hvcm/internal/azure"
	"hvcm/internal/backend"
	"hvcm/internal/hydration"
	"hvcm/internal/service"
)

func (s *Server) azureGet(w http.ResponseWriter, r *http.Request) {
	if s.Az == nil {
		writeErr(w, fmt.Errorf("%w: Azure 連携は無効です", backend.ErrNotFound))
		return
	}
	writeJSON(w, http.StatusOK, s.Az.Status())
}

// azurePost handles the settings actions: save, discover, signin-device, signin-browser, signout.
func (s *Server) azurePost(w http.ResponseWriter, r *http.Request) {
	if s.Az == nil {
		writeErr(w, fmt.Errorf("%w: Azure 連携は無効です", backend.ErrNotFound))
		return
	}
	var in struct {
		Action string       `json:"action"`
		Config azure.Config `json:"config"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	switch in.Action {
	case "save":
		if err := s.Az.SetConfig(in.Config); err != nil {
			writeErr(w, fmt.Errorf("%w: %v", backend.ErrBadRequest, err))
			return
		}
		writeJSON(w, http.StatusOK, s.Az.Status())
	case "discover":
		d, ok := s.Svc.B.(backend.AzureHost)
		if !ok {
			writeErr(w, fmt.Errorf("%w: このバックエンドは自動検出に対応していません", backend.ErrBadRequest))
			return
		}
		info, err := d.AzureDiscover(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	case "signin-device":
		code, u, err := s.Az.StartDevice(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"userCode": code, "verifyUrl": u})
	case "signin-browser":
		_, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			port = "80"
		}
		if _, err := strconv.Atoi(port); err != nil {
			writeErr(w, fmt.Errorf("%w: invalid port", backend.ErrBadRequest))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": s.Az.StartBrowser("http://localhost:"+port, "http://"+r.Host)})
	case "signout":
		s.Az.SignOut()
		writeJSON(w, http.StatusOK, s.Az.Status())
	default:
		writeErr(w, fmt.Errorf("%w: unknown action", backend.ErrBadRequest))
	}
}

func (s *Server) azureResources(w http.ResponseWriter, r *http.Request) {
	if s.Az == nil {
		writeErr(w, fmt.Errorf("%w: Azure 連携は無効です", backend.ErrNotFound))
		return
	}
	res, err := s.Az.Resources(r.Context())
	if err != nil {
		writeErr(w, fmt.Errorf("%w: %v", backend.ErrBadRequest, err))
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// azureCallback finishes the browser sign-in. The redirect comes from login.microsoftonline.com, so it is
// a cross-site navigation; it is only accepted when `state` matches a sign-in this process started.
func (s *Server) azureCallback(w http.ResponseWriter, r *http.Request) bool {
	if s.Az == nil || r.Method != http.MethodGet || r.URL.Path != "/" {
		return false
	}
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" || (q.Get("code") == "" && q.Get("error") == "") || !s.Az.HasState(state) {
		return false
	}
	dest := s.Az.HandleCallback(r.Context(), q.Get("code"), state, q.Get("error"))
	if u, err := url.Parse(dest); err != nil || (u.Host != "" && !s.hostAllowed(u.Host)) {
		dest = "/"
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
	return true
}

func (s *Server) hostAllowed(h string) bool {
	if s.AllowedHosts == nil {
		return true
	}
	h = hostOnly(h)
	for _, a := range s.AllowedHosts {
		if strings.EqualFold(a, h) {
			return true
		}
	}
	return false
}

type hydrationReq struct {
	hydration.Params
	VMID string `json:"vmId"`
	// Acknowledged must be true: the UI shows the "unofficial tool" warning and the user accepted it.
	Acknowledged bool `json:"acknowledged"`
}

func (s *Server) hydrationRun(w http.ResponseWriter, r *http.Request) {
	if s.Az == nil || s.Hyd == nil {
		writeErr(w, fmt.Errorf("%w: ハイドレーションは無効です", backend.ErrNotFound))
		return
	}
	var in hydrationReq
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if !in.Acknowledged {
		writeErr(w, fmt.Errorf("%w: 非公式ツールである旨の注意事項への同意が必要です", backend.ErrBadRequest))
		return
	}
	p := in.Params
	var vm backend.VM
	raw, err := s.Svc.Section(r.Context(), service.SecVMs)
	if err == nil {
		var vms []backend.VM
		if json.Unmarshal(raw, &vms) == nil {
			for _, v := range vms {
				if v.ID == in.VMID {
					vm = v
				}
			}
		}
	}
	if vm.ID == "" {
		writeErr(w, fmt.Errorf("%w: VM が見つかりません", backend.ErrNotFound))
		return
	}
	p.LocalVMName, p.ExpectedVMID = vm.Name, vm.ID
	// An Azure Local VM must use an Azure-managed NIC, which always has a static address.
	p.ReplaceNIC, p.ConvertDHCP = true, true
	cfg := s.Az.Config()
	p.TenantID, p.SubscriptionID = cfg.Tenant, cfg.Subscription
	p.Location = cfg.Location
	if p.ResourceGroup == "" {
		p.ResourceGroup = cfg.ResourceGroup
	}
	if h, ok := s.Svc.B.(backend.AzureHost); ok {
		a := h.HostAccess()
		p.ClusterName = a.Cluster
		if p.HostUser == "" {
			p.HostUser, p.HostPassword = a.User, a.Password
		}
	}
	tok, user, err := s.Az.AccessToken(r.Context())
	if err != nil {
		writeErr(w, fmt.Errorf("%w: %v", backend.ErrBadRequest, err))
		return
	}
	p.AccessToken, p.AzureUser = tok, user
	record := func(op, result, detail string) {
		if s.OpLog != nil {
			s.OpLog.Add(backend.OpRecord{Time: time.Now(), Operator: osUser, Client: r.RemoteAddr, Result: result, Error: detail, Op: op})
		}
	}
	target := fmt.Sprintf("%s → %s / モード %s", vm.Name, p.MachineName, p.Mode)
	id, err := s.Hyd.Start(p, func(run hydration.Run, tail []string) {
		if run.Status == "done" {
			record("VM ハイドレーション (非公式ツール) 終了: "+target, "ok", "")
			return
		}
		record("VM ハイドレーション (非公式ツール) 失敗: "+target, "error", backend.RedactText(run.Error+"\n"+strings.Join(tail, "\n")))
	})
	if err != nil {
		record("VM ハイドレーション (非公式ツール) 開始できず: "+target, "error", err.Error())
		if err == hydration.ErrBusy {
			err = fmt.Errorf("%w: %v", backend.ErrConflict, err)
		} else {
			err = fmt.Errorf("%w: %v", backend.ErrBadRequest, err)
		}
		writeErr(w, err)
		return
	}
	record("VM ハイドレーション (非公式ツール) 開始: "+target, "ok", "")
	writeJSON(w, http.StatusAccepted, map[string]string{"runId": id})
}

func (s *Server) hydrationGet(w http.ResponseWriter, r *http.Request) {
	if s.Hyd == nil {
		writeErr(w, fmt.Errorf("%w: ハイドレーションは無効です", backend.ErrNotFound))
		return
	}
	since, _ := strconv.Atoi(r.URL.Query().Get("since"))
	v, ok := s.Hyd.Get(r.PathValue("id"), since)
	if !ok {
		writeErr(w, fmt.Errorf("%w: run not found", backend.ErrNotFound))
		return
	}
	writeJSON(w, http.StatusOK, v)
}
