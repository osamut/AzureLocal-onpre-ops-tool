package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"hvcm/internal/backend"
	"hvcm/internal/service"
)

type listedHostBackend struct{ *backend.Mock }

func (b listedHostBackend) Nodes(context.Context) ([]backend.Node, error) {
	return []backend.Node{{Name: "HV-NODE1", State: "Up", Cfg: &backend.HostSettings{Node: "HV-NODE1", VMPath: `C:\listed`}}}, nil
}

func TestHostSettingsFromNodeList(t *testing.T) {
	svc := service.New(listedHostBackend{backend.NewMock()}, time.Minute)
	s := &Server{Svc: svc}
	if s.listedHost("HV-NODE1") != nil {
		t.Fatal("nothing is listed yet")
	}
	svc.Refresh(context.Background())
	if c := s.listedHost("HV-NODE1"); c == nil || !strings.Contains(c.VMPath, "listed") {
		t.Fatalf("got %+v", c)
	}
	s.hostSaved.Store("HV-NODE1", time.Now())
	if s.listedHost("HV-NODE1") != nil {
		t.Fatal("must read live just after a save")
	}
}
