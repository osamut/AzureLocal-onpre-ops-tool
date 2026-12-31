package backend

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

func (m *Mock) Images(context.Context) (ImageLibrary, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	lib := ImageLibrary{Folders: []ImageFolder{}, Images: append([]Image{}, m.images...)}
	for _, f := range m.folders {
		n := 0
		for _, i := range m.images {
			if i.Folder == f {
				n++
			}
		}
		lib.Folders = append(lib.Folders, ImageFolder{Path: f, Volume: f[:strings.LastIndex(f, `\`)], Count: n})
	}
	return lib, nil
}

func (m *Mock) AddImageFolders(_ context.Context, paths []string) error {
	if err := CheckImageFolders(paths); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range paths {
		if !slices.Contains(m.folders, p) {
			m.folders = append(m.folders, p)
		}
	}
	return nil
}

func (m *Mock) RemoveImageFolder(_ context.Context, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.Index(m.folders, path)
	if i < 0 {
		return fmt.Errorf("folder %q: %w", path, ErrNotFound)
	}
	m.folders = slices.Delete(m.folders, i, i+1)
	m.images = slices.DeleteFunc(m.images, func(img Image) bool { return img.Folder == path })
	return nil
}

func (m *Mock) CreateImage(_ context.Context, vmID string, s ImageSpec) error {
	if err := s.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.vms {
		if v.ID != vmID {
			continue
		}
		if v.State != "Off" {
			return fmt.Errorf("shut down %s before making an image: %w", v.Name, ErrConflict)
		}
		folder := s.Folder
		if folder == "" {
			folder = BrowseRoot + `\Volume1\` + ImageDirName
		}
		path := folder + `\` + s.Name + ".vhdx"
		if m.imageIndex(path) >= 0 {
			return fmt.Errorf("image %q: %w", s.Name, ErrConflict)
		}
		if !slices.Contains(m.folders, folder) {
			m.folders = append(m.folders, folder)
		}
		os := s.OS
		if os == "" {
			os = OSWindows
		}
		m.images = append(m.images, Image{Name: s.Name, Path: path, Folder: folder, OS: os, SizeMB: 9216, MaxGB: 60, Modified: "2026-01-01 00:00"})
		return nil
	}
	return fmt.Errorf("vm %q: %w", vmID, ErrNotFound)
}

func (m *Mock) imageIndex(path string) int {
	return slices.IndexFunc(m.images, func(i Image) bool { return strings.EqualFold(i.Path, path) })
}

func (m *Mock) UpdateImage(_ context.Context, path, name, os string) error {
	if err := CheckImageUpdate(path, name, os); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.imageIndex(path)
	if i < 0 {
		return fmt.Errorf("image %q: %w", path, ErrNotFound)
	}
	to := m.images[i].Folder + `\` + name + diskExt(path)
	if j := m.imageIndex(to); j >= 0 && j != i {
		return fmt.Errorf("image %q: %w", name, ErrConflict)
	}
	m.images[i].Name, m.images[i].Path, m.images[i].OS = name, to, os
	return nil
}

func (m *Mock) DeleteImage(_ context.Context, path string) error {
	if err := CheckImagePath(path); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.imageIndex(path)
	if i < 0 {
		return fmt.Errorf("image %q: %w", path, ErrNotFound)
	}
	m.images = slices.Delete(m.images, i, i+1)
	return nil
}
