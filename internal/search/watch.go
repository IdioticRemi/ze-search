package search

import (
	"context"
	"errors"
	"slices"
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
	// rules) of instances that answered, possibly with none, even if some of
	// their upstream engines were unresponsive (see Down).
	Healthy map[int64][]api.Result
	// Down lists, per healthy instance, the upstream engines that were
	// unresponsive in this answer (metasearch providers only).
	Down map[int64][]string
	// Inconclusive lists healthy instances that answered nothing while some
	// engines were down: maybe no results, maybe every engine failed.
	Inconclusive []int64
	// Unhealthy lists eligible instances that failed or were cooling down
	// after a rate limit. They contributed nothing.
	Unhealthy []int64
}

// ErrPollSkipped is returned when PollOptions.Ready refuses the poll.
var ErrPollSkipped = errors.New("search: poll skipped")

// PollOptions narrows one poll.
type PollOptions struct {
	// Types limits the poll to these provider types (the ones the user
	// confirmed); other eligible instances are never contacted.
	Types []string
	// Ready runs after per-profile admission, right before eligibility is
	// decided and any provider is contacted; false skips the poll
	// (ErrPollSkipped). Admission can wait behind foreground searches, so the
	// caller rechecks its state (watch, settings) here.
	Ready func(context.Context) (bool, error)
}

// Poll runs one first-page query for an alert against eligible providers
// only. It bypasses the shared result cache (a poll must observe upstream)
// but reuses provider timeouts, rate-limit cooldowns, per-profile admission,
// status and usage accounting. It returns ErrNoProviders when nothing is
// eligible and never logs the query.
func (s *Service) Poll(ctx context.Context, r Request, opt PollOptions) (*PollResult, error) {
	r.Text = strings.Join(strings.Fields(r.Text), " ")
	r.Cursor = ""
	if len(s.pollProviders(r.Vertical, opt.Types)) == 0 {
		return nil, ErrNoProviders // don't wait for a slot just to find nothing
	}
	release, err := s.acquireScope(ctx, r.Scope)
	if err != nil {
		return nil, err
	}
	defer release()
	if opt.Ready != nil {
		ok, err := opt.Ready(ctx)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrPollSkipped
		}
	}
	// Admission can take a while: decide eligibility now, not before waiting.
	eligible := s.pollProviders(r.Vertical, opt.Types)
	if len(eligible) == 0 {
		return nil, ErrNoProviders
	}
	out := &PollResult{Healthy: map[int64][]api.Result{}, Down: map[int64][]string{}}
	outcomes := s.runWave(ctx, eligible, nil, r, providerDeadline)
	for i, o := range outcomes {
		id := eligible[i].ID
		if o.err != nil || o.resp == nil {
			out.Unhealthy = append(out.Unhealthy, id)
			continue
		}
		// An empty answer with failed engines can't tell "no results" from
		// "every engine failed" (SearXNG often lists a suspended engine on
		// every query). The down engines stay pending in the baseline.
		if len(o.resp.Results) == 0 && len(o.resp.Degraded) > 0 {
			out.Inconclusive = append(out.Inconclusive, id)
		}
		visible := applyDomainRules(&api.SearchResponse{Results: o.resp.Results}, r)
		out.Healthy[id] = visible.Results
		for _, d := range o.resp.Degraded {
			if d.Engine != "" {
				out.Down[id] = append(out.Down[id], d.Engine)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) pollProviders(v provider.Vertical, types []string) []provider.Instance {
	eligible, _ := s.WatchProviders(v)
	return slices.DeleteFunc(eligible, func(in provider.Instance) bool { return !slices.Contains(types, in.Type) })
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
