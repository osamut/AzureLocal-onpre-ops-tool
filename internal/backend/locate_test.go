package backend

import (
	"context"
	"testing"
)

func TestMockLocateDisk(t *testing.T) {
	m := NewMock()
	ctx := context.Background()
	tp, _ := m.Topology(ctx)
	id := tp.Storage.Disks[0].ID
	if err := m.LocateDisk(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	tp, _ = m.Topology(ctx)
	if !tp.Storage.Disks[0].LED {
		t.Fatal("led not on")
	}
	if err := m.LocateDisk(ctx, "nope", true); err == nil {
		t.Fatal("expected not found")
	}
}
