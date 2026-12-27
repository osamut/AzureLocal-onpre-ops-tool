package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hvcm/internal/azure"
	"hvcm/internal/backend"
	"hvcm/internal/hydration"
	"hvcm/internal/service"
	"hvcm/web"
)

func newAzureTS(t *testing.T) *httptest.Server {
	svc := service.New(backend.NewMock(), time.Minute)
	az := azure.NewManager("")
	az.Mock = true
	ts := httptest.NewServer((&Server{Svc: svc, Static: web.Handler(), Az: az,
		Hyd: hydration.NewManager(hydration.MockRunner{})}).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestAzureAndHydrationFlow(t *testing.T) {
	ts := newAzureTS(t)
	resp, body := do(t, "POST", ts.URL+"/api/azure", `{"action":"discover"}`, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "japaneast") {
		t.Fatalf("discover %d %s", resp.StatusCode, body)
	}
	cfg := `{"action":"save","config":{"tenant":"11111111-1111-1111-1111-111111111111","subscription":"22222222-2222-2222-2222-222222222222","resourceGroup":"rg1","location":"japaneast"}}`
	if resp, body = do(t, "POST", ts.URL+"/api/azure", cfg, nil); resp.StatusCode != 200 {
		t.Fatalf("save %d %s", resp.StatusCode, body)
	}
	if resp, _ = do(t, "POST", ts.URL+"/api/azure", `{"action":"save","config":{"tenant":"bad"}}`, nil); resp.StatusCode != 400 {
		t.Fatalf("bad config %d", resp.StatusCode)
	}
	if resp, _ = do(t, "POST", ts.URL+"/api/azure", `{"action":"signin-device"}`, nil); resp.StatusCode != 200 {
		t.Fatalf("signin %d", resp.StatusCode)
	}
	var res struct {
		Clusters []struct{ ID string } `json:"clusters"`
	}
	resp, body = do(t, "GET", ts.URL+"/api/azure/resources", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("resources %d %s", resp.StatusCode, body)
	}
	_ = json.Unmarshal(body, &res)

	req := `{"vmId":"vm-01","mode":"plan","machineName":"vm01","clusterId":"","acknowledged":false}`
	if resp, _ = do(t, "POST", ts.URL+"/api/hydration/run", req, nil); resp.StatusCode != 400 {
		t.Fatalf("without acknowledgement must be 400, got %d", resp.StatusCode)
	}
	if resp, _ = do(t, "POST", ts.URL+"/api/hydration/run", strings.Replace(req, "false", "true", 1), nil); resp.StatusCode == http.StatusAccepted {
		t.Fatal("incomplete params must not start a run")
	}
	var r2 struct {
		Clusters, CustomLocations, LogicalNetworks []struct{ ID string }
	}
	_ = json.Unmarshal(body, &r2)
	good, _ := json.Marshal(map[string]any{"vmId": "vm-01", "mode": "whatif", "machineName": "vm01", "acknowledged": true,
		"clusterId": r2.Clusters[0].ID, "customLocationId": r2.CustomLocations[0].ID, "logicalNetworkId": r2.LogicalNetworks[0].ID,
		"replaceNic": true, "guestUser": "Administrator", "guestPassword": "Pw-1234"})
	resp, body = do(t, "POST", ts.URL+"/api/hydration/run", string(good), nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("run %d %s", resp.StatusCode, body)
	}
	var run struct {
		RunID string `json:"runId"`
	}
	_ = json.Unmarshal(body, &run)
	for i := 0; i < 100; i++ {
		_, body = do(t, "GET", ts.URL+"/api/hydration/runs/"+run.RunID, "", nil)
		if strings.Contains(string(body), `"status":"done"`) {
			if strings.Contains(string(body), "Pw-1234") {
				t.Fatal("password in log")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run did not finish: %s", body)
}
