package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// VMConfig is everything the settings dialog shows, grouped like Hyper-V Manager.
type VMConfig struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Node        string        `json:"node"`
	State       string        `json:"state"`
	Generation  int           `json:"generation"`
	Notes       string        `json:"notes"`
	Processor   CfgProcessor  `json:"processor"`
	Memory      CfgMemory     `json:"memory"`
	Firmware    CfgFirmware   `json:"firmware"`
	Security    CfgSecurity   `json:"security"`
	Management  CfgManagement `json:"management"`
	Integration []CfgService  `json:"integration"`
	Com         []CfgComPort  `json:"com"`
	SCSI        []int         `json:"scsi"` // SCSI controller numbers
	Drives      []CfgDrive    `json:"drives"`
	NICs        []CfgNIC      `json:"nics"`
}

type CfgProcessor struct {
	Count         int  `json:"count"`
	Reserve       int  `json:"reserve"`
	Limit         int  `json:"limit"`
	Weight        int  `json:"weight"`
	Compatibility bool `json:"compatibility"`
	Nested        bool `json:"nested"`
	NumaMax       int  `json:"numaMax"`
}

type CfgMemory struct {
	StartupMB int  `json:"startupMB"`
	Dynamic   bool `json:"dynamic"`
	MinMB     int  `json:"minMB"`
	MaxMB     int  `json:"maxMB"`
	Buffer    int  `json:"buffer"`
	Priority  int  `json:"priority"`
}

type CfgBootEntry struct {
	Index int    `json:"index"`
	Type  string `json:"type"`
	Label string `json:"label"`
}

type CfgFirmware struct {
	SecureBoot bool           `json:"secureBoot"`
	Template   string         `json:"template"`
	Boot       []CfgBootEntry `json:"boot"`      // generation 2
	BiosOrder  []string       `json:"biosOrder"` // generation 1
	NumLock    bool           `json:"numLock"`
}

type CfgSecurity struct {
	TPM     bool `json:"tpm"`
	Encrypt bool `json:"encrypt"`
}

type CfgManagement struct {
	AutoStart            string `json:"autoStart"`
	AutoStartDelay       int    `json:"autoStartDelay"`
	AutoStop             string `json:"autoStop"`
	CheckpointType       string `json:"checkpointType"`
	AutomaticCheckpoints bool   `json:"automaticCheckpoints"`
	CheckpointPath       string `json:"checkpointPath"`
	SmartPagingPath      string `json:"smartPagingPath"`
}

type CfgService struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type CfgComPort struct {
	Number int    `json:"number"`
	Path   string `json:"path"`
}

type CfgDrive struct {
	Kind           string  `json:"kind"` // disk / dvd
	ControllerType string  `json:"controllerType"`
	Number         int     `json:"number"`
	Location       int     `json:"location"`
	Path           string  `json:"path"`
	MinIOPS        int64   `json:"minIOPS"`
	MaxIOPS        int64   `json:"maxIOPS"`
	VhdType        string  `json:"vhdType"`
	Format         string  `json:"format"`
	SizeGB         float64 `json:"sizeGB"`
	FileGB         float64 `json:"fileGB"`
}

type CfgNIC struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Switch       string `json:"switch"`
	VLANID       int    `json:"vlanId"`
	SDN          bool   `json:"sdn"`
	MaxMbps      int64  `json:"maxMbps"`
	MinMbps      int64  `json:"minMbps"`
	MAC          string `json:"mac"`
	DynamicMAC   bool   `json:"dynamicMac"`
	VMQ          bool   `json:"vmq"`
	IPsec        bool   `json:"ipsec"`
	SRIOV        bool   `json:"sriov"`
	MACSpoofing  bool   `json:"macSpoofing"`
	DHCPGuard    bool   `json:"dhcpGuard"`
	RouterGuard  bool   `json:"routerGuard"`
	Mirroring    string `json:"mirroring"`
	Teaming      bool   `json:"teaming"`
	DeviceNaming bool   `json:"deviceNaming"`
	Protected    bool   `json:"protected"`
	IPs          string `json:"ips"`
}

// VMChange holds only what was edited; absent fields are left as they are.
type VMChange struct {
	Name        *string        `json:"name,omitempty"`
	Notes       *string        `json:"notes,omitempty"`
	Processor   map[string]any `json:"processor,omitempty"`
	Memory      map[string]any `json:"memory,omitempty"`
	Firmware    map[string]any `json:"firmware,omitempty"`
	Security    map[string]any `json:"security,omitempty"`
	Management  map[string]any `json:"management,omitempty"`
	Integration []CfgService   `json:"integration,omitempty"`
	Com         []CfgComPort   `json:"com,omitempty"`
	AddSCSI     int            `json:"addScsi,omitempty"`
	RemoveSCSI  []int          `json:"removeScsi,omitempty"`
	Drives      []DriveChange  `json:"drives,omitempty"`
	NICs        []NICChange    `json:"nics,omitempty"`
}

// DriveChange adds, removes or changes the drive at a controller position.
type DriveChange struct {
	Op             string  `json:"op"` // add / remove / set
	Kind           string  `json:"kind"`
	ControllerType string  `json:"controllerType"`
	Number         int     `json:"number"`
	Location       int     `json:"location"`
	Path           *string `json:"path,omitempty"` // "" ejects a DVD
	MinIOPS        *int64  `json:"minIOPS,omitempty"`
	MaxIOPS        *int64  `json:"maxIOPS,omitempty"`
}

// NICChange adds, removes or changes a network adapter.
type NICChange struct {
	Op  string         `json:"op"`
	ID  string         `json:"id,omitempty"`
	Set map[string]any `json:"set,omitempty"`
}

var macPattern = regexp.MustCompile(`^[0-9A-Fa-f]{2}([-:]?[0-9A-Fa-f]{2}){5}$`)

type fieldRule struct {
	kind     byte // b = bool, i = integer, s = one of values, t = text
	min, max int64
	values   []string
}

func flag() fieldRule                  { return fieldRule{kind: 'b'} }
func number(min, max int64) fieldRule  { return fieldRule{kind: 'i', min: min, max: max} }
func oneOf(values ...string) fieldRule { return fieldRule{kind: 's', values: values} }
func text(max int64) fieldRule         { return fieldRule{kind: 't', max: max} }

var cfgRules = map[string]map[string]fieldRule{
	"processor": {"count": number(1, 2048), "reserve": number(0, 100), "limit": number(0, 100), "weight": number(1, 10000), "compatibility": flag(), "nested": flag(), "numaMax": number(1, 2048)},
	"memory":    {"startupMB": number(32, 12582912), "dynamic": flag(), "minMB": number(32, 12582912), "maxMB": number(32, 12582912), "buffer": number(5, 2000), "priority": number(0, 100)},
	"firmware": {"secureBoot": flag(), "numLock": flag(), "template": oneOf("MicrosoftWindows", "MicrosoftUEFICertificateAuthority", "OpenSourceShieldedVM"),
		"order": {kind: 'o'}, "biosOrder": {kind: 'B'}},
	"security": {"tpm": flag(), "encrypt": flag()},
	"management": {"autoStart": oneOf("Nothing", "StartIfRunning", "Start"), "autoStartDelay": number(0, 999999999), "autoStop": oneOf("Save", "TurnOff", "ShutDown"),
		"checkpointType": oneOf("Disabled", "Production", "ProductionOnly", "Standard"), "automaticCheckpoints": flag(), "checkpointPath": text(260), "smartPagingPath": text(260)},
	"nic": {"switch": text(128), "vlanId": number(0, 4094), "maxMbps": number(0, 1000000), "minMbps": number(0, 1000000), "mac": text(17), "dynamicMac": flag(), "vmq": flag(), "ipsec": flag(), "sriov": flag(),
		"macSpoofing": flag(), "dhcpGuard": flag(), "routerGuard": flag(), "mirroring": oneOf("None", "Source", "Destination"), "teaming": flag(), "deviceNaming": flag(), "protected": flag()},
}

func checkFields(group string, m map[string]any) error {
	for k, v := range m {
		r, ok := cfgRules[group][k]
		if !ok {
			return badRequest("unknown setting %s.%s", group, k)
		}
		bad := badRequest("invalid value for %s.%s", group, k)
		switch r.kind {
		case 'b':
			if _, ok := v.(bool); !ok {
				return bad
			}
		case 'i':
			n, ok := v.(float64)
			if !ok || n != float64(int64(n)) || int64(n) < r.min || int64(n) > r.max {
				return bad
			}
		case 's', 't':
			s, ok := v.(string)
			if !ok || strings.ContainsAny(s, "\r\n\x00") || (r.kind == 't' && int64(len(s)) > r.max) {
				return bad
			}
			if r.kind == 's' {
				found := false
				for _, x := range r.values {
					found = found || x == s
				}
				if !found {
					return bad
				}
			}
		case 'o', 'B':
			l, ok := v.([]any)
			if !ok || len(l) == 0 || len(l) > 64 {
				return bad
			}
			for _, e := range l {
				if n, ok := e.(float64); r.kind == 'o' && (!ok || n < 0 || n != float64(int(n))) {
					return bad
				}
				if s, ok := e.(string); r.kind == 'B' && (!ok || (s != "CD" && s != "IDE" && s != "LegacyNetworkAdapter" && s != "Floppy")) {
					return bad
				}
			}
		}
	}
	return nil
}

func (c VMChange) Validate() error {
	if c.Name != nil && !validImageName(*c.Name) {
		return badRequest("invalid VM name (letters, digits, space . _ -)")
	}
	if c.Notes != nil && len(*c.Notes) > 2048 {
		return badRequest("notes too long")
	}
	for g, m := range map[string]map[string]any{"processor": c.Processor, "memory": c.Memory, "firmware": c.Firmware, "security": c.Security, "management": c.Management} {
		if err := checkFields(g, m); err != nil {
			return err
		}
	}
	for _, k := range []string{"checkpointPath", "smartPagingPath"} {
		if p, ok := c.Management[k].(string); ok {
			if p == "" || CheckClusterPath(p) != nil {
				return badRequest("%s must be a folder in a volume under %s", k, BrowseRoot)
			}
		}
	}
	for _, p := range c.Com {
		if p.Number != 1 && p.Number != 2 || p.Path != "" && (!strings.HasPrefix(p.Path, `\\.\pipe\`) || len(p.Path) > 256 || strings.ContainsAny(p.Path, "\r\n\x00")) {
			return badRequest(`a COM port takes a named pipe (\\.\pipe\name)`)
		}
	}
	if c.AddSCSI < 0 || c.AddSCSI > 4 {
		return badRequest("at most 4 SCSI controllers")
	}
	for _, d := range c.Drives {
		if d.Op != "add" && d.Op != "remove" && d.Op != "set" || d.Kind != "disk" && d.Kind != "dvd" || d.ControllerType != "SCSI" && d.ControllerType != "IDE" ||
			d.Number < 0 || d.Number > 3 || d.Location < 0 || d.Location > 63 {
			return badRequest("invalid drive change")
		}
		if d.Path != nil && *d.Path != "" {
			if d.Kind == "disk" {
				if err := checkExistingDisk(*d.Path); err != nil {
					return err
				}
			} else if n, err := NormalizeBrowsePath(*d.Path); err != nil || n != *d.Path || !strings.HasSuffix(strings.ToLower(n), ".iso") {
				return badRequest("the DVD takes an .iso file under %s", BrowseRoot)
			}
		}
		if d.Op == "add" && d.Kind == "disk" && (d.Path == nil || *d.Path == "") {
			return badRequest("choose a virtual hard disk file")
		}
		for _, v := range []*int64{d.MinIOPS, d.MaxIOPS} {
			if v != nil && (*v < 0 || *v > 1000000000) {
				return badRequest("invalid IOPS")
			}
		}
	}
	for _, n := range c.NICs {
		if n.Op != "add" && n.Op != "remove" && n.Op != "set" || n.Op != "add" && n.ID == "" {
			return badRequest("invalid network adapter change")
		}
		if err := checkFields("nic", n.Set); err != nil {
			return err
		}
		if m, ok := n.Set["mac"].(string); ok && !macPattern.MatchString(m) {
			return badRequest("MAC address must be 12 hex digits")
		}
	}
	return nil
}

const psGetVMConfig = psFindVM + `
if($f.offline){throw "CONFLICT: $($f.name) is offline in the cluster; start it first"}
$r=Invoke-Command -ComputerName $f.node -ScriptBlock{param($id)
$ErrorActionPreference='Stop'
$vm=Get-VM -Id ([guid]$id) -ErrorAction SilentlyContinue;if(-not $vm){throw "STALE: vm moved"}
$gen=[int]$vm.Generation;$p=Get-VMProcessor -VM $vm;$m=Get-VMMemory -VM $vm
$drives=@(Get-VMHardDiskDrive -VM $vm | ForEach-Object {$d=$_;$v=$null;if($d.Path){try{$v=Get-VHD -Path $d.Path -ErrorAction Stop}catch{}}
[pscustomobject]@{kind='disk';controllerType="$($d.ControllerType)";number=[int]$d.ControllerNumber;location=[int]$d.ControllerLocation;path="$($d.Path)";minIOPS=[int64]$d.MinimumIOPS;maxIOPS=[int64]$d.MaximumIOPS;vhdType="$($v.VhdType)";format="$($v.VhdFormat)";sizeGB=[math]::Round($v.Size/1GB,1);fileGB=[math]::Round($v.FileSize/1GB,1)}})
$drives+=@(Get-VMDvdDrive -VM $vm | ForEach-Object {[pscustomobject]@{kind='dvd';controllerType="$($_.ControllerType)";number=[int]$_.ControllerNumber;location=[int]$_.ControllerLocation;path="$($_.Path)"}})
$nics=@(Get-VMNetworkAdapter -VM $vm | ForEach-Object {$n=$_;$vl=Get-VMNetworkAdapterVlan -VMNetworkAdapter $n;$iso=Get-VMNetworkAdapterIsolation -VMNetworkAdapter $n;$bw=$n.BandwidthSetting
$vid=0;if("$($vl.OperationMode)" -eq 'Access'){$vid=[int]$vl.AccessVlanId}
[pscustomobject]@{id="$($n.Id)";name=$n.Name;switch="$($n.SwitchName)";vlanId=$vid;sdn=("$($iso.IsolationMode)" -ne 'None');maxMbps=[int64]($bw.MaximumBandwidth/1000000);minMbps=[int64]($bw.MinimumBandwidthAbsolute/1000000);mac="$($n.MacAddress)";dynamicMac=[bool]$n.DynamicMacAddressEnabled
vmq=($n.VmqWeight -gt 0);ipsec=($n.IPsecOffloadMaxSA -gt 0);sriov=($n.IovWeight -gt 0);macSpoofing=("$($n.MacAddressSpoofing)" -eq 'On');dhcpGuard=("$($n.DhcpGuard)" -eq 'On');routerGuard=("$($n.RouterGuard)" -eq 'On');mirroring="$($n.PortMirroringMode)";teaming=("$($n.AllowTeaming)" -eq 'On');deviceNaming=("$($n.DeviceNaming)" -eq 'On');protected=[bool]$n.ClusterMonitored;ips=(@($n.IPAddresses) -join ', ')}})
$fw=@{secureBoot=$false;template='';boot=@();biosOrder=@();numLock=$false};$sec=@{tpm=$false;encrypt=$false};$com=@(Get-VMComPort -VM $vm | ForEach-Object {[pscustomobject]@{number=[int]($_.Name -replace '\D','');path="$($_.Path)"}})
if($gen -eq 2){
$x=Get-VMFirmware -VM $vm;$i=0
$fw.secureBoot=("$($x.SecureBoot)" -eq 'On');$fw.template="$($x.SecureBootTemplate)"
$fw.boot=@($x.BootOrder | ForEach-Object {$dv=$_.Device
$label="$($_.Description)";if(-not $label){$label="$($_.FirmwarePath)"}
if($_.BootType -eq 'Network'){$label="$($dv.Name) ($(if($dv.SwitchName){$dv.SwitchName}else{'未接続'}))"}
elseif($_.BootType -eq 'Drive'){$label="$($dv.ControllerType) $($dv.ControllerNumber):$($dv.ControllerLocation) $(if($dv.Path){Split-Path $dv.Path -Leaf})"}
[pscustomobject]@{index=$i;type="$($_.BootType)";label=$label};$i++})
$s=Get-VMSecurity -VM $vm;$sec.tpm=[bool]$s.TpmEnabled;$sec.encrypt=[bool]$s.EncryptStateAndVmMigrationTraffic
}else{$b=Get-VMBios -VM $vm;$fw.biosOrder=@($b.StartupOrder | ForEach-Object {"$_"});$fw.numLock=[bool]$b.NumLockEnabled}
[pscustomobject]@{id="$($vm.Id)";name=$vm.Name;node=$env:COMPUTERNAME;state="$($vm.State)";generation=$gen;notes="$($vm.Notes)"
processor=@{count=[int]$p.Count;reserve=[int]$p.Reserve;limit=[int]$p.Maximum;weight=[int]$p.RelativeWeight;compatibility=[bool]$p.CompatibilityForMigrationEnabled;nested=[bool]$p.ExposeVirtualizationExtensions;numaMax=[int]$p.MaximumCountPerNumaNode}
memory=@{startupMB=[int64]($m.Startup/1MB);dynamic=[bool]$m.DynamicMemoryEnabled;minMB=[int64]($m.Minimum/1MB);maxMB=[int64]($m.Maximum/1MB);buffer=[int]$m.Buffer;priority=[int]$m.Priority}
firmware=$fw;security=$sec
management=@{autoStart="$($vm.AutomaticStartAction)";autoStartDelay=[int]$vm.AutomaticStartDelay;autoStop="$($vm.AutomaticStopAction)";checkpointType="$($vm.CheckpointType)";automaticCheckpoints=[bool]$vm.AutomaticCheckpointsEnabled;checkpointPath="$($vm.SnapshotFileLocation)";smartPagingPath="$($vm.SmartPagingFilePath)"}
integration=@(Get-VMIntegrationService -VM $vm | ForEach-Object {[pscustomobject]@{id=("$($_.Id)" -split '\\')[-1];name=$_.Name;enabled=[bool]$_.Enabled}})
com=$com;scsi=@(Get-VMScsiController -VM $vm | ForEach-Object {[int]$_.ControllerNumber});drives=@($drives);nics=@($nics)} | ConvertTo-Json -Depth 6 -Compress} -ArgumentList $a.id
"$r"`

// psSetVMConfig applies only what the change holds. A failure names the step; earlier steps stay.
const psSetVMConfig = psFindVM + `
if($f.offline){throw "CONFLICT: $($f.name) is offline in the cluster; start it first"}
Invoke-Command -ComputerName $f.node -ScriptBlock{param($id,$json)
$ErrorActionPreference='Stop'
$c=$json | ConvertFrom-Json
$vm=Get-VM -Id ([guid]$id) -ErrorAction SilentlyContinue;if(-not $vm){throw "STALE: vm moved"}
function Has($o,$n){$null -ne $o -and $null -ne $o.PSObject.Properties[$n]}
function OnOff($v){if($v){'On'}else{'Off'}}
# On a clustered VM a device change can succeed and then report that the cluster configuration
# update failed. The change is in place and the configuration is refreshed at the end.
function Invoke-Change($action){try{& $action}catch{if($_.Exception.Message -notmatch 'Update-ClusterVirtualMachineConfiguration'){throw}}}
# a port of an SDN (VFP) switch without a profile is blocked
function Set-PortProfile($nic,$sw){
if(-not $sw -or -not @(Get-VMSwitchExtension -VMSwitchName $sw | Where-Object {$_.Name -like '*VFP*' -and $_.Enabled}).Count){return}
$fid='9940cd46-8b06-43bb-b9d5-93d50381fd56'
if(Get-VMSwitchExtensionPortFeature -VMNetworkAdapter $nic -FeatureId $fid -ErrorAction SilentlyContinue){return}
$pf=Get-VMSystemSwitchExtensionPortFeature -FeatureId $fid
$pf.SettingData.ProfileId="{$([guid]::Empty)}";$pf.SettingData.NetCfgInstanceId='{56785678-a0e5-4a26-bc9b-c0cba27311a3}'
$pf.SettingData.CdnLabelString='hvcm';$pf.SettingData.CdnLabelId=1111;$pf.SettingData.ProfileName='hvcm';$pf.SettingData.VendorId='{1FA41B39-B444-4E43-B35A-E1F7985FD548}';$pf.SettingData.VendorName='NetworkController';$pf.SettingData.ProfileData=2
Add-VMSwitchExtensionPortFeature -VMNetworkAdapter $nic -VMSwitchExtensionFeature $pf}
# Set-VMNetworkAdapter -DynamicMacAddress fails once an address was set ("Invalid MAC address"),
# so the flag is cleared the way Hyper-V Manager does it.
function Set-DynamicMac($nic){
$ns='root\virtualization\v2'
$sd=Get-WmiObject -Namespace $ns -Class Msvm_SyntheticEthernetPortSettingData -Filter "InstanceID like '%$($nic.VMId)%$(($nic.Id -split '\\')[-1])%'" | Select-Object -First 1
$sd.StaticMacAddress=$false;$sd.Address=''
$r=(Get-WmiObject -Namespace $ns -Class Msvm_VirtualSystemManagementService).ModifyResourceSettings(@($sd.GetText(1)))
if($r.ReturnValue -eq 4096){$job=[wmi]$r.Job;while($job.JobState -in 3,4){Start-Sleep -Milliseconds 300;$job=[wmi]$r.Job};if($job.JobState -ne 7){throw $job.ErrorDescription}}
elseif($r.ReturnValue -ne 0){throw "could not switch to a dynamic MAC address (error $($r.ReturnValue))"}}
function Set-Nic($nic,$s){
$p=@{}
if(Has $s 'maxMbps'){$p.MaximumBandwidth=[int64]$s.maxMbps*1000000}
if(Has $s 'minMbps'){$p.MinimumBandwidthAbsolute=[int64]$s.minMbps*1000000}
if(Has $s 'vmq'){$p.VmqWeight=$(if($s.vmq){100}else{0})}
if(Has $s 'ipsec'){$p.IPsecOffloadMaximumSecurityAssociation=$(if($s.ipsec){512}else{0})}
if(Has $s 'sriov'){$p.IovWeight=$(if($s.sriov){100}else{0})}
if(Has $s 'macSpoofing'){$p.MacAddressSpoofing=OnOff $s.macSpoofing}
if(Has $s 'dhcpGuard'){$p.DhcpGuard=OnOff $s.dhcpGuard}
if(Has $s 'routerGuard'){$p.RouterGuard=OnOff $s.routerGuard}
if(Has $s 'mirroring'){$p.PortMirroring=$s.mirroring}
if(Has $s 'teaming'){$p.AllowTeaming=OnOff $s.teaming}
if(Has $s 'deviceNaming'){$p.DeviceNaming=OnOff $s.deviceNaming}
if(Has $s 'protected'){$p.NotMonitoredInCluster=(-not $s.protected)}
if((Has $s 'mac') -and -not ((Has $s 'dynamicMac') -and $s.dynamicMac)){$p.StaticMacAddress=$s.mac}

if($p.Count){Set-VMNetworkAdapter -VMNetworkAdapter $nic @p}
if((Has $s 'dynamicMac') -and $s.dynamicMac -and -not $nic.DynamicMacAddressEnabled){Set-DynamicMac $nic}
if(Has $s 'switch'){if($s.switch){Connect-VMNetworkAdapter -VMNetworkAdapter $nic -SwitchName $s.switch;Set-PortProfile $nic $s.switch}else{Disconnect-VMNetworkAdapter -VMNetworkAdapter $nic}}
if(Has $s 'vlanId'){if($s.vlanId -gt 0){Set-VMNetworkAdapterVlan -VMNetworkAdapter $nic -Access -VlanId $s.vlanId}else{Set-VMNetworkAdapterVlan -VMNetworkAdapter $nic -Untagged}}}
$step='';$done=@()
try{
if(Has $c 'processor'){$step='プロセッサ';$x=$c.processor;$p=@{}
foreach($k in @{count='Count';reserve='Reserve';limit='Maximum';weight='RelativeWeight';compatibility='CompatibilityForMigrationEnabled';nested='ExposeVirtualizationExtensions';numaMax='MaximumCountPerNumaNode'}.GetEnumerator()){if(Has $x $k.Key){$p[$k.Value]=$x.($k.Key)}}
Set-VMProcessor -VM $vm @p;$done+=$step}
if(Has $c 'memory'){$step='メモリ';$x=$c.memory;$p=@{}
if(Has $x 'dynamic'){$p.DynamicMemoryEnabled=[bool]$x.dynamic}
foreach($k in @{startupMB='StartupBytes';minMB='MinimumBytes';maxMB='MaximumBytes'}.GetEnumerator()){if(Has $x $k.Key){$p[$k.Value]=[int64]$x.($k.Key)*1MB}}
if(Has $x 'buffer'){$p.Buffer=[int]$x.buffer}
if(Has $x 'priority'){$p.Priority=[int]$x.priority}
Set-VMMemory -VM $vm @p;$done+=$step}
if(Has $c 'firmware'){$step='ファームウェア';$x=$c.firmware
if($vm.Generation -eq 2){
if((Has $x 'secureBoot') -or (Has $x 'template')){$p=@{}
if(Has $x 'secureBoot'){$p.EnableSecureBoot=OnOff $x.secureBoot}
if(Has $x 'template'){$p.SecureBootTemplate=$x.template}
Set-VMFirmware -VM $vm @p}
if(Has $x 'order'){$cur=@((Get-VMFirmware -VM $vm).BootOrder);if(@($x.order).Count -ne $cur.Count){throw "the boot entries changed; reload the settings"}
Set-VMFirmware -VM $vm -BootOrder @($x.order | ForEach-Object {$cur[[int]$_]})}}
else{$p=@{}
if(Has $x 'biosOrder'){$p.StartupOrder=@($x.biosOrder)}
if(Has $x 'numLock'){if($x.numLock){$p.EnableNumLock=$true}else{$p.DisableNumLock=$true}}
if($p.Count){Set-VMBios -VM $vm @p}}
$done+=$step}
if(Has $c 'security'){$step='セキュリティ';$x=$c.security
if(Has $x 'tpm'){if($x.tpm){if(-not (Get-VMKeyProtector -VM $vm) -or (Get-VMKeyProtector -VM $vm).Length -le 4){Set-VMKeyProtector -VM $vm -NewLocalKeyProtector};Enable-VMTPM -VM $vm}else{Disable-VMTPM -VM $vm}}
if(Has $x 'encrypt'){Set-VMSecurity -VM $vm -EncryptStateAndVmMigrationTraffic ([bool]$x.encrypt)}
$done+=$step}
if((Has $c 'management') -or (Has $c 'notes')){$step='管理';$x=$c.management;$p=@{}
if(Has $c 'notes'){$p.Notes=$c.notes}
foreach($k in @{autoStart='AutomaticStartAction';autoStartDelay='AutomaticStartDelay';autoStop='AutomaticStopAction';checkpointType='CheckpointType';automaticCheckpoints='AutomaticCheckpointsEnabled';checkpointPath='SnapshotFileLocation';smartPagingPath='SmartPagingFilePath'}.GetEnumerator()){if(Has $x $k.Key){$p[$k.Value]=$x.($k.Key)}}
Set-VM -VM $vm @p;$done+=$step}
if(Has $c 'integration'){$step='統合サービス';$all=@(Get-VMIntegrationService -VM $vm)
foreach($i in $c.integration){$o=$all | Where-Object {("$($_.Id)" -split '\\')[-1] -eq $i.id};if($o){if($i.enabled){$o | Enable-VMIntegrationService}else{$o | Disable-VMIntegrationService}}};$done+=$step}
if(Has $c 'com'){$step='COM ポート';foreach($i in $c.com){Set-VMComPort -VM $vm -Number $i.number -Path $(if($i.path){$i.path}else{$null})};$done+=$step}
if(Has $c 'addScsi'){$step='SCSI コントローラーの追加';foreach($i in 1..([int]$c.addScsi)){Invoke-Change {Add-VMScsiController -VM $vm}};$done+=$step}
if(Has $c 'drives'){$all=@($c.drives)
foreach($d in @($all | Where-Object {$_.op -eq 'remove'})+@($all | Where-Object {$_.op -eq 'set'})+@($all | Where-Object {$_.op -eq 'add'})){
$step="$(if($d.kind -eq 'dvd'){'DVD ドライブ'}else{'ハード ドライブ'}) $($d.controllerType) $($d.number):$($d.location)"
$at=@{ControllerType=$d.controllerType;ControllerNumber=[int]$d.number;ControllerLocation=[int]$d.location}
$q=@{};if(Has $d 'minIOPS'){$q.MinimumIOPS=[int64]$d.minIOPS};if(Has $d 'maxIOPS'){$q.MaximumIOPS=[int64]$d.maxIOPS}
if($d.kind -eq 'dvd'){
$cd=@{ControllerNumber=[int]$d.number;ControllerLocation=[int]$d.location}
Invoke-Change {if($d.op -eq 'remove'){Get-VMDvdDrive -VM $vm @cd | Remove-VMDvdDrive}
elseif($d.op -eq 'add'){if($d.path){Add-VMDvdDrive -VM $vm -ControllerNumber $d.number -ControllerLocation $d.location -Path $d.path}else{Add-VMDvdDrive -VM $vm -ControllerNumber $d.number -ControllerLocation $d.location}}
else{Get-VMDvdDrive -VM $vm @cd | Set-VMDvdDrive -Path $(if($d.path){$d.path}else{$null})}}}
else{
Invoke-Change {if($d.op -eq 'remove'){Get-VMHardDiskDrive -VM $vm @at | Remove-VMHardDiskDrive}
elseif($d.op -eq 'add'){Add-VMHardDiskDrive -VM $vm @at -Path $d.path @q}
else{if(Has $d 'path'){$q.Path=$d.path};Get-VMHardDiskDrive -VM $vm @at | Set-VMHardDiskDrive @q}}}
$done+=$step}}
if(Has $c 'removeScsi'){$step='SCSI コントローラーの削除';foreach($i in @($c.removeScsi | Sort-Object -Descending)){Invoke-Change {Get-VMScsiController -VM $vm -ControllerNumber $i | Remove-VMScsiController}};$done+=$step}
if(Has $c 'nics'){
foreach($n in @($c.nics)){$step="ネットワーク アダプター ($($n.op))"
if($n.op -eq 'add'){$before=@(Get-VMNetworkAdapter -VM $vm | ForEach-Object {"$($_.Id)"})
Invoke-Change {Add-VMNetworkAdapter -VM $vm}
$nic=Get-VMNetworkAdapter -VM $vm | Where-Object {$before -notcontains "$($_.Id)"} | Select-Object -First 1
if(Has $n 'set'){Invoke-Change {Set-Nic $nic $n.set}}}
else{$nic=Get-VMNetworkAdapter -VM $vm | Where-Object {"$($_.Id)" -eq $n.id};if(-not $nic){throw "the adapter is gone; reload the settings"}
Invoke-Change {if($n.op -eq 'remove'){Remove-VMNetworkAdapter -VMNetworkAdapter $nic}else{Set-Nic $nic $n.set}}}
$done+=$step}}
if(Has $c 'name'){$step='名前';$old=$vm.Name;Rename-VM -VM $vm -NewName $c.name
$g=Get-ClusterGroup -Name $old -ErrorAction SilentlyContinue
if($g){@($g | Get-ClusterResource) | ForEach-Object {if($_.Name.Contains($old)){$_.Name=$_.Name.Replace($old,$c.name)}};$g.Name=$c.name};$done+=$step}
}catch{$msg=$_.Exception.Message
throw "CONFLICT: 「$step」を適用できませんでした: $msg$(if($done.Count){" (適用済み: $(($done | Select-Object -Unique) -join ', '))"})"}
finally{if($done.Count){try{Get-ClusterGroup -Name (Get-VM -Id ([guid]$id)).Name | Update-ClusterVirtualMachineConfiguration -ErrorAction Stop | Out-Null}catch{}}}
} -ArgumentList $a.id,$a.json
'{}'`

// VMConfig reads every setting of one VM.
func (p *PowerShell) VMConfig(ctx context.Context, id string) (VMConfig, error) {
	var v VMConfig
	if !idPattern.MatchString(id) {
		return v, badRequest("invalid vm id")
	}
	b, err := p.runVM(ctx, psGetVMConfig, map[string]any{"id": id})
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &v); err != nil {
		return v, fmt.Errorf("decode vm config: %w", err)
	}
	return v, nil
}

// ChangeVM applies the edited settings.
func (p *PowerShell) ChangeVM(ctx context.Context, id string, c VMChange) error {
	if !idPattern.MatchString(id) {
		return badRequest("invalid vm id")
	}
	if err := c.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	_, err = p.runVM(ctx, psSetVMConfig, map[string]any{"id": id, "json": string(b)})
	return err
}
