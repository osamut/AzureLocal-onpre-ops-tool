package api

import (
	"strings"
	"testing"
)

func TestConsistencyData(t *testing.T) {
	ts := newAzureTS(t)
	resp, body := do(t, "GET", ts.URL+"/api/consistency", "", nil)
	for _, want := range []string{`"azure":`, `"node":`, "mocDisks", "instances"} {
		if resp.StatusCode != 200 || !strings.Contains(string(body), want) {
			t.Fatalf("%d, missing %s: %s", resp.StatusCode, want, body)
		}
	}
}
