package backend

import (
	"context"
	"fmt"
)

const mockUnclusteredID = "standalone-1"

func (m *Mock) CloneVM(_ context.Context, vmID string, s CloneSpec) error {
	if err := s.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var src *VM
	for i := range m.vms {
		if m.vms[i].Name == s.Name {
			return fmt.Errorf("vm %q: %w", s.Name, ErrConflict)
		}
		if m.vms[i].ID == vmID {
			src = &m.vms[i]
		}
	}
	if src == nil {
		return fmt.Errorf("vm %q: %w", vmID, ErrNotFound)
	}
	if src.State != "Off" {
		return fmt.Errorf("shut down %s before cloning it: %w", src.Name, ErrConflict)
	}
	c := *src
	c.ID, c.Name = "clone-"+s.Name, s.Name
	if !s.Sysprepped || s.Start {
		c.State = "Running"
	}
	m.vms = append(m.vms, c)
	return nil
}

func (m *Mock) UnclusteredVMs(context.Context) ([]UnclusteredVM, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.vms {
		if v.ID == mockUnclusteredID {
			return []UnclusteredVM{}, nil
		}
	}
	return []UnclusteredVM{{ID: mockUnclusteredID, Name: "standalone-vm", Node: m.nodes[0].Name, State: "Off", Path: `C:\ClusterStorage\Volume1\standalone-vm`}}, nil
}

func (m *Mock) RegisterVM(_ context.Context, node, vmID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if vmID != mockUnclusteredID {
		return fmt.Errorf("vm %q: %w", vmID, ErrNotFound)
	}
	m.vms = append(m.vms, VM{ID: vmID, Name: "standalone-vm", Node: node, State: "Off", CPUCount: 2, MemoryMB: 4096})
	return nil
}
