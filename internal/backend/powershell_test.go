package backend

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

type fakeExec struct {
	out    string
	err    error
	script string
	args   any
	calls  int
}

func (f *fakeExec) Run(_ context.Context, script string, args any) ([]byte, error) {
	f.calls++
	f.script, f.args = script, args
	return []byte(f.out), f.err
}

func TestPSClusterAndMapAnyArgs(t *testing.T) {
	f := &fakeExec{out: "{}"}
	p := &PowerShell{Exec: f, Cluster: "ALCLAB01"}
	if err := p.DeleteVM(context.Background(), "11111111-2222-3333-4444-555555555555", false); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.args.(map[string]any); m["cluster"] != "ALCLAB01" {
		t.Fatalf("cluster missing from args: %#v", f.args)
	}
	if !strings.Contains(f.script, "Remove-ClusterGroup") {
		t.Fatal("delete must remove the cluster role")
	}
	if !strings.Contains(psCreateVM, "Add-ClusterVirtualMachineRole -VMId") {
		t.Fatal("create must register the VM from the management host")
	}
}

func TestPSDecodeSingleAndArray(t *testing.T) {
	f := &fakeExec{out: `{"id":"vm1","name":"a","node":"n","state":"Running","cpuCount":2,"memoryMB":1024}`}
	p := &PowerShell{Exec: f}
	vms, err := p.VMs(context.Background())
	if err != nil || len(vms) != 1 || vms[0].Name != "a" {
		t.Fatalf("single: %v %v", vms, err)
	}
	f.out = `[{"id":"1","name":"a"},{"id":"2","name":"b"}]`
	vms, _ = p.VMs(context.Background())
	if len(vms) != 2 {
		t.Fatalf("array: %v", vms)
	}
	f.out = ""
	vms, err = p.VMs(context.Background())
	if err != nil || len(vms) != 0 {
		t.Fatalf("empty: %v %v", vms, err)
	}
}

func TestPSArgsNotInterpolated(t *testing.T) {
	f := &fakeExec{out: "{}"}
	p := &PowerShell{Exec: f}
	if err := p.VMPower(context.Background(), "abc-123", "start"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.script, "abc-123") {
		t.Fatal("argument leaked into script text")
	}
	before := f.calls
	for _, bad := range []string{"x'; Remove-Item *", "a b", "$(calc)", ""} {
		if err := p.VMPower(context.Background(), bad, "start"); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("id %q accepted: %v", bad, err)
		}
		if err := p.LiveMigrate(context.Background(), "ok", bad); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("dest %q accepted: %v", bad, err)
		}
	}
	if f.calls != before {
		t.Fatal("executor invoked for invalid input")
	}
}

func TestPSErrorMapping(t *testing.T) {
	f := &fakeExec{err: errors.New("powershell: NOTFOUND: vm x")}
	p := &PowerShell{Exec: f, SDN: true, NCURI: "https://nc.local"}
	if err := p.VMPower(context.Background(), "x", "start"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	f.err = errors.New("CONFLICT: a")
	if err := p.SDNCreate(context.Background(), KindNSGs, Resource{"id": "a"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v", err)
	}
}

func TestPSVMSettingsUsesHint(t *testing.T) {
	f := &fakeExec{out: `{"id":"1","name":"vm1"}`}
	p := &PowerShell{Exec: f}
	ctx := WithVMHint(context.Background(), VM{Name: "vm1", Node: "N1"})
	if _, err := p.VMSettings(ctx, "11111111-2222-3333-4444-555555555555"); err != nil {
		t.Fatal(err)
	}
	m := f.args.(map[string]any)
	if m["hintName"] != "vm1" || m["hintNode"] != "N1" {
		t.Fatalf("hint not passed: %v", m)
	}
}

func TestPSNCCredential(t *testing.T) {
	f := &fakeExec{out: "[]"}
	p := &PowerShell{Exec: f}
	cfg := Config{SDN: true, NCURI: "https://nc.local", NCUser: `OSAMUT\ncadmin`, NCPassword: "s3cret"}
	if err := p.SetConfig(cfg, ""); err != nil {
		t.Fatal(err)
	}
	p.Exec = f // SetConfig installs a real executor; keep the fake
	if _, err := p.SDNList(context.Background(), KindNSGs); err != nil {
		t.Fatal(err)
	}
	m := f.args.(map[string]any)
	if m["ncUser"] != `OSAMUT\ncadmin` || m["ncPass"] != "s3cret" {
		t.Fatalf("credential not passed: %v", m)
	}
	if strings.Contains(f.script, "s3cret") || !strings.Contains(f.script, "@nca") {
		t.Fatal("password must travel in args and the script must use the credential splat")
	}
	if c := p.Config(); c.NCPassword != "" || !p.HasNCPassword() {
		t.Fatalf("password must not be exposed: %+v", c)
	}
	// blank password keeps the stored one for the same user/endpoint, but not for another user
	cfg.NCPassword = ""
	_ = p.SetConfig(cfg, "")
	if !p.HasNCPassword() {
		t.Fatal("stored password should be kept")
	}
	cfg.NCUser = `OSAMUT\other`
	_ = p.SetConfig(cfg, "")
	if p.HasNCPassword() {
		t.Fatal("password must not be reused for a different user")
	}
	if (Config{NCUser: "a'b"}).Validate() == nil {
		t.Fatal("invalid ncUser accepted")
	}
}

func TestPSSDNPutPayload(t *testing.T) {
	f := &fakeExec{out: "{}"}
	p := &PowerShell{Exec: f, SDN: true, NCURI: "https://nc.local"}
	if err := p.SDNUpdate(context.Background(), KindNSGs, Resource{"id": "a", "rules": []any{}}); err != nil {
		t.Fatal(err)
	}
	m := f.args.(map[string]any)
	if m["noun"] != "AccessControlList" || m["create"] != false || m["id"] != "a" {
		t.Fatalf("args %v", m)
	}
	if _, has := m["props"].(Resource)["id"]; has {
		t.Fatal("id must not be in properties")
	}
}

func TestRemoteExecutorRejectsBadInput(t *testing.T) {
	for _, e := range []RemoteExecutor{{Host: "x'; calc"}, {Host: "OnpreDC", User: "a'b"}, {Host: "OnpreDC", User: "x\u2019+(calc)+\u2019"}} {
		if _, err := e.Run(context.Background(), "1", nil); err == nil || strings.Contains(err.Error(), "powershell:") {
			t.Errorf("%+v: want validation error, got %v", e, err)
		}
	}
}

func TestHostAccessDropsUserWithoutPassword(t *testing.T) {
	t.Setenv("HVCM_REMOTE_PASSWORD", "")
	p := &PowerShell{Exec: &fakeExec{out: "[]"}}
	if err := p.SetConfig(Config{Cluster: "C1", RemoteUser: `LAB\admin`}, ""); err != nil {
		t.Fatal(err)
	}
	if a := p.HostAccess(); a.User != "" || a.Password != "" || a.Cluster != "C1" {
		t.Fatalf("access %q %q", a.User, a.Cluster)
	}
	if err := p.SetConfig(Config{Cluster: "C1", RemoteUser: `LAB\admin`}, "secret"); err != nil {
		t.Fatal(err)
	}
	if a := p.HostAccess(); a.User != `LAB\admin` || a.Password != "secret" {
		t.Fatalf("access user %q", a.User)
	}
}

func TestPSSetConfigAndClusterArg(t *testing.T) {
	f := &fakeExec{out: "[]"}
	p := &PowerShell{Exec: f}
	if err := p.SetConfig(Config{Cluster: "x'; calc"}, ""); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad cluster accepted: %v", err)
	}
	if err := p.SetConfig(Config{RemoteHost: "ALNODE01", RemoteUser: `OSAMUT\labadmin`, Cluster: "ALCLAB01", SDN: true, NCURI: "https://alnc.osamut.net"}, "secret"); err != nil {
		t.Fatal(err)
	}
	c := p.Config()
	if c.Cluster != "ALCLAB01" || c.RemoteHost != "ALNODE01" || !p.HasPassword() {
		t.Fatalf("config %+v", c)
	}
	if _, ok := p.Exec.(RemoteExecutor); !ok {
		t.Fatalf("executor %T", p.Exec)
	}
	// keep the password when the update has none; switch back to local when no host
	if err := p.SetConfig(Config{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Exec.(LocalExecutor); !ok {
		t.Fatalf("executor %T", p.Exec)
	}
	p.Exec = f
	p.Cluster = "C1"
	if _, err := p.Nodes(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.args.(map[string]string)["cluster"] != "C1" {
		t.Fatalf("args %v", f.args)
	}
}

func TestPSNCStatus(t *testing.T) {
	p := &PowerShell{Exec: &fakeExec{out: `[{"name":"a","status":"Up"},{"name":"b","status":"Down"}]`}, SDN: true, NCURI: "https://nc.local"}
	s, err := p.NCStatus(context.Background())
	if err != nil || s.State != "Degraded" || len(s.Nodes) != 2 {
		t.Fatalf("%v %v", s, err)
	}
	s, _ = (&PowerShell{Exec: &fakeExec{}}).NCStatus(context.Background())
	if s.State != "NotConfigured" {
		t.Fatalf("got %v", s)
	}
}

func TestSDNDisabled(t *testing.T) {
	f := &fakeExec{out: "[]"}
	p := &PowerShell{Exec: f, NCURI: "https://nc.local"}
	ctx := context.Background()
	if _, err := p.SDNList(ctx, KindVirtualNetworks); err == nil {
		t.Fatal("SDNList must fail when SDN is off")
	}
	if p.SDNCreate(ctx, KindNSGs, Resource{"id": "a"}) == nil || p.SDNDelete(ctx, KindNSGs, "a") == nil {
		t.Fatal("SDN writes must fail when SDN is off")
	}
	if s, _ := p.NCStatus(ctx); s.State != "NotConfigured" {
		t.Fatalf("nc: %+v", s)
	}
	if err := p.CreateVM(ctx, VMSpec{Name: "a", Node: "n1", CPUCount: 1, MemoryMB: 512, DiskGB: 1, VNet: "v", VSubnet: "s"}); err == nil {
		t.Fatal("vnet attach must fail when SDN is off")
	}
	if err := p.CreateVM(ctx, VMSpec{Name: "a", Node: "n1", CPUCount: 1, MemoryMB: 512, DiskGB: 1}); err != nil {
		t.Fatalf("plain VM: %v", err)
	}
	if p.Config().SDN || (Config{SDN: true}).Validate() == nil {
		t.Fatal("config: sdn flag / required URI")
	}
}

func TestLoadConfigLegacySDN(t *testing.T) {
	dir := t.TempDir()
	old := dir + "/old.json"
	_ = os.WriteFile(old, []byte(`{"cluster":"C1","ncUri":"https://nc.local"}`), 0o600)
	c, ok, err := LoadConfig(old)
	if err != nil || !ok || !c.SDN {
		t.Fatalf("legacy: %+v %v %v", c, ok, err)
	}
	off := dir + "/off.json"
	_ = os.WriteFile(off, []byte(`{"cluster":"C1","sdn":false,"ncUri":"https://nc.local"}`), 0o600)
	if c, _, _ = LoadConfig(off); c.SDN {
		t.Fatal("explicit sdn:false must stay off")
	}
}
