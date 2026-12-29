package hydration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	rgPrefix = "/subscriptions/22222222-2222-2222-2222-222222222222/resourceGroups/rg1/providers/"
)

func valid() Params {
	return Params{Mode: ModeExecute, TenantID: "11111111-1111-1111-1111-111111111111", SubscriptionID: "22222222-2222-2222-2222-222222222222",
		ResourceGroup: "rg1", MachineName: "vm01", Location: "japaneast",
		ClusterID: rgPrefix + "Microsoft.AzureStackHCI/clusters/c1", CustomLocationID: rgPrefix + "Microsoft.ExtendedLocation/customLocations/cl1",
		LogicalNetworkID: rgPrefix + "Microsoft.AzureStackHCI/logicalNetworks/ln1", LocalVMName: "vm01", ClusterName: "ALCLAB01",
		ReplaceNIC: true, GuestUser: "Administrator", GuestPassword: "Gu3st-Pass", HostPassword: "Hos7-Pass", AccessToken: "tok-abcdef", AzureUser: "u@c.com"}
}

func TestValidate(t *testing.T) {
	p := valid()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.TimeoutSeconds != 900 {
		t.Fatalf("default timeout %d", p.TimeoutSeconds)
	}
	bad := map[string]func(*Params){
		"mode":       func(p *Params) { p.Mode = "x" },
		"tenant":     func(p *Params) { p.TenantID = "t" },
		"machine":    func(p *Params) { p.MachineName = "a b;calc" },
		"cluster id": func(p *Params) { p.ClusterID = "/subscriptions/x" },
		"dns":        func(p *Params) { p.ClusterName = "a;b" },
		"nic no ln":  func(p *Params) { p.LogicalNetworkID = "" },
		"guest":      func(p *Params) { p.GuestPassword = "" },
		"token":      func(p *Params) { p.AccessToken = "" },
		"vm name":    func(p *Params) { p.LocalVMName = "a\nb" },
	}
	for name, mut := range bad {
		q := valid()
		mut(&q)
		if q.Validate() == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	q := valid()
	q.Mode, q.GuestUser, q.GuestPassword = ModePlan, "", ""
	if err := q.Validate(); err != nil {
		t.Errorf("plan without guest credential: %v", err)
	}
}

func TestValidateAcceptsLowerCaseARMID(t *testing.T) {
	p := valid()
	p.CustomLocationID = "/subscriptions/22222222-2222-2222-2222-222222222222/resourcegroups/rg1/providers/microsoft.extendedlocation/customlocations/cl1"
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateHostUserNeedsPassword(t *testing.T) {
	p := valid()
	p.HostUser, p.HostPassword = `LAB\admin`, ""
	if p.Validate() == nil {
		t.Fatal("expected error for a host user without password")
	}
}

func TestConfigJSONHasNoSecrets(t *testing.T) {
	p := valid()
	b, err := p.ConfigJSON()
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, secret := range p.secrets() {
		if strings.Contains(s, secret) {
			t.Fatalf("secret leaked into config: %s", secret)
		}
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m["OsType"] != "Windows" || m["StackHciApiVersion"] != "2026-07-01-preview" {
		t.Fatalf("%v %v", m, err)
	}
}

func TestEmbeddedToolkit(t *testing.T) {
	for _, f := range []string{"toolkit/hvcm-runner.ps1", "toolkit/hvcm-storage.ps1", "toolkit/Invoke-AzureLocalVmSetup.ps1", "toolkit/AzureLocalVmRegistration.psm1"} {
		if _, err := toolkitFS.ReadFile(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	if err := extract(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

type fakeRunner struct {
	release chan struct{}
	err     error
}

func (f fakeRunner) Run(ctx context.Context, p Params, out func(string)) error {
	out("token=" + p.AccessToken + " pw=" + p.GuestPassword)
	out("line2")
	<-f.release
	return f.err
}

func wait(t *testing.T, m *Manager, id string) View {
	for i := 0; i < 200; i++ {
		if v, _ := m.Get(id, 0); v.Status != "running" {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timeout")
	return View{}
}

func TestManagerRedactsBlocksParallelAndPaginates(t *testing.T) {
	rel := make(chan struct{})
	m := NewManager(fakeRunner{release: rel, err: errors.New("failed with Gu3st-Pass")})
	id, err := m.Start(valid())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(valid()); !errors.Is(err, ErrBusy) {
		t.Fatalf("second run must be rejected, got %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	v, _ := m.Get(id, 0)
	if v.Status != "running" || len(v.Lines) != 2 || v.Next != 2 {
		t.Fatalf("%+v", v)
	}
	if strings.Contains(v.Lines[0], "tok-abcdef") || strings.Contains(v.Lines[0], "Gu3st-Pass") {
		t.Fatalf("secret in log: %q", v.Lines[0])
	}
	if v2, _ := m.Get(id, 1); len(v2.Lines) != 1 || v2.Lines[0] != "line2" {
		t.Fatalf("since: %+v", v2)
	}
	close(rel)
	v = wait(t, m, id)
	if v.Status != "failed" || strings.Contains(v.Error, "Gu3st-Pass") {
		t.Fatalf("%+v", v)
	}
	if m.Active() != "" {
		t.Fatal("still active")
	}
	if _, err := m.Start(valid()); err != nil {
		t.Fatalf("new run after finish: %v", err)
	}
}

func TestMockRunner(t *testing.T) {
	m := NewManager(MockRunner{})
	p := valid()
	p.Mode = ModeWhatIf
	id, err := m.Start(p)
	if err != nil {
		t.Fatal(err)
	}
	v := wait(t, m, id)
	if v.Status != "done" || len(v.Lines) < 5 {
		t.Fatalf("%+v", v)
	}
}
