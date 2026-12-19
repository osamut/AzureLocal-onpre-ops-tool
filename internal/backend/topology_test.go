package backend

import (
	"context"
	"testing"
)

func TestMockTopology(t *testing.T) {
	m := NewMock()
	tp, err := m.Topology(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	nodes, _ := m.Nodes(context.Background())
	if len(tp.Net.NICs) != 4*len(nodes) || len(tp.Storage.Disks) != 4*len(nodes) {
		t.Fatalf("nics=%d disks=%d", len(tp.Net.NICs), len(tp.Storage.Disks))
	}
	if len(tp.Net.HUD) != 3 || tp.Net.HUD[0].Status != "warn" || tp.Net.HUD[1].Status != "warn" || tp.Net.HUD[2].Status != "ok" {
		t.Fatalf("hud=%+v", tp.Net.HUD)
	}
	for _, in := range tp.Net.Intents {
		want := "ok"
		if in.Name == "storage" {
			want = "warn"
		}
		if in.Status != want {
			t.Errorf("intent %s status %s", in.Name, in.Status)
		}
	}
}

func TestHUDMTUMismatch(t *testing.T) {
	n := NetTopology{
		NICs: []PhysNIC{
			{Node: "A", Name: "N1", Link: "Up", Intent: "storage", MTU: 9014, RDMA: true},
			{Node: "B", Name: "N1", Link: "Up", Intent: "storage", MTU: 1514, RDMA: true},
		},
		Intents: []Intent{{Name: "storage"}},
	}
	n.Finalize()
	if n.HUD[2].Status != "warn" || n.HUD[0].Status != "ok" {
		t.Fatalf("hud=%+v", n.HUD)
	}
}
