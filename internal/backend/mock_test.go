package backend

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestMockPowerAndMigrate(t *testing.T) {
	m := NewMock()
	ctx := context.Background()
	if err := m.VMPower(ctx, "vm-01", "stop"); err != nil {
		t.Fatal(err)
	}
	if err := m.LiveMigrate(ctx, "vm-01", "HV-NODE2"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("migrating stopped vm should fail, got %v", err)
	}
	m.VMPower(ctx, "vm-01", "start")
	if err := m.LiveMigrate(ctx, "vm-01", "HV-NODE3"); err != nil {
		t.Fatal(err)
	}
	vms, _ := m.VMs(ctx)
	if vms[0].Node != "HV-NODE3" {
		t.Fatalf("node = %s", vms[0].Node)
	}
	if err := m.VMPower(ctx, "nope", "start"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if err := m.VMPower(ctx, "vm-01", "explode"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("got %v", err)
	}
}

func TestMockSDNCRUD(t *testing.T) {
	m := NewMock()
	ctx := context.Background()
	r := Resource{"id": "nsg-new", "rules": []any{}}
	if err := m.SDNCreate(ctx, KindNSGs, r); err != nil {
		t.Fatal(err)
	}
	if err := m.SDNCreate(ctx, KindNSGs, r); !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v", err)
	}
	r["note"] = "x"
	if err := m.SDNUpdate(ctx, KindNSGs, r); err != nil {
		t.Fatal(err)
	}
	l, _ := m.SDNList(ctx, KindNSGs)
	found := false
	for _, x := range l {
		if x.ID() == "nsg-new" && x["note"] == "x" {
			found = true
		}
	}
	if !found {
		t.Fatal("updated resource missing")
	}
	if err := m.SDNDelete(ctx, KindNSGs, "nsg-new"); err != nil {
		t.Fatal(err)
	}
	if err := m.SDNDelete(ctx, KindNSGs, "nsg-new"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if err := m.SDNCreate(ctx, "bogus", r); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("got %v", err)
	}
	if err := m.SDNCreate(ctx, KindNSGs, Resource{}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("got %v", err)
	}
}

func TestSaveLoadConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	if _, ok, err := LoadConfig(p); ok || err != nil {
		t.Fatalf("missing file: %v %v", ok, err)
	}
	want := Config{Cluster: "ALCLAB01", SDN: true, NCURI: "https://nc.example.com"}
	if err := SaveConfig(p, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadConfig(p)
	if !ok || err != nil || got != want {
		t.Fatalf("got %+v %v %v", got, ok, err)
	}
}

func TestMockQuickMigrate(t *testing.T) {
	m := NewMock()
	ctx := context.Background()
	if err := m.QuickMigrate(ctx, "vm-01", "HV-NODE3"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("running vm should be rejected, got %v", err)
	}
	m.VMPower(ctx, "vm-01", "stop")
	if err := m.QuickMigrate(ctx, "vm-01", "HV-NODE3"); err != nil {
		t.Fatal(err)
	}
	vms, _ := m.VMs(ctx)
	if vms[0].Node != "HV-NODE3" {
		t.Fatalf("node = %s", vms[0].Node)
	}
}
