package backend

import (
	"context"
	"fmt"
)

type VMDisk struct {
	Path     string  `json:"path"`
	SizeGB   float64 `json:"sizeGB"`
	UsedGB   float64 `json:"usedGB"`
	Type     string  `json:"type"`
	ReadBps  float64 `json:"readBps"`
	WriteBps float64 `json:"writeBps"`
}

type VMNic struct {
	Name   string `json:"name"`
	Switch string `json:"switch"`
	VLAN   int    `json:"vlan"`
	MAC    string `json:"mac"`
	IPs    string `json:"ips"`

	SDNBy     string `json:"sdnBy,omitempty"` // evidence for SDN: port profile and/or IP in an NC subnet
	ProfileID string `json:"profileId,omitempty"`
	// AzureManaged: the adapter was created by Azure Local (MOC). This does not imply SDN.
	AzureManaged bool `json:"azureManaged,omitempty"`
	SDN          bool `json:"sdn"` // port profile from Network Controller is applied (traffic controlled via NC/VFP)

	// Filled from Network Controller data by EnrichNetworks.
	Network string `json:"network,omitempty"` // virtual / logical network name
	Kind    string `json:"kind,omitempty"`    // overlay / vlan
	Subnet  string `json:"subnet,omitempty"`
	Gateway string `json:"gateway,omitempty"`
	DNS     string `json:"dns,omitempty"`
}

// VMPerf combines the resources assigned to a VM with its current load.
type VMPerf struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Node          string   `json:"node"`
	State         string   `json:"state"`
	CPUCount      int      `json:"cpuCount"`
	CPUPercent    float64  `json:"cpuPercent"`
	DynamicMemory bool     `json:"dynamicMemory"`
	MemStartupMB  int64    `json:"memStartupMB"`
	MemAssignedMB int64    `json:"memAssignedMB"`
	MemDemandMB   int64    `json:"memDemandMB"`
	UptimeSec     int64    `json:"uptimeSec"`
	Disks         []VMDisk `json:"disks"`
	Nics          []VMNic  `json:"nics"`
}

// Disk counter instances are matched to VHD paths after stripping every non-alphanumeric character.
const psVMPerf = psClusterVMs + `
$out=@();if($nodes.Count -and $cvm.Count){$out+=@(Invoke-Command -ComputerName $nodes -ScriptBlock{
$norm={param($s) ($s.ToLower() -replace '[^a-z0-9]','')}
$io=@{}
try{$c=Get-Counter -Counter '\Hyper-V Virtual Storage Device(*)\Read Bytes/sec','\Hyper-V Virtual Storage Device(*)\Write Bytes/sec' -ErrorAction Stop
foreach($s in $c.CounterSamples){$k=& $norm $s.InstanceName;if(-not $io[$k]){$io[$k]=@{r=0.0;w=0.0}};if($s.Path -like '*read bytes*'){$io[$k].r+=$s.CookedValue}else{$io[$k].w+=$s.CookedValue}}}catch{}
Get-VM | Where-Object {($using:cvm) -contains $_.Name} | ForEach-Object {$vm=$_
$run=("$($vm.State)" -eq 'Running')
$disks=@(Get-VMHardDiskDrive -VM $vm -ErrorAction SilentlyContinue | ForEach-Object {$p=$_.Path;$sz=0.0;$us=0.0;$ty='';
try{$v=Get-VHD -Path $p -ErrorAction Stop;$sz=[math]::Round($v.Size/1GB,1);$us=[math]::Round($v.FileSize/1GB,1);$ty="$($v.VhdType)"}catch{}
$k=& $norm $p;$d=$io[$k]
[pscustomobject]@{path=$p;sizeGB=$sz;usedGB=$us;type=$ty;readBps=$(if($d){[double]$d.r}else{0.0});writeBps=$(if($d){[double]$d.w}else{0.0})}})
$nics=@(Get-VMNetworkAdapter -VM $vm -ErrorAction SilentlyContinue | ForEach-Object {$n=$_;$vl=0;try{$vi=Get-VMNetworkAdapterVlan -VMNetworkAdapter $n -ErrorAction Stop;if($vi.AccessVlanId){$vl=[int]$vi.AccessVlanId}}catch{}
$sdn=$false;$prof="";$az=$n.Name -match '-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}-.+-[0-9a-f]{8}$';try{$pf=Get-VMSwitchExtensionPortFeature -VMNetworkAdapter $n -FeatureId 9940cd46-8b06-43bb-b9d5-93d50381fd56 -ErrorAction Stop;if($pf){$d=$pf.SettingData;if($d.ProfileName -eq 'moc'){$az=$true};if(@(1,6) -contains [int]$d.ProfileData){$sdn=$true;$id="$($d.ProfileId)";if($id.Trim('{}') -ne [guid]::Empty.ToString()){$prof=$id}}}}catch{}
[pscustomobject]@{name=$n.Name;switch="$($n.SwitchName)";sdn=$sdn;azureManaged=[bool]$az;profileId=$prof;sdnBy=$(if($sdn){"ポートプロファイル (VFP 有効)"}else{""});vlan=$vl;mac="$($n.MacAddress)";ips=(@($n.IPAddresses | Where-Object {$_ -match '^\d+\.\d+\.\d+\.\d+$'}) -join ', ')}})
[pscustomobject]@{id="$($vm.Id)";name=$vm.Name;node=$env:COMPUTERNAME;state="$($vm.State)";cpuCount=[int]$vm.ProcessorCount;cpuPercent=[double]$vm.CPUUsage;dynamicMemory=[bool]$vm.DynamicMemoryEnabled;
memStartupMB=[int64]($vm.MemoryStartup/1MB);memAssignedMB=[int64]($vm.MemoryAssigned/1MB);memDemandMB=[int64]($vm.MemoryDemand/1MB);uptimeSec=[int64]$vm.Uptime.TotalSeconds;disks=$disks;nics=$nics}}
} | Select-Object id,name,node,state,cpuCount,cpuPercent,dynamicMemory,memStartupMB,memAssignedMB,memDemandMB,uptimeSec,disks,nics)}
$out` + jsonTail

func (p *PowerShell) VMPerf(ctx context.Context) ([]VMPerf, error) {
	b, err := p.run(ctx, psVMPerf, nil)
	if err != nil {
		return nil, err
	}
	return decodeList[VMPerf](b)
}

// VMPerf returns synthetic but varying load so the UI can be exercised without Hyper-V.
func (m *Mock) VMPerf(_ context.Context) ([]VMPerf, error) {
	m.mu.Lock()
	m.tick++
	t := m.tick
	vms := append([]VM(nil), m.vms...)
	m.mu.Unlock()
	out := make([]VMPerf, 0, len(vms))
	for i, v := range vms {
		p := VMPerf{ID: v.ID, Name: v.Name, Node: v.Node, State: v.State, CPUCount: v.CPUCount, MemStartupMB: v.MemoryMB,
			Disks: []VMDisk{{Path: fmt.Sprintf(`C:\ClusterStorage\Volume1\%s\%s.vhdx`, v.Name, v.Name), SizeGB: 60, UsedGB: float64(12 + i), Type: "Dynamic"}},
			Nics:  []VMNic{mockNic(i)}}
		m.mu.RLock()
		p.Disks = append(p.Disks, m.extra[v.ID]...)
		m.mu.RUnlock()
		if v.State == "Running" {
			p.CPUPercent = float64((t*7 + i*13) % 90)
			p.DynamicMemory = i%2 == 0
			p.MemAssignedMB = v.MemoryMB
			p.MemDemandMB = v.MemoryMB * int64(30+(t*5+i*11)%60) / 100
			p.UptimeSec = int64(3600*(i+1) + t*5)
			p.Disks[0].ReadBps = float64((t*37+i*101)%50) * 1e5
			p.Disks[0].WriteBps = float64((t*53+i*71)%30) * 1e5
		}
		out = append(out, p)
	}
	return out, nil
}

func mockNic(i int) VMNic {
	mac := fmt.Sprintf("00155D00%02X00", i)
	if i%2 == 1 {
		return VMNic{Name: "Network Adapter", Switch: "ConvergedSwitch", MAC: mac, IPs: fmt.Sprintf("192.168.%d.%d", 1+(i/2)%2, 10+i), SDN: true, SDNBy: "モック"}
	}
	return VMNic{Name: "Network Adapter", Switch: "ConvergedSwitch", VLAN: 200, MAC: mac, IPs: fmt.Sprintf("10.20.0.%d", 10+i)}
}
