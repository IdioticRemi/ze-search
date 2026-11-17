package cache

import (
	"testing"
	"time"
)

func TestLRUEvictsOldestAndExpires(t *testing.T) {
	now := time.Unix(0, 0)
	c := NewLRU[int](2)
	c.now = func() time.Time { return now }

	c.Set("a", 1, time.Minute)
	c.Set("b", 2, time.Minute)
	c.Get("a") // a is now most recent
	c.Set("c", 3, time.Minute)

	if _, ok := c.Get("b"); ok {
		t.Fatal("b should have been evicted")
	}
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatalf("a = %v, %v", v, ok)
	}

	now = now.Add(2 * time.Minute)
	if _, ok := c.Get("a"); ok {
		t.Fatal("a should have expired")
	}
	for _, tt := range []struct {
		name    string
		ttl     time.Duration
		elapsed time.Duration
		want    bool
	}{
		{"shorten", time.Minute, 2 * time.Minute, false},
		{"do not extend", time.Hour, 11 * time.Minute, false},
		{"keep fresh", time.Minute, 30 * time.Second, true},
		{"remove", 0, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c.Set("scope", 1, 10*time.Minute)
			c.LimitTTL("scope", tt.ttl)
			now = now.Add(tt.elapsed)
			c.LimitTTL("scope", tt.ttl)
			if _, ok := c.Get("scope"); ok != tt.want {
				t.Fatalf("present=%v want=%v", ok, tt.want)
			}
		})
	}
}
