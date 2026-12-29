package azure

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLinkClusters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/bad") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"properties":{"configurationSettings":{"HCIClusterID":"/subscriptions/s/clusters/c2"}}}`))
	}))
	defer srv.Close()
	m := &Manager{ARMBase: srv.URL, HTTP: srv.Client()}
	l := []Item{{Name: "a", extensions: []string{"/subscriptions/s/ext/ok"}}, {Name: "b", extensions: []string{"/subscriptions/s/ext/bad"}}, {Name: "c", extensions: []string{"https://evil.example/x"}}}
	failed := m.linkClusters(context.Background(), "t", l)
	if l[0].ClusterID != "/subscriptions/s/clusters/c2" || l[1].ClusterID != "" || l[2].ClusterID != "" || strings.Join(failed, ",") != "b,c" {
		t.Fatalf("%+v %v", l, failed)
	}
}
