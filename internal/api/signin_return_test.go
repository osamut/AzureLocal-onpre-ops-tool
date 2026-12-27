package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// After the Azure sign-in the browser arrives from another site (localhost -> 127.0.0.1).
func TestReturnFromSignIn(t *testing.T) {
	s := &Server{AllowedHosts: []string{"localhost", "127.0.0.1"}, Token: "secret"}
	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("app")) }))
	do := func(path, site, mode, dest, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+path, nil)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("Sec-Fetch-Mode", mode)
		r.Header.Set("Sec-Fetch-Dest", dest)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "hvcm_token", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// the strict cookie is not sent yet: a page that moves on from our own origin is returned, not the app
	w := do("/", "cross-site", "navigate", "document", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "url=/?signin=done#tab=settings") || w.Body.String() == "app" {
		t.Fatalf("bounce: %d %q", w.Code, w.Body.String())
	}
	if w := do("/?signin=done", "same-origin", "navigate", "document", "secret"); w.Code != 200 || w.Body.String() != "app" {
		t.Fatalf("after bounce: %d %q", w.Code, w.Body.String())
	}
	// everything else from another site stays blocked
	for name, w := range map[string]*httptest.ResponseRecorder{
		"api":    do("/api/config", "cross-site", "navigate", "document", "secret"),
		"fetch":  do("/", "cross-site", "cors", "empty", "secret"),
		"iframe": do("/", "cross-site", "navigate", "iframe", "secret"),
		"query":  do("/?token=secret", "cross-site", "navigate", "document", ""),
	} {
		if w.Code != 403 {
			t.Errorf("%s: got %d want 403", name, w.Code)
		}
	}
}
