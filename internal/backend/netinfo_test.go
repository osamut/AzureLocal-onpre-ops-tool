package backend

import (
	"context"
	"testing"
)

func TestEnrichNetworks(t *testing.T) {
	vnets := []Resource{{"id": "vnet1", "dhcpOptions": map[string]any{"dnsServers": []any{"10.0.0.2"}},
		"subnets": []any{map[string]any{"resourceId": "s1", "properties": map[string]any{"addressPrefix": "192.168.10.0/24"}}}}}
	lnets := []Resource{{"id": "ln1",
		"subnets": []any{map[string]any{"resourceId": "v100", "properties": map[string]any{
			"addressPrefix": "10.20.0.0/24", "vlanID": float64(100),
			"defaultGateways": []any{"10.20.0.1"}, "dnsServers": []any{"10.20.0.2"}}}}}}
	vms := []VMPerf{{Nics: []VMNic{{IPs: "192.168.10.5"}, {IPs: "fe80::1, 10.20.0.9"}, {IPs: "172.16.0.1", VLAN: 5}}}}
	EnrichNetworks(vms, vnets, lnets, nil)
	n := vms[0].Nics
	if !n[0].SDN || n[0].Kind != "overlay" || n[0].Gateway != "192.168.10.1" || n[0].DNS != "10.0.0.2" || n[0].Network != "vnet1" {
		t.Fatalf("overlay: %+v", n[0])
	}
	if n[1].Kind != "vlan" || n[1].Gateway != "10.20.0.1" || n[1].VLAN != 100 || n[1].Subnet != "v100 (10.20.0.0/24)" {
		t.Fatalf("vlan: %+v", n[1])
	}
	if n[2].Kind != "vlan" || n[2].Network != "" {
		t.Fatalf("unmatched: %+v", n[2])
	}
}

func TestMockAddVMDisk(t *testing.T) {
	m := NewMock()
	vms, _ := m.VMs(context.Background())
	if err := m.AddVMDisk(context.Background(), vms[0].ID, DiskSpec{SizeGB: 10, Thin: true}); err != nil {
		t.Fatal(err)
	}
	p, _ := m.VMPerf(context.Background())
	if len(p[0].Disks) != 2 || p[0].Disks[1].Type != "Dynamic" {
		t.Fatalf("disks: %+v", p[0].Disks)
	}
	if m.AddVMDisk(context.Background(), vms[0].ID, DiskSpec{}) == nil {
		t.Fatal("expected validation error")
	}
}

func TestEnrichByInterfaceAndVLANID(t *testing.T) {
	vnets := []Resource{{"id": "vnet1", "subnets": []any{map[string]any{"resourceId": "web", "properties": map[string]any{"addressPrefix": "10.1.0.0/24"}}}}}
	lnets := []Resource{{"id": "ln1", "subnets": []any{map[string]any{"resourceId": "v200", "properties": map[string]any{"addressPrefix": "10.20.0.0/24", "vlanID": float64(200)}}}}}
	ifaces := []Resource{{"id": "nic1", "instanceId": "AAAA-bbbb", "ipConfigurations": []any{map[string]any{"resourceId": "ipconfig1", "properties": map[string]any{
		"privateIPAddress": "10.1.0.7", "subnet": map[string]any{"resourceRef": "/virtualNetworks/vnet1/subnets/web"}}}}}}
	vms := []VMPerf{{Nics: []VMNic{{ProfileID: "{aaaabbbb}", SDN: true}, {VLAN: 200}}}}
	EnrichNetworks(vms, vnets, lnets, ifaces)
	n := vms[0].Nics
	if n[0].Network != "vnet1" || n[0].Kind != "overlay" || n[0].IPs != "10.1.0.7" {
		t.Fatalf("iface: %+v", n[0])
	}
	if n[1].Network != "ln1" || n[1].Kind != "vlan" {
		t.Fatalf("vlan id: %+v", n[1])
	}
}
