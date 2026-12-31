package api

import (
	"context"
	"testing"

	"hvcm/internal/backend"
)

func TestCloneSpecNeedsGuestCredentialForSysprep(t *testing.T) {
	s := backend.CloneSpec{Name: "copy1", VLANID: -1}
	if s.Validate() == nil {
		t.Fatal("expected error without credential")
	}
	s.Sysprepped = true
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestMockRegisterThenClone(t *testing.T) {
	m, ctx := backend.NewMock(), context.Background()
	list, _ := m.UnclusteredVMs(ctx)
	if len(list) != 1 {
		t.Fatalf("got %d", len(list))
	}
	if err := m.RegisterVM(ctx, list[0].Node, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := m.CloneVM(ctx, list[0].ID, backend.CloneSpec{Name: "copy1", VLANID: -1, Sysprepped: true}); err != nil {
		t.Fatal(err)
	}
	if list, _ = m.UnclusteredVMs(ctx); len(list) != 0 {
		t.Fatal("still unclustered")
	}
}
