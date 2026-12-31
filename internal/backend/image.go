package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ImageDirName is the default image folder of a volume. Any other folder becomes an image folder
// when it holds the list file imageListName, which also records the OS of each image.
const (
	ImageDirName  = "hvcm-images"
	imageListName = "hvcm-images.json"
)

// Where the disk of a new VM comes from.
const (
	DiskNew      = "new"
	DiskExisting = "existing" // attach a virtual hard disk where it is
	DiskImage    = "image"    // copy an image into the folder of the new VM
)

// Guest operating system of an image.
const (
	OSWindows = "windows"
	OSLinux   = "linux"
)

// ImageFolder is a folder whose VHD / VHDX files are offered as images.
type ImageFolder struct {
	Path   string `json:"path"`
	Volume string `json:"volume"`
	Count  int    `json:"count"`
}

// Image is a virtual hard disk in an image folder.
type Image struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Folder   string `json:"folder"`
	OS       string `json:"os"` // empty = not set
	SizeMB   int64  `json:"sizeMB"`
	MaxGB    int64  `json:"maxGB"`
	Modified string `json:"modified"`
	UsedBy   string `json:"usedBy"`
}

// ImageLibrary is every image folder of the cluster and its images.
type ImageLibrary struct {
	Folders []ImageFolder `json:"folders"`
	Images  []Image       `json:"images"`
}

// ImageSpec describes an image made from a stopped VM.
type ImageSpec struct {
	Name   string `json:"name"`
	Folder string `json:"folder"` // empty = hvcm-images on the CSV of the source VM
	OS     string `json:"os"`     // empty = windows
	// Sysprepped means the source is already generalized, so its disk is only copied.
	Sysprepped    bool   `json:"sysprepped"`
	GuestUser     string `json:"guestUser"`
	GuestPassword string `json:"guestPassword"`
}

func validImageName(n string) bool {
	return vmNamePattern.MatchString(n) && !strings.HasSuffix(n, " ") && !strings.HasSuffix(n, ".")
}

func (s ImageSpec) Validate() error {
	if !validImageName(s.Name) {
		return badRequest("invalid image name (letters, digits, space . _ -)")
	}
	if s.Folder != "" {
		if err := CheckImageFolder(s.Folder); err != nil {
			return err
		}
	}
	switch s.OS {
	case "", OSWindows:
	case OSLinux:
		if !s.Sysprepped {
			return badRequest("Linux cannot be generalized here; generalize it in the guest and only copy the disk")
		}
	default:
		return badRequest("OS must be windows or linux")
	}
	if !s.Sysprepped && (s.GuestUser == "" || s.GuestPassword == "") {
		return badRequest("guest administrator user and password are required to run Sysprep")
	}
	return nil
}

// CheckImageFolder accepts a folder one or two levels below a user volume.
func CheckImageFolder(p string) error {
	n, err := NormalizeBrowsePath(p)
	if err != nil || n != p || n == BrowseRoot {
		return badRequest("the folder must be in a volume under %s", BrowseRoot)
	}
	s := strings.Split(n[len(BrowseRoot)+1:], `\`)
	if len(s) < 2 || len(s) > 3 {
		return badRequest("the folder must be one or two levels below a volume")
	}
	if strings.Contains(strings.ToLower(s[0]), "infrastructure") {
		return badRequest("Infrastructure volumes are reserved")
	}
	for _, seg := range s[1:] {
		if strings.EqualFold(seg, "_work") || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return badRequest("invalid folder name %q", seg)
		}
	}
	return nil
}

// diskExt returns ".vhd" or ".vhdx" as written in p, or "" for any other file.
func diskExt(p string) string {
	for _, e := range []string{".vhd", ".vhdx"} {
		if len(p) > len(e) && strings.EqualFold(p[len(p)-len(e):], e) {
			return p[len(p)-len(e):]
		}
	}
	return ""
}

func diskParts(p string) ([]string, bool) {
	n, err := NormalizeBrowsePath(p)
	if err != nil || n != p || n == BrowseRoot || diskExt(n) == "" {
		return nil, false
	}
	return strings.Split(n[len(BrowseRoot)+1:], `\`), true
}

// CheckImagePath accepts a VHD or VHDX directly in a folder that can be an image folder. Whether the
// folder is one is checked on the node.
func CheckImagePath(p string) error {
	if _, ok := diskParts(p); !ok || CheckImageFolder(p[:strings.LastIndex(p, `\`)]) != nil {
		return badRequest("not an image file")
	}
	return nil
}

func checkExistingDisk(p string) error {
	if s, ok := diskParts(p); !ok || len(s) < 2 {
		return badRequest("the disk must be a .vhd or .vhdx file in a volume under %s", BrowseRoot)
	}
	return nil
}

// psUsedDisks lists every disk a VM of the node refers to, including parents and checkpoints.
const psUsedDisks = `{
Get-VM | ForEach-Object {$v=$_
$ds=@($v | Get-VMHardDiskDrive)+@($v | Get-VMSnapshot -ErrorAction SilentlyContinue | Get-VMHardDiskDrive)
foreach($d in $ds){$p=$d.Path
while($p){[pscustomobject]@{path=$p;vm=$v.Name;node=$env:COMPUTERNAME}
$p=if($p -match '\.a?vhdx?$'){(Get-VHD -Path $p -ErrorAction SilentlyContinue).ParentPath}else{$null}}}}
}`

// psImageHelpers defines, inside a node script block, how image folders are read and written.
const psImageHelpers = `
function Get-Meta($d){$m=@{hidden=$false;os=@{}};$f=Join-Path $d 'hvcm-images.json'
if(Test-Path -LiteralPath $f){try{$j=Get-Content -LiteralPath $f -Raw -Encoding UTF8 | ConvertFrom-Json;$m.hidden=[bool]$j.hidden;if($j.os){$j.os.psobject.Properties | ForEach-Object {$m.os[$_.Name]="$($_.Value)"}}}catch{}};$m}
function Set-Meta($d,$m){$m | ConvertTo-Json -Compress | Set-Content -LiteralPath (Join-Path $d 'hvcm-images.json') -Encoding UTF8}
function Test-ImageFolder($d){if(Test-Path -LiteralPath (Join-Path $d 'hvcm-images.json')){return -not (Get-Meta $d).hidden}
(Split-Path $d -Leaf) -eq 'hvcm-images' -and (Split-Path (Split-Path $d -Parent) -Parent) -eq 'C:\ClusterStorage' -and (Test-Path -LiteralPath $d)}
function Test-DiskFile($f){$f.Extension -in '.vhd','.vhdx'}
function Test-ImageName($d,$n){(Test-Path -LiteralPath (Join-Path $d ($n+'.vhd'))) -or (Test-Path -LiteralPath (Join-Path $d ($n+'.vhdx')))}
# Azure Local and Azure do not always name a disk after its format, so look at the file itself
function Get-DiskFormat($p){$head=New-Object byte[] 8
$fs=[IO.File]::Open($p,'Open','Read','ReadWrite');try{$null=$fs.Read($head,0,8)}finally{$fs.Dispose()}
if([Text.Encoding]::ASCII.GetString($head) -eq 'vhdxfile'){'vhdx'}else{'vhd'}}
function Get-SubFolders{Get-ChildItem C:\ClusterStorage -Directory | Where-Object {$_.Name -notmatch 'Infrastructure'} | ForEach-Object {
Get-ChildItem -LiteralPath $_.FullName -Directory -ErrorAction SilentlyContinue | ForEach-Object {$_;Get-ChildItem -LiteralPath $_.FullName -Directory -ErrorAction SilentlyContinue}} | Where-Object {$_.Name -ne '_work' -and $_.Name -ne 'System Volume Information'}}
`

// psUsedMap sets $used (disk path -> VM) from every node.
const psUsedMap = `$used=@{};Invoke-Command -ComputerName $nodes -ScriptBlock ` + psUsedDisks + ` | ForEach-Object {$used[$_.path.ToLower()]="$($_.vm) ($($_.node))"}
`

const psNeedNode = psUpNodes + `
if(-not $nodes.Count){throw "no cluster node is up"}
`

// psImages asks every node once. Only directly attached disks are reported as used, to keep the
// list fast; delete and rename check checkpoints and parent disks as well.
const psImages = psNeedNode + `$r=@(Invoke-Command -ComputerName $nodes -ScriptBlock{param($first)
Get-VM | ForEach-Object {$v=$_;$v | Get-VMHardDiskDrive | ForEach-Object {[pscustomobject]@{used=$_.Path;vm="$($v.Name) ($env:COMPUTERNAME)"}}}
if($env:COMPUTERNAME -ne $first){return}
` + psImageHelpers + `
$dirs=@(Get-Item 'C:\ClusterStorage\*\hvcm-images','C:\ClusterStorage\*\*\hvcm-images.json','C:\ClusterStorage\*\*\*\hvcm-images.json' -ErrorAction SilentlyContinue | ForEach-Object {if($_.PSIsContainer){$_.FullName}else{$_.DirectoryName}} | Sort-Object -Unique | Where-Object {$_ -notmatch '\\Infrastructure' -and (Test-ImageFolder $_)})
foreach($d in $dirs){
$m=Get-Meta $d
$files=@(Get-ChildItem -LiteralPath $d -File | Where-Object {Test-DiskFile $_})
[pscustomobject]@{folder=$d;volume=($d -split '\\')[0..2] -join '\';count=$files.Count}
foreach($f in $files){$max=0;try{$max=[int64][math]::Ceiling((Get-VHD -Path $f.FullName -ErrorAction Stop).Size/1GB)}catch{}
[pscustomobject]@{image=$f.BaseName;path=$f.FullName;dir=$d;os="$($m.os[$f.BaseName])";sizeMB=[int64]($f.Length/1MB);maxGB=$max;modified=$f.LastWriteTime.ToString('yyyy-MM-dd HH:mm')}}}
} -ArgumentList $nodes[0])
$used=@{};$r | Where-Object {$_.used} | ForEach-Object {$used[$_.used.ToLower()]=$_.vm}
$folders=@($r | Where-Object {$_.folder} | ForEach-Object {[pscustomobject]@{path=$_.folder;volume=$_.volume;count=$_.count}})
$images=@($r | Where-Object {$_.image} | ForEach-Object {[pscustomobject]@{name=$_.image;path=$_.path;folder=$_.dir;os=$_.os;sizeMB=$_.sizeMB;maxGB=$_.maxGB;modified=$_.modified;usedBy="$($used[$_.path.ToLower()])"}})
ConvertTo-Json -Compress -Depth 4 -InputObject @{folders=$folders;images=$images}`
const psImageFolderAdd = psNeedNode + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($paths)
$ErrorActionPreference='Stop'
` + psImageHelpers + `
foreach($p in $paths){
$vol=($p -split '\\')[0..2] -join '\'
if(-not (Test-Path -LiteralPath $vol)){throw "NOTFOUND: $vol"}
[IO.Directory]::CreateDirectory($p) | Out-Null
$m=Get-Meta $p;$m.hidden=$false;Set-Meta $p $m}
} -ArgumentList (,@($a.paths))
'{}'`

const psImageFolderRemove = psNeedNode + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($p)
$ErrorActionPreference='Stop'
` + psImageHelpers + `
if(-not (Test-ImageFolder $p)){throw "NOTFOUND: $p is not an image folder"}
$m=Get-Meta $p;$m.hidden=$true;Set-Meta $p $m} -ArgumentList $a.path
'{}'`

const psImageDelete = psNeedNode + psUsedMap + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($p,$used)
$ErrorActionPreference='Stop'
` + psImageHelpers + `
$d=Split-Path $p -Parent
if(-not (Test-ImageFolder $d) -or -not (Test-Path -LiteralPath $p -PathType Leaf)){throw "NOTFOUND: $p"}
if($used[$p.ToLower()]){throw "CONFLICT: the disk is used by $($used[$p.ToLower()])"}
Remove-Item -LiteralPath $p -Force
$m=Get-Meta $d;$m.os.Remove([IO.Path]::GetFileNameWithoutExtension($p));Set-Meta $d $m} -ArgumentList $a.path,$used
'{}'`

const psImageUpdate = psNeedNode + psUsedMap + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($p,$name,$os,$used)
$ErrorActionPreference='Stop'
` + psImageHelpers + `
$d=Split-Path $p -Parent
if(-not (Test-ImageFolder $d) -or -not (Test-Path -LiteralPath $p -PathType Leaf)){throw "NOTFOUND: $p"}
$old=[IO.Path]::GetFileNameWithoutExtension($p)
if($name -cne $old){
if($used[$p.ToLower()]){throw "CONFLICT: the disk is used by $($used[$p.ToLower()])"}
if($name -ne $old -and (Test-ImageName $d $name)){throw "CONFLICT: the image $name already exists"}
Rename-Item -LiteralPath $p -NewName ($name+[IO.Path]::GetExtension($p))}
$m=Get-Meta $d;$m.os.Remove($old);if($os){$m.os[$name]=$os};Set-Meta $d $m} -ArgumentList $a.path,$a.name,$a.os,$used
'{}'`

// psImageVM copies the boot disk of a stopped VM, generalizes the copy in a temporary VM that is
// never connected to a network, and keeps only the VHDX.
const psImageVM = `$ErrorActionPreference='Stop'
Invoke-Command -ComputerName $f.node -ScriptBlock{param($id,$s,$user,$pass)
$ErrorActionPreference='Stop'
` + psImageHelpers + `
$src=Get-VM -Id ([guid]$id) -ErrorAction SilentlyContinue;if(-not $src){throw "STALE: vm moved"}
if($src.State -ne 'Off'){throw "CONFLICT: shut down $($src.Name) before making an image (current state: $($src.State))"}
$gen=$src.Generation
$drives=@(Get-VMHardDiskDrive -VM $src)
if(-not $drives.Count){throw "CONFLICT: $($src.Name) has no virtual hard disk"}
$os=@($drives | Sort-Object {"$($_.ControllerType)" -ne 'IDE'},ControllerNumber,ControllerLocation)[0]
$fw=$null
if($gen -eq 2){$os=$drives[0];$fw=Get-VMFirmware -VM $src
$boot=@($fw.BootOrder | Where-Object {$_.Device -is [Microsoft.HyperV.PowerShell.HardDiskDrive]} | Select-Object -First 1)
if($boot.Count){$m=@($drives | Where-Object {$_.Path -eq $boot[0].Device.Path});if($m.Count){$os=$m[0]}}}
if($os.Path -notmatch '\.a?vhdx?$'){throw "CONFLICT: the boot disk is not a virtual hard disk file"}
$folder=$s.folder
if($folder){
if(-not (Test-ImageFolder $folder)){throw "NOTFOUND: $folder is not an image folder"}
$base=($folder -split '\\')[0..2] -join '\'}
else{
if($os.Path -match '^([A-Za-z]:\\ClusterStorage\\[^\\]+)\\'){$base=$Matches[1]}else{throw "CONFLICT: the boot disk is not on a cluster shared volume; choose an image folder"}
if($base -match 'Infrastructure'){throw "BADREQUEST: Infrastructure volumes are reserved"}
$folder=Join-Path $base 'hvcm-images'}
$ext=Get-DiskFormat $os.Path
$to=Join-Path $folder ($s.name+'.'+$ext)
if(Test-ImageName $folder $s.name){throw "CONFLICT: the image $($s.name) already exists"}
$tmp="hvcm-img-$($s.name)"
if(Get-VM -Name $tmp -ErrorAction SilentlyContinue){throw "CONFLICT: $tmp already exists; an image of this name is being made"}
$mem=Get-VMMemory -VM $src
$need=(Get-Item -LiteralPath $os.Path).Length+1GB
if(-not $s.sysprepped){
$need+=$mem.Startup
$free=(Get-CimInstance Win32_OperatingSystem).FreePhysicalMemory*1KB
if($free -lt $mem.Startup+512MB){throw "CONFLICT: not enough free memory on $env:COMPUTERNAME to run Sysprep ($([math]::Round($mem.Startup/1GB,1)) GB needed, $([math]::Round($free/1GB,1)) GB free)"}}
$csv=Get-ClusterSharedVolume | Where-Object {"$base\".StartsWith("$($_.SharedVolumeInfo[0].FriendlyVolumeName)\",[StringComparison]::OrdinalIgnoreCase)} | Select-Object -First 1
if($csv -and $csv.SharedVolumeInfo[0].Partition.FreeSpace -lt $need){throw "CONFLICT: not enough free space on $base (need about $([math]::Ceiling($need/1GB)) GB)"}
$work=Join-Path $folder ('_work\'+[guid]::NewGuid().ToString('N'))
$vm=$null
try{
New-Item -ItemType Directory -Force -Path $work | Out-Null
$disk=Join-Path $work ($s.name+'.'+$ext)
if($os.Path -match '\.avhdx?$' -or (Get-VHD -Path $os.Path -ErrorAction SilentlyContinue).ParentPath){Convert-VHD -Path $os.Path -DestinationPath $disk -VHDType Dynamic}else{Copy-Item -LiteralPath $os.Path -Destination $disk}
if(-not $s.sysprepped){
$vm=New-VM -Name $tmp -Generation $gen -MemoryStartupBytes $mem.Startup -Path $work -VHDPath $disk
Set-VM -VM $vm -AutomaticStartAction Nothing -AutomaticStopAction TurnOff
Set-VMProcessor -VM $vm -Count (Get-VMProcessor -VM $src).Count
if($gen -eq 2){
if("$($fw.SecureBoot)" -eq 'On'){Set-VMFirmware -VM $vm -EnableSecureBoot On -SecureBootTemplate $fw.SecureBootTemplate}else{Set-VMFirmware -VM $vm -EnableSecureBoot Off}
Set-VMFirmware -VM $vm -FirstBootDevice (Get-VMHardDiskDrive -VM $vm | Select-Object -First 1)
if((Get-VMSecurity -VM $src).TpmEnabled){Set-VMKeyProtector -VM $vm -NewLocalKeyProtector;Enable-VMTPM -VM $vm}}
Start-VM -VM $vm
` + psGuestSignIn + `
Invoke-Command -Session $ps -ScriptBlock ` + psGuestSysprep + `
Invoke-Command -Session $ps -ScriptBlock{shutdown.exe /s /t 5}
Remove-PSSession $ps
$end=(Get-Date).AddMinutes(10)
while((Get-VM -Id $vm.Id).State -ne 'Off'){if((Get-Date) -gt $end){throw "the guest did not shut down after Sysprep"};Start-Sleep -Seconds 5}
Remove-VM -VM $vm -Force;$vm=$null}
if(Test-ImageName $folder $s.name){throw "CONFLICT: the image $($s.name) already exists"}
Move-Item -LiteralPath $disk -Destination $to
$meta=Get-Meta $folder;$meta.hidden=$false;$meta.os[$s.name]=$(if($s.os){$s.os}else{'windows'});Set-Meta $folder $meta
}catch{$m=$_.Exception.Message -replace '^(CONFLICT: )',''
throw "CONFLICT: the image was not made ($($src.Name) is unchanged): $m"}
finally{
if($vm){Stop-VM -VM $vm -TurnOff -Force -ErrorAction SilentlyContinue;Remove-VM -VM $vm -Force -ErrorAction SilentlyContinue}
foreach($i in 1..5){Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue;if(-not (Test-Path -LiteralPath $work)){break};Start-Sleep -Seconds 3}
$w=Join-Path $folder '_work';if((Test-Path -LiteralPath $w) -and -not (Get-ChildItem -LiteralPath $w -Force)){Remove-Item -LiteralPath $w -Force -ErrorAction SilentlyContinue}}
} -ArgumentList $a.id,$a.spec,$a.spec.guestUser,$a.guestPassword
'{}'`

func (p *PowerShell) Images(ctx context.Context) (ImageLibrary, error) {
	lib := ImageLibrary{Folders: []ImageFolder{}, Images: []Image{}}
	b, err := p.run(ctx, psImages, nil)
	if err != nil {
		return lib, err
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &lib); err != nil {
		return lib, fmt.Errorf("decode images: %w", err)
	}
	return lib, nil
}

// AddImageFolders creates the folders that do not exist and makes them image folders.
func (p *PowerShell) AddImageFolders(ctx context.Context, paths []string) error {
	if err := CheckImageFolders(paths); err != nil {
		return err
	}
	_, err := p.run(ctx, psImageFolderAdd, map[string]any{"paths": paths})
	return err
}

func CheckImageFolders(paths []string) error {
	if len(paths) == 0 || len(paths) > 100 {
		return badRequest("choose 1-100 folders")
	}
	for _, path := range paths {
		if err := CheckImageFolder(path); err != nil {
			return err
		}
	}
	return nil
}

// RemoveImageFolder takes a folder off the list; its files stay.
func (p *PowerShell) RemoveImageFolder(ctx context.Context, path string) error {
	if err := CheckImageFolder(path); err != nil {
		return err
	}
	_, err := p.run(ctx, psImageFolderRemove, map[string]any{"path": path})
	return err
}

func (p *PowerShell) DeleteImage(ctx context.Context, path string) error {
	if err := CheckImagePath(path); err != nil {
		return err
	}
	_, err := p.run(ctx, psImageDelete, map[string]any{"path": path})
	return err
}

// CheckImageUpdate validates a rename and/or OS change of an image.
func CheckImageUpdate(path, name, os string) error {
	if err := CheckImagePath(path); err != nil {
		return err
	}
	current := strings.TrimSuffix(path[strings.LastIndex(path, `\`)+1:], diskExt(path))
	if name != current && !validImageName(name) {
		return badRequest("invalid image name (letters, digits, space . _ -)")
	}
	if os != "" && os != OSWindows && os != OSLinux {
		return badRequest("OS must be windows or linux")
	}
	return nil
}

func (p *PowerShell) UpdateImage(ctx context.Context, path, name, os string) error {
	if err := CheckImageUpdate(path, name, os); err != nil {
		return err
	}
	_, err := p.run(ctx, psImageUpdate, map[string]any{"path": path, "name": name, "os": os})
	return err
}

// CreateImage makes an image from a stopped VM. Copy and Sysprep outlive the normal job limit.
func (p *PowerShell) CreateImage(ctx context.Context, vmID string, s ImageSpec) error {
	if !idPattern.MatchString(vmID) || strings.HasPrefix(vmID, "cg-") {
		return badRequest("invalid vm id")
	}
	if err := s.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Hour)
	defer cancel()
	// the password travels under its own key so the operation log masks it
	password := s.GuestPassword
	s.GuestPassword = ""
	_, err := p.runVM(ctx, psFindVM+"\n"+psImageVM, map[string]any{"id": vmID, "spec": s, "guestPassword": password})
	return err
}
