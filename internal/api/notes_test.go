package api

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hvcm/internal/backend"
	"hvcm/internal/service"
)

func TestNotesPersist(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "hvcm-config.json")
	mk := func() *Server {
		return &Server{Svc: service.New(backend.NewMock(), time.Minute), ConfigPath: cfg}
	}
	s := mk()
	ts := newServerTS(t, s)
	h := map[string]string{RequestHeader: "1", "Content-Type": "application/json"}
	resp, _ := do(t, "PUT", ts+"/api/notes", `[{"system":" A ","range":"10.1.0.0/24","memo":""},{"system":"","range":"","memo":""}]`, h)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	ts2 := newServerTS(t, mk())
	_, body := do(t, "GET", ts2+"/api/notes", "", nil)
	var got []Note
	if err := json.Unmarshal(body, &got); err != nil || len(got) != 1 || got[0].System != "A" {
		t.Fatalf("got %s (%v)", body, err)
	}
}

func TestRolesAndDNSSections(t *testing.T) {
	ts, _ := newTS(t)
	for _, p := range []string{"/api/roles", "/api/dns"} {
		resp, body := do(t, "GET", ts.URL+p, "", nil)
		if resp.StatusCode != 200 || !strings.Contains(string(body), "[") && !strings.Contains(string(body), "{") {
			t.Fatalf("%s: %d %s", p, resp.StatusCode, body)
		}
	}
}

func newServerTS(t *testing.T, s *Server) string {
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts.URL
}
