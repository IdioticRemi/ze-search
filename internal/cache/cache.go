// Package cache provides a small in-memory LRU cache with per-entry TTLs.
package cache

import (
	"container/list"
	"sync"
	"time"
)

type entry[V any] struct {
	key     string
	value   V
	expires time.Time
}

type LRU[V any] struct {
	mu    sync.Mutex
	max   int
	ll    *list.List
	items map[string]*list.Element
	now   func() time.Time
}

func NewLRU[V any](max int) *LRU[V] {
	return NewLRUWithClock[V](max, time.Now)
}

func NewLRUWithClock[V any](max int, now func() time.Time) *LRU[V] {
	if now == nil {
		now = time.Now
	}
	return &LRU[V]{max: max, ll: list.New(), items: make(map[string]*list.Element), now: now}
}

func (c *LRU[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var zero V
	el, ok := c.items[key]
	if !ok {
		return zero, false
	}
	e := el.Value.(*entry[V])
	if c.now().After(e.expires) {
		c.ll.Remove(el)
		delete(c.items, key)
		return zero, false
	}
	c.ll.MoveToFront(el)
	return e.value, true
}

func (c *LRU[V]) Set(key string, value V, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	exp := c.now().Add(ttl)
	if el, ok := c.items[key]; ok {
		e := el.Value.(*entry[V])
		e.value, e.expires = value, exp
		c.ll.MoveToFront(el)
		return
	}
	c.items[key] = c.ll.PushFront(&entry[V]{key: key, value: value, expires: exp})
	for c.ll.Len() > c.max {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.items, last.Value.(*entry[V]).key)
	}
}

// LimitTTL shortens an existing entry's lifetime; a nonpositive TTL removes it.
func (c *LRU[V]) LimitTTL(key string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return
	}
	if ttl <= 0 {
		c.ll.Remove(el)
		delete(c.items, key)
		return
	}
	e := el.Value.(*entry[V])
	if expires := c.now().Add(ttl); expires.Before(e.expires) {
		e.expires = expires
	}
}

// Purge drops every entry, e.g. after provider configuration changes.
func (c *LRU[V]) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	clear(c.items)
}
