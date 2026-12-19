// Package cache provides a TTL cache with request coalescing and stale-on-error fallback.
package cache

import (
	"sync"
	"time"
)

type entry struct {
	val     any
	expires time.Time
}

type call struct {
	wg  sync.WaitGroup
	val any
	err error
}

type Cache struct {
	mu       sync.Mutex
	entries  map[string]entry
	inflight map[string]*call
	now      func() time.Time
}

func New() *Cache {
	return &Cache{entries: map[string]entry{}, inflight: map[string]*call{}, now: time.Now}
}

// Get returns a fresh cached value or loads it. Concurrent loads of the same key are
// coalesced. If the loader fails and a stale value exists, the stale value is returned.
func Get[T any](c *Cache, key string, ttl time.Duration, load func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && c.now().Before(e.expires) {
		c.mu.Unlock()
		return e.val.(T), nil
	}
	if cl, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		cl.wg.Wait()
		if cl.err != nil {
			var zero T
			return zero, cl.err
		}
		return cl.val.(T), nil
	}
	cl := &call{}
	cl.wg.Add(1)
	c.inflight[key] = cl
	c.mu.Unlock()

	v, err := load()

	c.mu.Lock()
	delete(c.inflight, key)
	var stale any
	var hasStale bool
	if err == nil {
		c.entries[key] = entry{val: v, expires: c.now().Add(ttl)}
	} else if e, ok := c.entries[key]; ok {
		stale, hasStale = e.val, true
	}
	c.mu.Unlock()

	if err != nil && hasStale {
		cl.val, cl.err = stale, nil
		cl.wg.Done()
		return stale.(T), nil
	}
	cl.val, cl.err = v, err
	cl.wg.Done()
	return v, err
}

// Invalidate expires the given keys (stale values remain available as fallback).
func (c *Cache) Invalidate(keys ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		if e, ok := c.entries[k]; ok {
			e.expires = time.Time{}
			c.entries[k] = e
		}
	}
}

// InvalidateAll expires every entry.
func (c *Cache) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		e.expires = time.Time{}
		c.entries[k] = e
	}
}
