package backend

import (
	"context"
	"strings"
	"testing"
)

func TestFindISOs(t *testing.T) {
	l, err := NewMock().FindISOs(context.Background(), "n1")
	if err != nil || len(l) != 2 || !strings.HasPrefix(l[0].Name, BrowseRoot+`\`) || !strings.HasSuffix(l[0].Name, ".iso") {
		t.Fatalf("%v %+v", err, l)
	}
	if _, err := (&PowerShell{}).FindISOs(context.Background(), "bad node;"); err == nil {
		t.Fatal("invalid node accepted")
	}
}
