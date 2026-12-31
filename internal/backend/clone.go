package backend

import (
	"context"
	"strings"
	"time"
)

// CloneSpec describes a copy of an existing (stopped) VM, created on the same node and clustered.
type CloneSpec struct {
	Name    string `json:"name"`
	Path    string `json:"path"`      // empty = the CSV of the source VM
	Switch  string `json:"switch"`    // empty = the switch of the source VM
	VLANID  int    `json:"vlanId"`    // -1 = same as the source, 0 = untagged
	VNet    string `json:"vnet"`      // optional SDN virtual network
	VSubnet string `json:"vsubnet"`   //
	IP      string `json:"ipAddress"` // optional static IP inside VSubnet
	// Sysprepped means the source is already generalized. Otherwise the copy is generalized here,
	// which needs a local administrator of the guest.
	Sysprepped    bool   `json:"sysprepped"`
	Start         bool   `json:"start"` // only used when Sysprepped
	GuestUser     string `json:"guestUser"`
	GuestPassword string `json:"guestPassword"`
}

func (s CloneSpec) Validate() error {
	if !vmNamePattern.MatchString(s.Name) || strings.HasSuffix(s.Name, " ") || strings.HasSuffix(s.Name, ".") {
		return badRequest("invalid VM name (letters, digits, space . _ -)")
	}
	if s.VLANID < -1 || s.VLANID > 4094 {
		return badRequest("VLAN ID must be 0-4094")
	}
	if strings.ContainsAny(s.Switch+s.Path, "\r\n\x00") {
		return badRequest("invalid characters in switch/path")
	}
	if err := CheckClusterPath(s.Path); err != nil {
		return err
	}
	if s.VNet != "" && (!idPattern.MatchString(s.VNet) || !idPattern.MatchString(s.VSubnet)) {
		return badRequest("virtual network and subnet are required")
	}
	if !s.Sysprepped && (s.GuestUser == "" || s.GuestPassword == "") {
		return badRequest("guest administrator user and password are required to run Sysprep")
	}
	return nil
}

// UnclusteredVM is a Hyper-V VM on a cluster node that has no cluster role yet.
type UnclusteredVM struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Node  string `json:"node"`
	State string `json:"state"`
	Path  string `json:"path"`
	// Problem says why the VM cannot be registered; empty when it can.
	Problem string `json:"problem"`
}

// psLocalFiles lists the files of $vm that are not on a cluster shared volume.
const psLocalFiles = `@(@($vm.ConfigurationLocation)+@($vm.HardDrives | ForEach-Object {$_.Path}) | Where-Object {$_ -notlike '?:\ClusterStorage\*'})`

const psUnclustered = psUpNodes + `
$ids=@(Get-ClusterResource @cp | Where-Object {"$($_.ResourceType)" -eq 'Virtual Machine'} | ForEach-Object {"$(($_ | Get-ClusterParameter -Name VmID).Value)".ToLower()})
$out=@();if($nodes.Count){$out=@(Invoke-Command -ComputerName $nodes -ScriptBlock{param($ids)
foreach($vm in Get-VM){
if($ids -contains "$($vm.Id)".ToLower() -or $vm.Name -like 'hvcm-img-*'){continue}
$bad=` + psLocalFiles + `
$why='';if($bad.Count){$why="共有ボリューム (CSV) の外にファイルがあります: $($bad[0])"}
[pscustomobject]@{id="$($vm.Id)";name=$vm.Name;node=$env:COMPUTERNAME;state="$($vm.State)";path="$($vm.Path)";problem=$why}}
} -ArgumentList (,$ids) | Select-Object id,name,node,state,path,problem)}
ConvertTo-Json -Compress -InputObject @($out)`

const psRegisterVM = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster}
Invoke-Command -ComputerName $a.node -ScriptBlock{param($id)
$ErrorActionPreference='Stop'
$vm=Get-VM -Id ([guid]$id)
$bad=` + psLocalFiles + `
if($bad.Count){throw "CONFLICT: files are outside the cluster shared volumes: $($bad -join ', ')"}
} -ArgumentList $a.id
Add-ClusterVirtualMachineRole -VMId $a.id @cp | Out-Null
'{}'`

const psCloneVM = `$ErrorActionPreference='Stop'
$cpp=@{};if($a.cluster){$cpp.Cluster=$a.cluster}
if(Get-ClusterGroup @cpp | Where-Object {$_.Name -eq $a.spec.name}){throw "CONFLICT: $($a.spec.name) already exists in the cluster"}
foreach($n in @(Get-ClusterNode @cpp | Where-Object {$_.State -eq 'Up'})){if(Invoke-Command -ComputerName $n.Name -ScriptBlock{param($x) Get-VM -Name $x -ErrorAction SilentlyContinue} -ArgumentList $a.spec.name){throw "CONFLICT: $($a.spec.name) already exists on $($n.Name)"}}
Invoke-Command -ComputerName $f.node -ScriptBlock{param($id)
$vm=Get-VM -Id ([guid]$id) -ErrorAction SilentlyContinue;if(-not $vm){throw "STALE: vm moved"}
if($vm.State -ne 'Off'){throw "CONFLICT: shut down $($vm.Name) before cloning it (current state: $($vm.State))"}} -ArgumentList $a.id
` + psNCNic + `
$vmid=Invoke-Command -ComputerName $f.node -ScriptBlock{param($id,$s,$mac,$inst)
$ErrorActionPreference='Stop'
$src=Get-VM -Id ([guid]$id)
$drives=@(Get-VMHardDiskDrive -VM $src)
if(-not $drives.Count -or @($drives | Where-Object {-not $_.Path -or $_.Path -notmatch '\.a?vhdx?$'}).Count){throw "CONFLICT: only VMs with virtual hard disk files can be cloned"}
$base=$s.path
if(-not $base){if($drives[0].Path -match '^([A-Za-z]:\\ClusterStorage\\[^\\]+)\\'){$base=$Matches[1]}else{throw "CONFLICT: the source disks are not on a cluster shared volume; choose a destination"}}
if($base -match 'Infrastructure'){throw "BADREQUEST: Infrastructure volumes are reserved"}
$dir=Join-Path $base $s.name
if(Test-Path -LiteralPath $dir){throw "CONFLICT: the folder $dir already exists"}
$need=($drives | ForEach-Object {(Get-VHD -Path $_.Path).FileSize} | Measure-Object -Sum).Sum
$csv=Get-ClusterSharedVolume | Where-Object {"$base\".StartsWith("$($_.SharedVolumeInfo[0].FriendlyVolumeName)\",[StringComparison]::OrdinalIgnoreCase)} | Select-Object -First 1
if($csv -and $csv.SharedVolumeInfo[0].Partition.FreeSpace -lt $need+1GB){throw "CONFLICT: not enough free space on $base (need about $([math]::Ceiling($need/1GB)) GB)"}
if(-not $s.sysprepped -or $s.start){
$free=(Get-CimInstance Win32_OperatingSystem).FreePhysicalMemory*1KB;$want=(Get-VMMemory -VM $src).Startup
if($free -lt $want+512MB){throw "CONFLICT: not enough free memory on $env:COMPUTERNAME to start the copy ($([math]::Round($want/1GB,1)) GB needed, $([math]::Round($free/1GB,1)) GB free)"}}
$oldNic=Get-VMNetworkAdapter -VM $src | Select-Object -First 1
$sw=$s.switch;if(-not $sw){$sw="$($oldNic.SwitchName)"}
if(-not $sw){$sw=(Get-VMSwitch -SwitchType External | Select-Object -First 1).Name}
if(-not $sw){throw "CONFLICT: no virtual switch on $env:COMPUTERNAME"}
$null=Get-VMSwitch -Name $sw
$vlan=[int]$s.vlanId
if($vlan -lt 0){$vlan=0;if($oldNic){$v=Get-VMNetworkAdapterVlan -VMNetworkAdapter $oldNic;if("$($v.OperationMode)" -eq 'Access'){$vlan=[int]$v.AccessVlanId}
else{$i=Get-VMNetworkAdapterIsolation -VMNetworkAdapter $oldNic;if("$($i.IsolationMode)" -eq 'Vlan'){$vlan=[int]$i.DefaultIsolationID}}}}
$gen=$src.Generation
$mem=Get-VMMemory -VM $src
$vm=$null
try{
New-Item -ItemType Directory -Path $dir,"$dir\Virtual Hard Disks" | Out-Null
$new=@(foreach($d in $drives){
$leaf=(Split-Path $d.Path -Leaf) -replace '\.avhdx$','.vhdx' -replace '\.avhd$','.vhd'
$leaf=$leaf -replace [regex]::Escape($src.Name),$s.name
$to=Join-Path "$dir\Virtual Hard Disks" $leaf
if(Test-Path -LiteralPath $to){$to=Join-Path "$dir\Virtual Hard Disks" "$($d.ControllerNumber)-$($d.ControllerLocation)-$leaf"}
if((Get-VHD -Path $d.Path).ParentPath){Convert-VHD -Path $d.Path -DestinationPath $to -VHDType Dynamic}else{Copy-Item -LiteralPath $d.Path -Destination $to}
[pscustomobject]@{d=$d;path=$to}})
$vm=New-VM -Name $s.name -Generation $gen -MemoryStartupBytes $mem.Startup -Path $base -NoVHD
Set-VMProcessor -VM $vm -Count (Get-VMProcessor -VM $src).Count
if($mem.DynamicMemoryEnabled){Set-VMMemory -VM $vm -DynamicMemoryEnabled $true -MinimumBytes $mem.Minimum -MaximumBytes $mem.Maximum}
foreach($x in $new){$d=$x.d
if("$($d.ControllerType)" -eq 'SCSI'){while(@(Get-VMScsiController -VM $vm).Count -le $d.ControllerNumber){Add-VMScsiController -VM $vm}}
elseif(Get-VMDvdDrive -VM $vm | Where-Object {$_.ControllerNumber -eq $d.ControllerNumber -and $_.ControllerLocation -eq $d.ControllerLocation}){Get-VMDvdDrive -VM $vm | Remove-VMDvdDrive}
Add-VMHardDiskDrive -VM $vm -ControllerType $d.ControllerType -ControllerNumber $d.ControllerNumber -ControllerLocation $d.ControllerLocation -Path $x.path}
if($gen -eq 2){
$fw=Get-VMFirmware -VM $src
if("$($fw.SecureBoot)" -eq 'On'){Set-VMFirmware -VM $vm -EnableSecureBoot On -SecureBootTemplate $fw.SecureBootTemplate}else{Set-VMFirmware -VM $vm -EnableSecureBoot Off}
$boot=@($fw.BootOrder | Where-Object {$_.Device -is [Microsoft.HyperV.PowerShell.HardDiskDrive]} | Select-Object -First 1)
$os=$new[0];if($boot.Count){$m=@($new | Where-Object {$_.d.Path -eq $boot[0].Device.Path});if($m.Count){$os=$m[0]}}
Set-VMFirmware -VM $vm -FirstBootDevice (Get-VMHardDiskDrive -VM $vm | Where-Object {$_.Path -eq $os.path})
if((Get-VMSecurity -VM $src).TpmEnabled){Set-VMKeyProtector -VM $vm -NewLocalKeyProtector;Enable-VMTPM -VM $vm}
}
$nic=Get-VMNetworkAdapter -VM $vm | Select-Object -First 1
if($mac){Set-VMNetworkAdapter -VMNetworkAdapter $nic -StaticMacAddress $mac;Set-VMNetworkAdapterIsolation -VMNetworkAdapter $nic -IsolationMode Vlan -AllowUntaggedTraffic $true}
elseif($vlan -gt 0){Set-VMNetworkAdapterVlan -VMNetworkAdapter $nic -Access -VlanId $vlan}
# on an SDN (VFP) switch a port without a profile is blocked
$vfp=[bool](Get-VMSwitchExtension -VMSwitchName $sw | Where-Object {$_.Name -like '*VFP*' -and $_.Enabled})
if($mac -or $vfp){
$fid='9940cd46-8b06-43bb-b9d5-93d50381fd56'
$pf=Get-VMSystemSwitchExtensionPortFeature -FeatureId $fid
$pid0=[guid]::Empty.ToString();$data=2;if($mac){$pid0=$inst;$data=1}
$pf.SettingData.ProfileId="{$pid0}";$pf.SettingData.NetCfgInstanceId='{56785678-a0e5-4a26-bc9b-c0cba27311a3}'
$pf.SettingData.CdnLabelString='hvcm';$pf.SettingData.CdnLabelId=1111;$pf.SettingData.ProfileName='hvcm';$pf.SettingData.VendorId='{1FA41B39-B444-4E43-B35A-E1F7985FD548}';$pf.SettingData.VendorName='NetworkController';$pf.SettingData.ProfileData=$data
Add-VMSwitchExtensionPortFeature -VMNetworkAdapter $nic -VMSwitchExtensionFeature $pf
}
}catch{
if($vm){Remove-VM -VM $vm -Force -ErrorAction SilentlyContinue}
Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue
throw}
"$($vm.Id)|$sw"
} -ArgumentList $a.id,$a.spec,$mac,$inst | Select-Object -Last 1
$vmid,$sw=$vmid -split '\|',2
# cluster the copy afterwards: a clustered VM can be moved to another node while Sysprep runs
try{
` + psGeneralize + `
}finally{Add-ClusterVirtualMachineRole -VMId $vmid -Name $a.spec.name @cpp | Out-Null}
'{}'`

// psGuestSignIn waits for the started $vm and opens a PowerShell Direct session in $ps.
const psGuestSignIn = `$cred=New-Object pscredential($user,(ConvertTo-SecureString $pass -AsPlainText -Force))
$end=(Get-Date).AddMinutes(10);$ps=$null;$last=''
while(-not $ps){
try{$ps=New-PSSession -VMId $vm.Id -Credential $cred}catch{$last=$_.Exception.Message
if($last -match 'credential|password|資格情報|パスワード' -or (Get-Date) -gt $end){throw "could not sign in to the guest (PowerShell Direct): $last"}
Start-Sleep -Seconds 10}}`

// psGuestSysprep runs in the guest: it removes the Arc agent and its identity, then generalizes Windows.
const psGuestSysprep = `{
$ErrorActionPreference='Stop'
$exe="$env:ProgramFiles\AzureConnectedMachineAgent\azcmagent.exe"
if(Test-Path -LiteralPath $exe){
$ErrorActionPreference='Continue'
# the agent service often times out right after an offline boot; the files are removed below either way
foreach($i in 1..3){& $exe disconnect --force-local-only 2>&1 | Out-Null;if(-not $LASTEXITCODE){break};Restart-Service himds -Force -ErrorAction SilentlyContinue;Start-Sleep -Seconds 30}
$ErrorActionPreference='Stop'
$app=Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*' | Where-Object {$_.DisplayName -eq 'Azure Connected Machine Agent'} | Select-Object -First 1
if(-not $app){throw "the Azure Arc agent is installed but its uninstaller was not found"}
$p=Start-Process msiexec.exe -ArgumentList '/x',$app.PSChildName,'/qn','/norestart' -Wait -PassThru
if($p.ExitCode -notin 0,3010){throw "uninstalling the Azure Arc agent failed (msiexec $($p.ExitCode))"}
# identity, certificates and extension state of the source machine must not survive in the copy
$dirs=@('AzureConnectedMachineAgent','GuestConfig' | ForEach-Object {Join-Path $env:ProgramData $_})
# extension processes can outlive the uninstall and keep their logs open
$held=@($dirs)+"$env:ProgramFiles\AzureConnectedMachineAgent","$env:SystemDrive\Packages\Plugins"
foreach($i in 1..6){
Get-Process | Where-Object {$p=$_.Path;$p -and @($held | Where-Object {$p.StartsWith("$_\",[StringComparison]::OrdinalIgnoreCase)}).Count} | Stop-Process -Force -ErrorAction SilentlyContinue
foreach($x in $dirs){if(Test-Path -LiteralPath $x){Remove-Item -LiteralPath $x -Recurse -Force -ErrorAction SilentlyContinue}}
$left=@($dirs | Where-Object {Test-Path -LiteralPath $_} | ForEach-Object {Get-ChildItem -LiteralPath $_ -Recurse -Force -File -ErrorAction SilentlyContinue})
if(-not $left.Count){break}
Start-Sleep -Seconds 10}
$bad=@($left | Where-Object {$_.Extension -ne '.log'})
if($bad.Count){throw "could not remove the Azure Arc data of the source machine: $($bad[0].FullName)"}
}
$dir="$env:WINDIR\System32\Sysprep";$tag="$dir\Sysprep_succeeded.tag"
Remove-Item $tag -Force -ErrorAction SilentlyContinue
$p=Start-Process "$dir\sysprep.exe" -ArgumentList '/generalize','/oobe','/quit','/quiet' -PassThru
if(-not $p.WaitForExit(1800000)){throw "sysprep did not finish in 30 minutes"}
if(-not (Test-Path $tag)){$log=Get-Content "$dir\Panther\setuperr.log" -Tail 3 -ErrorAction SilentlyContinue;throw "sysprep failed: $($log -join ' / ')"}
}`

// psGeneralize connects the copy, after removing the Arc agent and running Sysprep when needed.
// The network stays disconnected until then so the copy never appears as the source machine.
const psGeneralize = `Invoke-Command -ComputerName $f.node -ScriptBlock{param($vmid,$sw,$s,$user,$pass)
$ErrorActionPreference='Stop'
$vm=Get-VM -Id ([guid]$vmid)
if($s.sysprepped){
Get-VMNetworkAdapter -VM $vm | Connect-VMNetworkAdapter -SwitchName $sw
if($s.start){Start-VM -VM $vm}
return}
try{
Start-VM -VM $vm
` + psGuestSignIn + `
Invoke-Command -Session $ps -ScriptBlock ` + psGuestSysprep + `
Get-VMNetworkAdapter -VM $vm | Connect-VMNetworkAdapter -SwitchName $sw
# restart from inside the guest; Restart-VM would be a hard reset
Invoke-Command -Session $ps -ScriptBlock{shutdown.exe /r /t 5}
Remove-PSSession $ps
}catch{$m=$_.Exception.Message
Stop-VM -VM $vm -TurnOff -Force -ErrorAction SilentlyContinue
throw "CONFLICT: $($vm.Name) was created but is not ready. It is turned off and disconnected from the network: $m"}
} -ArgumentList $vmid,$sw,$a.spec,$a.spec.guestUser,$a.guestPassword`

// CloneVM copies a stopped VM. The long-running copy and Sysprep outlive the normal job limit.
func (p *PowerShell) CloneVM(ctx context.Context, vmID string, s CloneSpec) error {
	if !idPattern.MatchString(vmID) || strings.HasPrefix(vmID, "cg-") {
		return badRequest("invalid vm id")
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if s.VNet != "" && p.ncURI() == "" {
		return badRequest("SDN is disabled: enable SDN in the connection settings to attach a virtual network")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Hour)
	defer cancel()
	// the password travels under its own key so the operation log masks it
	password := s.GuestPassword
	s.GuestPassword = ""
	args := map[string]any{"id": vmID, "spec": s, "guestPassword": password, "uri": p.ncURI()}
	p.mu.RLock()
	if p.ncUser != "" {
		args["ncUser"], args["ncPass"] = p.ncUser, p.ncPassword
	}
	p.mu.RUnlock()
	_, err := p.runVM(ctx, psNCAuth+psFindVM+"\n"+psCloneVM, args)
	return err
}

func (p *PowerShell) UnclusteredVMs(ctx context.Context) ([]UnclusteredVM, error) {
	b, err := p.run(ctx, psUnclustered, nil)
	if err != nil {
		return nil, err
	}
	return decodeList[UnclusteredVM](b)
}

func (p *PowerShell) RegisterVM(ctx context.Context, node, vmID string) error {
	if !nodePattern.MatchString(node) || !idPattern.MatchString(vmID) {
		return badRequest("invalid node or vm id")
	}
	_, err := p.run(ctx, psRegisterVM, map[string]any{"node": node, "id": vmID})
	return err
}
