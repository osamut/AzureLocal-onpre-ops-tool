package azure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

type obj = map[string]any

var errMissing = errors.New("not found")

func (m *Manager) getObj(ctx context.Context, tok, url string) (obj, error) {
	if !strings.HasPrefix(url, m.ARMBase+"/") {
		return nil, errors.New("unexpected URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode == http.StatusNotFound {
		return nil, errMissing
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, url[len(m.ARMBase):])
	}
	var v obj
	return v, json.Unmarshal(b, &v)
}

func (m *Manager) listObj(ctx context.Context, tok, url string) ([]obj, error) {
	out := []obj{}
	for page := 0; url != "" && page < maxPages; page++ {
		v, err := m.getObj(ctx, tok, url)
		if err != nil {
			return nil, err
		}
		items, _ := v["value"].([]any)
		for _, i := range items {
			if o, ok := i.(obj); ok {
				out = append(out, o)
			}
		}
		url, _ = v["nextLink"].(string)
	}
	return out, nil
}

func str(o obj, path ...string) string {
	for i, k := range path {
		if i == len(path)-1 {
			s, _ := o[k].(string)
			return s
		}
		o, _ = o[k].(obj)
	}
	return ""
}

// slim keeps only the compared fields, so nothing else of the resource reaches the browser.
func slim(o obj, props ...string) obj {
	p, _ := o["properties"].(obj)
	kept := obj{}
	for _, k := range props {
		parts := strings.SplitN(k, ".", 2)
		if len(parts) == 1 {
			kept[k] = p[k]
			continue
		}
		child, _ := p[parts[0]].(obj)
		dst, _ := kept[parts[0]].(obj)
		if dst == nil {
			dst = obj{}
			kept[parts[0]] = dst
		}
		dst[parts[1]] = child[parts[1]]
	}
	out := obj{"id": o["id"], "name": o["name"], "kind": o["kind"], "properties": kept}
	if e, ok := o["extendedLocation"].(obj); ok {
		out["extendedLocation"] = obj{"name": e["name"]}
	}
	return out
}

func slimAll(list []obj, props ...string) []obj {
	out := []obj{}
	for _, o := range list {
		out = append(out, slim(o, props...))
	}
	return out
}

// Consistency reads what Azure holds about one cluster. A list that cannot be read is an error, because
// judging with a partial list would report differences that do not exist.
func (m *Manager) Consistency(ctx context.Context, cluster string, nodes []string) (map[string]any, error) {
	if m.Mock {
		return mockConsistency(), nil
	}
	sub := m.Config().Subscription
	if sub == "" {
		return nil, errors.New("サブスクリプション ID を設定してください")
	}
	tok, _, err := m.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	base := m.ARMBase + "/subscriptions/" + sub + "/providers/"
	list := func(provider, api string) ([]obj, error) {
		return m.listObj(ctx, tok, base+provider+"?api-version="+api)
	}
	get := func(id, api string) (obj, error) { return m.getObj(ctx, tok, m.ARMBase+id+"?api-version="+api) }

	clusters, err := list("Microsoft.AzureStackHCI/clusters", "2024-04-01")
	if err != nil {
		return nil, err
	}
	var cl obj
	short, _, _ := strings.Cut(cluster, ".")
	for _, c := range clusters {
		if strings.EqualFold(str(c, "name"), short) {
			cl = c
		}
	}
	if cl == nil {
		return nil, fmt.Errorf("Azure にクラスター %q がありません。サブスクリプションの設定を確認してください", short)
	}
	clusterID := str(cl, "id")
	rg := rgOf(clusterID)

	res, err := m.Resources(ctx)
	if err != nil {
		return nil, err
	}
	var location, appliance obj
	for _, c := range res.CustomLocations {
		if strings.EqualFold(c.ClusterID, clusterID) {
			if location, err = get(c.ID, "2021-08-15"); err != nil {
				return nil, err
			}
		}
	}
	if location == nil {
		return nil, errors.New("このクラスターのカスタムの場所を Azure で確認できません")
	}
	appliances := []obj{}
	if id := str(location, "properties", "hostResourceId"); id != "" {
		if appliance, err = get(id, "2022-10-27"); err != nil && !errors.Is(err, errMissing) {
			return nil, err
		} else if err == nil {
			appliances = append(appliances, appliance)
		}
	}
	updates, err := get(clusterID+"/updateSummaries/default", "2024-04-01")
	if err != nil && !errors.Is(err, errMissing) {
		return nil, err
	}

	machines, err := list("Microsoft.HybridCompute/machines", "2024-07-10")
	if err != nil {
		return nil, err
	}
	isNode := map[string]bool{}
	for _, n := range nodes {
		isNode[strings.ToLower(n)] = true
	}
	var (
		mu         sync.Mutex
		wg         sync.WaitGroup
		firstErr   error
		instances  = []obj{}
		extensions = []obj{}
		limit      = make(chan struct{}, 8)
	)
	each := func(f func() error) {
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer func() { <-limit; wg.Done() }()
			if err := f(); err != nil {
				mu.Lock()
				defer mu.Unlock()
				firstErr = err
			}
		}()
	}
	for _, machine := range machines {
		id, name := str(machine, "id"), str(machine, "name")
		switch {
		case strings.EqualFold(str(machine, "kind"), "HCI"):
			each(func() error {
				v, err := get(id+"/providers/Microsoft.AzureStackHCI/virtualMachineInstances/default", "2026-07-01-preview")
				if errors.Is(err, errMissing) {
					return nil
				}
				if err != nil {
					return err
				}
				s := slim(v, "provisioningState", "hyperVVmId", "status.powerState", "status.errorMessage")
				s["machine"] = name
				mu.Lock()
				defer mu.Unlock()
				instances = append(instances, s)
				return nil
			})
		case isNode[strings.ToLower(name)] && strings.EqualFold(rgOf(id), rg):
			each(func() error {
				list, err := m.listObj(ctx, tok, m.ARMBase+id+"/extensions?api-version=2024-07-10")
				if err != nil {
					return err
				}
				mu.Lock()
				defer mu.Unlock()
				for _, e := range list {
					extensions = append(extensions, obj{"machine": name, "name": e["name"],
						"version": str(e, "properties", "typeHandlerVersion"), "state": str(e, "properties", "provisioningState")})
				}
				return nil
			})
		}
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	nics, err := list("Microsoft.AzureStackHCI/networkInterfaces", "2024-01-01")
	if err != nil {
		return nil, err
	}
	containers, err := list("Microsoft.AzureStackHCI/storageContainers", "2024-01-01")
	if err != nil {
		return nil, err
	}
	if updates == nil {
		updates = obj{}
	}
	return map[string]any{
		"resourceGroup":   rg,
		"cluster":         slim(cl, "status", "connectivityStatus", "reportedProperties.nodes"),
		"updates":         slim(updates, "currentVersion"),
		"appliances":      slimAll(appliances, "status", "version"),
		"customLocations": []obj{slim(location, "provisioningState")},
		"machines":        slimAll(machines, "status", "agentVersion"),
		"instances":       instances,
		"extensions":      extensions,
		"nics":            slimAll(nics, "macAddress"),
		"containers":      slimAll(containers, "path"),
	}, nil
}

func mockConsistency() map[string]any {
	const p = "/subscriptions/22222222-2222-2222-2222-222222222222/resourceGroups/rg-azurelocal-lab/providers/"
	loc := obj{"name": p + "Microsoft.ExtendedLocation/customLocations/cl-lab"}
	res := func(name string, props obj) obj {
		return obj{"id": p + "x/" + name, "name": name, "extendedLocation": loc, "properties": props}
	}
	vm := func(name, id, state string) obj {
		o := res(name, obj{"provisioningState": state, "hyperVVmId": id, "status": obj{"powerState": "Running"}})
		o["machine"] = name
		return o
	}
	node := func(name string) obj {
		return obj{"id": p + "m/" + name, "name": name, "kind": "", "properties": obj{"status": "Connected", "agentVersion": "1.0"}}
	}
	ext := func(name string) obj {
		return obj{"machine": name, "name": "AzureEdgeLifecycleManager", "version": "30.0", "state": "Succeeded"}
	}
	return map[string]any{
		"resourceGroup":   "rg-azurelocal-lab",
		"cluster":         res("HV-CLUSTER", obj{"status": "ConnectedRecently", "connectivityStatus": "Connected", "reportedProperties": obj{"nodes": []obj{{"name": "HV01"}, {"name": "HV02"}}}}),
		"updates":         res("default", obj{"currentVersion": "12.0.0.1"}),
		"appliances":      []obj{res("arb", obj{"status": "Running", "version": "1.0"})},
		"customLocations": []obj{{"id": loc["name"], "name": "cl-lab", "properties": obj{"provisioningState": "Succeeded"}}},
		"machines":        []obj{node("HV01"), node("HV02")},
		"instances":       []obj{vm("app01", "a1", "Succeeded"), vm("app02", "a2", "Failed")},
		"extensions":      []obj{ext("HV01"), ext("HV02")},
		"nics":            []obj{res("app01-nic0", obj{"macAddress": "02:ec:00:00:00:01"}), res("app02-nic0", obj{"macAddress": "02:ec:00:00:00:02"})},
		"containers":      []obj{res("UserStorage1", obj{"path": `C:\ClusterStorage\UserStorage_1\abc`})},
	}
}
