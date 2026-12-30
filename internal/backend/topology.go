package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// PhysNIC is a physical network adapter of a cluster node and the Network ATC intent it belongs to.
type PhysNIC struct {
	Node      string  `json:"node"`
	Name      string  `json:"name"`
	SpeedGbps float64 `json:"speedGbps"`
	Link      string  `json:"link"` // Up | Down
	Intent    string  `json:"intent"`
	Network   string  `json:"network"` // logical network role (mgmt, comp, st1, st2 ...)
	VLAN      int     `json:"vlan"`
	MTU       int     `json:"mtu"`
	RDMA      bool    `json:"rdma"`
}

// Intent is a Network ATC intent.
type Intent struct {
	Name     string   `json:"name"`
	Traffic  []string `json:"traffic"` // Management, Compute, Storage
	Adapters []string `json:"adapters"`
	Status   string   `json:"status"` // ok | warn | ng (derived from NIC links)
}

// HUDCheck is one result of the network health overview.
type HUDCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | ng
	Detail string `json:"detail"`
}

type NetTopology struct {
	NICs    []PhysNIC  `json:"nics"`
	Intents []Intent   `json:"intents"`
	HUD     []HUDCheck `json:"hud"`
}

type PhysDisk struct {
	Node   string  `json:"node"`
	Name   string  `json:"name"`
	ID     string  `json:"id"`    // unique id used to address the disk (UniqueId)
	LED    bool    `json:"led"`   // locate indicator is on
	Media  string  `json:"media"` // NVMe | SSD | HDD
	Usage  string  `json:"usage"` // Cache | Capacity
	SizeGB float64 `json:"sizeGB"`
	Health string  `json:"health"` // Healthy | Warning | Unhealthy
	Detail string  `json:"detail,omitempty"`
}

type Pool struct {
	Name       string  `json:"name"`
	Health     string  `json:"health"`
	SizeGB     float64 `json:"sizeGB"`
	AllocGB    float64 `json:"allocGB"`
	Resiliency string  `json:"resiliency"`
}

type Volume struct {
	Name       string  `json:"name"`
	Resiliency string  `json:"resiliency"`
	Health     string  `json:"health"`
	SizeGB     float64 `json:"sizeGB"`
	UsedGB     float64 `json:"usedGB"`
	Owner      string  `json:"owner"`
	Thin       bool    `json:"thin"`
}

type StorageTopology struct {
	Pool    Pool       `json:"pool"`
	Disks   []PhysDisk `json:"disks"`
	Volumes []Volume   `json:"volumes"`
}

type Topology struct {
	Net     NetTopology     `json:"net"`
	Storage StorageTopology `json:"storage"`
}

// Finalize derives intent status and the HUD checks from the adapter data.
func (n *NetTopology) Finalize() {
	if n.NICs == nil {
		n.NICs = []PhysNIC{}
	}
	for i := range n.Intents {
		down := 0
		for _, nic := range n.NICs {
			if nic.Intent == n.Intents[i].Name && nic.Link != "Up" {
				down++
			}
		}
		switch {
		case down == 0:
			n.Intents[i].Status = "ok"
		default:
			n.Intents[i].Status = "warn"
		}
	}
	n.HUD = computeHUD(n.NICs)
}

func computeHUD(nics []PhysNIC) []HUDCheck {
	var down, mtuBad []string
	storage, storageDown := 0, 0
	mtu := map[string]map[int]bool{}
	for _, n := range nics {
		if n.Link != "Up" {
			down = append(down, n.Node+"/"+n.Name)
		}
		if n.Intent != "" && strings.Contains(strings.ToLower(n.Intent), "storage") || n.RDMA {
			storage++
			if n.Link != "Up" {
				storageDown++
			}
		}
		if n.Intent != "" {
			if mtu[n.Intent] == nil {
				mtu[n.Intent] = map[int]bool{}
			}
			mtu[n.Intent][n.MTU] = true
		}
	}
	for in, m := range mtu {
		if len(m) > 1 {
			mtuBad = append(mtuBad, in)
		}
	}
	sort.Strings(mtuBad)
	link := HUDCheck{Name: "物理 NIC リンク", Status: "ok", Detail: fmt.Sprintf("%d 枚すべて Up", len(nics))}
	if len(down) > 0 {
		link = HUDCheck{Name: "物理 NIC リンク", Status: "warn", Detail: "Down: " + strings.Join(down, ", ")}
	}
	st := HUDCheck{Name: "ストレージ ネットワーク (RDMA)", Status: "ok", Detail: fmt.Sprintf("%d 経路が正常", storage)}
	if storageDown > 0 {
		st = HUDCheck{Name: "ストレージ ネットワーク (RDMA)", Status: "warn", Detail: fmt.Sprintf("%d / %d 経路が Down (冗長性低下)", storageDown, storage)}
	}
	cfg := HUDCheck{Name: "構成の一貫性 (MTU)", Status: "ok", Detail: "全ノードで一致"}
	if len(mtuBad) > 0 {
		cfg = HUDCheck{Name: "構成の一貫性 (MTU)", Status: "warn", Detail: "不一致: " + strings.Join(mtuBad, ", ")}
	}
	return []HUDCheck{link, st, cfg}
}

// Topology returns the physical network/storage layout (mock data).
func (m *Mock) Topology(ctx context.Context) (Topology, error) {
	nodes, _ := m.Nodes(ctx)
	var t Topology
	t.Net.Intents = []Intent{
		{Name: "mgmt_compute", Traffic: []string{"Management", "Compute"}, Adapters: []string{"NIC1", "NIC2"}},
		{Name: "storage", Traffic: []string{"Storage"}, Adapters: []string{"NIC3", "NIC4"}},
	}
	for i, n := range nodes {
		for j := 1; j <= 4; j++ {
			nic := PhysNIC{Node: n.Name, Name: fmt.Sprintf("NIC%d", j), SpeedGbps: 25, Link: "Up", MTU: 1514}
			switch j {
			case 1:
				nic.Intent, nic.Network, nic.VLAN = "mgmt_compute", "mgmt", 0
			case 2:
				nic.Intent, nic.Network, nic.VLAN = "mgmt_compute", "comp", 100
			case 3:
				nic.Intent, nic.Network, nic.VLAN, nic.MTU, nic.RDMA = "storage", "st1", 711, 9014, true
			case 4:
				nic.Intent, nic.Network, nic.VLAN, nic.MTU, nic.RDMA = "storage", "st2", 712, 9014, true
				if i == 2 {
					nic.Link = "Down"
				}
			}
			t.Net.NICs = append(t.Net.NICs, nic)
		}
		for j := 1; j <= 4; j++ {
			d := PhysDisk{Node: n.Name, Name: fmt.Sprintf("SSD%d", j), Media: "SSD", Usage: "Capacity", SizeGB: 2000, Health: "Healthy"}
			if j == 1 {
				d = PhysDisk{Node: n.Name, Name: "NVMe1", Media: "NVMe", Usage: "Cache", SizeGB: 1000, Health: "Healthy"}
			}
			if i == 2 && j == 4 {
				d.Health, d.Detail = "Warning", "予測障害 (SMART)"
			}
			d.ID = d.Node + ":" + d.Name
			m.mu.RLock()
			d.LED = m.led[d.ID]
			m.mu.RUnlock()
			t.Storage.Disks = append(t.Storage.Disks, d)
		}
	}
	t.Net.Finalize()
	var raw float64
	for _, d := range t.Storage.Disks {
		if d.Usage == "Capacity" {
			raw += d.SizeGB
		}
	}
	t.Storage.Pool = Pool{Name: "S2D on cluster", Health: "Healthy", SizeGB: raw, AllocGB: raw / 3 * 0.6, Resiliency: "3-way mirror"}
	csvs, _ := m.CSVs(ctx)
	for _, c := range csvs {
		t.Storage.Volumes = append(t.Storage.Volumes, Volume{Name: c.Name, Resiliency: "3-way mirror", Health: "Healthy",
			SizeGB: c.SizeGB, UsedGB: c.SizeGB - c.FreeGB, Owner: c.Owner})
	}
	return t, nil
}

const psTopology = psUpNodes + `
$nics=@();$disks=@();$intents=@();$st=$null;
if($nodes.Count){
$jn=Invoke-Command -ComputerName $nodes -AsJob -ScriptBlock{
$ErrorActionPreference='SilentlyContinue'
$rd=@{};Get-NetAdapterRdma | ForEach-Object {$rd[$_.Name]=[bool]$_.Enabled}
$vl=@{};Get-NetAdapterAdvancedProperty -RegistryKeyword VlanID | ForEach-Object {$vl[$_.Name]=[int]$_.RegistryValue[0]}
Get-NetAdapter -Physical | ForEach-Object {
[pscustomobject]@{node=$env:COMPUTERNAME;name=$_.Name;speedGbps=[math]::Round($_.Speed/1e9,1);link=$(if("$($_.Status)" -eq 'Up'){'Up'}else{'Down'});vlan=[int]$vl[$_.Name];mtu=[int]$_.MtuSize;rdma=[bool]$rd[$_.Name]}}
}
$ji=Invoke-Command -ComputerName $nodes[0] -AsJob -ScriptBlock{Get-NetIntent | ForEach-Object {[pscustomobject]@{name="$($_.IntentName)";traffic=@(@($(if($_.IsManagementIntentSet){'Management'}),$(if($_.IsComputeIntentSet){'Compute'}),$(if($_.IsStorageIntentSet){'Storage'})) | Where-Object {$_});adapters=@($_.NetAdapterNamesAsList)}}}
$js=Invoke-Command -ComputerName $nodes[0] -AsJob -ScriptBlock{
$ErrorActionPreference='SilentlyContinue'
$pool=Get-StoragePool -IsPrimordial $false | Where-Object {$_.FriendlyName -notmatch 'Primordial'} | Select-Object -First 1
$disks=@();$ss=Get-StorageSubSystem | Where-Object {$_.FriendlyName -like '*Cluster*'} | Select-Object -First 1
if($ss){$disks=@($ss | Get-StorageNode | ForEach-Object {$sn=$_;$short=("$($sn.Name)" -split '\.')[0]
Get-PhysicalDisk -StorageNode $sn -PhysicallyConnected | ForEach-Object {$m="$($_.MediaType)";if($m -in '','Unspecified'){$m="$($_.BusType)"}
[pscustomobject]@{node=$short;name="$($_.FriendlyName)";id="$($_.UniqueId)";led=[bool]$_.IsIndicationEnabled;media=$m;usage=$(if("$($_.Usage)" -eq 'Journal'){'Cache'}else{'Capacity'});sizeGB=[math]::Round($_.Size/1GB,0);health="$($_.HealthStatus)";detail=$(if("$($_.OperationalStatus)" -ne 'OK'){"$($_.OperationalStatus)"}else{''})}}})}
$vols=@(Get-VirtualDisk | ForEach-Object {$vd=$_;$r="$($vd.ResiliencySettingName)";if($r -eq 'Mirror'){$r="$($vd.NumberOfDataCopies)-way mirror"}
[pscustomobject]@{name="$($vd.FriendlyName)";resiliency=$r;health="$($vd.HealthStatus)";sizeGB=[math]::Round($vd.Size/1GB,0);usedGB=[math]::Round($vd.FootprintOnPool/1GB,0);owner='';thin=("$($vd.ProvisioningType)" -eq 'Thin')}})
[pscustomobject]@{pool=[pscustomobject]@{name="$($pool.FriendlyName)";health="$($pool.HealthStatus)";sizeGB=[math]::Round($pool.Size/1GB,0);allocGB=[math]::Round($pool.AllocatedSize/1GB,0);resiliency=$(if($vols.Count){$vols[0].resiliency}else{''})};disks=$disks;volumes=$vols}
}
$null=Wait-Job $jn,$ji,$js -Timeout 60
$nics0=@(Receive-Job $jn -ErrorAction SilentlyContinue);$intents=@(Receive-Job $ji -ErrorAction SilentlyContinue | Select-Object name,traffic,adapters);$st=Receive-Job $js -ErrorAction SilentlyContinue | Select-Object -First 1
Remove-Job $jn,$ji,$js -Force -ErrorAction SilentlyContinue
$ir=@{};foreach($i in $intents){foreach($n in @($i.adapters)){$ir[$n]=$i.name}}
$nics=@($nics0 | ForEach-Object {[pscustomobject]@{node=$_.node;name=$_.name;speedGbps=$_.speedGbps;link=$_.link;intent=[string]$ir[$_.name];network=[string]$ir[$_.name];vlan=$_.vlan;mtu=$_.mtu;rdma=$_.rdma}})
}
if(-not $st){$st=[pscustomobject]@{pool=[pscustomobject]@{name='';health='';sizeGB=0;allocGB=0;resiliency=''};disks=@();volumes=@()}}
$disks=@($st.disks);$vols=@($st.volumes);$p=$st.pool
[pscustomobject]@{net=[pscustomobject]@{nics=$nics;intents=$intents};storage=[pscustomobject]@{pool=$p;disks=$disks;volumes=$vols}}` + jsonTail

func (p *PowerShell) Topology(ctx context.Context) (Topology, error) {
	b, err := p.run(ctx, psTopology, nil)
	if err != nil {
		return Topology{}, err
	}
	var t Topology
	if err := json.Unmarshal(b, &t); err != nil {
		return Topology{}, err
	}
	if t.Storage.Disks == nil {
		t.Storage.Disks = []PhysDisk{}
	}
	if t.Storage.Volumes == nil {
		t.Storage.Volumes = []Volume{}
	}
	if t.Net.Intents == nil {
		t.Net.Intents = []Intent{}
	}
	t.Net.Finalize()
	return t, nil
}
