package backend

import (
	"context"
	"strings"
)

// TreeEntry is a folder or a disk / ISO file under a user volume. P is relative to BrowseRoot.
type TreeEntry struct {
	P      string `json:"p"`
	Dir    bool   `json:"d"`
	SizeMB int64  `json:"s"`
}

// psTree reads the whole folder structure in one call, so that the pickers can move between
// folders without asking the cluster again. The infrastructure volume is left out.
const psTree = `$r=Invoke-Command -ComputerName $a.node -ScriptBlock{
$root='C:\ClusterStorage'
Get-ChildItem -LiteralPath $root -ErrorAction Stop | Where-Object {$_.PSIsContainer -and $_.Name -notmatch '^(Infrastructure|ClusterPerformanceHistory)'} | ForEach-Object {$_;Get-ChildItem -LiteralPath $_.FullName -Recurse -Depth 4 -ErrorAction SilentlyContinue} |
Where-Object {$_.FullName -notmatch '\\(_work|System Volume Information)(\\|$)' -and ($_.PSIsContainer -or $_.Extension -in '.vhd','.vhdx','.iso')} | Select-Object -First 8000 |
ForEach-Object {[pscustomobject]@{p=$_.FullName.Substring($root.Length+1);d=[bool]$_.PSIsContainer;s=[int64]($(if($_.PSIsContainer){0}else{$_.Length})/1MB)}}}
@($r) | Where-Object {$_} | Select-Object p,d,s` + jsonTail

// Tree returns every folder and disk / ISO file of the user volumes.
func (p *PowerShell) Tree(ctx context.Context, node string) ([]TreeEntry, error) {
	if !nodePattern.MatchString(node) {
		return nil, badRequest("invalid node")
	}
	b, err := p.run(ctx, psTree, map[string]string{"node": node})
	if err != nil {
		return nil, err
	}
	return decodeList[TreeEntry](b)
}

// Tree returns a fixed fake structure.
func (m *Mock) Tree(context.Context, string) ([]TreeEntry, error) {
	out := []TreeEntry{}
	for _, s := range strings.Split(`UserStorage_1/,UserStorage_1/iso/,UserStorage_1/iso/ws2025.iso:5200,UserStorage_1/iso/ubuntu.iso:2900,UserStorage_1/old-vm/,UserStorage_1/old-vm/data.vhd:4096,UserStorage_1/old-vm/old-vm.vhdx:12288,UserStorage_2/,Volume1/,Volume1/gold/,Volume1/templates/`, ",") {
		path, size, file := strings.Cut(s, ":")
		e := TreeEntry{P: strings.ReplaceAll(strings.TrimSuffix(path, "/"), "/", `\`), Dir: !file}
		for _, c := range size {
			e.SizeMB = e.SizeMB*10 + int64(c-'0')
		}
		out = append(out, e)
	}
	return out, nil
}
