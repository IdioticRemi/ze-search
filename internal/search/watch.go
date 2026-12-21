package search

import (
	"context"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

// SetClock overrides the service clock used for cooldowns and status (tests).
func (s *Service) SetClock(fn func() time.Time) {
	if fn == nil {
		fn = time.Now
	}
	s.now = fn
}

// WatchExclusion explains why a configured instance is never polled for alerts.
type WatchExclusion string

const (
	// ExcludedFallback: fallback providers only answer when primaries fail.
	ExcludedFallback WatchExclusion = "fallback"
	// ExcludedRetention: the provider's terms forbid storing its results.
	ExcludedRetention WatchExclusion = "retention"
	// ExcludedMetered: the provider bills per request.
	ExcludedMetered WatchExclusion = "metered"
)

// watchExclusion applies the alert eligibility rules: background polls only
// use primary ("always") providers that may cache results and are not billed
// per request, so a watch never triggers fallback or paid traffic.
func watchExclusion(in provider.Instance) WatchExclusion {
	switch {
	case isFallback(in.UseMode):
		return ExcludedFallback
	case !provider.CanCache(in.Provider):
		return ExcludedRetention
	case provider.IsMetered(in.Type):
		return ExcludedMetered
	}
	return ""
}

// WatchProviders splits the instances serving v into those a watch would
// poll and those it skips (with the reason).
func (s *Service) WatchProviders(v provider.Vertical) (eligible []provider.Instance, excluded map[int64]WatchExclusion) {
	excluded = map[int64]WatchExclusion{}
	for _, in := range s.instancesFor(v) {
		if why := watchExclusion(in); why != "" {
			excluded[in.ID] = why
			continue
		}
		eligible = append(eligible, in)
	}
	return eligible, excluded
}

// PollResult is one watch poll, kept per provider instance so callers can
// baseline each provider separately.
type PollResult struct {
	// Healthy holds the visible first-page results (after the user's site
	// rules) of instances that answered, even if some of their upstream
	// engines were unresponsive: callers baseline per engine (Result.Sources).
	Healthy map[int64][]api.Result
	// Unhealthy lists eligible instances that failed or were cooling down
	// after a rate limit. They contributed nothing.
	Unhealthy []int64
}

// Poll runs one first-page query for an alert against eligible providers
// only. It bypasses the shared result cache (a poll must observe upstream)
// but reuses provider timeouts, rate-limit cooldowns, per-profile admission,
// status and usage accounting. It returns ErrNoProviders when nothing is
// eligible and never logs the query.
func (s *Service) Poll(ctx context.Context, r Request) (*PollResult, error) {
	r.Text = strings.Join(strings.Fields(r.Text), " ")
	r.Cursor = ""
	eligible, _ := s.WatchProviders(r.Vertical)
	if len(eligible) == 0 {
		return nil, ErrNoProviders
	}
	release, err := s.acquireScope(ctx, r.Scope)
	if err != nil {
		return nil, err
	}
	defer release()
	out := &PollResult{Healthy: map[int64][]api.Result{}}
	outcomes := s.runWave(ctx, eligible, nil, r, providerDeadline)
	for i, o := range outcomes {
		id := eligible[i].ID
		if o.err != nil || o.resp == nil {
			out.Unhealthy = append(out.Unhealthy, id)
			continue
		}
		visible := applyDomainRules(&api.SearchResponse{Results: o.resp.Results}, r)
		out.Healthy[id] = visible.Results
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// InstanceType returns the provider type of a configured instance ("" if unknown).
func (s *Service) InstanceType(id int64) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, in := range s.instances {
		if in.ID == id {
			return in.Type
		}
	}
	return ""
}
