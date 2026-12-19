package backend

import (
	"context"
	"errors"
	"testing"
)

func TestVolumeSpecValidate(t *testing.T) {
	ok := VolumeSpec{Name: "UserStorage_3", SizeGB: 100, Resiliency: "Mirror", FileSystem: "CSVFS_ReFS"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []VolumeSpec{
		{Name: "a b", SizeGB: 1, Resiliency: "Mirror", FileSystem: "CSVFS_ReFS"},
		{Name: "x", SizeGB: 0, Resiliency: "Mirror", FileSystem: "CSVFS_ReFS"},
		{Name: "x", SizeGB: 1, Resiliency: "Raid", FileSystem: "CSVFS_ReFS"},
		{Name: "x", SizeGB: 1, Resiliency: "Mirror", FileSystem: "FAT"},
		{Name: "x", SizeGB: 1, Resiliency: "Mirror", FileSystem: "CSVFS_ReFS", Owner: "n; rm"},
	} {
		if !errors.Is(bad.Validate(), ErrBadRequest) {
			t.Errorf("expected bad request for %+v", bad)
		}
	}
}

func TestMockVolumeAndVSwitch(t *testing.T) {
	m, ctx := NewMock(), context.Background()
	v := VolumeSpec{Name: "Vol9", SizeGB: 10, Resiliency: "Mirror", FileSystem: "CSVFS_ReFS"}
	if err := m.CreateVolume(ctx, v); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateVolume(ctx, v); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	sp := VSwitchSpec{Name: "Lab", Type: "External", Adapters: []string{"Intel-I350-2"}, AllNodes: true}
	if err := m.CreateVSwitch(ctx, sp); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateVSwitch(ctx, sp); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	if err := m.DeleteVSwitch(ctx, "HV-NODE1", "Lab"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteVSwitch(ctx, "HV-NODE1", "Lab"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	if (VSwitchSpec{Name: "x", Type: "External", Node: "n"}).Validate() == nil {
		t.Error("external without adapters must fail")
	}
}

func TestMockSettings(t *testing.T) {
	m, ctx := NewMock(), context.Background()
	h, err := m.HostSettings(ctx, "HV-NODE1")
	if err != nil {
		t.Fatal(err)
	}
	h.MaxLiveMigrations = 4
	if err := m.SetHostSettings(ctx, h); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.HostSettings(ctx, "HV-NODE1"); got.MaxLiveMigrations != 4 {
		t.Fatal("host settings not stored")
	}
	h.MigrationAuth = "NTLM"
	if !errors.Is(m.SetHostSettings(ctx, h), ErrBadRequest) {
		t.Error("invalid auth must be rejected")
	}
	s, err := m.VMSettings(ctx, "vm-01") // running
	if err != nil {
		t.Fatal(err)
	}
	s.CPUCount++
	if err := m.SetVMSettings(ctx, "vm-01", s); !errors.Is(err, ErrConflict) {
		t.Fatalf("cpu change on running VM must conflict, got %v", err)
	}
	s, _ = m.VMSettings(ctx, "vm-04") // off
	s.CPUCount, s.Notes = 8, "memo"
	if err := m.SetVMSettings(ctx, "vm-04", s); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.VMSettings(ctx, "vm-04"); got.CPUCount != 8 || got.Notes != "memo" {
		t.Fatalf("not stored: %+v", got)
	}
}

func TestNormalizeBrowsePath(t *testing.T) {
	if p, err := NormalizeBrowsePath(""); err != nil || p != BrowseRoot {
		t.Fatalf("root: %q %v", p, err)
	}
	if _, err := NormalizeBrowsePath(BrowseRoot + `\UserStorage_1\iso`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`C:\Windows`, BrowseRoot + `\..\Windows`, `C:\ClusterStorageX`} {
		if _, err := NormalizeBrowsePath(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
