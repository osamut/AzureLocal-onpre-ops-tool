package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

func (m *Mock) VMConfig(_ context.Context, id string) (VMConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := m.findVM(id)
	if vm == nil {
		return VMConfig{}, fmt.Errorf("vm %q: %w", id, ErrNotFound)
	}
	c, ok := m.configs[id]
	if !ok {
		c = VMConfig{Generation: 2,
			Processor:   CfgProcessor{Count: vm.CPUCount, Limit: 100, Weight: 100, NumaMax: 64},
			Memory:      CfgMemory{StartupMB: int(vm.MemoryMB), MinMB: 512, MaxMB: int(vm.MemoryMB) * 2, Buffer: 20, Priority: 50},
			Firmware:    CfgFirmware{SecureBoot: true, Template: "MicrosoftWindows", Boot: []CfgBootEntry{{0, "Drive", "SCSI 0:0 " + vm.Name + ".vhdx"}, {1, "Network", "ネットワーク アダプター (ConvergedSwitch)"}}, BiosOrder: []string{}},
			Management:  CfgManagement{AutoStart: "StartIfRunning", AutoStop: "Save", CheckpointType: "Production", CheckpointPath: BrowseRoot + `\Volume1\` + vm.Name, SmartPagingPath: BrowseRoot + `\Volume1\` + vm.Name},
			Integration: []CfgService{{"shutdown", "Shutdown", true}, {"time", "Time Synchronization", true}, {"kvp", "Key-Value Pair Exchange", true}, {"heartbeat", "Heartbeat", true}, {"vss", "VSS", true}, {"guest", "Guest Service Interface", false}},
			Com:         []CfgComPort{{1, ""}, {2, ""}},
			SCSI:        []int{0},
			Drives: []CfgDrive{{Kind: "disk", ControllerType: "SCSI", Path: BrowseRoot + `\Volume1\` + vm.Name + `\` + vm.Name + ".vhdx", VhdType: "Dynamic", Format: "VHDX", SizeGB: 60, FileGB: 12},
				{Kind: "dvd", ControllerType: "SCSI", Location: 1}},
			NICs: []CfgNIC{{ID: "nic-1", Name: "ネットワーク アダプター", Switch: "ConvergedSwitch", VLANID: 200, MAC: "00155D010203", DynamicMAC: true, VMQ: true, Mirroring: "None", Protected: true, IPs: "10.20.0.10"}},
		}
	}
	c.ID, c.Name, c.Node, c.State = vm.ID, vm.Name, vm.Node, vm.State
	m.configs[id] = c
	return c, nil
}

// patch overwrites the fields of dst that m names.
func patch(dst any, m map[string]any) {
	if len(m) > 0 {
		b, _ := json.Marshal(m)
		_ = json.Unmarshal(b, dst)
	}
}

func (m *Mock) ChangeVM(ctx context.Context, id string, ch VMChange) error {
	if err := ch.Validate(); err != nil {
		return err
	}
	c, err := m.VMConfig(ctx, id)
	if err != nil {
		return err
	}
	off := c.State == "Off"
	if _, ok := ch.Processor["count"]; ok && !off {
		return fmt.Errorf("changing the CPU count requires the VM to be off: %w", ErrConflict)
	}
	patch(&c.Processor, ch.Processor)
	patch(&c.Memory, ch.Memory)
	patch(&c.Security, ch.Security)
	patch(&c.Management, ch.Management)
	if order, ok := ch.Firmware["order"].([]any); ok {
		old := c.Firmware.Boot
		c.Firmware.Boot = nil
		for i, x := range order {
			e := old[int(x.(float64))]
			e.Index = i
			c.Firmware.Boot = append(c.Firmware.Boot, e)
		}
		delete(ch.Firmware, "order")
	}
	patch(&c.Firmware, ch.Firmware)
	for _, s := range ch.Integration {
		for i := range c.Integration {
			if c.Integration[i].ID == s.ID {
				c.Integration[i].Enabled = s.Enabled
			}
		}
	}
	for _, p := range ch.Com {
		c.Com[p.Number-1].Path = p.Path
	}
	for i := 0; i < ch.AddSCSI; i++ {
		c.SCSI = append(c.SCSI, len(c.SCSI))
	}
	c.SCSI = slices.DeleteFunc(slices.Clone(c.SCSI), func(n int) bool { return slices.Contains(ch.RemoveSCSI, n) })
	c.Drives = slices.Clone(c.Drives)
	for _, d := range ch.Drives {
		i := slices.IndexFunc(c.Drives, func(x CfgDrive) bool {
			return x.ControllerType == d.ControllerType && x.Number == d.Number && x.Location == d.Location
		})
		switch {
		case d.Op == "add" && i < 0:
			n := CfgDrive{Kind: d.Kind, ControllerType: d.ControllerType, Number: d.Number, Location: d.Location}
			if d.Path != nil {
				n.Path = *d.Path
			}
			c.Drives = append(c.Drives, n)
		case d.Op == "remove" && i >= 0:
			c.Drives = slices.Delete(c.Drives, i, i+1)
		case d.Op == "set" && i >= 0:
			if d.Path != nil {
				c.Drives[i].Path = *d.Path
			}
			if d.MinIOPS != nil {
				c.Drives[i].MinIOPS = *d.MinIOPS
			}
			if d.MaxIOPS != nil {
				c.Drives[i].MaxIOPS = *d.MaxIOPS
			}
		default:
			return fmt.Errorf("drive %s %d:%d: %w", d.ControllerType, d.Number, d.Location, ErrConflict)
		}
	}
	c.NICs = slices.Clone(c.NICs)
	for _, n := range ch.NICs {
		i := slices.IndexFunc(c.NICs, func(x CfgNIC) bool { return x.ID == n.ID })
		switch {
		case n.Op == "add":
			a := CfgNIC{ID: fmt.Sprintf("nic-%d", len(c.NICs)+2), Name: "ネットワーク アダプター", DynamicMAC: true, Mirroring: "None"}
			patch(&a, n.Set)
			c.NICs = append(c.NICs, a)
		case i < 0:
			return fmt.Errorf("network adapter: %w", ErrNotFound)
		case n.Op == "remove":
			c.NICs = slices.Delete(c.NICs, i, i+1)
		default:
			patch(&c.NICs[i], n.Set)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := m.findVM(id)
	vm.CPUCount, vm.MemoryMB = c.Processor.Count, int64(c.Memory.StartupMB)
	if ch.Notes != nil {
		c.Notes = *ch.Notes
	}
	if ch.Name != nil {
		vm.Name, c.Name = *ch.Name, *ch.Name
	}
	m.configs[id] = c
	return nil
}
