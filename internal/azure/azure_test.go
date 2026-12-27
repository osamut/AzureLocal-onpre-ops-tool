package azure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func idToken(user string) string {
	p, _ := json.Marshal(map[string]string{"preferred_username": user})
	return "x." + base64.RawURLEncoding.EncodeToString(p) + ".y"
}

func fake(t *testing.T) (*Manager, *httptest.Server, *int32) {
	var polls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/organizations/oauth2/v2.0/devicecode", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"device_code": "dc", "user_code": "ABCD1234", "verification_uri": "https://microsoft.com/devicelogin", "interval": 1, "expires_in": 900})
	})
	mux.HandleFunc("/organizations/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		switch r.Form.Get("grant_type") {
		case "urn:ietf:params:oauth:grant-type:device_code":
			if atomic.AddInt32(&polls, 1) < 2 {
				json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "AT1", "refresh_token": "RT1", "expires_in": 3600, "id_token": idToken("u@contoso.com")})
		case "authorization_code":
			if r.Form.Get("code_verifier") == "" || r.Form.Get("code") != "CODE" {
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "AT2", "refresh_token": "RT2", "expires_in": 3600, "id_token": idToken("b@contoso.com")})
		case "refresh_token":
			if r.Form.Get("refresh_token") != "RT2" {
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "AT3", "expires_in": 3600})
		}
	})
	mux.HandleFunc("/subscriptions/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(401)
			return
		}
		name := "x"
		switch {
		case strings.Contains(r.URL.Path, "clusters"):
			name = "c1"
		case strings.Contains(r.URL.Path, "customLocations"):
			name = "cl1"
		case strings.Contains(r.URL.Path, "logicalNetworks"):
			w.WriteHeader(403)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "denied"}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"value": []map[string]string{{"id": "/subscriptions/s/resourceGroups/rg1/providers/p/" + name, "name": name, "location": "japaneast"}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	m := NewManager("")
	m.LoginBase, m.ARMBase = srv.URL, srv.URL
	return m, srv, &polls
}

func TestConfigValidate(t *testing.T) {
	for _, c := range []Config{{Tenant: "nope"}, {Subscription: "1"}, {ResourceGroup: "a/b"}, {Location: "Japan East"}} {
		if c.Validate() == nil {
			t.Errorf("%+v should be rejected", c)
		}
	}
	ok := Config{Tenant: "11111111-1111-1111-1111-111111111111", ResourceGroup: "rg-1", Location: "japaneast"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestConfigPersistence(t *testing.T) {
	p := t.TempDir() + "\\azure.json"
	m := NewManager(p)
	c := Config{Tenant: "11111111-1111-1111-1111-111111111111", Subscription: "22222222-2222-2222-2222-222222222222", ResourceGroup: "rg", Location: "japaneast"}
	if err := m.SetConfig(c); err != nil {
		t.Fatal(err)
	}
	if got := NewManager(p).Config(); got != c {
		t.Fatalf("got %+v", got)
	}
}

func TestDeviceFlowAndResources(t *testing.T) {
	m, _, _ := fake(t)
	code, u, err := m.StartDevice(context.Background())
	if err != nil || code != "ABCD1234" || u == "" {
		t.Fatalf("%q %q %v", code, u, err)
	}
	if s := m.Status(); !s.Pending || s.UserCode != code {
		t.Fatalf("status %+v", s)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !m.Status().SignedIn && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	s := m.Status()
	if !s.SignedIn || s.User != "u@contoso.com" || s.Pending {
		t.Fatalf("status %+v", s)
	}
	m.cfg.Subscription = "22222222-2222-2222-2222-222222222222"
	res, err := m.Resources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Clusters) != 1 || res.Clusters[0].ResourceGroup != "rg1" || len(res.CustomLocations) != 1 || len(res.LogicalNetworks) != 0 || len(res.Warnings) != 1 {
		t.Fatalf("%+v", res)
	}
	m.SignOut()
	if m.Status().SignedIn {
		t.Fatal("still signed in")
	}
	if _, _, err := m.AccessToken(context.Background()); err == nil {
		t.Fatal("expected error after sign-out")
	}
}

func TestBrowserFlowPKCEAndRefresh(t *testing.T) {
	m, _, _ := fake(t)
	au := m.StartBrowser("http://localhost:8080", "http://127.0.0.1:8080")
	u, _ := url.Parse(au)
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("redirect_uri") != "http://localhost:8080" {
		t.Fatalf("bad authorize url %s", au)
	}
	state := q.Get("state")
	if !m.HasState(state) || m.HasState("other") {
		t.Fatal("state tracking")
	}
	if back := m.HandleCallback(context.Background(), "CODE", "forged", ""); back != "/" || m.Status().SignedIn {
		t.Fatal("forged state accepted")
	}
	back := m.HandleCallback(context.Background(), "CODE", state, "")
	if back != "http://127.0.0.1:8080/#tab=settings" || m.Status().User != "b@contoso.com" {
		t.Fatalf("back=%s status=%+v", back, m.Status())
	}
	if m.HasState(state) {
		t.Fatal("state must be single use")
	}
	m.mu.Lock()
	m.tok.expires = time.Now().Add(5 * time.Minute)
	m.mu.Unlock()
	tok, _, err := m.AccessToken(context.Background())
	if err != nil || tok != "AT3" {
		t.Fatalf("refresh: %q %v", tok, err)
	}
}

func TestMockMode(t *testing.T) {
	m := NewManager("")
	m.Mock = true
	if _, _, err := m.StartDevice(context.Background()); err != nil || !m.Status().SignedIn {
		t.Fatal("mock sign-in")
	}
	r, err := m.Resources(context.Background())
	if err != nil || len(r.Clusters) == 0 {
		t.Fatal("mock resources")
	}
}
