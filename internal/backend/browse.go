package backend

import (
	"context"
	"regexp"
	"strings"
)

// BrowseRoot is the only tree the file browser may list (cluster shared volumes).
const BrowseRoot = `C:\ClusterStorage`

// FileEntry is a sub-folder or ISO file.
type FileEntry struct {
	Name   string `json:"name"`
	Dir    bool   `json:"dir"`
	SizeMB int64  `json:"sizeMB"`
}

// Listing is the content of one folder.
type Listing struct {
	Path    string      `json:"path"`
	Parent  string      `json:"parent"` // empty at the root
	Entries []FileEntry `json:"entries"`
}

var browseSeg = regexp.MustCompile(`^[^\\/:*?"<>|]+$`)

// NormalizeBrowsePath validates dir (empty = root) and keeps it under BrowseRoot.
func NormalizeBrowsePath(dir string) (string, error) {
	dir = strings.TrimRight(strings.TrimSpace(dir), `\`)
	if dir == "" {
		return BrowseRoot, nil
	}
	if len(dir) < len(BrowseRoot) || !strings.EqualFold(dir[:len(BrowseRoot)], BrowseRoot) {
		return "", badRequest("path must be under %s", BrowseRoot)
	}
	rest := dir[len(BrowseRoot):]
	if rest == "" {
		return BrowseRoot, nil
	}
	if rest[0] != '\\' {
		return "", badRequest("invalid path")
	}
	for _, seg := range strings.Split(rest[1:], `\`) {
		if seg == "." || seg == ".." || !browseSeg.MatchString(seg) {
			return "", badRequest("invalid path")
		}
	}
	return dir, nil
}

// CheckClusterPath accepts an empty value (= default) or a path inside a cluster shared volume.
// UNC paths, other drives and ".." segments are rejected.
func CheckClusterPath(p string) error {
	if p == "" {
		return nil
	}
	n, err := NormalizeBrowsePath(p)
	if err != nil || n == BrowseRoot {
		return badRequest("path must be inside a volume under %s", BrowseRoot)
	}
	return nil
}

func browseParent(dir string) string {
	if dir == BrowseRoot {
		return ""
	}
	return dir[:strings.LastIndex(dir, `\`)]
}

const psBrowse = `$r=Invoke-Command -ComputerName $a.node -ScriptBlock{param($p)
Get-ChildItem -LiteralPath $p -Force -ErrorAction Stop | Where-Object {$_.PSIsContainer -or $_.Extension -eq '.iso'} | Sort-Object @{e={-not $_.PSIsContainer}},Name | ForEach-Object {[pscustomobject]@{name=$_.Name;dir=[bool]$_.PSIsContainer;sizeMB=[int64]($(if($_.PSIsContainer){0}else{$_.Length})/1MB)}}} -ArgumentList $a.path
@($r) | Where-Object {$_} | Select-Object name,dir,sizeMB` + jsonTail

// BrowseFiles lists folders and ISO files under the cluster shared volumes.
func (p *PowerShell) BrowseFiles(ctx context.Context, node, dir string) (Listing, error) {
	if !nodePattern.MatchString(node) {
		return Listing{}, badRequest("invalid node")
	}
	dir, err := NormalizeBrowsePath(dir)
	if err != nil {
		return Listing{}, err
	}
	b, err := p.run(ctx, psBrowse, map[string]string{"node": node, "path": dir})
	if err != nil {
		return Listing{}, err
	}
	entries, err := decodeList[FileEntry](b)
	if err != nil {
		return Listing{}, err
	}
	return Listing{Path: dir, Parent: browseParent(dir), Entries: entries}, nil
}

// BrowseFiles returns a fixed fake tree.
func (m *Mock) BrowseFiles(_ context.Context, _, dir string) (Listing, error) {
	dir, err := NormalizeBrowsePath(dir)
	if err != nil {
		return Listing{}, err
	}
	tree := map[string][]FileEntry{
		BrowseRoot:                        {{Name: "UserStorage_1", Dir: true}, {Name: "UserStorage_2", Dir: true}},
		BrowseRoot + `\UserStorage_1`:     {{Name: "iso", Dir: true}},
		BrowseRoot + `\UserStorage_1\iso`: {{Name: "ws2025.iso", SizeMB: 5200}, {Name: "ubuntu.iso", SizeMB: 2900}},
		BrowseRoot + `\UserStorage_2`:     nil,
	}
	e, ok := tree[dir]
	if !ok {
		return Listing{}, ErrNotFound
	}
	return Listing{Path: dir, Parent: browseParent(dir), Entries: e}, nil
}
