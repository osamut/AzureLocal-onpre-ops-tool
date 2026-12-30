package backend

import (
	"context"
	"errors"
	"testing"
)

func TestValidateResize(t *testing.T) {
	if err := ValidateResize("UserStorage_1", 500); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "a'b", "Infrastructure_1", "ClusterPerformanceHistory"} {
		if ValidateResize(name, 500) == nil {
			t.Errorf("%q accepted", name)
		}
	}
	if ValidateResize("UserStorage_1", 0) == nil {
		t.Error("zero size accepted")
	}
}

func TestValidateMaintenance(t *testing.T) {
	for _, a := range []string{"optimize", "repair", "thin"} {
		if err := ValidateMaintenance(a, "UserStorage_1"); err != nil {
			t.Error(err)
		}
		if ValidateMaintenance(a, "Infrastructure_1") == nil {
			t.Errorf("%s on a system volume accepted", a)
		}
	}
	if err := ValidateMaintenance("rebalance", ""); err != nil {
		t.Error(err)
	}
	if ValidateMaintenance("format", "UserStorage_1") == nil {
		t.Error("unknown action accepted")
	}
}

func TestMockResizeOnlyGrows(t *testing.T) {
	m, ctx := NewMock(), context.Background()
	if err := m.CreateVolume(ctx, VolumeSpec{Name: "Data1", SizeGB: 100, Resiliency: "Mirror", FileSystem: "CSVFS_ReFS"}); err != nil {
		t.Fatal(err)
	}
	if err := m.ResizeVolume(ctx, "Data1", 50); !errors.Is(err, ErrConflict) {
		t.Fatalf("shrink: %v", err)
	}
	if err := m.ResizeVolume(ctx, "Data1", 200); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteVolume(ctx, "Infrastructure_1", true); err == nil {
		t.Fatal("system volume deleted")
	}
	if err := m.DeleteVolume(ctx, "Data1", false); err != nil {
		t.Fatalf("delete empty: %v", err)
	}
	if err := m.DeleteVolume(ctx, "Data1", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if err := m.ResizeVolume(ctx, "Nothing", 200); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}
