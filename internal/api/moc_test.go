package api

import (
	"strings"
	"testing"

	"hvcm/internal/backend"
)

func TestMocLeftoverRules(t *testing.T) {
	const sub = "22222222-2222-2222-2222-222222222222"
	n := func(s string) string { return s + "-" + sub + "-rg1" }
	disk := func(name, usedBy string, file bool) backend.MocRecord {
		return backend.MocRecord{Kind: backend.MocDisk, Name: name, UsedBy: usedBy, FileExists: file, Path: `C:\ClusterStorage\v\` + name + ".vhdx"}
	}
	st := backend.MocState{HyperVVMs: []string{"Live"}, Records: []backend.MocRecord{
		{Kind: backend.MocVM, Name: n("ok")}, {Kind: backend.MocVM, Name: n("Live")}, {Kind: backend.MocVM, Name: n("gone")},
		{Kind: backend.MocVM, Name: "no-suffix"},
		{Kind: backend.MocNIC, Name: n("ok-nic0")}, {Kind: backend.MocNIC, Name: n("gone-nic0")},
		disk("ok-OsDisk", n("ok"), true), disk("data", "", true), disk(n("azdisk"), "", false),
		disk("gone-OsDisk", "", false), disk("moved-OsDisk", "", true), disk("held-OsDisk", n("gone"), false),
	}}
	got := backend.FindMocLeftovers(st, backend.AzureNames{SubscriptionID: sub,
		Machines: []backend.AzureName{{Name: "ok", ResourceGroup: "RG1"}},
		NICs:     []backend.AzureName{{Name: "ok-nic0", ResourceGroup: "rg1"}},
		Disks:    []backend.AzureName{{Name: "azdisk", ResourceGroup: "rg1"}}})
	var res []string
	for _, l := range got {
		s := strings.Split(l.Name, "-"+sub)[0]
		if l.Deletable {
			s += "+"
		}
		res = append(res, s)
	}
	want := "Live gone+ gone-nic0+ data gone-OsDisk+ moved-OsDisk held-OsDisk"
	if strings.Join(res, " ") != want {
		t.Fatalf("got %q want %q", strings.Join(res, " "), want)
	}
}

func TestMocDeleteRechecks(t *testing.T) {
	ts := newAzureTS(t)
	do(t, "POST", ts.URL+"/api/azure", `{"action":"save","config":{"tenant":"11111111-1111-1111-1111-111111111111","subscription":"22222222-2222-2222-2222-222222222222","resourceGroup":"rg1","location":"japaneast"}}`, nil)
	url := ts.URL + "/api/moc/leftovers"
	resp, body := do(t, "GET", url, "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "test-old-OsDisk") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	for req, code := range map[string]int{
		`{"items":[{"kind":"disk","name":"test-old-OsDisk"}]}`:                        400,
		`{"items":[{"kind":"disk","name":"test-moved-OsDisk"}],"acknowledged":true}`:  409,
		`{"items":[{"kind":"disk","name":"LocalVM-not-listed"}],"acknowledged":true}`: 409,
	} {
		if resp, body = do(t, "POST", url+"/delete", req, nil); resp.StatusCode != code {
			t.Fatalf("%s: %d %s", req, resp.StatusCode, body)
		}
	}
	if resp, body = do(t, "POST", url+"/delete", `{"items":[{"kind":"disk","name":"test-old-OsDisk"}],"acknowledged":true}`, nil); resp.StatusCode != 200 {
		t.Fatalf("delete %d %s", resp.StatusCode, body)
	}
	if _, body = do(t, "GET", url, "", nil); strings.Contains(string(body), "test-old-OsDisk") {
		t.Fatalf("still listed: %s", body)
	}
}
