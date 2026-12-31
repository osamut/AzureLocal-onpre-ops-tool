package backend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScrubScriptRemovesPasswordLines(t *testing.T) {
	for name, s := range map[string]string{"create": psNCAuth + psCreateVM, "clone": psNCAuth + psCloneVM, "image": psImageVM} {
		if got := scrubScript(s); credentialLine.MatchString(got) {
			t.Errorf("%s still mentions a password: %s", name, credentialLine.FindString(got))
		}
	}
	if got := scrubScript(psNCAuth + "$x=1"); got != "$x=1" {
		t.Errorf("got %q", got)
	}
}

func TestOldLogFilesAreCleaned(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "hvcm-oplog-20260101.jsonl")
	old := `{"op":"x","result":"ok","scripts":[{"script":"$a=1\n$c=ConvertTo-SecureString $a.ncPass","args":{"guestPassword":"***","id":"vm1"}}]}` + "\n"
	if err := os.WriteFile(f, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := len(NewOpLog(dir).List()); n != 1 {
		t.Fatalf("entries = %d", n)
	}
	b, _ := os.ReadFile(f)
	for _, bad := range []string{"SecureString", "ncPass", "guestPassword", "***"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("file still has %q: %s", bad, b)
		}
	}
	if !strings.Contains(string(b), "vm1") {
		t.Errorf("record lost: %s", b)
	}
}
