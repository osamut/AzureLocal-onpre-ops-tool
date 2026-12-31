package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

// Mock is an in-memory Backend with seeded data; it works without Hyper-V.
type Mock struct {
	mu         sync.RWMutex
	nodes      []Node
	vms        []VM
	images     []Image
	folders    []string
	isoChanged map[string]string
	isoFolders []string
	configs    map[string]VMConfig
	csvs       []CSV
	sdn        map[string]map[string]Resource
	vsw        []VSwitch
	hosts      map[string]HostSettings
	vmset      map[string]VMSettings
	tick       int
	extra      map[string][]VMDisk
	led        map[string]bool
}

func NewMock() *Mock {
	m := &Mock{sdn: map[string]map[string]Resource{}, hosts: map[string]HostSettings{}, vmset: map[string]VMSettings{}, configs: map[string]VMConfig{}, led: map[string]bool{}}
	for _, k := range SDNKinds {
		m.sdn[k] = map[string]Resource{}
	}
	for i := 1; i <= 3; i++ {
		m.nodes = append(m.nodes, Node{Name: fmt.Sprintf("HV-NODE%d", i), State: "Up",
			CPUPercent: float64(10 * i), MemTotalGB: 256, MemUsedGB: float64(60 * i)})
	}
	for i := 1; i <= 9; i++ {
		st := "Running"
		if i%4 == 0 {
			st = "Off"
		}
		m.vms = append(m.vms, VM{ID: fmt.Sprintf("vm-%02d", i), Name: fmt.Sprintf("web-%02d", i),
			Node: m.nodes[(i-1)%3].Name, State: st, CPUCount: 2 + i%3*2, MemoryMB: 4096})
	}
	for _, n := range m.nodes {
		m.vsw = append(m.vsw, VSwitch{Name: "ConvergedSwitch", Node: n.Name, Type: "External", Uplink: "Mellanox ConnectX-4 #1, #2", SET: true, SDN: true},
			VSwitch{Name: "MgmtSwitch", Node: n.Name, Type: "External", Uplink: "Intel I350"})
	}
	m.csvs = []CSV{
		{Name: "Volume1", Path: `C:\ClusterStorage\Volume1`, Owner: "HV-NODE1", State: "Online", SizeGB: 2048, FreeGB: 900},
		{Name: "Volume2", Path: `C:\ClusterStorage\Volume2`, Owner: "HV-NODE2", State: "Online", SizeGB: 4096, FreeGB: 3100},
	}
	m.sdn[KindLogicalNetworks]["hnv-pa"] = Resource{"id": "hnv-pa", "networkVirtualizationEnabled": true, "subnets": []any{
		map[string]any{"resourceId": "pa-subnet", "properties": map[string]any{"addressPrefix": "10.10.0.0/24", "vlanID": 100.0, "defaultGateways": []any{"10.10.0.1"}}}}}
	m.sdn[KindLogicalNetworks]["vlan200"] = Resource{"id": "vlan200", "networkVirtualizationEnabled": false, "subnets": []any{
		map[string]any{"resourceId": "vlan200-subnet", "properties": map[string]any{"addressPrefix": "10.20.0.0/24", "vlanID": 200.0, "defaultGateways": []any{"10.20.0.1"}}}}}
	m.sdn[KindVirtualNetworks]["vnet-prod"] = Resource{"id": "vnet-prod",
		"logicalNetwork": map[string]any{"resourceRef": "/logicalNetworks/hnv-pa"},
		"addressSpace":   map[string]any{"addressPrefixes": []any{"192.168.0.0/16"}}, "subnets": []any{
			map[string]any{"resourceId": "web", "properties": map[string]any{"addressPrefix": "192.168.1.0/24",
				"accessControlList": map[string]any{"resourceRef": "/accessControlLists/nsg-web"}}},
			map[string]any{"resourceId": "db", "properties": map[string]any{"addressPrefix": "192.168.2.0/24"}}}}
	m.sdn[KindNSGs]["nsg-web"] = Resource{"id": "nsg-web", "aclRules": []any{
		map[string]any{"resourceId": "allow-https", "properties": map[string]any{"priority": 1000.0, "type": "Inbound", "action": "Allow",
			"protocol": "TCP", "sourceAddressPrefix": "*", "destinationAddressPrefix": "*", "destinationPortRange": "443"}}}}
	m.sdn[KindLoadBalancers]["slb-web"] = Resource{"id": "slb-web", "frontendIP": "10.10.0.50",
		"backends": []any{"192.168.1.4", "192.168.1.5"}, "rules": []any{
			map[string]any{"name": "https", "protocol": "Tcp", "frontendPort": 443.0, "backendPort": 443.0}}}
	return m
}

func (m *Mock) Nodes(context.Context) ([]Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]Node(nil), m.nodes...), nil
}

func (m *Mock) VMs(context.Context) ([]VM, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]VM(nil), m.vms...), nil
}

func (m *Mock) CSVs(context.Context) ([]CSV, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]CSV(nil), m.csvs...), nil
}

func (m *Mock) VSwitches(context.Context) ([]VSwitch, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]VSwitch(nil), m.vsw...), nil
}

func (m *Mock) DeleteVM(_ context.Context, vmID string, _ bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.vms {
		if m.vms[i].ID == vmID {
			m.vms = append(m.vms[:i], m.vms[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("vm %q: %w", vmID, ErrNotFound)
}

func (m *Mock) findVM(id string) *VM {
	for i := range m.vms {
		if m.vms[i].ID == id {
			return &m.vms[i]
		}
	}
	return nil
}

func (m *Mock) CreateVM(_ context.Context, s VMSpec) error {
	if err := s.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.vms {
		if v.Name == s.Name {
			return fmt.Errorf("vm %q: %w", s.Name, ErrConflict)
		}
	}
	st := "Off"
	if s.VNet != "" {
		if _, ok := m.sdn[KindVirtualNetworks][s.VNet]; !ok {
			return fmt.Errorf("virtual network %q: %w", s.VNet, ErrNotFound)
		}
	}
	if s.Start {
		st = "Running"
	}
	m.vms = append(m.vms, VM{ID: fmt.Sprintf("vm-%02d", len(m.vms)+1), Name: s.Name, Node: s.Node,
		State: st, CPUCount: s.CPUCount, MemoryMB: s.MemoryMB})
	return nil
}

func (m *Mock) VMPower(_ context.Context, vmID, action string) error {
	if !ValidPowerAction(action) {
		return badRequest("unknown power action %q", action)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := m.findVM(vmID)
	if vm == nil {
		return fmt.Errorf("vm %q: %w", vmID, ErrNotFound)
	}
	switch action {
	case "start", "restart", "resume":
		vm.State = "Running"
	case "stop", "shutdown":
		vm.State = "Off"
	case "save":
		vm.State = "Saved"
	case "pause":
		vm.State = "Paused"
	}
	return nil
}

func (m *Mock) LiveMigrate(_ context.Context, vmID, dest string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := m.findVM(vmID)
	if vm == nil {
		return fmt.Errorf("vm %q: %w", vmID, ErrNotFound)
	}
	found := false
	for _, n := range m.nodes {
		if n.Name == dest {
			found = n.State == "Up"
		}
	}
	if !found {
		return badRequest("destination node %q unavailable", dest)
	}
	if vm.State != "Running" {
		return badRequest("vm %q must be running to live migrate", vmID)
	}
	vm.Node = dest
	return nil
}

func (m *Mock) QuickMigrate(_ context.Context, vmID, dest string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := m.findVM(vmID)
	if vm == nil {
		return fmt.Errorf("vm %q: %w", vmID, ErrNotFound)
	}
	found := false
	for _, n := range m.nodes {
		if n.Name == dest {
			found = n.State == "Up"
		}
	}
	if !found {
		return badRequest("destination node %q unavailable", dest)
	}
	if vm.State != "Off" && vm.State != "Saved" {
		return badRequest("vm %q must be off or saved for quick migration", vmID)
	}
	vm.Node = dest
	return nil
}

func (m *Mock) NCStatus(context.Context) (NCStatus, error) {
	return NCStatus{Endpoint: "https://nc.mock.local", State: "Healthy", Version: "10.0.0",
		Nodes: []NCNode{{"NC01", "Up"}, {"NC02", "Up"}, {"NC03", "Up"}}}, nil
}

func (m *Mock) SDNList(_ context.Context, kind string) ([]Resource, error) {
	if !ValidKind(kind) {
		return nil, badRequest("unknown kind %q", kind)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Resource, 0, len(m.sdn[kind]))
	for _, r := range m.sdn[kind] {
		out = append(out, clone(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out, nil
}

func (m *Mock) SDNCreate(_ context.Context, kind string, r Resource) error {
	if err := ValidateResource(kind, r); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sdn[kind][r.ID()]; ok {
		return fmt.Errorf("%s %q: %w", kind, r.ID(), ErrConflict)
	}
	m.sdn[kind][r.ID()] = clone(r)
	return nil
}

func (m *Mock) SDNUpdate(_ context.Context, kind string, r Resource) error {
	if err := ValidateResource(kind, r); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sdn[kind][r.ID()]; !ok {
		return fmt.Errorf("%s %q: %w", kind, r.ID(), ErrNotFound)
	}
	m.sdn[kind][r.ID()] = clone(r)
	return nil
}

func (m *Mock) SDNDelete(_ context.Context, kind, id string) error {
	if !ValidKind(kind) {
		return badRequest("unknown kind %q", kind)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sdn[kind][id]; !ok {
		return fmt.Errorf("%s %q: %w", kind, id, ErrNotFound)
	}
	delete(m.sdn[kind], id)
	return nil
}

func clone(r Resource) Resource {
	b, _ := json.Marshal(r)
	var out Resource
	_ = json.Unmarshal(b, &out)
	return out
}
