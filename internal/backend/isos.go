package backend

import "context"

// psFindISOs lists every ISO file on the cluster shared volumes in one remote call, so the user
// does not wait for one call per folder. The infrastructure volume is large and is left to the
// folder browser.
const psFindISOs = `$r=Invoke-Command -ComputerName $a.node -ScriptBlock{
Get-ChildItem -LiteralPath 'C:\ClusterStorage' -ErrorAction Stop | Where-Object {$_.Name -notmatch '^(Infrastructure_|ClusterPerformanceHistory)'} |
ForEach-Object {Get-ChildItem -LiteralPath $_.FullName -Filter *.iso -Recurse -Depth 3 -ErrorAction SilentlyContinue} |
Where-Object {-not $_.PSIsContainer -and $_.Extension -eq '.iso'} | Select-Object -First 500 |
ForEach-Object {[pscustomobject]@{name=$_.FullName;dir=$false;sizeMB=[int64]($_.Length/1MB)}}}
@($r) | Where-Object {$_} | Sort-Object name | Select-Object name,dir,sizeMB` + jsonTail

// FindISOs returns all ISO files; Name is the full path.
func (p *PowerShell) FindISOs(ctx context.Context, node string) ([]FileEntry, error) {
	if !nodePattern.MatchString(node) {
		return nil, badRequest("invalid node")
	}
	b, err := p.run(ctx, psFindISOs, map[string]string{"node": node})
	if err != nil {
		return nil, err
	}
	return decodeList[FileEntry](b)
}

// FindISOs returns the ISO files of the fake tree.
func (m *Mock) FindISOs(ctx context.Context, node string) ([]FileEntry, error) {
	dir := BrowseRoot + `\UserStorage_1\iso`
	l, err := m.BrowseFiles(ctx, node, dir)
	if err != nil {
		return nil, err
	}
	out := []FileEntry{}
	for _, e := range l.Entries {
		e.Name = dir + `\` + e.Name
		out = append(out, e)
	}
	return out, nil
}
