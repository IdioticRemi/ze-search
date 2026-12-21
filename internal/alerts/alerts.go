// Package alerts runs explicit, profile-owned search watches in the
// background: one small cancellable worker inside the server process that
// polls due watches against eligible providers and files newly discovered
// links into the owner's in-app inbox. Nothing is sent outside ze-search
// (no email, no push) and queries are never logged.
package alerts

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	// Interval is the only schedule for now: daily.
	Interval = 24 * time.Hour
	// DefaultTick is how often the worker looks for due watches.
	DefaultTick = time.Minute
	// DefaultPerTick bounds watches polled per tick, so a restart after a long
	// outage drains overdue watches gradually instead of in one burst.
	DefaultPerTick = 10
	// DefaultPerProfile bounds watches polled per profile per tick.
	DefaultPerProfile = 2
	// ManualCheckCooldown is the minimum gap between a run and "Check now".
	ManualCheckCooldown = time.Hour
	// MaxNewPerRun caps inbox items filed by one run (the rest are still
	// marked seen) so a reshuffled result page can't flood the inbox.
	MaxNewPerRun = 20
	// unavailableRetry rechecks watches with no eligible provider or a
	// disabled tab. It costs no outbound traffic.
	unavailableRetry = time.Hour
	// pollTimeout bounds one poll beyond the search service's own deadlines.
	pollTimeout = 20 * time.Second
	minBackoff  = 15 * time.Minute
	maxSnippet  = 400
	// maxPending bounds stored pending engines (instances × engines).
	maxPending = 200
)

// Verticals that can be watched.
var Verticals = []api.Vertical{api.VerticalWeb, api.VerticalNews}

// Watchable reports whether v can be watched.
func Watchable(v api.Vertical) bool { return slices.Contains(Verticals, v) }

// Worker polls due watches. Create it with New and start it with Start.
type Worker struct {
	store  *store.Store
	search *search.Service

	now   func() time.Time
	after func(time.Duration) <-chan time.Time

	Tick       time.Duration
	PerTick    int
	PerProfile int

	wake    chan struct{}
	running sync.Mutex
}

func New(st *store.Store, sr *search.Service) *Worker {
	return &Worker{
		store:      st,
		search:     sr,
		now:        time.Now,
		after:      time.After,
		Tick:       DefaultTick,
		PerTick:    DefaultPerTick,
		PerProfile: DefaultPerProfile,
		wake:       make(chan struct{}, 1),
	}
}

// SetClock replaces the clock and timer source (tests).
func (w *Worker) SetClock(now func() time.Time, after func(time.Duration) <-chan time.Time) {
	w.now = now
	if after != nil {
		w.after = after
	}
}

// Wake asks the worker to look for due watches now (after a watch is created
// or a check is requested). It never blocks.
func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Start runs the worker until ctx is done. The returned channel closes once
// the loop and any in-flight poll have stopped. The first scan waits one tick
// so startup never begins with outbound traffic.
func (w *Worker) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			case <-w.after(w.Tick):
			}
			if _, err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("alerts: run failed", "reason", reason(err))
			}
		}
	}()
	return done
}

// ErrBusy is returned by RunOnce while another run is in progress.
var ErrBusy = errors.New("alerts: run in progress")

// RunOnce polls up to PerTick due watches and returns how many it handled.
// Runs never overlap.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	if !w.running.TryLock() {
		return 0, ErrBusy
	}
	defer w.running.Unlock()
	now := w.now()
	// Cheap gate: installations and profiles without due watches do no
	// further work at all (no settings reads, no provider traffic).
	due, err := w.store.HasDueWatches(ctx, now)
	if err != nil || !due {
		return 0, err
	}
	recs, err := w.store.DueWatches(ctx, now, w.PerTick, w.PerProfile)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range recs {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		if err := w.runWatch(ctx, rec); err != nil {
			if ctx.Err() != nil {
				return n, ctx.Err()
			}
			slog.Warn("alerts: watch run failed", "watch_id", rec.ID, "reason", reason(err))
		}
		n++
	}
	return n, nil
}

func (w *Worker) runWatch(ctx context.Context, rec store.WatchRecord) error {
	// The batch can be stale by now (earlier polls take seconds): recheck the
	// watch, its profile and the tab settings before doing anything, and the
	// watch again once the poll is admitted (it may wait for a search slot).
	runnable := func(ctx context.Context) (bool, error) {
		if ok, err := w.store.WatchRunnable(ctx, rec); err != nil || !ok {
			return false, err
		}
		disabled, err := w.store.DisabledVerticals(ctx)
		return err == nil && Watchable(rec.Def.Vertical) && !slices.Contains(disabled, rec.Def.Vertical), err
	}
	if ok, err := w.store.WatchRunnable(ctx, rec); err != nil || !ok {
		return err
	}
	disabled, err := w.store.DisabledVerticals(ctx)
	if err != nil {
		return err
	}
	if !Watchable(rec.Def.Vertical) || slices.Contains(disabled, rec.Def.Vertical) {
		return w.unavailable(ctx, rec)
	}
	req, err := w.request(ctx, rec)
	if err != nil {
		return w.fail(ctx, rec, err)
	}
	pctx, cancel := context.WithTimeout(ctx, pollTimeout)
	poll, err := w.search.Poll(pctx, req, search.PollOptions{Types: rec.Def.Providers, Ready: runnable})
	cancel()
	if ctx.Err() != nil {
		// Shutdown: store nothing; the watch stays due and runs after restart.
		return ctx.Err()
	}
	if errors.Is(err, search.ErrPollSkipped) {
		return nil // paused, changed or deleted while waiting: nothing was sent
	}
	ranAt := w.now()
	if errors.Is(err, search.ErrNoProviders) {
		return w.unavailable(ctx, rec)
	}
	if err != nil {
		return w.fail(ctx, rec, err)
	}
	state, items, status := Evaluate(rec.State, poll)
	res := store.WatchRunResult{State: state, Status: status, RanAt: ranAt, NewItems: items}
	if status == api.WatchStatusFailed {
		res.Failures = rec.Failures + 1
		res.NextRunAt = ranAt.Add(Backoff(res.Failures))
	} else {
		res.NextRunAt = ranAt.Add(Interval)
	}
	return w.commit(ctx, rec, res)
}

// unavailable records a run that sent nothing (tab off, no eligible
// provider): it keeps the last-checked time and retries cheaply later.
func (w *Worker) unavailable(ctx context.Context, rec store.WatchRecord) error {
	return w.commit(ctx, rec, store.WatchRunResult{
		State: rec.State, Status: api.WatchStatusUnavailable, Failures: rec.Failures,
		NextRunAt: w.now().Add(unavailableRetry),
	})
}

func (w *Worker) fail(ctx context.Context, rec store.WatchRecord, cause error) error {
	ranAt := w.now()
	failures := rec.Failures + 1
	if err := w.commit(ctx, rec, store.WatchRunResult{
		State: rec.State, Status: api.WatchStatusFailed, Failures: failures,
		RanAt: ranAt, NextRunAt: ranAt.Add(Backoff(failures)),
	}); err != nil {
		return err
	}
	return cause
}

func (w *Worker) commit(ctx context.Context, rec store.WatchRecord, res store.WatchRunResult) error {
	// The commit is short and local; finish it even if shutdown starts now.
	_, err := w.store.CommitWatchRun(context.WithoutCancel(ctx), rec, res)
	return err
}

// request rebuilds the search request from the profile's current settings,
// rechecked on every run.
func (w *Worker) request(ctx context.Context, rec store.WatchRecord) (search.Request, error) {
	prefs, err := w.store.Prefs(ctx, rec.UserID)
	if err != nil {
		return search.Request{}, err
	}
	rules, err := w.store.DomainRules(ctx, rec.UserID)
	if err != nil {
		return search.Request{}, err
	}
	tags, err := w.store.DomainTags(ctx, rec.UserID)
	if err != nil {
		return search.Request{}, err
	}
	var lists []*reputation.List
	for _, id := range prefs.TagLists {
		if l := reputation.Get(id); l != nil {
			lists = append(lists, l)
		}
	}
	lang := prefs.Language
	if lang == "" {
		lang = "auto"
	}
	return search.Request{
		Scope:             rec.ProfileID,
		Text:              rec.Def.Query,
		Vertical:          rec.Def.Vertical,
		Language:          lang,
		SafeSearch:        prefs.SafeSearch,
		Rules:             rules,
		Tags:              tags,
		TagEffects:        prefs.TagEffects,
		Lists:             lists,
		HideInstanceNames: true,
	}, nil
}

// Backoff is the retry delay after the given number of consecutive failed runs.
func Backoff(failures int) time.Duration {
	d := minBackoff
	for i := 1; i < failures && d < Interval; i++ {
		d *= 2
	}
	return min(d, Interval)
}

func pendingKey(instance int64, engine string) string {
	return strconv.FormatInt(instance, 10) + "/" + engine
}

func keyInstance(key string) int64 {
	head, _, _ := strings.Cut(key, "/")
	id, _ := strconv.ParseInt(head, 10, 64)
	return id
}

// fromKnownSource reports whether instance's result r may be new: it has no
// engine attribution, or at least one engine that is not pending.
func fromKnownSource(instance int64, r api.Result, pending map[string]bool) bool {
	attributed := false
	for _, src := range r.Sources {
		for _, e := range src.Engines {
			attributed = true
			if !pending[pendingKey(instance, e)] {
				return true
			}
		}
	}
	return !attributed
}

// Evaluate folds one poll into a watch's dedup state. The first answer of a
// provider instance (even an empty one) is its baseline and is absorbed
// silently; after that its unseen results are new, except those only
// attributed to upstream engines that were unresponsive when the instance was
// baselined (their first answer is absorbed too). A result is new when any
// provider returning it qualifies. Failed providers change nothing, so a
// failed or degraded poll never clears the baseline or invents items, and a
// provider or engine recovering later never floods the inbox.
//
// Trade-off: SearXNG reports failed engines but not engines that answered
// with nothing, so an engine enabled after the baseline files its current
// results as new once (bounded by MaxNewPerRun).
func Evaluate(prev store.WatchState, poll *search.PollResult) (store.WatchState, []store.WatchItemPayload, api.WatchStatus) {
	seenSet := make(map[string]bool, len(prev.Seen))
	for _, id := range prev.Seen {
		seenSet[id] = true
	}
	configured := map[int64]bool{}
	for id := range poll.Healthy {
		configured[id] = true
	}
	for _, id := range poll.Unhealthy {
		configured[id] = true
	}
	// Forget removed instances; a re-added one baselines again.
	baselined := map[int64]bool{}
	for _, id := range prev.Baselined {
		if configured[id] {
			baselined[id] = true
		}
	}
	pending := map[string]bool{}
	for _, key := range prev.Pending {
		if baselined[keyInstance(key)] {
			pending[key] = true
		}
	}

	ids := make([]int64, 0, len(poll.Healthy))
	for id := range poll.Healthy {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	first := map[string]api.Result{}
	fresh := map[string]bool{}
	var order []string
	for _, pid := range ids {
		wasBaselined := baselined[pid]
		for _, r := range poll.Healthy[pid] {
			if r.ID == "" {
				continue
			}
			if _, ok := first[r.ID]; !ok {
				first[r.ID] = r
				order = append(order, r.ID)
			}
			if wasBaselined && fromKnownSource(pid, r, pending) {
				fresh[r.ID] = true
			}
		}
		down := poll.Down[pid]
		if !wasBaselined {
			baselined[pid] = true
			for _, e := range down {
				pending[pendingKey(pid, e)] = true
			}
			continue
		}
		// Pending engines that answered this time are baselined now.
		for key := range pending {
			if keyInstance(key) == pid {
				_, engine, _ := strings.Cut(key, "/")
				if !slices.Contains(down, engine) {
					delete(pending, key)
				}
			}
		}
	}
	var items []store.WatchItemPayload
	for _, id := range order {
		if fresh[id] && !seenSet[id] && len(items) < MaxNewPerRun {
			items = append(items, itemFrom(first[id]))
		}
	}

	// Most recently seen IDs move to the end; the oldest fall off first.
	seen := make([]string, 0, len(prev.Seen)+len(order))
	for _, id := range prev.Seen {
		if _, again := first[id]; !again {
			seen = append(seen, id)
		}
	}
	seen = append(seen, order...)
	if over := len(seen) - store.MaxWatchSeen; over > 0 {
		seen = seen[over:]
	}
	next := store.WatchState{Seen: seen, Baselined: make([]int64, 0, len(baselined))}
	for id := range baselined {
		next.Baselined = append(next.Baselined, id)
	}
	slices.Sort(next.Baselined)
	for key := range pending {
		next.Pending = append(next.Pending, key)
	}
	slices.Sort(next.Pending)
	if over := len(next.Pending) - maxPending; over > 0 {
		next.Pending = next.Pending[over:]
	}

	status := api.WatchStatusOK
	switch {
	case len(poll.Healthy) == 0:
		status = api.WatchStatusFailed
	case len(poll.Unhealthy) > 0 || len(poll.Inconclusive) > 0:
		// Inconclusive is not a failure: a suspended engine would otherwise
		// keep the watch in backoff forever.
		status = api.WatchStatusPartial
	}
	return next, items, status
}

func itemFrom(r api.Result) store.WatchItemPayload {
	snippet := r.Snippet
	if len(snippet) > maxSnippet {
		cut := maxSnippet
		for cut > 0 && !utf8.RuneStart(snippet[cut]) {
			cut--
		}
		snippet = snippet[:cut] + "…"
	}
	return store.WatchItemPayload{
		Title: r.Title, URL: r.URL, Host: r.Host, DisplayURL: r.DisplayURL,
		Snippet: snippet, Published: r.Published,
	}
}

// reason maps errors to fixed log strings: upstream and store errors can
// embed URLs or queries, which must never reach logs.
func reason(err error) string {
	var rl *provider.RateLimitedError
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, search.ErrAllFailed), errors.As(err, &rl):
		return "providers_failed"
	case errors.Is(err, store.ErrNotFound):
		return "not_found"
	default:
		return "internal"
	}
}
