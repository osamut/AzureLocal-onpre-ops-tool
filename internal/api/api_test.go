package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hvcm/internal/backend"
	"hvcm/internal/service"
	"hvcm/web"
)

func newTS(t *testing.T) (*httptest.Server, *service.Service) {
	svc := service.New(backend.NewMock(), time.Minute)
	ts := httptest.NewServer((&Server{Svc: svc, Static: web.Handler()}).Handler())
	t.Cleanup(ts.Close)
	return ts, svc
}

func do(t *testing.T, method, url, body string, hdr map[string]string) (*http.Response, []byte) {
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp, []byte(sb.String())
}

func TestSnapshotETag(t *testing.T) {
	ts, _ := newTS(t)
	resp, body := do(t, "GET", ts.URL+"/api/snapshot", "", nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	var s service.Snapshot
	if err := json.Unmarshal(body, &s); err != nil || len(s.Data) == 0 {
		t.Fatalf("bad snapshot %v", err)
	}
	resp2, _ := do(t, "GET", ts.URL+"/api/snapshot", "", map[string]string{"If-None-Match": resp.Header.Get("ETag")})
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("want 304, got %d", resp2.StatusCode)
	}
}

func TestPowerAsyncAndWait(t *testing.T) {
	ts, _ := newTS(t)
	resp, body := do(t, "POST", ts.URL+"/api/vms/vm-01/power", `{"action":"stop"}`, nil)
	if resp.StatusCode != http.StatusAccepted || !strings.Contains(string(body), "jobId") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms/vm-01/power?wait=1", `{"action":"start"}`, nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms/nope/power?wait=1", `{"action":"start"}`, nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("failed job should be 502, got %d", resp.StatusCode)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms/vm-01/power", `{"action":"explode"}`, nil)
	if resp.StatusCode != 400 {
		t.Fatal(resp.StatusCode)
	}
	resp, _ = do(t, "POST", ts.URL+"/api/vms/vm-01/power", `not json`, nil)
	if resp.StatusCode != 400 {
		t.Fatal(resp.StatusCode)
	}
}

func TestSDNCrudOverHTTP(t *testing.T) {
	ts, _ := newTS(t)
	u := ts.URL + "/api/sdn/loadbalancers"
	resp, _ := do(t, "POST", u+"?wait=1", `{"id":"lb2","frontendIP":"1.2.3.4"}`, nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	resp, _ = do(t, "PUT", u+"/lb2?wait=1", `{"frontendIP":"1.2.3.5"}`, nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	_, body := do(t, "GET", u, "", nil)
	if !strings.Contains(string(body), "1.2.3.5") {
		t.Fatalf("list missing update: %s", body)
	}
	resp, _ = do(t, "DELETE", u+"/lb2?wait=1", "", nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	resp, _ = do(t, "GET", ts.URL+"/api/sdn/bogus", "", nil)
	if resp.StatusCode != 400 {
		t.Fatal(resp.StatusCode)
	}
	resp, body = do(t, "GET", ts.URL+"/api/sdn/status", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Healthy") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

func TestCrossOriginRejected(t *testing.T) {
	ts, _ := newTS(t)
	resp, _ := do(t, "POST", ts.URL+"/api/vms/vm-01/power", `{"action":"stop"}`, map[string]string{"Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestSSEAndStatic(t *testing.T) {
	ts, svc := newTS(t)
	svc.Refresh(context.Background())
	resp, err := http.Get(ts.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	got := false
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "event: update") {
			got = true
			break
		}
	}
	if !got {
		t.Fatal("no SSE update received")
	}
	resp2, body := do(t, "GET", ts.URL+"/", "", nil)
	if resp2.StatusCode != 200 || !strings.Contains(string(body), "Azure Local オンプレ運用支援ツール") {
		t.Fatal("static UI not served")
	}
}

func TestVMPerf(t *testing.T) {
	ts, _ := newTS(t)
	resp, err := http.Get(ts.URL + "/api/vmperf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v []backend.VMPerf
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || len(v) == 0 {
		t.Fatalf("decode: %v len=%d", err, len(v))
	}
	if len(v[0].Disks) == 0 || len(v[0].Nics) == 0 {
		t.Fatal("expected disks and nics")
	}
}
