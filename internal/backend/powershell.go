package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Executor runs a PowerShell script. Arguments are delivered as JSON through the
// HVCM_ARGS environment variable (never interpolated into the script text), and the
// script must emit JSON on stdout.
type Executor interface {
	Run(ctx context.Context, script string, args any) ([]byte, error)
}

// LocalExecutor runs scripts with the local powershell binary (on a cluster node or management host).
type LocalExecutor struct {
	Binary string
	Env    []string // extra KEY=VALUE environment entries for the child process
}

func (e LocalExecutor) Run(ctx context.Context, script string, args any) ([]byte, error) {
	bin := e.Binary
	if bin == "" {
		bin = "powershell.exe"
	}
	ab, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	pre := "$ErrorActionPreference='Stop';[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false;$OutputEncoding=[Console]::OutputEncoding;$a=$env:HVCM_ARGS|ConvertFrom-Json;"
	cmd := exec.CommandContext(ctx, bin, "-NoProfile", "-NonInteractive", "-Command", pre+script)
	cmd.Env = append(append(os.Environ(), e.Env...), "HVCM_ARGS="+string(ab))
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("powershell: %w: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// RemoteExecutor runs scripts on a management/jump host (e.g. the domain controller that
// has the FailoverClusters, Hyper-V and NetworkController modules) via Invoke-Command, so
// hvcm itself can run on any workstation. Kerberos/current identity is used unless User
// and PasswordEnv are set.
type RemoteExecutor struct {
	Host        string
	User        string
	PasswordEnv string // name of the env var holding the password
	Password    string // in-memory password (takes precedence over the env var)
	Local       LocalExecutor
}

func (e RemoteExecutor) Run(ctx context.Context, script string, args any) ([]byte, error) {
	if !nodePattern.MatchString(e.Host) {
		return nil, fmt.Errorf("invalid remote host %q", e.Host)
	}
	cred := ""
	if e.User != "" {
		if !userPattern.MatchString(e.User) {
			return nil, fmt.Errorf("invalid remote user")
		}
		cred = fmt.Sprintf(" -Credential (New-Object pscredential($env:HVCM_REMOTE_USER,(ConvertTo-SecureString $env:%s -AsPlainText -Force)))", e.passwordVar())
	}
	// The jump host reaches the cluster nodes with a second hop, which Kerberos does not delegate;
	// hand the explicit credential to the nested Invoke-Command calls instead.
	argList, pre := " -ArgumentList $env:HVCM_ARGS", ""
	if e.User != "" {
		argList = fmt.Sprintf(" -ArgumentList $env:HVCM_ARGS,$env:HVCM_REMOTE_USER,$env:%s", e.passwordVar())
		pre = "$PSDefaultParameterValues['Invoke-Command:Credential']=(New-Object pscredential($u,(ConvertTo-SecureString $pw -AsPlainText -Force)));"
	}
	params := "param($j)"
	if e.User != "" {
		params = "param($j,$u,$pw)"
	}
	wrapped := "Invoke-Command -ComputerName '" + e.Host + "'" + cred + argList +
		" -ScriptBlock{" + params + ";$ErrorActionPreference='Stop';" + pre + "$a=$j|ConvertFrom-Json;" + script + "}"
	local := e.Local
	if e.User != "" {
		local.Env = append(append([]string{}, local.Env...), "HVCM_REMOTE_USER="+e.User)
	}
	if e.Password != "" {
		local.Env = append(append([]string{}, local.Env...), e.passwordVar()+"="+e.Password)
	}
	return local.Run(ctx, wrapped, args)
}

func (e RemoteExecutor) passwordVar() string {
	if e.PasswordEnv != "" && regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(e.PasswordEnv) {
		return e.PasswordEnv
	}
	return "HVCM_REMOTE_PASSWORD"
}

// PowerShell implements Backend using Failover Cluster / Hyper-V / NetworkController cmdlets.
type PowerShell struct {
	Exec      Executor
	NCURI     string // e.g. https://nc.contoso.local
	SDN       bool   // SDN (Network Controller) features enabled
	DNS       bool   // read DNS information
	DNSServer string // DNS server queried when DNS is on
	Cluster   string // optional failover cluster name; empty = local cluster

	mu                                     sync.RWMutex
	remoteHost, remoteUser, remotePassword string
	ncUser, ncPassword                     string
	configured                             bool
}

func (p *PowerShell) Configured() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.configured
}

func (p *PowerShell) SetConfigured(v bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.configured = v
}

// snapshot returns a consistent view of the mutable connection settings.
func (p *PowerShell) snapshot() (ex Executor, nc, cluster string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	nc = ""
	if p.SDN {
		nc = p.NCURI
	}
	return p.Exec, nc, p.Cluster
}

func (p *PowerShell) Config() Config {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return Config{Backend: "powershell", Cluster: p.Cluster, RemoteHost: p.remoteHost,
		RemoteUser: p.remoteUser, NCURI: p.NCURI, NCUser: p.ncUser, SDN: p.SDN, DNS: p.DNS, DNSServer: p.DNSServer}
}

func (p *PowerShell) HasNCPassword() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.ncPassword != ""
}

func (p *PowerShell) HasPassword() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.remotePassword != "" || os.Getenv("HVCM_REMOTE_PASSWORD") != ""
}

// SetConfig replaces the connection settings. An empty password keeps the current one.
func (p *PowerShell) SetConfig(c Config, password string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if password != "" {
		p.remotePassword = password
	} else if !strings.EqualFold(c.RemoteHost, p.remoteHost) || !strings.EqualFold(c.RemoteUser, p.remoteUser) {
		// never reuse a stored password against a different host or user
		p.remotePassword = ""
	}
	if c.NCPassword != "" {
		p.ncPassword = c.NCPassword
	} else if c.NCUser == "" || !strings.EqualFold(c.NCUser, p.ncUser) || !strings.EqualFold(c.NCURI, p.NCURI) {
		// never reuse a stored password against a different user or endpoint
		p.ncPassword = ""
	}
	p.ncUser = c.NCUser
	p.Cluster, p.NCURI, p.remoteHost, p.remoteUser = c.Cluster, c.NCURI, c.RemoteHost, c.RemoteUser
	p.SDN = c.SDN
	p.DNS, p.DNSServer = c.DNS, c.DNSServer
	if c.RemoteHost == "" {
		p.Exec = LocalExecutor{}
	} else {
		p.Exec = RemoteExecutor{Host: c.RemoteHost, User: c.RemoteUser, Password: p.remotePassword}
	}
	p.configured = true
	return nil
}

// withCluster adds the cluster name to string-map arguments.
func (p *PowerShell) withCluster(args any) any {
	_, _, cluster := p.snapshot()
	switch v := args.(type) {
	case nil:
		return map[string]string{"cluster": cluster}
	case map[string]string:
		m := map[string]string{"cluster": cluster}
		for k, s := range v {
			m[k] = s
		}
		return m
	case map[string]any:
		m := map[string]any{"cluster": cluster}
		for k, s := range v {
			m[k] = s
		}
		return m
	}
	return args
}

func (p *PowerShell) ncURI() string {
	_, nc, _ := p.snapshot()
	return nc
}

var errSDNOff = badRequest("SDN is disabled: enable SDN and set the Network Controller URI in the connection settings")

const jsonTail = " | ConvertTo-Json -Depth 10 -Compress"

const psUpNodes = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster};$nodes=@(Get-ClusterNode @cp | Where-Object {$_.State -eq 'Up'} | ForEach-Object {$_.Name});`

// psClusterVMs lists the VM roles registered in the failover cluster; Hyper-V results are filtered by these names.
const psClusterVMs = psUpNodes + `$cg=@(Get-ClusterGroup @cp | Where-Object {$_.GroupType -eq 'VirtualMachine'});$cvm=@($cg | ForEach-Object {$_.Name});`

const psNodes = psUpNodes + `$cn=@(Get-ClusterNode @cp);
$m=@{};if($nodes.Count){Invoke-Command -ComputerName $nodes -ScriptBlock{
$os=Get-CimInstance Win32_OperatingSystem;
[pscustomobject]@{n=$env:COMPUTERNAME;cpu=[double](Get-CimInstance Win32_Processor|Measure-Object LoadPercentage -Average).Average;t=$os.TotalVisibleMemorySize/1MB;f=$os.FreePhysicalMemory/1MB;cfg=$(try{$h=Get-VMHost -ErrorAction Stop;` + psHostObject + `}catch{$null})}
} | ForEach-Object {$m[$_.n]=$_}}
$cn | ForEach-Object {$x=$m[$_.Name];[pscustomobject]@{name=$_.Name;state="$($_.State)";drainStatus="$($_.DrainStatus)";cpuPercent=[double]$x.cpu;memTotalGB=[math]::Round([double]$x.t,1);memUsedGB=[math]::Round([double]($x.t-$x.f),1);cfg=$x.cfg}}` + jsonTail

const psVMs = psClusterVMs + `
$out=@();if($nodes.Count -and $cvm.Count){$out+=@(Invoke-Command -ComputerName $nodes -ScriptBlock{
Get-VM | Where-Object {($using:cvm) -contains $_.Name} | ForEach-Object {[pscustomobject]@{id="$($_.Id)";name=$_.Name;node=$env:COMPUTERNAME;state="$($_.State)";cpuCount=$_.ProcessorCount;memoryMB=[int64]($_.MemoryStartup/1MB);cfg=$(try{$m=Get-VMMemory -VM $_ -ErrorAction Stop;[pscustomobject]@{startupMB=[int]($m.Startup/1MB);dynamicMemory=[bool]$m.DynamicMemoryEnabled;minMB=[int]($m.Minimum/1MB);maxMB=[int]($m.Maximum/1MB);notes="$($_.Notes)";autoStart="$($_.AutomaticStartAction)";autoStop="$($_.AutomaticStopAction)"}}catch{$null})}}
} | Select-Object id,name,node,state,cpuCount,memoryMB,cfg)}
$seen=@($out | ForEach-Object {$_.name})
foreach($g in $cg){if($seen -notcontains $g.Name){$out+=[pscustomobject]@{id="cg-"+(([Text.Encoding]::UTF8.GetBytes($g.Name) | ForEach-Object {$_.ToString('x2')}) -join '');name=$g.Name;node="$($g.OwnerNode)";state=$(if("$($g.State)" -eq 'Offline'){'Off'}else{"$($g.State)"});cpuCount=0;memoryMB=0}}}
$out` + jsonTail

const psCSVs = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster};Get-ClusterSharedVolume @cp | ForEach-Object {$p=$_.SharedVolumeInfo[0];[pscustomobject]@{name=$_.Name;path=$p.FriendlyVolumeName;owner="$($_.OwnerNode)";state="$($_.State)";sizeGB=[math]::Round($p.Partition.Size/1GB,1);freeGB=[math]::Round($p.Partition.FreeSpace/1GB,1)}}` + jsonTail

// psFindVM locates the VM by id and sets $vmName/$vmNode.
const psFindVM = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster}
if($a.hintName){$f=[pscustomobject]@{name=$a.hintName;node=$a.hintNode;offline=("$($a.id)".StartsWith('cg-'))}}else{` + psClusterVMs + `
if("$($a.id)".StartsWith('cg-')){$hex=$a.id.Substring(3);$by=[byte[]]@(for($i=0;$i -lt $hex.Length;$i+=2){[Convert]::ToByte($hex.Substring($i,2),16)});$f=[pscustomobject]@{name=[Text.Encoding]::UTF8.GetString($by);node=$null;offline=$true}}else{
$f=Invoke-Command -ComputerName $nodes -ScriptBlock{param($id) Get-VM | Where-Object {"$($_.Id)" -eq $id -and ($using:cvm) -contains $_.Name} | ForEach-Object {[pscustomobject]@{name=$_.Name;node=$env:COMPUTERNAME}}} -ArgumentList $a.id | Select-Object -First 1}}
if(-not $f){throw "NOTFOUND: vm $($a.id)"};`

// stop = hard power off on the owner node; the cluster role stays online-registered, so the VM remains visible in Hyper-V and the list.
const psPower = psFindVM + `
if($f.offline -and $a.action -ne 'start'){throw "CONFLICT: $($f.name) is offline in the cluster; start it first"}
switch($a.action){
'start'{
if($f.offline){Start-ClusterGroup -Name $f.name @cp | Out-Null}
else{Invoke-Command -ComputerName $f.node -ScriptBlock{param($id)
$vm=Get-VM | Where-Object {"$($_.Id)" -eq $id}
if(-not $vm){throw "STALE: vm moved"}
if($vm.State -eq 'Paused'){Resume-VM -VM $vm}elseif($vm.State -ne 'Running'){Start-VM -VM $vm}} -ArgumentList $a.id | Out-Null}}
default{
Invoke-Command -ComputerName $f.node -ScriptBlock{param($id,$act)
$vm=Get-VM | Where-Object {"$($_.Id)" -eq $id}
if(-not $vm){throw "STALE: vm moved"}
switch($act){
'stop'{Stop-VM -VM $vm -TurnOff -Force}
'shutdown'{Stop-VM -VM $vm -Force}
'restart'{Restart-VM -VM $vm -Force}
'save'{Save-VM -VM $vm}
'pause'{Suspend-VM -VM $vm}
'resume'{Resume-VM -VM $vm}
}} -ArgumentList $a.id,$a.action | Out-Null}}
'{}'`

const psVSwitches = psUpNodes + `
if($nodes.Count){Invoke-Command -ComputerName $nodes -ScriptBlock{
Get-VMSwitch | ForEach-Object {$sw=$_;$vfp=$false
try{$vfp=[bool](Get-VMSwitchExtension -VMSwitchName $sw.Name | Where-Object {$_.Name -like '*VFP*' -and $_.Enabled})}catch{}
[pscustomobject]@{name=$sw.Name;node=$env:COMPUTERNAME;type="$($sw.SwitchType)";uplink=(@($sw.NetAdapterInterfaceDescriptions) -join ', ');set=[bool]$sw.EmbeddedTeamingEnabled;sdn=$vfp}}
} | Select-Object name,node,type,uplink,set,sdn` + jsonTail + `}`

const psDeleteVM = psFindVM + `
if($f.offline){Remove-ClusterGroup -Name $f.name -RemoveResources -Force @cp;return '{}'}
$info=Invoke-Command -ComputerName $f.node -ScriptBlock{param($id)
$vm=Get-VM | Where-Object {"$($_.Id)" -eq $id}
if(-not $vm){throw "STALE: vm moved"}
if($vm.State -ne 'Off'){Stop-VM -VM $vm -TurnOff -Force}
[pscustomobject]@{dir=$vm.Path;disks=@($vm.HardDrives | ForEach-Object {$_.Path})}} -ArgumentList $a.id
Remove-ClusterGroup -Name $f.name -RemoveResources -Force @cp
Invoke-Command -ComputerName $f.node -ScriptBlock{param($id,$name,$del,$dir,$disks)
$ErrorActionPreference='Stop'
Get-VM | Where-Object {"$($_.Id)" -eq $id} | Remove-VM -Force
if($del){
foreach($d in $disks){if($d){Remove-Item -LiteralPath $d -Force -ErrorAction SilentlyContinue}}
if($dir -and (Split-Path $dir -Leaf) -eq $name -and (Test-Path -LiteralPath $dir)){Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue}
}} -ArgumentList $a.id,$f.name,[bool]$a.deleteFiles,$info.dir,@($info.disks) | Out-Null;'{}'`

const psMigrate = psFindVM + `
Move-ClusterVirtualMachineRole -Name $f.name -Node $a.dest -MigrationType Live @cp | Out-Null;'{}'`

const psQuickMigrate = psFindVM + `
Move-ClusterVirtualMachineRole -Name $f.name -Node $a.dest -MigrationType Quick @cp | Out-Null;'{}'`

// psNCNic creates the Network Controller interface for $a.spec.vnet and sets $mac/$inst.
const psNCNic = `$mac=$null;$inst=$null
if($a.spec.vnet){
$mac='00155D'+('{0:X6}' -f (Get-Random -Maximum 16777216));$nid=[guid]::NewGuid().ToString()
$ipc=@{subnet=@{resourceRef="/virtualNetworks/$($a.spec.vnet)/subnets/$($a.spec.vsubnet)"};privateIPAllocationMethod='Dynamic'}
if($a.spec.ipAddress){$ipc.privateIPAddress=$a.spec.ipAddress;$ipc.privateIPAllocationMethod='Static'}
$u=$a.uri.TrimEnd('/')+'/networking/v1/networkInterfaces/'+$nid
$put={param($ipc)
$body=@{resourceId=$nid;properties=@{privateMacAddress=$mac;privateMacAllocationMethod='Static';ipConfigurations=@(@{resourceId='ipconfig1';properties=$ipc})}} | ConvertTo-Json -Depth 20 -Compress
Invoke-RestMethod -Method Put -Uri $u @nca -UseBasicParsing -ContentType 'application/json' -Body ([Text.Encoding]::UTF8.GetBytes($body))}
try{$r=& $put $ipc}catch{
$m="$($_.ErrorDetails.Message) $($_.Exception.Message)"
if($m -notmatch 'DynamicAllocationBlocked' -or $a.spec.ipAddress){throw $m}
# NC API version < 5 rejects dynamic IPs: pick the first free address in the subnet ourselves.
$nb=$a.uri.TrimEnd('/')+'/networking/v1/'
$vn=Invoke-RestMethod -Uri ($nb+'virtualNetworks/'+$a.spec.vnet) @nca -UseBasicParsing
$sn=@($vn.properties.subnets | Where-Object {$_.resourceId -eq $a.spec.vsubnet})[0]
if(-not $sn){throw "subnet $($a.spec.vsubnet) not found in $($a.spec.vnet)"}
$pre=$sn.properties.addressPrefix -split '/';$bits=[int]$pre[1]
$by=[Net.IPAddress]::Parse($pre[0]).GetAddressBytes();[array]::Reverse($by)
$mk=[uint64]((4294967295 -shl (32-$bits)) -band 4294967295)
$net=[uint64][BitConverter]::ToUInt32($by,0) -band $mk
$used=@{}
foreach($n in @((Invoke-RestMethod -Uri ($nb+'networkInterfaces') @nca -UseBasicParsing).value)){foreach($c in @($n.properties.ipConfigurations)){if($c.properties.privateIPAddress){$used[$c.properties.privateIPAddress]=$true}}}
$ip=$null;$size=[uint64]1 -shl (32-$bits)
for($i=[uint64]4;$i -lt $size-1;$i++){$b=[BitConverter]::GetBytes([uint32]($net+$i));[array]::Reverse($b);$c=([Net.IPAddress]::new($b)).ToString();if(-not $used[$c]){$ip=$c;break}}
if(-not $ip){throw "no free IP address in $($sn.properties.addressPrefix)"}
$ipc.privateIPAddress=$ip;$ipc.privateIPAllocationMethod='Static'
try{$r=& $put $ipc}catch{throw ("$($_.ErrorDetails.Message) $($_.Exception.Message)")}
}
$inst=$r.properties.instanceId;if(-not $inst){$inst=$nid}
}
`

const psCreateVM = `$ErrorActionPreference='Stop'
if($a.spec.diskSource -eq 'existing'){
$cpu=@{};if($a.cluster){$cpu.Cluster=$a.cluster}
$up=@(Get-ClusterNode @cpu | Where-Object {$_.State -eq 'Up'} | ForEach-Object {$_.Name})
$hit=Invoke-Command -ComputerName $up -ScriptBlock ` + psUsedDisks + ` | Where-Object {$_.path -eq $a.spec.diskPath} | Select-Object -First 1
if($hit){throw "CONFLICT: the disk is already used by $($hit.vm) on $($hit.node)"}}
` + psNCNic + `Invoke-Command -ComputerName $a.node -ScriptBlock{param($s,$mac,$inst)
$ErrorActionPreference='Stop'
` + psImageHelpers + `
if($s.diskSource -eq 'image' -and -not (Test-ImageFolder (Split-Path $s.diskPath -Parent))){throw "NOTFOUND: $($s.diskPath) is not an image"}
if($s.diskSource -eq 'existing' -and (Test-ImageFolder (Split-Path $s.diskPath -Parent))){throw "CONFLICT: an image cannot be attached directly; choose it as an image so it is copied"}
if(Get-VM -Name $s.name -ErrorAction SilentlyContinue){throw "CONFLICT: $($s.name)"}
$path=$s.path
if(-not $path){$csv=Get-ClusterSharedVolume | Where-Object {$_.SharedVolumeInfo[0].FriendlyVolumeName -notmatch 'Infrastructure'} | Sort-Object {$_.OwnerNode.Name -ne $env:COMPUTERNAME} | Select-Object -First 1;if($csv){$path=$csv.SharedVolumeInfo[0].FriendlyVolumeName}else{$path=(Get-VMHost).VirtualMachinePath}}
if($path -match 'Infrastructure'){throw "BADREQUEST: Infrastructure volumes are reserved and cannot host user VMs"}
$sw=$s.switch;if(-not $sw){$sw=(Get-VMSwitch | Select-Object -First 1).Name}
if(-not $sw){throw "no virtual switch on $env:COMPUTERNAME"}
$dir=Join-Path $path $s.name
$fmt='vhdx';if($s.diskSource -eq 'image'){$fmt=Get-DiskFormat $s.diskPath}
$vhd=Join-Path $dir ($s.name+'.'+$fmt)
if($s.diskSource -in 'existing','image' -and -not (Test-Path -LiteralPath $s.diskPath -PathType Leaf)){throw "NOTFOUND: $($s.diskPath)"}
if($s.diskSource -ne 'existing' -and (Test-Path -LiteralPath $dir)){
if(-not $s.overwrite){throw "STORAGE_EXISTS: $dir"}
if((Split-Path -Leaf $dir) -ne $s.name -or $dir -match 'Infrastructure'){throw "BADREQUEST: refusing to delete $dir"}
Remove-Item -LiteralPath $dir -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$vm=$null;$gen=2
try{
if($s.diskSource -eq 'existing'){$vhd=$s.diskPath;$fmt=Get-DiskFormat $vhd}
elseif($s.diskSource -eq 'image'){Copy-Item -LiteralPath $s.diskPath -Destination $vhd}
else{New-VHD -Path $vhd -SizeBytes ([int64]$s.diskGB*1GB) -Dynamic | Out-Null}
if($s.diskSource -in 'existing','image'){
# an MBR disk needs a generation 1 VM; a generation 2 VM cannot use the VHD format
$style=''
try{$d=Mount-VHD -Path $vhd -ReadOnly -NoDriveLetter -Passthru | Get-Disk;$style="$($d.PartitionStyle)"}catch{if($fmt -eq 'vhd'){throw "CONFLICT: the disk could not be read: $($_.Exception.Message)"}}
finally{Dismount-VHD -Path $vhd -ErrorAction SilentlyContinue}
if($style -eq 'MBR'){$gen=1}
elseif($fmt -eq 'vhd'){
$new=Join-Path $dir ($s.name+'.vhdx')
New-Item -ItemType Directory -Force -Path $dir | Out-Null
Convert-VHD -Path $vhd -DestinationPath $new -VHDType Dynamic
if($s.diskSource -eq 'image'){Remove-Item -LiteralPath $vhd -Force}
$vhd=$new}}
$vm=New-VM -Name $s.name -Generation $gen -MemoryStartupBytes ([int64]$s.memoryMB*1MB) -VHDPath $vhd -Path $path -SwitchName $sw
}catch{if(-not $vm -and $s.diskSource -eq 'image'){Remove-Item -LiteralPath $vhd -Force -ErrorAction SilentlyContinue};throw}
if($gen -eq 2 -and $s.diskSource -in 'existing','image' -and -not $s.iso){Set-VMFirmware -VM $vm -FirstBootDevice (Get-VMHardDiskDrive -VM $vm | Select-Object -First 1)}
# Linux does not start with the Windows secure boot template
if($gen -eq 2 -and $s.diskSource -eq 'image' -and (Get-Meta (Split-Path $s.diskPath -Parent)).os[[IO.Path]::GetFileNameWithoutExtension($s.diskPath)] -eq 'linux'){Set-VMFirmware -VM $vm -SecureBootTemplate MicrosoftUEFICertificateAuthority}
Set-VMProcessor -VM $vm -Count $s.cpuCount
if($s.vlanId -gt 0){Set-VMNetworkAdapterVlan -VMName $s.name -Access -VlanId $s.vlanId}
if($s.iso){
if($gen -eq 2){$d=Add-VMDvdDrive -VM $vm -Path $s.iso -Passthru;Set-VMFirmware -VM $vm -FirstBootDevice $d}
else{if(Get-VMDvdDrive -VM $vm){Get-VMDvdDrive -VM $vm | Select-Object -First 1 | Set-VMDvdDrive -Path $s.iso}else{Add-VMDvdDrive -VM $vm -Path $s.iso};Set-VMBios -VM $vm -StartupOrder CD,IDE,LegacyNetworkAdapter,Floppy}}
if($mac){
Set-VMNetworkAdapter -VMName $s.name -StaticMacAddress $mac
Set-VMNetworkAdapterIsolation -VMName $s.name -IsolationMode Vlan -AllowUntaggedTraffic $true
$fid='9940cd46-8b06-43bb-b9d5-93d50381fd56';$nic=Get-VMNetworkAdapter -VMName $s.name
$pf=Get-VMSystemSwitchExtensionPortFeature -FeatureId $fid
$pf.SettingData.ProfileId="{$inst}";$pf.SettingData.NetCfgInstanceId='{56785678-a0e5-4a26-bc9b-c0cba27311a3}'
$pf.SettingData.CdnLabelString='hvcm';$pf.SettingData.CdnLabelId=1111;$pf.SettingData.ProfileName='hvcm';$pf.SettingData.VendorId='{1FA41B39-B444-4E43-B35A-E1F7985FD548}';$pf.SettingData.VendorName='NetworkController';$pf.SettingData.ProfileData=1
Add-VMSwitchExtensionPortFeature -VMNetworkAdapter $nic -VMSwitchExtensionFeature $pf
}
"$($vm.Id)"
} -ArgumentList $a.spec,$mac,$inst | Select-Object -Last 1 | ForEach-Object {$vmid=$_}
$cpp=@{};if($a.cluster){$cpp.Cluster=$a.cluster}
Add-ClusterVirtualMachineRole -VMId $vmid -Name $a.spec.name @cpp | Out-Null
if($a.spec.start){Start-ClusterGroup -Name $a.spec.name @cpp | Out-Null};'{}'`

const psNCNodes = `Get-NetworkControllerNode -ComputerName $a.host @ncc | ForEach-Object {[pscustomobject]@{name=$_.Name;status="$($_.Status)"}}` + jsonTail

const psSDNList = `$u=$a.uri.TrimEnd('/')+'/networking/v1/'+$a.rtype;
$r=$null;$err=$null
foreach($i in 1..3){try{$r=Invoke-RestMethod -Uri $u @nca -UseBasicParsing -TimeoutSec 10;$err=$null;break}catch{$err="$($_.ErrorDetails.Message) $($_.Exception.Message)";if($_.ErrorDetails.Message){break};Start-Sleep -Seconds 1}}
if($err){$h=([uri]$u).Host;$dns="DNS 解決失敗";try{$dns="DNS "+((([Net.Dns]::GetHostAddresses($h)|ForEach-Object{"$_"}) -join ","))}catch{};$tcp="TCP 443 到達不可";try{$c=New-Object Net.Sockets.TcpClient;if($c.ConnectAsync($h,443).Wait(3000) -and $c.Connected){$tcp="TCP 443 到達可"};$c.Close()}catch{};throw ("$err ($u; 実行ホスト $env:COMPUTERNAME; $dns; $tcp)")}
@($r.value) | Where-Object {$_} | ForEach-Object {$o=[ordered]@{id=$_.resourceId};if($_.properties){$_.properties.psobject.Properties | ForEach-Object {$o[$_.Name]=$_.Value}};[pscustomobject]$o}` + jsonTail

const psSDNPut = `$u=$a.uri.TrimEnd('/')+'/networking/v1/'+$a.rtype+'/'+[uri]::EscapeDataString($a.id);
$exists=$true;try{Invoke-RestMethod -Uri $u @nca -UseBasicParsing | Out-Null}catch{$exists=$false}
if($a.create -and $exists){throw "CONFLICT: $($a.id)"};
if(-not $a.create -and -not $exists){throw "NOTFOUND: $($a.id)"};
$body=@{resourceId=$a.id;properties=$a.props} | ConvertTo-Json -Depth 20 -Compress;
try{Invoke-RestMethod -Method Put -Uri $u @nca -UseBasicParsing -ContentType 'application/json' -Body ([Text.Encoding]::UTF8.GetBytes($body)) | Out-Null}catch{throw ("$($_.ErrorDetails.Message) $($_.Exception.Message)")};'{}'`

const psSDNDelete = `$cmd="NetworkController"+$a.noun;
if(-not @(& ("Get-"+$cmd) -ConnectionUri $a.uri -ResourceId $a.id @ncc -ErrorAction SilentlyContinue).Count){throw "NOTFOUND: $($a.id)"};
& ("Remove-"+$cmd) -ConnectionUri $a.uri -ResourceId $a.id @ncc -Force | Out-Null;'{}'`

var sdnRESTTypes = map[string]string{
	KindVirtualNetworks: "virtualNetworks",
	KindLogicalNetworks: "logicalNetworks",
	KindNSGs:            "accessControlLists",
	KindLoadBalancers:   "loadBalancers",
	KindNetworkIfaces:   "networkInterfaces",
}

var sdnNouns = map[string]string{
	KindVirtualNetworks: "VirtualNetwork",
	KindLogicalNetworks: "LogicalNetwork",
	KindNSGs:            "AccessControlList",
	KindLoadBalancers:   "LoadBalancer",
	KindNetworkIfaces:   "NetworkInterface",
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
var nodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,254}$`)

// psNCAuth builds the credential splats for Network Controller calls: $nca for Invoke-RestMethod
// and $ncc for the NetworkController cmdlets. Without ncUser the executing identity is used.
const psNCAuth = `$nca=@{UseDefaultCredentials=$true};$ncc=@{};if($a.ncUser){$ncr=New-Object pscredential($a.ncUser,(ConvertTo-SecureString $a.ncPass -AsPlainText -Force));$nca=@{Credential=$ncr};$ncc=@{Credential=$ncr}};`

// runNC runs a script that talks to the Network Controller, handing it the configured credential.
func (p *PowerShell) runNC(ctx context.Context, script string, args map[string]any) ([]byte, error) {
	p.mu.RLock()
	user, pass := p.ncUser, p.ncPassword
	p.mu.RUnlock()
	if user != "" {
		args["ncUser"], args["ncPass"] = user, pass
	}
	return p.run(ctx, psNCAuth+script, args)
}

func (p *PowerShell) run(ctx context.Context, script string, args any) ([]byte, error) {
	ex, _, _ := p.snapshot()
	recordScript(ctx, script, args)
	b, err := ex.Run(ctx, script, p.withCluster(args))
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "NOTFOUND:"):
			return nil, fmt.Errorf("%w: %v", ErrNotFound, err)
		case strings.Contains(err.Error(), "CONFLICT:"):
			return nil, fmt.Errorf("%w: %v", ErrConflict, err)
		}
	}
	return b, err
}

// decodeList accepts PowerShell's JSON shapes: empty output, a single object, or an array.
func decodeList[T any](b []byte) ([]T, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		return []T{}, nil
	}
	if b[0] == '[' {
		var out []T
		return out, json.Unmarshal(b, &out)
	}
	var one T
	if err := json.Unmarshal(b, &one); err != nil {
		return nil, err
	}
	return []T{one}, nil
}

func (p *PowerShell) Nodes(ctx context.Context) ([]Node, error) {
	b, err := p.run(ctx, psNodes, nil)
	if err != nil {
		return nil, err
	}
	return decodeList[Node](b)
}

func (p *PowerShell) VMs(ctx context.Context) ([]VM, error) {
	b, err := p.run(ctx, psVMs, nil)
	if err != nil {
		return nil, err
	}
	return decodeList[VM](b)
}

func (p *PowerShell) CSVs(ctx context.Context) ([]CSV, error) {
	b, err := p.run(ctx, psCSVs, nil)
	if err != nil {
		return nil, err
	}
	return decodeList[CSV](b)
}

func (p *PowerShell) VSwitches(ctx context.Context) ([]VSwitch, error) {
	b, err := p.run(ctx, psVSwitches, nil)
	if err != nil {
		return nil, err
	}
	return decodeList[VSwitch](b)
}

func (p *PowerShell) DeleteVM(ctx context.Context, vmID string, deleteFiles bool) error {
	if !idPattern.MatchString(vmID) {
		return badRequest("invalid vm id")
	}
	_, err := p.runVM(ctx, psDeleteVM, map[string]any{"id": vmID, "deleteFiles": deleteFiles})
	return err
}

func (p *PowerShell) CreateVM(ctx context.Context, s VMSpec) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if s.VNet != "" && p.ncURI() == "" {
		return badRequest("SDN is disabled: enable SDN in the connection settings to attach a virtual network")
	}
	if s.DiskSource == DiskImage {
		// copying an image can outlive the normal job limit
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 4*time.Hour)
		defer cancel()
	}
	_, err := p.runNC(ctx, psCreateVM, map[string]any{"node": s.Node, "spec": s, "uri": p.ncURI()})
	return err
}

func (p *PowerShell) VMPower(ctx context.Context, vmID, action string) error {
	if !ValidPowerAction(action) {
		return badRequest("unknown power action %q", action)
	}
	if !idPattern.MatchString(vmID) {
		return badRequest("invalid vm id")
	}
	_, err := p.runVM(ctx, psPower, map[string]any{"id": vmID, "action": action})
	return err
}

func (p *PowerShell) LiveMigrate(ctx context.Context, vmID, dest string) error {
	if !idPattern.MatchString(vmID) || !nodePattern.MatchString(dest) {
		return badRequest("invalid vm id or destination")
	}
	_, err := p.runVM(ctx, psMigrate, map[string]any{"id": vmID, "dest": dest})
	return err
}

func (p *PowerShell) QuickMigrate(ctx context.Context, vmID, dest string) error {
	if !idPattern.MatchString(vmID) || !nodePattern.MatchString(dest) {
		return badRequest("invalid vm id or destination")
	}
	_, err := p.runVM(ctx, psQuickMigrate, map[string]any{"id": vmID, "dest": dest})
	return err
}

func (p *PowerShell) ncHost() (string, error) {
	u, err := url.Parse(p.ncURI())
	if err != nil || u.Host == "" {
		return "", badRequest("network controller URI is not configured")
	}
	return u.Hostname(), nil
}

func (p *PowerShell) NCStatus(ctx context.Context) (NCStatus, error) {
	host, err := p.ncHost()
	if err != nil {
		return NCStatus{Endpoint: p.ncURI(), State: "NotConfigured"}, nil
	}
	b, err := p.runNC(ctx, psNCNodes, map[string]any{"host": host})
	if err != nil {
		return NCStatus{Endpoint: p.ncURI(), State: "Unreachable"}, err
	}
	nodes, err := decodeList[NCNode](b)
	if err != nil {
		return NCStatus{}, err
	}
	state := "Healthy"
	for _, n := range nodes {
		if !strings.EqualFold(n.Status, "Up") {
			state = "Degraded"
		}
	}
	return NCStatus{Endpoint: p.ncURI(), State: state, Nodes: nodes}, nil
}

func (p *PowerShell) SDNList(ctx context.Context, kind string) ([]Resource, error) {
	noun, ok := sdnNouns[kind]
	if !ok {
		return nil, badRequest("unknown kind %q", kind)
	}
	if p.ncURI() == "" {
		return nil, errSDNOff
	}
	b, err := p.runNC(ctx, psSDNList, map[string]any{"noun": noun, "rtype": sdnRESTTypes[kind], "uri": p.ncURI()})
	if err != nil {
		return nil, err
	}
	return decodeList[Resource](b)
}

func (p *PowerShell) sdnPut(ctx context.Context, kind string, r Resource, create bool) error {
	if p.ncURI() == "" {
		return errSDNOff
	}
	if err := ValidateResource(kind, r); err != nil {
		return err
	}
	if !idPattern.MatchString(r.ID()) {
		return badRequest("invalid resource id")
	}
	props := Resource{}
	for k, v := range r {
		if k != "id" {
			props[k] = v
		}
	}
	_, err := p.runNC(ctx, psSDNPut, map[string]any{"noun": sdnNouns[kind], "rtype": sdnRESTTypes[kind], "uri": p.ncURI(),
		"id": r.ID(), "props": props, "create": create})
	return err
}

func (p *PowerShell) SDNCreate(ctx context.Context, kind string, r Resource) error {
	return p.sdnPut(ctx, kind, r, true)
}

func (p *PowerShell) SDNUpdate(ctx context.Context, kind string, r Resource) error {
	return p.sdnPut(ctx, kind, r, false)
}

func (p *PowerShell) SDNDelete(ctx context.Context, kind, id string) error {
	noun, ok := sdnNouns[kind]
	if !ok {
		return badRequest("unknown kind %q", kind)
	}
	if !idPattern.MatchString(id) {
		return badRequest("invalid resource id")
	}
	if p.ncURI() == "" {
		return errSDNOff
	}
	_, err := p.runNC(ctx, psSDNDelete, map[string]any{"noun": noun, "uri": p.ncURI(), "id": id})
	return err
}
