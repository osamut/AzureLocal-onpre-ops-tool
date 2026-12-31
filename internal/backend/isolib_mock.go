package backend

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// The mock keeps changes to its two ISO files in isoChanged (original path -> new path, "" = deleted).
func (m *Mock) ISOs(context.Context) (ISOLibrary, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	lib := ISOLibrary{Folders: []ISOFolder{}, ISOs: []ISOImage{}}
	for _, f := range m.isoFolders {
		lib.Folders = append(lib.Folders, ISOFolder{Path: f, Volume: f[:strings.LastIndex(f, `\`)]})
	}
	for _, i := range []ISOImage{
		{Path: BrowseRoot + `\UserStorage_1\iso\ws2025.iso`, SizeMB: 5200, Modified: "2026-01-01 00:00"},
		{Path: BrowseRoot + `\UserStorage_1\iso\ubuntu.iso`, SizeMB: 2900, Modified: "2026-01-02 00:00", UsedBy: "web-01 (HV-NODE1)"},
	} {
		if to, ok := m.isoChanged[i.Path]; ok {
			i.Path = to
		}
		if i.Path == "" {
			continue
		}
		n := strings.LastIndex(i.Path, `\`)
		if f := slices.Index(m.isoFolders, i.Path[:n]); f >= 0 {
			i.Name = i.Path[n+1 : len(i.Path)-len(".iso")]
			lib.ISOs = append(lib.ISOs, i)
			lib.Folders[f].Count++
		}
	}
	return lib, nil
}

func (m *Mock) AddISOFolders(_ context.Context, paths []string) error {
	if err := CheckImageFolders(paths); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range paths {
		if !slices.Contains(m.isoFolders, p) {
			m.isoFolders = append(m.isoFolders, p)
		}
	}
	return nil
}

func (m *Mock) RemoveISOFolder(_ context.Context, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.Index(m.isoFolders, path)
	if i < 0 {
		return fmt.Errorf("folder %q: %w", path, ErrNotFound)
	}
	m.isoFolders = slices.Delete(m.isoFolders, i, i+1)
	return nil
}

func (m *Mock) changeISO(path, to string) error {
	lib, _ := m.ISOs(context.Background())
	i := slices.IndexFunc(lib.ISOs, func(x ISOImage) bool { return x.Path == path })
	if i < 0 {
		return fmt.Errorf("iso %q: %w", path, ErrNotFound)
	}
	if u := lib.ISOs[i].UsedBy; u != "" {
		return fmt.Errorf("the ISO is mounted by %s: %w", u, ErrConflict)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isoChanged == nil {
		m.isoChanged = map[string]string{}
	}
	for from, now := range m.isoChanged {
		if now == path {
			m.isoChanged[from] = to
			return nil
		}
	}
	m.isoChanged[path] = to
	return nil
}

func (m *Mock) RenameISO(_ context.Context, path, name string) error {
	if err := CheckISORename(path, name); err != nil {
		return err
	}
	return m.changeISO(path, path[:strings.LastIndex(path, `\`)+1]+name+".iso")
}

func (m *Mock) DeleteISO(_ context.Context, path string) error {
	if err := CheckISOPath(path); err != nil {
		return err
	}
	return m.changeISO(path, "")
}
