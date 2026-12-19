package backend

import (
	"context"
	"regexp"
	"strings"
)

// DiskSpec describes a new data disk to add to a VM.
type DiskSpec struct {
	SizeGB int    `json:"sizeGB"`
	Thin   bool   `json:"thin"` // dynamically expanding (otherwise fixed size)
	Name   string `json:"name"` // file name without extension; empty = <vm>_diskN
	Path   string `json:"path"` // folder for the VHDX; empty = beside the VM's first disk
}

var (
	diskNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,99}$`)
	diskPathPattern = regexp.MustCompile(`^([A-Za-z]:\\|\\\\)[^"'<>|*?;$` + "`" + `\x00-\x1f]*$`)
)

func (d DiskSpec) Validate() error {
	if d.SizeGB < 1 || d.SizeGB > 65536 {
		return badRequest("disk size must be between 1 and 65536 GB")
	}
	if d.Name != "" && !diskNamePattern.MatchString(strings.TrimSuffix(d.Name, ".vhdx")) {
		return badRequest("invalid disk name (letters, digits, . _ - and space)")
	}
	if d.Path != "" {
		if !diskPathPattern.MatchString(d.Path) || strings.Contains(d.Path, "..") {
			return badRequest("invalid disk folder")
		}
		if err := CheckClusterPath(d.Path); err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(d.Path), "infrastructure") {
			return badRequest("Infrastructure volumes are reserved and cannot hold user disks")
		}
	}
	return nil
}

// The new VHDX is created in the requested folder (default: beside the VM's first disk) and attached to a SCSI controller.
const psAddDisk = psFindVM + `
if($f.offline){throw "CONFLICT: $($f.name) is offline in the cluster; start it first"}
Invoke-Command -ComputerName $f.node -ScriptBlock{param($x)
$ErrorActionPreference='Stop';$stage='find vm'
try{
$vm=Get-VM | Where-Object {"$($_.Id)" -eq $x.id}
if(-not $vm){throw "STALE: vm moved"}
$stage='resolve folder';$dir=$x.path
if(-not $dir){$first=@($vm.HardDrives | Where-Object {$_.Path})[0];$dir=if($first){Split-Path $first.Path -Parent}else{[string]$vm.Path}}
if(-not (Test-Path -LiteralPath $dir)){New-Item -ItemType Directory -Path $dir -Force | Out-Null}
$base=if($x.name){[string]$x.name -replace '\.vhdx$',''}else{$null}
if($base){$p=Join-Path $dir ($base+'.vhdx');if(Test-Path -LiteralPath $p){throw "CONFLICT: $p already exists"}}
else{$i=1;do{$p=Join-Path $dir ("{0}_disk{1}.vhdx" -f $vm.Name,$i);$i++}while(Test-Path -LiteralPath $p)}
$stage="create VHDX $p";$bytes=[int64]$x.gb*1GB
if($x.thin){New-VHD -Path $p -SizeBytes $bytes -Dynamic | Out-Null}else{New-VHD -Path $p -SizeBytes $bytes -Fixed | Out-Null}
$stage="attach $p";try{
if(-not @(Get-VMScsiController -VM $vm).Count){Add-VMScsiController -VM $vm}
Add-VMHardDiskDrive -VM $vm -ControllerType SCSI -Path $p
}catch{
$err=$_
$att=@(Get-VMHardDiskDrive -VM (Get-VM | Where-Object {"$($_.Id)" -eq $x.id}) -ErrorAction SilentlyContinue | Where-Object {$_.Path -eq $p}).Count
if(-not $att){Remove-Item -LiteralPath $p -Force -ErrorAction SilentlyContinue;throw $err}
try{Get-ClusterGroup -Name $vm.Name | Update-ClusterVirtualMachineConfiguration -ErrorAction Stop}catch{}
}
}catch{$m="$($_.Exception.Message)";if($m -match '^(STALE|CONFLICT):'){throw};throw ("DISKADD [$stage] on $env:COMPUTERNAME ($($_.Exception.GetType().Name)): $m")}
} -ArgumentList @{id=[string]$a.id;gb=[int]$a.gb;thin=[bool]$a.thin;name=[string]$a.name;path=[string]$a.path} | Out-Null;'{}'`

func (p *PowerShell) AddVMDisk(ctx context.Context, vmID string, d DiskSpec) error {
	if !idPattern.MatchString(vmID) {
		return badRequest("invalid vm id")
	}
	if err := d.Validate(); err != nil {
		return err
	}
	_, err := p.runVM(ctx, psAddDisk, map[string]any{"id": vmID, "gb": d.SizeGB, "thin": d.Thin, "name": d.Name, "path": d.Path})
	return err
}

func (m *Mock) AddVMDisk(_ context.Context, vmID string, d DiskSpec) error {
	if err := d.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.vms {
		if v.ID == vmID {
			if m.extra == nil {
				m.extra = map[string][]VMDisk{}
			}
			typ := "Fixed"
			if d.Thin {
				typ = "Dynamic"
			}
			n := len(m.extra[vmID]) + 2
			file := v.Name + "_disk" + itoa(n-1)
			if d.Name != "" {
				file = strings.TrimSuffix(d.Name, ".vhdx")
			}
			dir := d.Path
			if dir == "" {
				dir = `C:\ClusterStorage\Volume1\` + v.Name
			}
			m.extra[vmID] = append(m.extra[vmID], VMDisk{Path: strings.TrimRight(dir, `\`) + `\` + file + `.vhdx`,
				SizeGB: float64(d.SizeGB), UsedGB: 0, Type: typ})
			return nil
		}
	}
	return ErrNotFound
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}
