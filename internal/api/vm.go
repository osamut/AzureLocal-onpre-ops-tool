package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"

	"hvcm/internal/backend"
	"hvcm/internal/service"
)

func (s *Server) vmCreate(w http.ResponseWriter, r *http.Request) {
	var spec backend.VMSpec
	if err := decode(r, &spec); err != nil {
		writeErr(w, err)
		return
	}
	if err := spec.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "create vm "+spec.Name, func(ctx context.Context) error { return s.Svc.B.CreateVM(ctx, spec) }, vmSections...)
}

func (s *Server) vmDelete(w http.ResponseWriter, r *http.Request) {
	vm, err := s.findVM(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	files := r.URL.Query().Get("deleteFiles") == "1"
	hint := vm
	s.submitSecs(w, r, "delete vm "+vm.Name, func(ctx context.Context) error {
		return s.Svc.B.DeleteVM(backend.WithVMHint(ctx, hint), vm.ID, files)
	}, vmSections...)
}

func (s *Server) findVM(r *http.Request) (backend.VM, error) {
	// Use the cached VM list; querying the cluster here made the console button slow.
	var vms []backend.VM
	raw, err := s.Svc.Section(r.Context(), service.SecVMs)
	if err == nil {
		err = json.Unmarshal(raw, &vms)
	}
	if err != nil {
		if vms, err = s.Svc.B.VMs(r.Context()); err != nil {
			return backend.VM{}, err
		}
	}
	id := r.PathValue("id")
	for _, v := range vms {
		if v.ID == id {
			return v, nil
		}
	}
	return backend.VM{}, fmt.Errorf("vm %q: %w", id, backend.ErrNotFound)
}

// vmConsole opens Hyper-V Virtual Machine Connection (vmconnect.exe) on the machine running hvcm.
func (s *Server) vmConsole(w http.ResponseWriter, r *http.Request) {
	proxied := r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Real-IP") != ""
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err != nil || proxied || !net.ParseIP(host).IsLoopback() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "console can only be opened from the machine running hvcm"})
		return
	}
	vm, err := s.findVM(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	launch := s.Launch
	if launch == nil {
		launch = launchVMConnect
	}
	if err := launch(vm.Node, vm.Name); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "launched"})
}

func launchVMConnect(node, name string) error {
	if !nodeOK(node) || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") {
		return fmt.Errorf("%w: invalid node or VM name", backend.ErrBadRequest)
	}
	bin, err := exec.LookPath("vmconnect.exe")
	if err != nil {
		return fmt.Errorf("vmconnect.exe not found; install the Hyper-V management tools (RSAT) on this machine, or use the RDP file")
	}
	return exec.Command(bin, node, name).Start()
}

func nodeOK(n string) bool {
	return n != "" && !strings.ContainsAny(n, " /\\\"'") && !strings.HasPrefix(n, "-")
}

// vmRDP returns an .rdp file that connects to the VM console through the host's VMConnect port.
func (s *Server) vmRDP(w http.ResponseWriter, r *http.Request) {
	vm, err := s.findVM(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !nodeOK(vm.Node) {
		writeErr(w, backend.ErrBadRequest)
		return
	}
	rdp := fmt.Sprintf("full address:s:%s\r\nserver port:i:2179\r\npcb:s:%s\r\nusername:s:\r\nenablecredsspsupport:i:0\r\nauthentication level:i:0\r\nprompt for credentials:i:1\r\n", vm.Node, vm.ID)
	w.Header().Set("Content-Type", "application/x-rdp")
	w.Header().Set("Content-Disposition", `attachment; filename="console.rdp"`)
	_, _ = w.Write([]byte(rdp))
}
