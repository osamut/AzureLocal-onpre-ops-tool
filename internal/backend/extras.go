package backend

import (
	"bytes"
	"context"
	"encoding/json"
)

// ClusterRole is a failover cluster role (group), virtual machines included.
type ClusterRole struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	State     string   `json:"state"`
	Owner     string   `json:"owner"`
	Resources []string `json:"resources"`
}

type DNSZone struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Dynamic string `json:"dynamic"`
	Reverse bool   `json:"reverse"`
}

type DNSRecord struct {
	Zone string `json:"zone"`
	Name string `json:"name"`
	Type string `json:"type"`
	Data string `json:"data"`
	TTL  int    `json:"ttl"`
}

// DNSInfo is what the configured DNS server knows about the cluster's domain.
type DNSInfo struct {
	Server  string      `json:"server"`
	Domain  string      `json:"domain"`
	Zones   []DNSZone   `json:"zones"`
	Records []DNSRecord `json:"records"`
}

// Extras are optional read-only sections implemented by backends beyond the core interface.
type Extras interface {
	ClusterRoles(ctx context.Context) ([]ClusterRole, error)
	DNSInfo(ctx context.Context) (DNSInfo, error)
}

const psRoles = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster}
$res=@{};Get-ClusterResource @cp | ForEach-Object {$res["$($_.OwnerGroup)"]+=@("$($_.Name) ($($_.ResourceType))")}
Get-ClusterGroup @cp | ForEach-Object {$g=$_
[pscustomobject]@{name=$g.Name;type="$($g.GroupType)";state="$($g.State)";owner="$($g.OwnerNode)";resources=@($res[$g.Name] | Where-Object {$_})}
}` + jsonTail

const psDNS = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster}
$d='';try{$d="$((Get-Cluster @cp).Domain)"}catch{}
$zs=@(Get-DnsServerZone -ComputerName $a.dns -ErrorAction Stop | Where-Object {$_.ZoneName -notin 'TrustAnchors'})
$recs=@();foreach($z in ($zs | Where-Object {-not $_.IsReverseLookupZone -and $_.ZoneName -ne '.'})){
$recs+=@(Get-DnsServerResourceRecord -ComputerName $a.dns -ZoneName $z.ZoneName -ErrorAction SilentlyContinue | Where-Object {$_.RecordType -in 'A','AAAA','CNAME','SRV','NS','MX'} | Select-Object -First 1500 | ForEach-Object {$r=$_;$rd=$r.RecordData
$v=switch($r.RecordType){'A'{"$($rd.IPv4Address)"}'AAAA'{"$($rd.IPv6Address)"}'CNAME'{"$($rd.HostNameAlias)"}'NS'{"$($rd.NameServer)"}'MX'{"$($rd.MailExchange)"}'SRV'{"$($rd.DomainName) :$($rd.Port)"}default{''}}
[pscustomobject]@{zone=$z.ZoneName;name=$r.HostName;type="$($r.RecordType)";data=$v;ttl=[int]$r.TimeToLive.TotalSeconds}})}
[pscustomobject]@{server=$a.dns;domain=$d;zones=@($zs | ForEach-Object {[pscustomobject]@{name=$_.ZoneName;type="$($_.ZoneType)";dynamic="$($_.DynamicUpdate)";reverse=[bool]$_.IsReverseLookupZone}});records=$recs}` + jsonTail

func (p *PowerShell) ClusterRoles(ctx context.Context) ([]ClusterRole, error) {
	b, err := p.run(ctx, psRoles, nil)
	if err != nil {
		return nil, err
	}
	return decodeList[ClusterRole](b)
}

func (p *PowerShell) DNSInfo(ctx context.Context) (DNSInfo, error) {
	p.mu.RLock()
	srv, on := p.DNSServer, p.DNS
	p.mu.RUnlock()
	if !on || srv == "" {
		return DNSInfo{}, badRequest("DNS is disabled: enable it and set the DNS server in the connection settings")
	}
	b, err := p.run(ctx, psDNS, map[string]string{"dns": srv})
	if err != nil {
		return DNSInfo{}, err
	}
	var d DNSInfo
	if err := json.Unmarshal(bytes.TrimSpace(b), &d); err != nil {
		return DNSInfo{}, err
	}
	if d.Zones == nil {
		d.Zones = []DNSZone{}
	}
	if d.Records == nil {
		d.Records = []DNSRecord{}
	}
	return d, nil
}

func (m *Mock) ClusterRoles(context.Context) ([]ClusterRole, error) {
	roles := []ClusterRole{
		{Name: "Cluster Group", Type: "ClusterCoreGroup", State: "Online", Owner: "HV-NODE1", Resources: []string{"Cluster Name (Network Name)", "Cluster IP Address (IP Address)"}},
		{Name: "Available Storage", Type: "AvailableStorage", State: "Offline", Owner: "HV-NODE1", Resources: []string{}},
		{Name: "SDDC Group", Type: "UnknownGroup", State: "Online", Owner: "HV-NODE2", Resources: []string{"SDDC Management (SDDC Management)"}},
		{Name: "ClusterAwareUpdating", Type: "GenericService", State: "Online", Owner: "HV-NODE3", Resources: []string{"ClusterAwareUpdating (Generic Service)"}},
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.vms {
		state := "Online"
		if v.State == "Off" || v.State == "Saved" {
			state = "Offline"
		}
		roles = append(roles, ClusterRole{Name: v.Name, Type: "VirtualMachine", State: state, Owner: v.Node, Resources: []string{"Virtual Machine " + v.Name + " (Virtual Machine)"}})
	}
	return roles, nil
}

func (m *Mock) DNSInfo(context.Context) (DNSInfo, error) {
	rec := func(n, t, d string) DNSRecord {
		return DNSRecord{Zone: "contoso.local", Name: n, Type: t, Data: d, TTL: 3600}
	}
	return DNSInfo{Server: "DC01", Domain: "contoso.local",
		Zones: []DNSZone{{Name: "contoso.local", Type: "Primary", Dynamic: "Secure"}, {Name: "_msdcs.contoso.local", Type: "Primary", Dynamic: "Secure"}, {Name: "0.10.in-addr.arpa", Type: "Primary", Dynamic: "Secure", Reverse: true}},
		Records: []DNSRecord{rec("HV-NODE1", "A", "10.0.0.11"), rec("HV-NODE2", "A", "10.0.0.12"), rec("HV-NODE3", "A", "10.0.0.13"),
			rec("hvcluster", "A", "10.0.0.10"), rec("nc01", "A", "10.0.0.20"), rec("@", "NS", "dc01.contoso.local.")}}, nil
}
