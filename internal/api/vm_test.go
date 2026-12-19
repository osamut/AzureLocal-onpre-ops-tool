package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hvcm/internal/backend"
	"hvcm/internal/service"
)

func TestCreateVMAndConsole(t *testing.T) {
	var gotNode, gotName string
	svc := service.New(backend.NewMock(), time.Minute)
	ts := httptest.NewServer((&Server{Svc: svc, Launch: func(n, v string) error { gotNode, gotName = n, v; return nil }}).Handler())
	defer ts.Close()

	resp, _ := do(t, "POST", ts.URL+"/api/vms?wait=1", `{"name":"new-vm","node":"HV-NODE1","cpuCount":2,"memoryMB":2048,"diskGB":20}`, map[string]string{"Content-Type": "application/json"})
	if resp.StatusCode != 200 {
		t.Fatalf("create: %d", resp.StatusCode)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms", `{"name":"x","node":"HV-NODE1","cpuCount":0,"memoryMB":2048,"diskGB":20}`, nil)
	if resp.StatusCode != 400 {
		t.Fatalf("invalid spec: %d", resp.StatusCode)
	}
	vms, _ := svc.B.VMs(context.Background())
	var id string
	for _, v := range vms {
		if v.Name == "new-vm" {
			id = v.ID
		}
	}
	if id == "" {
		t.Fatal("vm not created")
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms/"+id+"/console", "", nil)
	if resp.StatusCode != 200 || gotNode != "HV-NODE1" || gotName != "new-vm" {
		t.Fatalf("console: %d %q %q", resp.StatusCode, gotNode, gotName)
	}
	resp, body := do(t, "GET", ts.URL+"/api/vms/"+id+"/console.rdp", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "full address:s:HV-NODE1") {
		t.Fatalf("rdp: %d %s", resp.StatusCode, body)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms/nope/console", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing vm: %d", resp.StatusCode)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms?wait=1", `{"name":"net-vm","node":"HV-NODE1","cpuCount":2,"memoryMB":2048,"diskGB":20,"vnet":"vnet-prod","vsubnet":"web","ipAddress":"192.168.1.10"}`, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("create with vnet: %d", resp.StatusCode)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms?wait=1", `{"name":"bad-vm","node":"HV-NODE1","cpuCount":2,"memoryMB":2048,"diskGB":20,"vnet":"nope","vsubnet":"web"}`, nil)
	if resp.StatusCode == 200 {
		t.Fatal("unknown vnet must fail")
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms", `{"name":"v","node":"HV-NODE1","cpuCount":2,"memoryMB":2048,"diskGB":20,"vnet":"vnet-prod","vsubnet":"web","vlanId":5}`, nil)
	if resp.StatusCode != 400 {
		t.Fatalf("vlan+vnet: %d", resp.StatusCode)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/refresh", "", nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("refresh: %d", resp.StatusCode)
	}
	resp, _ = do(t, "DELETE", ts.URL+"/api/vms/"+id+"?wait=1", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	resp, _ = do(t, "DELETE", ts.URL+"/api/vms/"+id+"?wait=1", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("delete twice: %d", resp.StatusCode)
	}
	resp, body = do(t, "GET", ts.URL+"/api/vswitches", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"sdn":true`) {
		t.Fatalf("vswitches: %d %s", resp.StatusCode, body)
	}
}
