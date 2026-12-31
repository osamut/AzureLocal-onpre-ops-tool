package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// An ISO folder is a folder the administrator chose; it holds the marker file hvcm-isos.json.
// Only the ISO files directly in those folders are listed, so that the media Azure Local keeps
// for itself never shows up.

// ISOFolder is a folder registered for ISO files.
type ISOFolder struct {
	Path   string `json:"path"`
	Volume string `json:"volume"`
	Count  int    `json:"count"`
}

// ISOImage is an installation media file in an ISO folder.
type ISOImage struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	SizeMB   int64  `json:"sizeMB"`
	Modified string `json:"modified"`
	UsedBy   string `json:"usedBy"` // VM that has it in a DVD drive
}

// ISOLibrary is every ISO folder and the files in them.
type ISOLibrary struct {
	Folders []ISOFolder `json:"folders"`
	ISOs    []ISOImage  `json:"isos"`
}

// CheckISOPath accepts an .iso file in a folder that can be an ISO folder. Whether the folder
// is registered is checked on the node.
func CheckISOPath(p string) error {
	n, err := NormalizeBrowsePath(p)
	if err != nil || n != p || !strings.HasSuffix(strings.ToLower(n), ".iso") || CheckImageFolder(n[:strings.LastIndex(n, `\`)]) != nil {
		return badRequest("not a managed ISO file")
	}
	return nil
}

// CheckISORename validates the new name (without extension) of an ISO file.
func CheckISORename(path, name string) error {
	if err := CheckISOPath(path); err != nil {
		return err
	}
	if !validImageName(name) {
		return badRequest("invalid name (letters, digits, space . _ -)")
	}
	return nil
}

// psMounted sets $used (ISO path -> VM) from every node.
const psMounted = `$used=@{};Invoke-Command -ComputerName $nodes -ScriptBlock{Get-VM | ForEach-Object {$v=$_;$v | Get-VMDvdDrive | Where-Object {$_.Path} | ForEach-Object {[pscustomobject]@{path=$_.Path;vm="$($v.Name) ($env:COMPUTERNAME)"}}}} | ForEach-Object {$used[$_.path.ToLower()]=$_.vm}
`

const psISOs = psNeedNode + psMounted + `$r=@(Invoke-Command -ComputerName $nodes[0] -ScriptBlock{
$dirs=@(Get-Item 'C:\ClusterStorage\*\*\hvcm-isos.json','C:\ClusterStorage\*\*\*\hvcm-isos.json' -ErrorAction SilentlyContinue | ForEach-Object {$_.DirectoryName} | Sort-Object -Unique | Where-Object {$_ -notmatch '\\Infrastructure'})
foreach($d in $dirs){
$files=@(Get-ChildItem -LiteralPath $d -File | Where-Object {$_.Extension -eq '.iso'})
[pscustomobject]@{folder=$d;volume=($d -split '\\')[0..2] -join '\';count=$files.Count}
foreach($f in $files){[pscustomobject]@{iso=$f.BaseName;path=$f.FullName;sizeMB=[int64]($f.Length/1MB);modified=$f.LastWriteTime.ToString('yyyy-MM-dd HH:mm')}}}})
$folders=@($r | Where-Object {$_.folder} | ForEach-Object {[pscustomobject]@{path=$_.folder;volume=$_.volume;count=$_.count}})
$isos=@($r | Where-Object {$_.iso} | ForEach-Object {[pscustomobject]@{name=$_.iso;path=$_.path;sizeMB=$_.sizeMB;modified=$_.modified;usedBy="$($used[$_.path.ToLower()])"}})
ConvertTo-Json -Compress -Depth 4 -InputObject @{folders=$folders;isos=$isos}`

const psISOFolderAdd = psNeedNode + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($paths)
$ErrorActionPreference='Stop'
foreach($p in $paths){
$vol=($p -split '\\')[0..2] -join '\'
if(-not (Test-Path -LiteralPath $vol)){throw "NOTFOUND: $vol"}
[IO.Directory]::CreateDirectory($p) | Out-Null
Set-Content -LiteralPath (Join-Path $p 'hvcm-isos.json') -Value '{}' -Encoding UTF8}
} -ArgumentList (,@($a.paths))
'{}'`

const psISOFolderRemove = psNeedNode + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($p)
$ErrorActionPreference='Stop'
$m=Join-Path $p 'hvcm-isos.json'
if(-not (Test-Path -LiteralPath $m)){throw "NOTFOUND: $p is not an ISO folder"}
Remove-Item -LiteralPath $m -Force} -ArgumentList $a.path
'{}'`

const psISOCheck = `$ErrorActionPreference='Stop'
if(-not (Test-Path -LiteralPath $p -PathType Leaf) -or -not (Test-Path -LiteralPath (Join-Path (Split-Path $p -Parent) 'hvcm-isos.json'))){throw "NOTFOUND: $p"}
if($used[$p.ToLower()]){throw "CONFLICT: the ISO is mounted by $($used[$p.ToLower()])"}
`

const psISORename = psNeedNode + psMounted + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($p,$name,$used)
` + psISOCheck + `if($name -ne [IO.Path]::GetFileNameWithoutExtension($p) -and (Test-Path -LiteralPath (Join-Path (Split-Path $p -Parent) ($name+'.iso')))){throw "CONFLICT: $name.iso already exists"}
Rename-Item -LiteralPath $p -NewName ($name+'.iso')} -ArgumentList $a.path,$a.name,$used
'{}'`

const psISODelete = psNeedNode + psMounted + `Invoke-Command -ComputerName $nodes[0] -ScriptBlock{param($p,$used)
` + psISOCheck + `Remove-Item -LiteralPath $p -Force} -ArgumentList $a.path,$used
'{}'`

func (p *PowerShell) ISOs(ctx context.Context) (ISOLibrary, error) {
	lib := ISOLibrary{Folders: []ISOFolder{}, ISOs: []ISOImage{}}
	b, err := p.run(ctx, psISOs, nil)
	if err != nil {
		return lib, err
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &lib); err != nil {
		return lib, fmt.Errorf("decode isos: %w", err)
	}
	return lib, nil
}

// AddISOFolders creates the folders that do not exist and registers them for ISO files.
func (p *PowerShell) AddISOFolders(ctx context.Context, paths []string) error {
	if err := CheckImageFolders(paths); err != nil {
		return err
	}
	_, err := p.run(ctx, psISOFolderAdd, map[string]any{"paths": paths})
	return err
}

// RemoveISOFolder takes a folder off the list; its files stay.
func (p *PowerShell) RemoveISOFolder(ctx context.Context, path string) error {
	if err := CheckImageFolder(path); err != nil {
		return err
	}
	_, err := p.run(ctx, psISOFolderRemove, map[string]any{"path": path})
	return err
}

func (p *PowerShell) RenameISO(ctx context.Context, path, name string) error {
	if err := CheckISORename(path, name); err != nil {
		return err
	}
	_, err := p.run(ctx, psISORename, map[string]any{"path": path, "name": name})
	return err
}

func (p *PowerShell) DeleteISO(ctx context.Context, path string) error {
	if err := CheckISOPath(path); err != nil {
		return err
	}
	_, err := p.run(ctx, psISODelete, map[string]any{"path": path})
	return err
}
