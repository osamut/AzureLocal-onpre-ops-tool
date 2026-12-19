package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGuard(t *testing.T) {
	s := &Server{AllowedHosts: []string{"localhost", "127.0.0.1"}}
	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	cases := []struct {
		name, method, host string
		hdr                map[string]string
		want               int
	}{
		{"get ok", "GET", "localhost:8080", nil, 200},
		{"rebinding host", "GET", "evil.example:8080", nil, 403},
		{"post without header", "POST", "localhost:8080", nil, 403},
		{"post with header", "POST", "127.0.0.1:8080", map[string]string{RequestHeader: "1"}, 200},
		{"cross origin", "POST", "localhost:8080", map[string]string{RequestHeader: "1", "Origin": "http://evil.example"}, 403},
		{"cross-site fetch", "GET", "localhost:8080", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "http://"+c.host+"/api/x", nil)
		r.Host = c.host
		for k, v := range c.hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: got %d want %d", c.name, w.Code, c.want)
		}
	}
}
