package backend

import (
	"context"
	"encoding/json"
	"strings"
)

type vmHintKey struct{}

// WithVMHint attaches the last known node/name of a VM so scripts can skip the cluster-wide search.
func WithVMHint(ctx context.Context, vm VM) context.Context {
	return context.WithValue(ctx, vmHintKey{}, vm)
}

// runVM runs a script that starts with psFindVM, using the VM hint when present and
// retrying without it if the VM is no longer on the hinted node.
func (p *PowerShell) runVM(ctx context.Context, script string, args map[string]any) ([]byte, error) {
	if h, ok := ctx.Value(vmHintKey{}).(VM); ok && h.Name != "" && vmNamePattern.MatchString(h.Name) &&
		(h.Node == "" || nodePattern.MatchString(h.Node)) {
		ha := map[string]any{"hintName": h.Name, "hintNode": h.Node}
		for k, v := range args {
			ha[k] = v
		}
		b, err := p.run(ctx, script, ha)
		if err == nil || !strings.Contains(err.Error(), "STALE:") {
			return b, err
		}
	}
	return p.run(ctx, script, args)
}

// VolumeSpec describes a new cluster shared volume created from the S2D storage pool.
type VolumeSpec struct {
	Name        string `json:"name"`
	SizeGB      int    `json:"sizeGB"`
	Resiliency  string `json:"resiliency"` // Mirror / Parity / Simple
	FileSystem  string `json:"fileSystem"` // CSVFS_ReFS / CSVFS_NTFS
	Owner       string `json:"owner"`      // optional node that should own the CSV
	Thin        bool   `json:"thin"`       // thin provisioning (allows sizes above the free pool capacity)
	Description string `json:"-"`
}

func (v VolumeSpec) Validate() error {
	if !idPattern.MatchString(v.Name) {
		return badRequest("invalid volume name")
	}
	if v.SizeGB < 1 || v.SizeGB > 65536 {
		return badRequest("size must be between 1 and 65536 GB")
	}
	switch v.Resiliency {
	case "Mirror", "Parity", "Simple":
	default:
		return badRequest("resiliency must be Mirror, Parity or Simple")
	}
	switch v.FileSystem {
	case "CSVFS_ReFS", "CSVFS_NTFS":
	default:
		return badRequest("file system must be CSVFS_ReFS or CSVFS_NTFS")
	}
	if v.Owner != "" && !nodePattern.MatchString(v.Owner) {
		return badRequest("invalid owner node")
	}
	return nil
}

// HostSettings are the editable Hyper-V host (Get-VMHost) settings of one node.
type HostSettings struct {
	Node                 string `json:"node"`
	VMPath               string `json:"vmPath"`
	VHDPath              string `json:"vhdPath"`
	EnhancedSession      bool   `json:"enhancedSession"`
	NumaSpanning         bool   `json:"numaSpanning"`
	LiveMigrationEnabled bool   `json:"liveMigrationEnabled"`
	MaxLiveMigrations    int    `json:"maxLiveMigrations"`
	MaxStorageMigrations int    `json:"maxStorageMigrations"`
	MigrationAuth        string `json:"migrationAuth"`        // Kerberos / CredSSP
	MigrationPerformance string `json:"migrationPerformance"` // TCPIP / Compression / SMB
}

func (h HostSettings) Validate() error {
	if !nodePattern.MatchString(h.Node) {
		return badRequest("invalid node")
	}
	for _, p := range []string{h.VMPath, h.VHDPath} {
		if p == "" || strings.ContainsAny(p, "\"'`$;|&<>\r\n") {
			return badRequest("invalid path")
		}
		if err := CheckClusterPath(p); err != nil {
			return err
		}
	}
	if h.MaxLiveMigrations < 1 || h.MaxLiveMigrations > 32 || h.MaxStorageMigrations < 1 || h.MaxStorageMigrations > 32 {
		return badRequest("maximum migrations must be between 1 and 32")
	}
	switch h.MigrationAuth {
	case "Kerberos", "CredSSP":
	default:
		return badRequest("authentication must be Kerberos or CredSSP")
	}
	switch h.MigrationPerformance {
	case "TCPIP", "Compression", "SMB":
	default:
		return badRequest("performance option must be TCPIP, Compression or SMB")
	}
	return nil
}

// VMSettings are the editable per-VM settings.
type VMSettings struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Node          string `json:"node"`
	State         string `json:"state"`
	CPUCount      int    `json:"cpuCount"`
	StartupMB     int    `json:"startupMB"`
	DynamicMemory bool   `json:"dynamicMemory"`
	MinMB         int    `json:"minMB"`
	MaxMB         int    `json:"maxMB"`
	Notes         string `json:"notes"`
	AutoStart     string `json:"autoStart"` // Nothing / StartIfRunning / Start
	AutoStop      string `json:"autoStop"`  // Save / TurnOff / ShutDown
}

func (v VMSettings) Validate() error {
	if v.CPUCount < 1 || v.CPUCount > 240 {
		return badRequest("cpu count must be between 1 and 240")
	}
	if v.StartupMB < 32 || v.StartupMB > 12582912 {
		return badRequest("invalid startup memory")
	}
	if v.DynamicMemory && (v.MinMB < 32 || v.MinMB > v.StartupMB || v.MaxMB < v.StartupMB) {
		return badRequest("dynamic memory needs min <= startup <= max")
	}
	if len(v.Notes) > 2048 {
		return badRequest("notes too long")
	}
	switch v.AutoStart {
	case "Nothing", "StartIfRunning", "Start":
	default:
		return badRequest("invalid automatic start action")
	}
	switch v.AutoStop {
	case "Save", "TurnOff", "ShutDown":
	default:
		return badRequest("invalid automatic stop action")
	}
	return nil
}

type NetAdapter struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
	SpeedMbps   int64  `json:"speedMbps"`
	InUse       bool   `json:"inUse"` // already bound to a virtual switch
}

type VSwitchSpec struct {
	Node            string   `json:"node"`
	Name            string   `json:"name"`
	Type            string   `json:"type"` // External / Internal / Private
	Adapters        []string `json:"adapters"`
	AllowManagement bool     `json:"allowManagementOS"`
	AllNodes        bool     `json:"allNodes"` // create the same switch on every Up node
}

func (v VSwitchSpec) Validate() error {
	if !idPattern.MatchString(v.Name) {
		return badRequest("invalid switch name")
	}
	if !v.AllNodes && !nodePattern.MatchString(v.Node) {
		return badRequest("invalid node")
	}
	switch v.Type {
	case "External":
		if len(v.Adapters) == 0 {
			return badRequest("external switch needs at least one adapter")
		}
		for _, a := range v.Adapters {
			if a == "" || len(a) > 128 || strings.ContainsAny(a, "\"'`$;|&<>\r\n") {
				return badRequest("invalid adapter name")
			}
		}
	case "Internal", "Private":
	default:
		return badRequest("switch type must be External, Internal or Private")
	}
	return nil
}

func ValidSwitchName(n string) bool { return idPattern.MatchString(n) }

const psCreateVolume = psUpNodes + `
$s=$a.spec
if(-not $nodes.Count){throw "NOTFOUND: no node available"}
Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($s)
if(Get-VirtualDisk -FriendlyName $s.name -ErrorAction SilentlyContinue){throw "CONFLICT: volume $($s.name) already exists"}
$pool=Get-StoragePool | Where-Object {-not $_.IsPrimordial} | Select-Object -First 1
if(-not $pool){throw "NOTFOUND: storage pool"}
$free=[math]::Round(($pool.Size-$pool.AllocatedSize)/1GB);$need=[int64]$s.sizeGB*$(if($s.resiliency -eq 'Mirror'){2}else{1})
if(-not $s.thin -and $need -gt $free){throw "CONFLICT: pool free space is about $free GB but $need GB is needed (including mirror copies); reduce the size or enable thin provisioning"}
$p=@{FriendlyName=$s.name;FileSystem=$s.fileSystem;StoragePoolFriendlyName=$pool.FriendlyName;Size=([int64]$s.sizeGB*1GB);ResiliencySettingName=$s.resiliency}
if($s.thin){$p.ProvisioningType='Thin'}
New-Volume @p | Out-Null} -ArgumentList $s
if($s.owner){Get-ClusterSharedVolume @cp | Where-Object {$_.Name -like "*($($s.name))*"} | Move-ClusterSharedVolume -Node $s.owner | Out-Null}
return '{}'`

// psHostObject builds HostSettings from $h (Get-VMHost).
const psHostObject = `[pscustomobject]@{node=$env:COMPUTERNAME;vmPath=$h.VirtualMachinePath;vhdPath=$h.VirtualHardDiskPath;enhancedSession=[bool]$h.EnableEnhancedSessionMode;numaSpanning=[bool]$h.NumaSpanningEnabled;liveMigrationEnabled=[bool]$h.VirtualMachineMigrationEnabled;maxLiveMigrations=[int]$h.MaximumVirtualMachineMigrations;maxStorageMigrations=[int]$h.MaximumStorageMigrations;migrationAuth="$($h.VirtualMachineMigrationAuthenticationType)";migrationPerformance="$($h.VirtualMachineMigrationPerformanceOption)"}`

const psGetHost = `
$r=Invoke-Command -ComputerName $a.node -ScriptBlock{$h=Get-VMHost
` + psHostObject + `}
$r | Select-Object node,vmPath,vhdPath,enhancedSession,numaSpanning,liveMigrationEnabled,maxLiveMigrations,maxStorageMigrations,migrationAuth,migrationPerformance` + jsonTail

const psSetHost = `
Invoke-Command -ComputerName $a.node -ScriptBlock{param($s)
Set-VMHost -VirtualMachinePath $s.vmPath -VirtualHardDiskPath $s.vhdPath -EnableEnhancedSessionMode ([bool]$s.enhancedSession) -NumaSpanningEnabled ([bool]$s.numaSpanning) -MaximumVirtualMachineMigrations ([int]$s.maxLiveMigrations) -MaximumStorageMigrations ([int]$s.maxStorageMigrations) -VirtualMachineMigrationAuthenticationType $s.migrationAuth -VirtualMachineMigrationPerformanceOption $s.migrationPerformance
if($s.liveMigrationEnabled){Enable-VMMigration}else{Disable-VMMigration}} -ArgumentList $a.spec
return '{}'`

const psGetVMSettings = psFindVM + `
if($f.offline){throw "CONFLICT: $($f.name) is offline in the cluster; start it first"}
$r=Invoke-Command -ComputerName $f.node -ScriptBlock{param($id)
$vm=Get-VM -Id ([guid]$id) -ErrorAction SilentlyContinue;if(-not $vm){throw "STALE: vm moved"};$m=Get-VMMemory -VM $vm
[pscustomobject]@{id="$($vm.Id)";name=$vm.Name;node=$env:COMPUTERNAME;state="$($vm.State)";cpuCount=[int](Get-VMProcessor -VM $vm).Count;startupMB=[int]($m.Startup/1MB);dynamicMemory=[bool]$m.DynamicMemoryEnabled;minMB=[int]($m.Minimum/1MB);maxMB=[int]($m.Maximum/1MB);notes="$($vm.Notes)";autoStart="$($vm.AutomaticStartAction)";autoStop="$($vm.AutomaticStopAction)"}} -ArgumentList $a.id
$r | Select-Object id,name,node,state,cpuCount,startupMB,dynamicMemory,minMB,maxMB,notes,autoStart,autoStop` + jsonTail

const psSetVMSettings = psFindVM + `
if($f.offline){throw "CONFLICT: $($f.name) is offline in the cluster; start it first"}
Invoke-Command -ComputerName $f.node -ScriptBlock{param($id,$s)
$vm=Get-VM -Id ([guid]$id) -ErrorAction SilentlyContinue;if(-not $vm){throw "STALE: vm moved"}
$off=($vm.State -eq 'Off')
if($off){Set-VMProcessor -VM $vm -Count ([int]$s.cpuCount)}elseif([int](Get-VMProcessor -VM $vm).Count -ne [int]$s.cpuCount){throw "CONFLICT: changing the CPU count requires the VM to be off"}
if($s.dynamicMemory){
if($off){Set-VMMemory -VM $vm -DynamicMemoryEnabled $true -StartupBytes ([int64]$s.startupMB*1MB) -MinimumBytes ([int64]$s.minMB*1MB) -MaximumBytes ([int64]$s.maxMB*1MB)}
else{Set-VMMemory -VM $vm -DynamicMemoryEnabled $true -MinimumBytes ([int64]$s.minMB*1MB) -MaximumBytes ([int64]$s.maxMB*1MB)}}
else{if($off){Set-VMMemory -VM $vm -DynamicMemoryEnabled $false -StartupBytes ([int64]$s.startupMB*1MB)}else{Set-VMMemory -VM $vm -StartupBytes ([int64]$s.startupMB*1MB)}}
Set-VM -VM $vm -Notes $s.notes -AutomaticStartAction $s.autoStart -AutomaticStopAction $s.autoStop} -ArgumentList $a.id,$a.spec
return '{}'`

const psNetAdapters = `
$r=Invoke-Command -ComputerName $a.node -ScriptBlock{
$used=@(Get-VMSwitch | ForEach-Object {$_.NetAdapterInterfaceDescriptions});
Get-NetAdapter -Physical | ForEach-Object {[pscustomobject]@{name=$_.Name;description=$_.InterfaceDescription;status="$($_.Status)";speedMbps=[int64]($_.LinkSpeed -replace '[^0-9]','' -as [int64]);inUse=($used -contains $_.InterfaceDescription)}}}
$r | Select-Object name,description,status,speedMbps,inUse` + jsonTail

const psCreateVSwitch = psUpNodes + `
$s=$a.spec
$targets=@($s.node);if($s.allNodes){$targets=$nodes}
if(-not $targets.Count){throw "NOTFOUND: no node available"}
Invoke-Command -ComputerName $targets -ScriptBlock{param($s)
if(Get-VMSwitch -Name $s.name -ErrorAction SilentlyContinue){throw "CONFLICT: switch $($s.name) already exists on $env:COMPUTERNAME"}
if($s.type -eq 'External'){
$ad=@($s.adapters)
if($ad.Count -gt 1){New-VMSwitch -Name $s.name -NetAdapterName $ad -EnableEmbeddedTeaming $true -AllowManagementOS ([bool]$s.allowManagementOS) | Out-Null}
else{New-VMSwitch -Name $s.name -NetAdapterName $ad[0] -AllowManagementOS ([bool]$s.allowManagementOS) | Out-Null}}
else{New-VMSwitch -Name $s.name -SwitchType $s.type | Out-Null}} -ArgumentList $s
return '{}'`

const psDeleteVSwitch = `
Invoke-Command -ComputerName $a.node -ScriptBlock{param($n)
$inUse=@(Get-VM | Where-Object {$_.NetworkAdapters.SwitchName -contains $n})
if($inUse.Count){throw "CONFLICT: switch $n is in use by VM $($inUse[0].Name)"}
Remove-VMSwitch -Name $n -Force} -ArgumentList $a.name
return '{}'`

func validDiskID(id string) error {
	if id == "" || len(id) > 256 {
		return badRequest("invalid disk id")
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return badRequest("invalid disk id")
		}
	}
	return nil
}

const psLocateDisk = psUpNodes + `
if(-not $nodes.Count){throw "NOTFOUND: no node available"}
Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($id,$on)
$d=Get-PhysicalDisk | Where-Object {"$($_.UniqueId)" -eq $id} | Select-Object -First 1
if(-not $d){throw "NOTFOUND: physical disk $id"}
if($on){$d | Enable-PhysicalDiskIdentification}else{$d | Disable-PhysicalDiskIdentification}} -ArgumentList $a.id,[bool]$a.on
return '{}'`

func (p *PowerShell) LocateDisk(ctx context.Context, id string, on bool) error {
	if err := validDiskID(id); err != nil {
		return err
	}
	_, err := p.run(ctx, psLocateDisk, map[string]any{"id": id, "on": on})
	return err
}

const psNodeAction = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster}
if($a.action -eq 'pause'){
# -Wait can return before the drain really finishes, so start the drain and poll DrainStatus until it settles.
Suspend-ClusterNode -Name $a.node -Drain @cp | Out-Null
$end=(Get-Date).AddMinutes(9);$ds=''
do{Start-Sleep -Seconds 3;$n=Get-ClusterNode -Name $a.node @cp;$ds="$($n.DrainStatus)"}while($ds -ne 'Completed' -and $ds -ne 'Failed' -and (Get-Date) -lt $end)
if($ds -eq 'Failed'){throw "ドレインに失敗しました (DrainStatus=Failed): $($a.node)"}
if($ds -ne 'Completed'){throw "ドレインが時間内に完了しませんでした (DrainStatus=$ds): $($a.node)"}
}else{Resume-ClusterNode -Name $a.node -Failback Immediate @cp | Out-Null}
return '{}'`

const psMoveCSV = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster}
$v=Get-ClusterSharedVolume -Name $a.name @cp -ErrorAction SilentlyContinue
if(-not $v){throw "NOTFOUND: volume $($a.name)"}
$v | Move-ClusterSharedVolume -Node $a.node | Out-Null
return '{}'`

func validNodeAction(a string) error {
	if a != "pause" && a != "resume" {
		return badRequest("action must be pause or resume")
	}
	return nil
}

func validCSVName(n string) error {
	if n == "" || len(n) > 256 {
		return badRequest("invalid volume name")
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return badRequest("invalid volume name")
		}
	}
	return nil
}

func (p *PowerShell) NodeAction(ctx context.Context, node, action string) error {
	if !nodePattern.MatchString(node) {
		return badRequest("invalid node name")
	}
	if err := validNodeAction(action); err != nil {
		return err
	}
	_, err := p.run(ctx, psNodeAction, map[string]any{"node": node, "action": action})
	return err
}

func (p *PowerShell) MoveCSV(ctx context.Context, name, node string) error {
	if err := validCSVName(name); err != nil {
		return err
	}
	if !nodePattern.MatchString(node) {
		return badRequest("invalid node name")
	}
	_, err := p.run(ctx, psMoveCSV, map[string]any{"name": name, "node": node})
	return err
}

func (p *PowerShell) CreateVolume(ctx context.Context, v VolumeSpec) error {
	if err := v.Validate(); err != nil {
		return err
	}
	_, err := p.run(ctx, psCreateVolume, map[string]any{"spec": v})
	return err
}

func (p *PowerShell) HostSettings(ctx context.Context, node string) (HostSettings, error) {
	var h HostSettings
	if !nodePattern.MatchString(node) {
		return h, badRequest("invalid node")
	}
	b, err := p.run(ctx, psGetHost, map[string]string{"node": node})
	if err != nil {
		return h, err
	}
	err = json.Unmarshal(b, &h)
	return h, err
}

func (p *PowerShell) SetHostSettings(ctx context.Context, h HostSettings) error {
	if err := h.Validate(); err != nil {
		return err
	}
	_, err := p.run(ctx, psSetHost, map[string]any{"node": h.Node, "spec": h})
	return err
}

func (p *PowerShell) VMSettings(ctx context.Context, id string) (VMSettings, error) {
	var v VMSettings
	if !idPattern.MatchString(id) {
		return v, badRequest("invalid vm id")
	}
	b, err := p.runVM(ctx, psGetVMSettings, map[string]any{"id": id})
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(b, &v)
	return v, err
}

func (p *PowerShell) SetVMSettings(ctx context.Context, id string, v VMSettings) error {
	if !idPattern.MatchString(id) {
		return badRequest("invalid vm id")
	}
	if err := v.Validate(); err != nil {
		return err
	}
	_, err := p.runVM(ctx, psSetVMSettings, map[string]any{"id": id, "spec": v})
	return err
}

func (p *PowerShell) NetAdapters(ctx context.Context, node string) ([]NetAdapter, error) {
	if !nodePattern.MatchString(node) {
		return nil, badRequest("invalid node")
	}
	b, err := p.run(ctx, psNetAdapters, map[string]string{"node": node})
	if err != nil {
		return nil, err
	}
	return decodeList[NetAdapter](b)
}

func (p *PowerShell) CreateVSwitch(ctx context.Context, v VSwitchSpec) error {
	if err := v.Validate(); err != nil {
		return err
	}
	_, err := p.run(ctx, psCreateVSwitch, map[string]any{"spec": v})
	return err
}

func (p *PowerShell) DeleteVSwitch(ctx context.Context, node, name string) error {
	if !nodePattern.MatchString(node) || !idPattern.MatchString(name) {
		return badRequest("invalid node or switch name")
	}
	_, err := p.run(ctx, psDeleteVSwitch, map[string]string{"node": node, "name": name})
	return err
}
