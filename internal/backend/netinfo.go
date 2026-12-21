package backend

import (
	"net/netip"
	"strings"
)

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

func asList(v any) []any { l, _ := v.([]any); return l }

func strList(v any) []string {
	var out []string
	for _, x := range asList(v) {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// subnetProps returns the subnet's name and properties (NC subnets nest values under "properties").
func subnetProps(s any) (string, map[string]any) {
	m := asMap(s)
	name, _ := m["resourceId"].(string)
	if p := asMap(m["properties"]); p != nil {
		return name, p
	}
	return name, m
}

func firstHost(p netip.Prefix) string {
	return p.Masked().Addr().Next().String()
}

// EnrichNetworks fills each NIC's network, subnet, gateway and DNS. Order of evidence:
// the NC network interface bound to the port profile (or MAC), then the guest IP against NC subnets,
// then the switch port VLAN against logical network subnets.
func EnrichNetworks(vms []VMPerf, vnets, lnets, ifaces []Resource) {
	for i := range vms {
		for j := range vms[i].Nics {
			n := &vms[i].Nics[j]
			done := matchInterface(n, vnets, lnets, ifaces)
			for _, s := range strings.Split(n.IPs, ",") {
				if done {
					break
				}
				ip, err := netip.ParseAddr(strings.TrimSpace(s))
				if err != nil {
					continue
				}
				done = matchOverlay(n, ip, vnets) || matchVLAN(n, ip, lnets)
			}
			if !done && n.VLAN > 0 {
				matchVLANID(n, lnets)
			}
			if n.Kind == "" && n.SDN {
				n.Kind = "sdn"
			}
			if n.Kind == "" && n.VLAN > 0 {
				n.Kind = "vlan"
			}
		}
	}
}

func normID(s string) string {
	return strings.ToLower(strings.NewReplacer("{", "", "}", "", "-", "", ":", "").Replace(strings.TrimSpace(s)))
}

// matchInterface resolves the NC network interface of a NIC and follows its subnet reference.
func matchInterface(n *VMNic, vnets, lnets, ifaces []Resource) bool {
	for _, f := range ifaces {
		inst := normID(strVal(f["instanceId"]))
		byProfile := n.ProfileID != "" && (normID(n.ProfileID) == inst || normID(n.ProfileID) == normID(f.ID()))
		byMAC := n.MAC != "" && normID(n.MAC) == normID(strVal(f["privateMacAddress"]))
		if !byProfile && !byMAC {
			continue
		}
		for _, c := range asList(f["ipConfigurations"]) {
			_, p := subnetProps(c)
			ref := strVal(asMap(p["subnet"])["resourceRef"])
			parts := strings.Split(strings.Trim(ref, "/"), "/")
			if len(parts) < 4 {
				continue
			}
			ipStr := strVal(p["privateIPAddress"])
			if ipStr != "" && !strings.Contains(n.IPs, ipStr) {
				if n.IPs != "" {
					n.IPs += ", "
				}
				n.IPs += ipStr
			}
			list, kind := vnets, "overlay"
			if strings.EqualFold(parts[0], "logicalnetworks") {
				list, kind = lnets, "vlan"
			}
			for _, net := range list {
				if !strings.EqualFold(net.ID(), parts[1]) {
					continue
				}
				for _, sn := range asList(net["subnets"]) {
					name, sp := subnetProps(sn)
					if !strings.EqualFold(name, parts[3]) {
						continue
					}
					if kind == "overlay" {
						fillOverlay(n, net, name, sp)
					} else {
						fillVLAN(n, net, name, sp)
					}
					return true
				}
				n.Network, n.Kind = net.ID(), kind
				return true
			}
		}
	}
	return false
}

func fillOverlay(n *VMNic, v Resource, name string, p map[string]any) {
	n.Network, n.Kind = v.ID(), "overlay"
	if !n.SDN {
		n.SDN, n.SDNBy = true, "NC のサブネット情報"
	} else if !strings.Contains(n.SDNBy, "NC のサブネット情報") {
		n.SDNBy += " + NC のサブネット情報"
	}
	n.Subnet = name
	if pre, err := netip.ParsePrefix(strings.TrimSpace(strVal(p["addressPrefix"]))); err == nil {
		n.Subnet = name + " (" + pre.String() + ")"
		n.Gateway = firstHost(pre)
	}
	n.DNS = strings.Join(strList(asMap(v["dhcpOptions"])["dnsServers"]), ", ")
}

func fillVLAN(n *VMNic, l Resource, name string, p map[string]any) {
	n.Network, n.Kind = l.ID(), "vlan"
	n.Subnet = name
	if pre, err := netip.ParsePrefix(strings.TrimSpace(strVal(p["addressPrefix"]))); err == nil {
		n.Subnet = name + " (" + pre.String() + ")"
	}
	n.Gateway = strings.Join(strList(p["defaultGateways"]), ", ")
	n.DNS = strings.Join(strList(p["dnsServers"]), ", ")
	if v, ok := p["vlanID"].(float64); ok && n.VLAN == 0 {
		n.VLAN = int(v)
	}
}

func matchOverlay(n *VMNic, ip netip.Addr, vnets []Resource) bool {
	for _, v := range vnets {
		for _, sn := range asList(v["subnets"]) {
			name, p := subnetProps(sn)
			pre, err := netip.ParsePrefix(strings.TrimSpace(strVal(p["addressPrefix"])))
			if err != nil || !pre.Contains(ip) {
				continue
			}
			fillOverlay(n, v, name, p)
			return true
		}
	}
	return false
}

func matchVLAN(n *VMNic, ip netip.Addr, lnets []Resource) bool {
	for _, l := range lnets {
		for _, sn := range asList(l["subnets"]) {
			name, p := subnetProps(sn)
			pre, err := netip.ParsePrefix(strings.TrimSpace(strVal(p["addressPrefix"])))
			if err != nil || !pre.Contains(ip) {
				continue
			}
			fillVLAN(n, l, name, p)
			return true
		}
	}
	return false
}

// matchVLANID maps a tagged switch port to the logical network subnet that uses the same VLAN.
func matchVLANID(n *VMNic, lnets []Resource) {
	for _, l := range lnets {
		for _, sn := range asList(l["subnets"]) {
			name, p := subnetProps(sn)
			if v, ok := p["vlanID"].(float64); ok && int(v) == n.VLAN {
				fillVLAN(n, l, name, p)
				return
			}
		}
	}
}

func strVal(v any) string { s, _ := v.(string); return s }
