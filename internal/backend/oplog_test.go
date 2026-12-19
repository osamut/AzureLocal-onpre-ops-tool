package backend

import (
	"context"
	"strings"
	"testing"
)

type fakeEx struct{}

func (fakeEx) Run(context.Context, string, any) ([]byte, error) { return []byte("[]"), nil }

func TestRunCollectsScriptsRedacted(t *testing.T) {
	p := &PowerShell{}
	p.Exec = fakeEx{}
	ctx, calls := WithOpCollector(context.Background())
	_, _ = p.run(ctx, "Stop-VM", map[string]any{"name": "vm1", "Password": "s3cret", "n": map[string]any{"token": "t"}})
	_, _ = p.run(context.Background(), "Get-VM", nil) // reads without a collector are not recorded
	c := calls()
	if len(c) != 1 || c[0].Script != "Stop-VM" {
		t.Fatalf("calls: %+v", c)
	}
	a := string(c[0].Args)
	if strings.Contains(a, "s3cret") || strings.Contains(a, `"t"`) || !strings.Contains(a, "vm1") {
		t.Fatalf("args not redacted: %s", a)
	}
}
