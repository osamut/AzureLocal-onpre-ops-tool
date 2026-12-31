// Package api exposes the REST + SSE interface.
package api

import (
	"context"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"hvcm/internal/azure"
	"hvcm/internal/backend"
	"hvcm/internal/hydration"
	"hvcm/internal/service"
)

type Server struct {
	Svc    *service.Service
	Static http.Handler
	Launch func(node, vmName string) error // opens the VM console; nil = vmconnect.exe
	OpLog  *backend.OpLog                  // change-operation audit log; nil = disabled
	Az     *azure.Manager                  // Azure sign-in / ARM lookups; nil = disabled
	Hyd    *hydration.Manager              // unofficial VM hydration runs; nil = disabled

	// AllowedHosts lists the Host header values (without port) the server answers to; nil = no check (tests).
	AllowedHosts []string
	ConfigPath   string // where PUT /api/config persists the connection settings; empty = not saved
	Token        string // required access token (cookie or Bearer); empty = no authentication

	notesMu sync.Mutex
	notes   []Note

	hostSaved sync.Map // node -> time of the last settings save
	perfMu    sync.Mutex
	perf      []backend.VMPerf
	perfAt    time.Time
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	switch {
	case errors.Is(err, backend.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, backend.ErrBadRequest):
		code = http.StatusBadRequest
	case errors.Is(err, backend.ErrConflict):
		code = http.StatusConflict
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/snapshot", s.snapshot)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/jobs/{id}", s.job)
	for _, sec := range []string{service.SecNodes, service.SecVMs, service.SecCSVs, service.SecVSw, service.SecTopo, service.SecRoles, service.SecDNS} {
		sec := sec
		mux.HandleFunc("GET /api/"+sec, func(w http.ResponseWriter, r *http.Request) { s.section(w, r, sec) })
	}
	mux.HandleFunc("GET /api/sdn/status", func(w http.ResponseWriter, r *http.Request) { s.section(w, r, service.SecNC) })
	mux.HandleFunc("POST /api/vms", s.vmCreate)
	mux.HandleFunc("POST /api/vms/{id}/clone", s.vmClone)
	mux.HandleFunc("POST /api/vms/{id}/image", s.vmImage)
	mux.HandleFunc("GET /api/images", s.imageList)
	mux.HandleFunc("POST /api/images/folders", s.imageFolderAdd)
	mux.HandleFunc("POST /api/images/folders/remove", s.imageFolderRemove)
	mux.HandleFunc("POST /api/images/update", s.imageUpdate)
	mux.HandleFunc("GET /api/isos", s.isoList)
	mux.HandleFunc("POST /api/isos/folders", s.isoFolderAdd)
	mux.HandleFunc("POST /api/isos/folders/remove", s.isoFolderRemove)
	mux.HandleFunc("POST /api/isos/update", s.isoRename)
	mux.HandleFunc("POST /api/isos/delete", s.isoDelete)
	mux.HandleFunc("POST /api/images/delete", s.imageDelete)
	mux.HandleFunc("GET /api/vms/unclustered", s.vmUnclustered)
	mux.HandleFunc("POST /api/vms/register", s.vmRegister)
	mux.HandleFunc("DELETE /api/vms/{id}", s.vmDelete)
	mux.HandleFunc("POST /api/vms/{id}/console", s.vmConsole)
	mux.HandleFunc("GET /api/vms/{id}/console.rdp", s.vmRDP)
	mux.HandleFunc("POST /api/vms/{id}/power", s.vmPower)
	mux.HandleFunc("POST /api/vms/{id}/migrate", s.vmMigrate)
	mux.HandleFunc("GET /api/vms/{id}/settings", s.vmSettingsGet)
	mux.HandleFunc("PUT /api/vms/{id}/settings", s.vmSettingsSet)
	mux.HandleFunc("POST /api/volumes", s.volumeCreate)
	mux.HandleFunc("POST /api/volumes/resize", s.volumeResize)
	mux.HandleFunc("POST /api/volumes/delete", s.volumeDelete)
	mux.HandleFunc("POST /api/storage/maintain", s.storageMaintain)
	mux.HandleFunc("POST /api/disks/locate", s.diskLocate)
	mux.HandleFunc("POST /api/nodes/{node}/action", s.nodeAction)
	mux.HandleFunc("POST /api/csvs/move", s.csvMove)
	mux.HandleFunc("GET /api/hosts/{node}", s.hostGet)
	mux.HandleFunc("PUT /api/hosts/{node}", s.hostSet)
	mux.HandleFunc("GET /api/hosts/{node}/adapters", s.netAdapters)
	mux.HandleFunc("GET /api/vmperf", s.vmPerf)
	mux.HandleFunc("POST /api/vms/{id}/disks", s.vmAddDisk)
	mux.HandleFunc("GET /api/hosts/{node}/files", s.browse)
	mux.HandleFunc("GET /api/hosts/{node}/tree", s.tree)
	mux.HandleFunc("GET /api/vms/{id}/config", s.vmConfigGet)
	mux.HandleFunc("PUT /api/vms/{id}/config", s.vmConfigSet)
	mux.HandleFunc("POST /api/vswitches", s.vswitchCreate)
	mux.HandleFunc("DELETE /api/vswitches/{node}/{name}", s.vswitchDelete)
	mux.HandleFunc("GET /api/sdn/{kind}", s.sdnList)
	mux.HandleFunc("POST /api/sdn/{kind}", s.sdnWrite(true))
	mux.HandleFunc("PUT /api/sdn/{kind}/{id}", s.sdnWrite(false))
	mux.HandleFunc("DELETE /api/sdn/{kind}/{id}", s.sdnDelete)
	mux.HandleFunc("POST /api/refresh", func(w http.ResponseWriter, r *http.Request) {
		s.Svc.Invalidate()
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "refreshing"})
	})
	mux.HandleFunc("GET /api/notes", s.notesGet)
	mux.HandleFunc("PUT /api/notes", s.notesPut)
	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("GET /api/oplog", s.opLogList)
	mux.HandleFunc("PUT /api/config", s.putConfig)
	mux.HandleFunc("POST /api/config/test", s.testConfig)
	mux.HandleFunc("GET /api/azure", s.azureGet)
	mux.HandleFunc("POST /api/azure", s.azurePost)
	mux.HandleFunc("GET /api/azure/resources", s.azureResources)
	mux.HandleFunc("GET /api/consistency", s.consistencyGet)
	mux.HandleFunc("GET /api/moc/leftovers", s.mocGet)
	mux.HandleFunc("POST /api/moc/leftovers/delete", s.mocDelete)
	mux.HandleFunc("POST /api/hydration/run", s.hydrationRun)
	mux.HandleFunc("GET /api/hydration/runs/{id}", s.hydrationGet)
	if s.Static != nil {
		mux.Handle("/", s.Static)
	}
	return s.guard(mux)
}

// RequestHeader must be present on every state-changing request. A custom header cannot be sent
// cross-origin without a CORS preflight, which this server never approves.
const RequestHeader = "X-Hvcm-Request"

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

// guard blocks DNS-rebinding and cross-site requests. When AllowedHosts is set, the Host header must be
// one of those names (defeats DNS rebinding) and state-changing requests need RequestHeader.
func (s *Server) guard(next http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, h := range s.AllowedHosts {
		allowed[strings.ToLower(h)] = true
	}
	deny := func(w http.ResponseWriter, msg string) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": msg})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.AllowedHosts != nil && !allowed[hostOnly(r.Host)] {
			deny(w, "host not allowed")
			return
		}
		if s.azureCallback(w, r) {
			return
		}
		if sf := r.Header.Get("Sec-Fetch-Site"); sf == "cross-site" || sf == "same-site" {
			if returningNavigation(r) {
				// Opening this page again from our own origin makes the browser send the strict cookie.
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=/?signin=done#tab=settings"><a href="/?signin=done#tab=settings">画面に戻る</a>`))
				return
			}
			deny(w, "cross-site request rejected")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || u.Host != r.Host {
					deny(w, "cross-origin request rejected")
					return
				}
			}
			if s.AllowedHosts != nil && r.Header.Get(RequestHeader) == "" {
				deny(w, "missing "+RequestHeader+" header")
				return
			}
		}
		if s.Token != "" && !s.authorize(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// returningNavigation is a whole-page visit to the top page, as after the Azure sign-in, which comes
// back on localhost and continues to the address the user was using (for example 127.0.0.1).
func returningNavigation(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.RawQuery == "" &&
		r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
}

// authorize requires the per-process token (cookie or Bearer). Opening /?token=... sets the cookie,
// so other local processes that cannot see the startup URL cannot call the API.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) bool {
	ok := func(t string) bool { return subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) == 1 }
	if t := r.URL.Query().Get("token"); t != "" && r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
		if ok(t) {
			http.SetCookie(w, &http.Cookie{Name: "hvcm_token", Value: t, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
			return false
		}
	}
	if c, err := r.Cookie("hvcm_token"); err == nil && ok(c.Value) {
		return true
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") && ok(strings.TrimPrefix(h, "Bearer ")) {
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized: open the URL printed at startup (with ?token=...)"})
	} else {
		http.Error(w, "unauthorized: open the URL printed at startup (with ?token=...)", http.StatusUnauthorized)
	}
	return false
}

func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	snap := s.Svc.Snapshot(r.Context())
	if c := s.Svc.Cached(); c != nil {
		snap = *c
	}
	body, _ := json.Marshal(snap)
	sum := sha1.Sum(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *Server) section(w http.ResponseWriter, r *http.Request, sec string) {
	d, err := s.Svc.Section(r.Context(), sec)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(d)
}

func (s *Server) sdnList(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if !backend.ValidKind(kind) {
		writeErr(w, fmt.Errorf("%w: unknown kind %q", backend.ErrBadRequest, kind))
		return
	}
	s.section(w, r, service.SDNSection(kind))
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.Svc.Subscribe()
	defer cancel()
	fmt.Fprint(w, ": connected\n\n")
	fl.Flush()
	ka := time.NewTicker(20 * time.Second)
	defer ka.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "event: update\ndata: %s\n\n", b)
			fl.Flush()
		case <-ka.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) {
	j, ok := s.Svc.Jobs.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, backend.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

// submit runs fn as an async job (202 + job id). With ?wait=1 it waits and returns the result.
func (s *Server) submit(w http.ResponseWriter, r *http.Request, desc string, fn func(context.Context) error) {
	s.submitSecs(w, r, desc, fn)
}

// submitSecs is submit, but after completion refreshes only the given sections (all when none).
func (s *Server) submitSecs(w http.ResponseWriter, r *http.Request, desc string, fn func(context.Context) error, secs ...string) {
	done := s.Svc.Invalidate
	if len(secs) > 0 {
		done = func() { s.Svc.InvalidateSections(secs...) }
	}
	id := s.Svc.Jobs.Submit(desc, s.audited(r, desc, fn), done)
	if r.URL.Query().Get("wait") == "" {
		writeJSON(w, http.StatusAccepted, map[string]string{"jobId": id})
		return
	}
	for {
		j, _ := s.Svc.Jobs.Get(id)
		if j.Status == "done" {
			writeJSON(w, http.StatusOK, j)
			return
		}
		if j.Status == "failed" {
			writeJSON(w, http.StatusBadGateway, j)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", backend.ErrBadRequest, err)
	}
	return nil
}

func (s *Server) vmPower(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if !backend.ValidPowerAction(in.Action) {
		writeErr(w, fmt.Errorf("%w: unknown action %q", backend.ErrBadRequest, in.Action))
		return
	}
	id := r.PathValue("id")
	hint := s.vmHint(r)
	s.submitSecs(w, r, in.Action+" "+id, func(ctx context.Context) error {
		return s.Svc.B.VMPower(backend.WithVMHint(ctx, hint), id, in.Action)
	}, vmSections...)
}

var vmSections = []string{service.SecVMs, service.SecNodes, service.SecCSVs, service.SecRoles}

// vmHint returns the cached node/name of the VM so the backend can skip a cluster-wide search.
func (s *Server) vmHint(r *http.Request) backend.VM {
	raw, err := s.Svc.Section(r.Context(), service.SecVMs)
	if err != nil {
		return backend.VM{}
	}
	var vms []backend.VM
	if json.Unmarshal(raw, &vms) != nil {
		return backend.VM{}
	}
	id := r.PathValue("id")
	for _, v := range vms {
		if v.ID == id {
			return v
		}
	}
	return backend.VM{}
}

func (s *Server) vmMigrate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Destination string `json:"destination"`
		Type        string `json:"type"` // "quick" = quick migration (Off/Saved VMs); otherwise live
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if in.Destination == "" {
		writeErr(w, fmt.Errorf("%w: destination is required", backend.ErrBadRequest))
		return
	}
	id := r.PathValue("id")
	hint := s.vmHint(r)
	if in.Type == "quick" {
		if hint.State != "Off" && hint.State != "Saved" {
			writeErr(w, fmt.Errorf("%w: quick migration needs an Off or Saved VM", backend.ErrBadRequest))
			return
		}
		s.submitSecs(w, r, "quick migrate "+id+" -> "+in.Destination,
			func(ctx context.Context) error {
				return s.Svc.B.QuickMigrate(backend.WithVMHint(ctx, hint), id, in.Destination)
			}, vmSections...)
		return
	}
	s.submitSecs(w, r, "migrate "+id+" -> "+in.Destination,
		func(ctx context.Context) error {
			return s.Svc.B.LiveMigrate(backend.WithVMHint(ctx, hint), id, in.Destination)
		}, vmSections...)
}

func (s *Server) sdnWrite(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		var res backend.Resource
		if err := decode(r, &res); err != nil {
			writeErr(w, err)
			return
		}
		if !create {
			if res == nil {
				res = backend.Resource{}
			}
			res["id"] = r.PathValue("id")
		}
		if err := backend.ValidateResource(kind, res); err != nil {
			writeErr(w, err)
			return
		}
		op := "update"
		fn := func(ctx context.Context) error { return s.Svc.B.SDNUpdate(ctx, kind, res) }
		if create {
			op = "create"
			fn = func(ctx context.Context) error { return s.Svc.B.SDNCreate(ctx, kind, res) }
		}
		s.submitSecs(w, r, fmt.Sprintf("%s %s/%s", op, kind, res.ID()), fn, service.SDNSection(kind))
	}
}

func (s *Server) sdnDelete(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if !backend.ValidKind(kind) {
		writeErr(w, fmt.Errorf("%w: unknown kind %q", backend.ErrBadRequest, kind))
		return
	}
	s.submitSecs(w, r, fmt.Sprintf("delete %s/%s", kind, id),
		func(ctx context.Context) error { return s.Svc.B.SDNDelete(ctx, kind, id) }, service.SDNSection(kind))
}
