package backend

import (
	"context"
	"fmt"
	"strings"
)

func (m *Mock) CreateVolume(_ context.Context, v VolumeSpec) error {
	if err := v.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.csvs {
		if strings.EqualFold(c.Name, v.Name) {
			return fmt.Errorf("volume %q: %w", v.Name, ErrConflict)
		}
	}
	owner := v.Owner
	if owner == "" {
		owner = m.nodes[0].Name
	}
	m.csvs = append(m.csvs, CSV{Name: v.Name, Path: `C:\ClusterStorage\` + v.Name, Owner: owner,
		State: "Online", SizeGB: float64(v.SizeGB), FreeGB: float64(v.SizeGB)})
	return nil
}

func (m *Mock) ResizeVolume(_ context.Context, name string, sizeGB int64) error {
	if err := ValidateResize(name, sizeGB); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, c := range m.csvs {
		if strings.EqualFold(c.Name, name) || strings.HasSuffix(strings.ToLower(c.Path), `\`+strings.ToLower(name)) {
			if float64(sizeGB) < c.SizeGB {
				return fmt.Errorf("volume %q cannot be made smaller: %w", name, ErrConflict)
			}
			m.csvs[i].FreeGB += float64(sizeGB) - c.SizeGB
			m.csvs[i].SizeGB = float64(sizeGB)
			return nil
		}
	}
	return fmt.Errorf("volume %q: %w", name, ErrNotFound)
}

func (m *Mock) DeleteVolume(_ context.Context, name string, deleteData bool) error {
	if err := ValidateVolumeTarget(name); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, c := range m.csvs {
		if strings.EqualFold(c.Name, name) || strings.HasSuffix(strings.ToLower(c.Path), `\`+strings.ToLower(name)) {
			if !deleteData && c.FreeGB < c.SizeGB {
				return fmt.Errorf("volume %q still has files: %w", name, ErrConflict)
			}
			m.csvs = append(m.csvs[:i:i], m.csvs[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("volume %q: %w", name, ErrNotFound)
}

func (m *Mock) MaintainStorage(_ context.Context, action, name string) error {
	return ValidateMaintenance(action, name)
}

func (m *Mock) NodeAction(_ context.Context, node, action string) error {
	if err := validNodeAction(action); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.nodes {
		if m.nodes[i].Name == node {
			if action == "pause" {
				m.nodes[i].State, m.nodes[i].DrainStatus = "Paused", "Completed"
			} else {
				m.nodes[i].State, m.nodes[i].DrainStatus = "Up", "NotInitiated"
			}
			return nil
		}
	}
	return fmt.Errorf("node %q: %w", node, ErrNotFound)
}

func (m *Mock) MoveCSV(_ context.Context, name, node string) error {
	if err := validCSVName(name); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	found := false
	for _, n := range m.nodes {
		found = found || n.Name == node
	}
	if !found {
		return fmt.Errorf("node %q: %w", node, ErrNotFound)
	}
	for i := range m.csvs {
		if m.csvs[i].Name == name {
			m.csvs[i].Owner = node
			return nil
		}
	}
	return fmt.Errorf("volume %q: %w", name, ErrNotFound)
}

func (m *Mock) LocateDisk(ctx context.Context, id string, on bool) error {
	if err := validDiskID(id); err != nil {
		return err
	}
	t, _ := m.Topology(ctx)
	for _, d := range t.Storage.Disks {
		if d.ID == id {
			m.mu.Lock()
			m.led[id] = on
			m.mu.Unlock()
			return nil
		}
	}
	return fmt.Errorf("disk %q: %w", id, ErrNotFound)
}

func (m *Mock) HostSettings(_ context.Context, node string) (HostSettings, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, n := range m.nodes {
		if n.Name == node {
			if h, ok := m.hosts[node]; ok {
				return h, nil
			}
			return HostSettings{Node: node, VMPath: `C:\ClusterStorage\Volume1\Hyper-V`, VHDPath: `C:\ClusterStorage\Volume1\Hyper-V\VHD`,
				EnhancedSession: true, LiveMigrationEnabled: true, MaxLiveMigrations: 2, MaxStorageMigrations: 2,
				MigrationAuth: "Kerberos", MigrationPerformance: "SMB", NumaSpanning: true}, nil
		}
	}
	return HostSettings{}, fmt.Errorf("node %q: %w", node, ErrNotFound)
}

func (m *Mock) SetHostSettings(_ context.Context, h HostSettings) error {
	if err := h.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.nodes {
		if n.Name == h.Node {
			m.hosts[h.Node] = h
			return nil
		}
	}
	return fmt.Errorf("node %q: %w", h.Node, ErrNotFound)
}

func (m *Mock) VMSettings(_ context.Context, id string) (VMSettings, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if s, ok := m.vmset[id]; ok {
		return s, nil
	}
	for _, v := range m.vms {
		if v.ID == id {
			return VMSettings{ID: v.ID, Name: v.Name, Node: v.Node, State: v.State, CPUCount: v.CPUCount,
				StartupMB: int(v.MemoryMB), MinMB: 512, MaxMB: int(v.MemoryMB) * 2, AutoStart: "StartIfRunning", AutoStop: "Save"}, nil
		}
	}
	return VMSettings{}, fmt.Errorf("vm %q: %w", id, ErrNotFound)
}

func (m *Mock) SetVMSettings(_ context.Context, id string, s VMSettings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := m.findVM(id)
	if vm == nil {
		return fmt.Errorf("vm %q: %w", id, ErrNotFound)
	}
	if vm.State != "Off" && s.CPUCount != vm.CPUCount {
		return fmt.Errorf("changing the CPU count requires the VM to be off: %w", ErrConflict)
	}
	vm.CPUCount = s.CPUCount
	vm.MemoryMB = int64(s.StartupMB)
	s.ID, s.Name, s.Node, s.State = vm.ID, vm.Name, vm.Node, vm.State
	m.vmset[id] = s
	return nil
}

func (m *Mock) NetAdapters(_ context.Context, node string) ([]NetAdapter, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	used := map[string]bool{}
	for _, s := range m.vsw {
		if s.Node == node {
			for _, u := range strings.Split(s.Uplink, ", ") {
				used[u] = true
			}
		}
	}
	var out []NetAdapter
	for _, d := range []string{"Mellanox ConnectX-4 #1", "Mellanox ConnectX-4 #2", "Intel I350", "Intel I350 #2"} {
		out = append(out, NetAdapter{Name: strings.ReplaceAll(d, " ", "-"), Description: d, Status: "Up", SpeedMbps: 10000, InUse: used[d]})
	}
	return out, nil
}

func (m *Mock) CreateVSwitch(_ context.Context, v VSwitchSpec) error {
	if err := v.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var targets []string
	if v.AllNodes {
		for _, n := range m.nodes {
			targets = append(targets, n.Name)
		}
	} else {
		targets = []string{v.Node}
	}
	for _, t := range targets {
		for _, s := range m.vsw {
			if s.Node == t && s.Name == v.Name {
				return fmt.Errorf("switch %q on %s: %w", v.Name, t, ErrConflict)
			}
		}
	}
	for _, t := range targets {
		m.vsw = append(m.vsw, VSwitch{Name: v.Name, Node: t, Type: v.Type, Uplink: strings.Join(v.Adapters, ", "), SET: len(v.Adapters) > 1})
	}
	return nil
}

func (m *Mock) DeleteVSwitch(_ context.Context, node, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, s := range m.vsw {
		if s.Node == node && s.Name == name {
			m.vsw = append(m.vsw[:i], m.vsw[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("switch %q: %w", name, ErrNotFound)
}
