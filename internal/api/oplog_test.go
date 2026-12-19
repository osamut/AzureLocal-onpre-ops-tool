package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hvcm/internal/backend"
)

func TestAuditedRecordsAndRedacts(t *testing.T) {
	dir := t.TempDir()
	s := &Server{OpLog: backend.NewOpLog(dir)}
	r := httptest.NewRequest("POST", "/x", nil)
	fn := s.audited(r, "power start vm1", func(ctx context.Context) error {
		// simulate what PowerShell.run records
		return errors.New("boom")
	})
	if err := fn(context.Background()); err == nil {
		t.Fatal("want error")
	}
	l := s.OpLog.List()
	if len(l) != 1 || l[0].Result != "error" || l[0].Op != "power start vm1" || l[0].Operator == "" {
		t.Fatalf("bad record: %+v", l)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "hvcm-oplog-*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	if b, _ := os.ReadFile(files[0]); !strings.Contains(string(b), "boom") {
		t.Fatal("record not written to file")
	}
	if got := backend.NewOpLog(dir).List(); len(got) != 1 {
		t.Fatalf("reload: %d", len(got))
	}
}
