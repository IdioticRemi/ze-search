package search

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	usageFlushInterval = 30 * time.Second
	usageRetentionDays = 90
)

// UsageStore persists buffered daily provider usage counters.
type UsageStore interface {
	FlushProviderUsage(ctx context.Context, deltas []store.ProviderUsageDelta) error
	ProviderUsageSince(ctx context.Context, sinceDay string) ([]store.ProviderUsageDelta, error)
	DeleteProviderUsage(ctx context.Context, instanceID int64) error
	PruneProviderUsage(ctx context.Context, cutoffDay string) error
}

type usageKey struct {
	id  int64
	day string
}

type usageTracker struct {
	store UsageStore
	now   func() time.Time

	flushMu sync.Mutex // serializes Flush, UsageStats read+snapshot, and ForgetInstance

	mu      sync.Mutex
	pending map[usageKey]*store.ProviderUsageDelta
}

func newUsageTracker(st UsageStore, now func() time.Time) *usageTracker {
	return &usageTracker{
		store:   st,
		now:     now,
		pending: map[usageKey]*store.ProviderUsageDelta{},
	}
}

func (u *usageTracker) record(id int64, elapsed time.Duration, err error, fallback bool) {
	day := u.now().UTC().Format("2006-01-02")
	key := usageKey{id: id, day: day}

	var rl *provider.RateLimitedError
	isRL := errors.As(err, &rl)
	isAuth := errors.Is(err, provider.ErrAuth)

	u.mu.Lock()
	d := u.pending[key]
	if d == nil {
		d = &store.ProviderUsageDelta{InstanceID: id, Day: day}
		u.pending[key] = d
	}
	d.Requests++
	if fallback {
		d.FallbackUsed++
	}
	if err != nil {
		d.Errors++
		if isRL {
			d.RateLimited++
		}
		if isAuth {
			d.AuthErrors++
		}
	} else {
		ms := max(int64(0), elapsed.Milliseconds())
		d.LatencySumMs += ms
		d.LatencyCount++
	}
	u.mu.Unlock()
}

func (u *usageTracker) flush(ctx context.Context) error {
	u.flushMu.Lock()
	defer u.flushMu.Unlock()

	u.mu.Lock()
	if len(u.pending) == 0 {
		u.mu.Unlock()
		return nil
	}
	snap := u.pending
	u.pending = map[usageKey]*store.ProviderUsageDelta{}
	u.mu.Unlock()

	deltas := make([]store.ProviderUsageDelta, 0, len(snap))
	for _, d := range snap {
		deltas = append(deltas, *d)
	}
	if err := u.store.FlushProviderUsage(ctx, deltas); err != nil {
		// Restore unsaved deltas so a transient SQLite failure never drops counts.
		u.mu.Lock()
		for k, d := range snap {
			cur := u.pending[k]
			if cur == nil {
				u.pending[k] = d
			} else {
				addDelta(cur, *d)
			}
		}
		u.mu.Unlock()
		return err
	}
	return nil
}

func (u *usageTracker) forgetInstance(ctx context.Context, id int64) error {
	u.flushMu.Lock()
	defer u.flushMu.Unlock()

	u.mu.Lock()
	for k := range u.pending {
		if k.id == id {
			delete(u.pending, k)
		}
	}
	u.mu.Unlock()
	return u.store.DeleteProviderUsage(ctx, id)
}

func (u *usageTracker) prune(ctx context.Context) error {
	cutoff := u.now().UTC().AddDate(0, 0, -usageRetentionDays).Format("2006-01-02")
	return u.store.PruneProviderUsage(ctx, cutoff)
}

type windowAccum struct {
	requests     int64
	errors       int64
	rateLimited  int64
	authErrors   int64
	fallbackUsed int64
	latencySum   int64
	latencyCount int64
}

func (a *windowAccum) add(d store.ProviderUsageDelta) {
	a.requests += d.Requests
	a.errors += d.Errors
	a.rateLimited += d.RateLimited
	a.authErrors += d.AuthErrors
	a.fallbackUsed += d.FallbackUsed
	a.latencySum += d.LatencySumMs
	a.latencyCount += d.LatencyCount
}

func (a windowAccum) toAPI() api.ProviderUsageWindow {
	w := api.ProviderUsageWindow{
		Requests:     a.requests,
		Errors:       a.errors,
		RateLimited:  a.rateLimited,
		AuthErrors:   a.authErrors,
		FallbackUsed: a.fallbackUsed,
	}
	if a.latencyCount > 0 {
		w.AvgLatencyMs = a.latencySum / a.latencyCount
	}
	return w
}

func (u *usageTracker) stats(ctx context.Context) (map[int64]api.ProviderUsageStats, error) {
	now := u.now().UTC()
	today := now.Format("2006-01-02")
	days7Start := now.AddDate(0, 0, -6).Format("2006-01-02")
	days30Start := now.AddDate(0, 0, -29).Format("2006-01-02")

	// Hold flushMu across DB read + pending snapshot so a concurrent flush
	// cannot double-count or hide in-flight deltas.
	u.flushMu.Lock()
	rows, err := u.store.ProviderUsageSince(ctx, days30Start)
	if err != nil {
		u.flushMu.Unlock()
		return nil, err
	}
	u.mu.Lock()
	for _, d := range u.pending {
		if d.Day >= days30Start {
			rows = append(rows, *d)
		}
	}
	u.mu.Unlock()
	u.flushMu.Unlock()

	type triple struct {
		today, d7, d30 windowAccum
	}
	acc := map[int64]*triple{}
	for _, d := range rows {
		if d.Day < days30Start || d.Day > today {
			continue
		}
		t := acc[d.InstanceID]
		if t == nil {
			t = &triple{}
			acc[d.InstanceID] = t
		}
		t.d30.add(d)
		if d.Day >= days7Start {
			t.d7.add(d)
		}
		if d.Day == today {
			t.today.add(d)
		}
	}

	out := make(map[int64]api.ProviderUsageStats, len(acc))
	for id, t := range acc {
		out[id] = api.ProviderUsageStats{
			Today:  t.today.toAPI(),
			Days7:  t.d7.toAPI(),
			Days30: t.d30.toAPI(),
		}
	}
	return out, nil
}

func addDelta(dst *store.ProviderUsageDelta, src store.ProviderUsageDelta) {
	dst.Requests += src.Requests
	dst.Errors += src.Errors
	dst.RateLimited += src.RateLimited
	dst.AuthErrors += src.AuthErrors
	dst.FallbackUsed += src.FallbackUsed
	dst.LatencySumMs += src.LatencySumMs
	dst.LatencyCount += src.LatencyCount
}

// AttachUsageStore enables buffered daily usage stats backed by st.
// Passing nil disables usage tracking.
func (s *Service) AttachUsageStore(st UsageStore) {
	s.mu.Lock()
	if st == nil {
		s.usage = nil
	} else {
		s.usage = newUsageTracker(st, func() time.Time { return s.now() })
	}
	s.mu.Unlock()
}

// recordUsageIfActive records a usage delta only while id is still in the
// active instance list, holding s.mu.RLock across the check and u.mu.Lock so
// SetInstances + ForgetInstanceUsage cannot interleave with a late record.
func (s *Service) recordUsageIfActive(id int64, elapsed time.Duration, err error, fallback bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.usage == nil {
		return
	}
	for _, in := range s.instances {
		if in.ID == id {
			s.usage.record(id, elapsed, err, fallback)
			return
		}
	}
}

func (s *Service) usageTracker() *usageTracker {
	s.mu.RLock()
	u := s.usage
	s.mu.RUnlock()
	return u
}

// StartUsageFlusher prunes rows older than 90 days on startup and flushes
// buffered usage deltas every 30s (and prunes once per UTC day) until ctx ends.
// Call FlushUsage after HTTP shutdown to persist final in-flight counts.
func (s *Service) StartUsageFlusher(ctx context.Context) <-chan struct{} {
	return s.startUsageFlusherInterval(ctx, usageFlushInterval)
}

func (s *Service) startUsageFlusherInterval(ctx context.Context, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	u := s.usageTracker()
	if u == nil {
		close(done)
		return done
	}
	var lastPrunedDay string
	if err := u.prune(ctx); err != nil {
		if ctx.Err() == nil || !errors.Is(err, context.Canceled) {
			slog.Warn("could not prune provider usage stats", "err", err)
		}
	} else {
		lastPrunedDay = u.now().UTC().Format("2006-01-02")
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := u.flush(ctx); err != nil {
					if ctx.Err() == nil || !errors.Is(err, context.Canceled) {
						slog.Warn("could not flush provider usage stats", "err", err)
					}
				}
				if day := u.now().UTC().Format("2006-01-02"); day != lastPrunedDay {
					if err := u.prune(ctx); err != nil {
						if ctx.Err() == nil || !errors.Is(err, context.Canceled) {
							slog.Warn("could not prune provider usage stats", "err", err)
						}
					} else {
						lastPrunedDay = day
					}
				}
			}
		}
	}()
	return done
}

// FlushUsage writes all buffered provider usage deltas to storage.
func (s *Service) FlushUsage(ctx context.Context) error {
	u := s.usageTracker()
	if u == nil {
		return nil
	}
	return u.flush(ctx)
}

// ForgetInstanceUsage drops buffered and persisted usage counters for a deleted instance.
func (s *Service) ForgetInstanceUsage(ctx context.Context, id int64) error {
	u := s.usageTracker()
	if u == nil {
		return nil
	}
	return u.forgetInstance(ctx, id)
}

// UsageStats returns aggregate today / 7-day / 30-day usage counters per instance.
func (s *Service) UsageStats(ctx context.Context) (map[int64]api.ProviderUsageStats, error) {
	u := s.usageTracker()
	if u == nil {
		return nil, nil
	}
	return u.stats(ctx)
}
