package azure

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// get reads one ARM resource.
func (m *Manager) get(ctx context.Context, tok, id, api string, v any) error {
	if !strings.HasPrefix(id, "/subscriptions/") || strings.ContainsAny(id, "?#%") || strings.Contains(id, "..") {
		return errInvalidID
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.ARMBase+id+"?api-version="+api, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errNotRead
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// linkClusters records which HCI cluster each custom location belongs to. The custom location
// itself does not name it; the HCIClusterID setting of its cluster extensions does.
func (m *Manager) linkClusters(ctx context.Context, tok string, locations []Item) (failed []string) {
	for i := range locations {
		for _, ext := range locations[i].extensions {
			var v struct {
				Properties struct {
					ConfigurationSettings map[string]any `json:"configurationSettings"`
				} `json:"properties"`
			}
			if err := m.get(ctx, tok, ext, "2024-11-01", &v); err != nil {
				failed = append(failed, locations[i].Name)
				break
			}
			if id, _ := v.Properties.ConfigurationSettings["HCIClusterID"].(string); id != "" {
				locations[i].ClusterID = id
				break
			}
		}
	}
	return failed
}
