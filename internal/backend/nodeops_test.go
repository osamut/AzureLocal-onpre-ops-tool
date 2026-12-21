package backend

import (
	"context"
	"errors"
	"testing"
)

func TestMockNodeActionAndMoveCSV(t *testing.T) {
	m, ctx := NewMock(), context.Background()
	nodes, _ := m.Nodes(ctx)
	n := nodes[0].Name
	if err := m.NodeAction(ctx, n, "pause"); err != nil {
		t.Fatal(err)
	}
	nodes, _ = m.Nodes(ctx)
	if nodes[0].State != "Paused" || nodes[0].DrainStatus != "Completed" {
		t.Fatalf("state = %s drain = %s", nodes[0].State, nodes[0].DrainStatus)
	}
	if err := m.NodeAction(ctx, n, "resume"); err != nil {
		t.Fatal(err)
	}
	if err := m.NodeAction(ctx, n, "reboot"); err == nil {
		t.Fatal("expected bad action")
	}
	if err := m.NodeAction(ctx, "nope", "pause"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	csvs, _ := m.CSVs(ctx)
	if err := m.MoveCSV(ctx, csvs[0].Name, nodes[1].Name); err != nil {
		t.Fatal(err)
	}
	csvs, _ = m.CSVs(ctx)
	if csvs[0].Owner != nodes[1].Name {
		t.Fatalf("owner = %s", csvs[0].Owner)
	}
	if err := m.MoveCSV(ctx, "nope", n); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestPSNodeActionRejectsBadInput(t *testing.T) {
	p := &PowerShell{}
	ctx := context.Background()
	if err := p.NodeAction(ctx, "a;b", "pause"); err == nil {
		t.Fatal("bad node accepted")
	}
	if err := p.NodeAction(ctx, "N1", "format"); err == nil {
		t.Fatal("bad action accepted")
	}
	if err := p.MoveCSV(ctx, "", "N1"); err == nil {
		t.Fatal("empty volume accepted")
	}
}
