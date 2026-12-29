package backend

import "testing"

func TestConsistencyJSON(t *testing.T) {
	b, err := consistencyJSON([]byte("WARNING: noise\r\n{\"errors\":[]}\r\n"))
	if err != nil || string(b) != `{"errors":[]}` {
		t.Fatalf("got %q, %v", b, err)
	}
	if _, err := consistencyJSON([]byte("only text")); err == nil {
		t.Fatal("expected error")
	}
}
