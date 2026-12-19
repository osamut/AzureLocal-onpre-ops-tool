package backend

import "testing"

func TestCheckClusterPath(t *testing.T) {
	ok := []string{"", `C:\ClusterStorage\Vol1`, `c:\clusterstorage\Vol1\VMs`}
	bad := []string{`\\evil\share`, `D:\x`, `C:\ClusterStorage`, `C:\ClusterStorage\Vol1\..\..\Windows`, `C:\Windows`}
	for _, p := range ok {
		if err := CheckClusterPath(p); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range bad {
		if CheckClusterPath(p) == nil {
			t.Errorf("%q should be rejected", p)
		}
	}
}

func TestConfigNCURI(t *testing.T) {
	if (Config{SDN: true, NCURI: "http://attacker.example"}).Validate() == nil {
		t.Error("http to remote host must be rejected")
	}
	if (Config{SDN: true, NCURI: "https://u:p@nc.contoso.local"}).Validate() == nil {
		t.Error("credentials in URI must be rejected")
	}
	if err := (Config{SDN: true, NCURI: "https://nc.contoso.local"}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestRedactText(t *testing.T) {
	if got := RedactText(`failed password=hunter2 for x`); got != `failed password=*** for x` {
		t.Error(got)
	}
}
