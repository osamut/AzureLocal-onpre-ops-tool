package cache

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTTLAndInvalidate(t *testing.T) {
	c := New()
	var n int32
	load := func() (int, error) { return int(atomic.AddInt32(&n, 1)), nil }
	a, _ := Get(c, "k", time.Hour, load)
	b, _ := Get(c, "k", time.Hour, load)
	if a != 1 || b != 1 {
		t.Fatalf("expected cached value, got %d %d", a, b)
	}
	c.Invalidate("k")
	d, _ := Get(c, "k", time.Hour, load)
	if d != 2 {
		t.Fatalf("expected reload, got %d", d)
	}
}

func TestExpiry(t *testing.T) {
	c := New()
	now := time.Now()
	c.now = func() time.Time { return now }
	var n int
	load := func() (int, error) { n++; return n, nil }
	Get(c, "k", time.Second, load)
	now = now.Add(2 * time.Second)
	if v, _ := Get(c, "k", time.Second, load); v != 2 {
		t.Fatalf("expected reload after expiry, got %d", v)
	}
}

func TestCoalescing(t *testing.T) {
	c := New()
	var n int32
	release := make(chan struct{})
	load := func() (int, error) { atomic.AddInt32(&n, 1); <-release; return 7, nil }
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); Get(c, "k", time.Hour, load) }()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n != 1 {
		t.Fatalf("loader called %d times", n)
	}
}

func TestStaleOnError(t *testing.T) {
	c := New()
	Get(c, "k", time.Hour, func() (int, error) { return 5, nil })
	c.InvalidateAll()
	v, err := Get(c, "k", time.Hour, func() (int, error) { return 0, errors.New("boom") })
	if err != nil || v != 5 {
		t.Fatalf("expected stale 5, got %d %v", v, err)
	}
	if _, err := Get(c, "other", time.Hour, func() (int, error) { return 0, errors.New("boom") }); err == nil {
		t.Fatal("expected error with no stale value")
	}
}
