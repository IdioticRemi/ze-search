// Package search fans a query out to the configured provider instances,
// merges and deduplicates their results, applies domain rules, and caches
// responses so repeated searches never hit upstream twice.
package search

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const (
	// totalSearchDeadline bounds end-to-end fan-out latency, including any
	// fallback wave triggered after primary ("always") providers complete.
	totalSearchDeadline = 10 * time.Second
	// providerDeadline bounds a single provider wave. If primary providers
	// exhaust the full 7s, fallback receives the remaining 3s; if primary
	// providers fail fast (cooldown or refused connection), fallback starts
	// immediately with up to 7s.
	providerDeadline = 7 * time.Second
	maxCooldown      = time.Hour
	resultTTL        = 10 * time.Minute
	emptyResultTTL   = time.Minute
	suggestTTL       = 30 * time.Minute
)

// ErrAllFailed is returned when no provider produced a response.
var ErrAllFailed = errors.New("all providers failed")

// ErrNoProviders is returned when nothing serves the requested vertical.
var ErrNoProviders = errors.New("no provider configured for this vertical")

// ErrBoundedMapsUnsupported is returned when a bounded maps search is requested
// but no enabled provider supports bounded bounding-box queries.
var ErrBoundedMapsUnsupported = errors.New("no provider supports bounded map search")

// ErrBadBounds is returned for invalid or misplaced map bounding-box requests.
var ErrBadBounds = errors.New("invalid map bounds")

type Service struct {
	mu           sync.RWMutex
	instances    []provider.Instance
	results      *cache.LRU[*api.SearchResponse]
	suggest      *cache.LRU[[]string]
	compareCache *cache.LRU[*provider.Response]
	sf           singleflight.Group
	compareSF    singleflight.Group
	compareSalt  [16]byte
	compareGen   atomic.Uint64
	now          func() time.Time

	scopeMu sync.Mutex
	scopes  map[string]*scopeSlot

	statusMu sync.Mutex
	status   map[int64]api.ProviderStatus
	cooldown map[int64]time.Time

	usage *usageTracker
}

type scopeSlot struct {
	sem  chan struct{}
	refs int
}

const perScopeSearchLimit = 2

func NewService(instances []provider.Instance) *Service {
	var salt [16]byte
	_, _ = rand.Read(salt[:])
	return &Service{
		instances:    instances,
		results:      cache.NewLRU[*api.SearchResponse](500),
		suggest:      cache.NewLRU[[]string](2000),
		compareCache: cache.NewLRU[*provider.Response](500),
		compareSalt:  salt,
		now:          time.Now,
		scopes:       map[string]*scopeSlot{},
		status:       map[int64]api.ProviderStatus{},
		cooldown:     map[int64]time.Time{},
	}
}

// SetInstances swaps the provider set and drops cached responses. Active
// cooldowns for surviving instances of the same type are preserved so editing
// or reordering one provider never lifts another provider's rate-limit backoff.
func (s *Service) SetInstances(instances []provider.Instance) {
	s.mu.Lock()
	oldTypes := make(map[int64]string, len(s.instances))
	for _, in := range s.instances {
		oldTypes[in.ID] = in.Type
	}
	s.instances = instances
	s.compareGen.Add(1)
	s.compareCache.Purge()
	s.mu.Unlock()

	keep := make(map[int64]struct{}, len(instances))
	for _, in := range instances {
		if prev, ok := oldTypes[in.ID]; !ok || prev == in.Type {
			keep[in.ID] = struct{}{}
		}
	}
	s.statusMu.Lock()
	for id := range s.cooldown {
		if _, ok := keep[id]; !ok {
			delete(s.cooldown, id)
		}
	}
	s.statusMu.Unlock()
	s.results.Purge()
	s.suggest.Purge()
}

// ClearCooldown drops any active rate-limit cooldown for a single instance
// (called when an operator updates that instance's configuration or secrets).
func (s *Service) ClearCooldown(id int64) {
	s.statusMu.Lock()
	delete(s.cooldown, id)
	s.statusMu.Unlock()
}

func (s *Service) instancesFor(v provider.Vertical) []provider.Instance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []provider.Instance
	for _, in := range s.instances {
		for _, pv := range in.Provider.Verticals() {
			if pv == v {
				out = append(out, in)
				break
			}
		}
	}
	return out
}

// AvailableVerticals returns the union served by enabled runtime instances.
func (s *Service) AvailableVerticals() []api.Vertical {
	out := make([]api.Vertical, 0)
	for _, v := range provider.KnownVerticals() {
		if len(s.instancesFor(v)) > 0 {
			out = append(out, v)
		}
	}
	return out
}

// CanSearchBoundedMaps reports whether at least one enabled maps provider
// implements genuine bounded bounding-box search.
func (s *Service) CanSearchBoundedMaps() bool {
	for _, in := range s.instancesFor(provider.VerticalMaps) {
		if provider.CanSearchBoundedMaps(in.Provider) {
			return true
		}
	}
	return false
}

type Request struct {
	// Scope isolates user-derived caches, flights and per-profile admission in
	// key mode (non-secret profile ID). Empty in none mode.
	Scope      string
	Text       string
	Vertical   provider.Vertical
	Cursor     string // opaque composite cursor from a previous response
	Language   string
	SafeSearch int
	TimeRange  api.TimeRange
	// Bounds restricts Maps searches to providers implementing BoundedMapsSearcher
	// and is included in the server cache key.
	Bounds *api.MapBounds
	// Rules apply to copies after the shared cache.
	Rules      []api.DomainRule
	Tags       []api.DomainTags
	TagEffects map[api.DomainTag]api.TagEffect
	// Lists are the reputation lists the owner enabled. Owner tags and
	// dismissals in Tags always win over them.
	Lists       []*reputation.List
	HomeArea    *api.HomeArea
	NearMe      bool
	LensDomains []string
	// OmitDomains are search-scoped excluded hosts applied on copies after
	// permanent site rules on Web and News searches.
	OmitDomains []string
	// HideInstanceNames reports failures by provider type: instance names are
	// installation configuration that personal profiles must not see.
	HideInstanceNames bool
	// ForAI skips providers whose Policy disallows AI grounding (e.g. Brave),
	// avoiding an unnecessary upstream query when their results would be dropped.
	ForAI bool
}

func (s *Service) acquireScope(ctx context.Context, scope string) (func(), error) {
	if scope == "" {
		return func() {}, nil
	}
	s.scopeMu.Lock()
	slot := s.scopes[scope]
	if slot == nil {
		slot = &scopeSlot{sem: make(chan struct{}, perScopeSearchLimit)}
		s.scopes[scope] = slot
	}
	slot.refs++
	s.scopeMu.Unlock()
	releaseRef := func() {
		s.scopeMu.Lock()
		if sl := s.scopes[scope]; sl != nil {
			if sl.refs--; sl.refs == 0 {
				delete(s.scopes, scope)
			}
		}
		s.scopeMu.Unlock()
	}
	select {
	case slot.sem <- struct{}{}:
		return func() {
			<-slot.sem
			releaseRef()
		}, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}

func (s *Service) Search(ctx context.Context, r Request) (*api.SearchResponse, error) {
	r.Text = strings.Join(strings.Fields(r.Text), " ")
	boundsKey := ""
	if r.Bounds != nil {
		if r.Vertical != provider.VerticalMaps {
			return nil, ErrBadBounds
		}
		norm, err := provider.NormalizeBounds(*r.Bounds)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBadBounds, err)
		}
		r.Bounds = &norm
		boundsKey = provider.FormatBounds(norm)
	}
	key := strings.Join([]string{string(r.Vertical), r.Text, r.Cursor, r.Language, strconv.Itoa(r.SafeSearch), string(r.TimeRange)}, "\x00")
	if boundsKey != "" {
		key += "\x00bbox=" + boundsKey
	}
	if r.Scope != "" {
		key = r.Scope + "\x00" + key
	}

	hasNoAI := s.hasDisallowedAI(r.Vertical)
	cacheKey := key
	resp, ok := s.results.Get(key)
	if !ok && r.ForAI && hasNoAI {
		resp, ok = s.results.Get("ai\x00" + key)
		if ok {
			cacheKey = "ai\x00" + key
		}
	}
	if !ok {
		sfKey := "s\x00" + key
		if r.ForAI && hasNoAI {
			sfKey = "ai\x00" + key
			cacheKey = sfKey
		}
		v, err, _ := s.sf.Do(sfKey, func() (any, error) {
			// A caller can miss the cache just before a previous flight fills
			// it. Recheck here, and publish before releasing this flight.
			if cached, ok := s.results.Get(key); ok {
				return cached, nil
			}
			if r.ForAI && hasNoAI {
				if cached, ok := s.results.Get("ai\x00" + key); ok {
					return cached, nil
				}
			}
			release, err := s.acquireScope(ctx, r.Scope)
			if err != nil {
				return nil, err
			}
			defer release()
			// Detach from the first caller's cancellation so a closed tab
			// doesn't fail the shared request for everyone else.
			ctx := context.WithoutCancel(ctx)
			resp, cacheable, aiSafe, err := s.fanOut(ctx, r)
			if err != nil {
				return nil, err
			}
			if cacheable {
				ttl := responseTTL(applyLens(resp, r.LensDomains))
				if ttl > 0 {
					s.results.Set(key, resp, ttl)
				}
			} else if aiSafe != nil {
				// Cache the AI-safe subset from cacheable providers so a follow-up
				// AI answer reuses them without re-querying SearXNG/Mojeek/Marginalia.
				ttl := responseTTL(applyLens(aiSafe, r.LensDomains))
				if ttl > 0 {
					s.results.Set("ai\x00"+key, aiSafe, ttl)
				}
			}
			return resp, nil
		})
		if err != nil {
			return nil, err
		}
		resp = v.(*api.SearchResponse)
	}
	resp = applyLens(resp, r.LensDomains)
	if len(r.LensDomains) > 0 && len(resp.Results) == 0 {
		// Existing site: queries can reuse a cache entry populated without a
		// lens. Shorten its lifetime too, without extending it on each hit.
		s.results.LimitTTL(cacheKey, responseTTL(resp))
	}
	return applyPlaceRules(applyOmitDomains(applyDomainRules(resp, r), r), r.HomeArea, r.NearMe), nil
}

func responseTTL(resp *api.SearchResponse) time.Duration {
	if len(resp.Results) > 0 {
		return resultTTL
	}
	if len(resp.Degraded) > 0 {
		return 0
	}
	return emptyResultTTL
}

// A lens filters copies after the shared cache, independently of site rules.
func applyLens(resp *api.SearchResponse, domains []string) *api.SearchResponse {
	if len(domains) == 0 {
		return resp
	}
	cp := *resp
	cp.Results = make([]api.Result, 0, len(resp.Results))
	for _, result := range resp.Results {
		for _, domain := range domains {
			if urlnorm.HostMatches(result.Host, domain) {
				cp.Results = append(cp.Results, result)
				break
			}
		}
	}
	// Unscoped upstream answers and infoboxes have no host to verify.
	cp.Answers = []api.Answer{}
	cp.Infobox = nil
	return &cp
}

type waveOutcome struct {
	resp *provider.Response
	err  error
}

func isFallback(m api.ProviderUseMode) bool {
	return m == api.ProviderUseFallback
}

func (s *Service) cooldownRemaining(id int64) time.Duration {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	until, ok := s.cooldown[id]
	if !ok {
		return 0
	}
	rem := until.Sub(s.now())
	if rem <= 0 {
		delete(s.cooldown, id)
		return 0
	}
	return rem
}

func (s *Service) recordCooldown(id int64, retryAfter time.Duration) {
	if retryAfter <= 0 {
		return
	}
	if retryAfter > maxCooldown {
		retryAfter = maxCooldown
	}
	until := s.now().Add(retryAfter)
	s.statusMu.Lock()
	if until.After(s.cooldown[id]) {
		s.cooldown[id] = until
	}
	s.statusMu.Unlock()
}

func hasResults(lists [][]api.Result) bool {
	for _, l := range lists {
		if len(l) > 0 {
			return true
		}
	}
	return false
}

func (s *Service) runWave(ctx context.Context, instances []provider.Instance, cursors map[string]string, r Request, budget time.Duration) []waveOutcome {
	outcomes := make([]waveOutcome, len(instances))
	var wg sync.WaitGroup
	for i, in := range instances {
		cur := cursors[strconv.FormatInt(in.ID, 10)]
		if rem := s.cooldownRemaining(in.ID); rem > 0 {
			err := &provider.RateLimitedError{RetryAfter: rem}
			// Preserve the original failure's CheckedAt/LatencyMs when already
			// recorded as rate-limited so cooldown skips don't look like fresh probes.
			s.statusMu.Lock()
			st, exists := s.status[in.ID]
			if !exists || st.State != api.ProviderStateError || st.Message != "rate limited" {
				now := s.now().UTC()
				s.status[in.ID] = api.ProviderStatus{State: api.ProviderStateError, Message: "rate limited", CheckedAt: &now}
			}
			s.statusMu.Unlock()
			outcomes[i] = waveOutcome{err: err}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			wctx, cancel := context.WithTimeout(ctx, budget)
			defer cancel()
			started := s.now()
			pq := provider.Query{
				Text: r.Text, Vertical: r.Vertical, Cursor: cur,
				Language: r.Language, SafeSearch: r.SafeSearch, TimeRange: r.TimeRange,
			}
			var (
				resp *provider.Response
				err  error
			)
			if r.Bounds != nil {
				bm, ok := in.Provider.(provider.BoundedMapsSearcher)
				if !ok || !bm.SupportsBoundedMaps() {
					err = ErrBoundedMapsUnsupported
				} else {
					resp, err = bm.SearchBoundedMaps(wctx, pq, *r.Bounds)
				}
			} else {
				resp, err = in.Provider.Search(wctx, pq)
			}
			elapsed := s.now().Sub(started)
			var rl *provider.RateLimitedError
			if errors.As(err, &rl) {
				s.recordCooldown(in.ID, rl.RetryAfter)
			}
			s.recordStatus(in.ID, elapsed, resp, err)
			if !errors.Is(err, context.Canceled) {
				s.recordUsageIfActive(in.ID, elapsed, err, isFallback(in.UseMode))
			}
			outcomes[i] = waveOutcome{resp, err}
		}()
	}
	wg.Wait()
	return outcomes
}

func (s *Service) hasDisallowedAI(v provider.Vertical) bool {
	for _, in := range s.instancesFor(v) {
		if !provider.CanUseForAI(in.Provider) {
			return true
		}
	}
	return false
}

// AIAllowed reports whether r may be used to ground AI answers based on the
// policy of the active provider type that supplied its title and snippet.
func (s *Service) AIAllowed(r api.Result) bool {
	if len(r.Sources) == 0 {
		return true
	}
	primary := r.Sources[0].Provider
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, in := range s.instances {
		if in.Type == primary && !provider.CanUseForAI(in.Provider) {
			return false
		}
	}
	return true
}

// RetainAllowed reports whether the content of a result with these sources
// (title, snippet, place and media details) may be kept in a saved library.
// The primary source supplied the shown content; it must be an active
// provider type whose terms allow storing results. Unknown sources fail closed.
func (s *Service) RetainAllowed(sources []api.Source) bool {
	if len(sources) == 0 {
		return false
	}
	primary := sources[0].Provider
	s.mu.RLock()
	defer s.mu.RUnlock()
	found := false
	for _, in := range s.instances {
		if in.Type != primary {
			continue
		}
		if !provider.CanCache(in.Provider) {
			return false
		}
		found = true
	}
	return found
}

func emptySearchResponse(q string) *api.SearchResponse {
	return &api.SearchResponse{
		Query:       q,
		Results:     []api.Result{},
		Answers:     []api.Answer{},
		Suggestions: []string{},
		Corrections: []string{},
		Degraded:    []api.Degraded{},
	}
}

func (s *Service) fanOut(ctx context.Context, r Request) (*api.SearchResponse, bool, *api.SearchResponse, error) {
	start := s.now()
	instances := s.instancesFor(r.Vertical)
	if len(instances) == 0 {
		return nil, false, nil, ErrNoProviders
	}
	if r.Bounds != nil {
		bounded := make([]provider.Instance, 0, len(instances))
		for _, in := range instances {
			if provider.CanSearchBoundedMaps(in.Provider) {
				bounded = append(bounded, in)
			}
		}
		if len(bounded) == 0 {
			return nil, false, nil, ErrBoundedMapsUnsupported
		}
		instances = bounded
	}
	cursors, err := decodeCursor(r.Cursor)
	if err != nil {
		return nil, false, nil, err
	}

	cacheable := true
	out := emptySearchResponse(r.Text)
	next, prev := map[string]string{}, map[string]string{}
	var lists [][]api.Result
	var aiLists [][]api.Result
	var aiDegraded []api.Degraded
	aiCacheable := true
	aiAnswered := 0
	answered := 0
	var lastErr error

	collect := func(wave []provider.Instance, outcomes []waveOutcome) {
		for i, o := range outcomes {
			in := wave[i]
			if o.resp == nil && o.err == nil {
				continue
			}
			if o.err != nil {
				lastErr = o.err
				slog.Warn("provider failed", "provider_id", in.ID, "reason", describe(o.err))
				name := in.Name
				reason := describe(o.err)
				if r.HideInstanceNames {
					name = in.Type
					reason = "unavailable"
				}
				d := api.Degraded{Provider: name, Reason: reason}
				out.Degraded = append(out.Degraded, d)
				if provider.CanUseForAI(in.Provider) {
					aiDegraded = append(aiDegraded, d)
				}
				continue
			}
			answered++
			if !provider.CanCache(in.Provider) {
				cacheable = false
				if provider.CanUseForAI(in.Provider) {
					aiCacheable = false
				}
			} else if provider.CanUseForAI(in.Provider) {
				aiAnswered++
				aiLists = append(aiLists, o.resp.Results)
				aiDegraded = append(aiDegraded, o.resp.Degraded...)
			}
			lists = append(lists, o.resp.Results)
			out.Answers = append(out.Answers, o.resp.Answers...)
			if out.Infobox == nil {
				out.Infobox = o.resp.Infobox
			}
			out.Suggestions = appendUnique(out.Suggestions, o.resp.Suggestions...)
			out.Corrections = appendUnique(out.Corrections, o.resp.Corrections...)
			out.Degraded = append(out.Degraded, o.resp.Degraded...)
			id := strconv.FormatInt(in.ID, 10)
			if o.resp.Next != "" {
				next[id] = o.resp.Next
			}
			if o.resp.Prev != "" {
				prev[id] = o.resp.Prev
			}
		}
	}

	if r.Cursor != "" {
		// Later pages query only the instances present in the decoded cursor
		// and never switch into fallback mid-pagination.
		var selected []provider.Instance
		for _, in := range instances {
			if cur := cursors[strconv.FormatInt(in.ID, 10)]; cur != "" {
				if r.ForAI && !provider.CanUseForAI(in.Provider) {
					cacheable = false
					continue
				}
				selected = append(selected, in)
			}
		}
		if len(selected) > 0 {
			collect(selected, s.runWave(ctx, selected, cursors, r, providerDeadline))
		} else if r.ForAI {
			return emptySearchResponse(r.Text), false, nil, nil
		}
	} else {
		var primary, fallback []provider.Instance
		hadPrimary := false
		for _, in := range instances {
			if isFallback(in.UseMode) {
				if r.ForAI && !provider.CanUseForAI(in.Provider) {
					cacheable = false
					continue
				}
				fallback = append(fallback, in)
			} else {
				hadPrimary = true
				if r.ForAI && !provider.CanUseForAI(in.Provider) {
					cacheable = false
					continue
				}
				primary = append(primary, in)
			}
		}
		// If every primary ("always") instance was excluded by AI policy, return
		// empty rather than promoting a fallback (possibly paid) provider for AI.
		if r.ForAI && hadPrimary && len(primary) == 0 {
			return emptySearchResponse(r.Text), false, nil, nil
		}
		if len(primary) > 0 {
			collect(primary, s.runWave(ctx, primary, cursors, r, providerDeadline))
			if len(fallback) > 0 && (answered == 0 || !hasResults(lists)) {
				if remaining := totalSearchDeadline - s.now().Sub(start); remaining > 0 {
					budget := min(providerDeadline, remaining)
					collect(fallback, s.runWave(ctx, fallback, cursors, r, budget))
				}
			}
		} else if len(fallback) > 0 {
			collect(fallback, s.runWave(ctx, fallback, cursors, r, providerDeadline))
		} else if r.ForAI {
			return emptySearchResponse(r.Text), false, nil, nil
		}
	}

	if answered == 0 {
		if lastErr != nil {
			return nil, false, nil, fmt.Errorf("%w: %w", ErrAllFailed, lastErr)
		}
		return nil, false, nil, ErrAllFailed
	}

	out.Results = merge(lists)
	// Cursors carry their page number; older cursors without one (0) never
	// set PrevFirst.
	page := 1
	if r.Cursor != "" {
		page, _ = strconv.Atoi(cursors[pageKey])
		// The page number makes every token unique, so catch a provider that
		// repeats its cursor here: no provider moved on means no next page.
		stuck := true
		for id, c := range next {
			stuck = stuck && cursors[id] == c
		}
		if stuck {
			clear(next)
		}
	}
	if len(next) > 0 && page > 0 {
		next[pageKey] = strconv.Itoa(page + 1)
	}
	if len(prev) > 0 && page > 2 {
		prev[pageKey] = strconv.Itoa(page - 1)
	}
	out.Next = encodeCursor(next)
	out.Prev = encodeCursor(prev)
	out.PrevFirst = len(prev) > 0 && page == 2
	out.TookMs = s.now().Sub(start).Milliseconds()

	var aiSafe *api.SearchResponse
	if !cacheable && aiCacheable && aiAnswered > 0 {
		if r.ForAI {
			aiSafe = out
		} else if hasResults(aiLists) {
			aiSafe = emptySearchResponse(r.Text)
			aiSafe.Results = merge(aiLists)
			aiSafe.Degraded = aiDegraded
		}
	}
	return out, cacheable, aiSafe, nil
}

// merge interleaves provider lists in configured order and collapses
// duplicates (same normalized URL), keeping the first position and all
// sources. Provider scores are not comparable, so no re-ranking happens.
func merge(lists [][]api.Result) []api.Result {
	out := []api.Result{}
	seen := map[string]int{}
	for i := 0; ; i++ {
		progressed := false
		for _, l := range lists {
			if i >= len(l) {
				continue
			}
			progressed = true
			r := l[i]
			if at, dup := seen[r.ID]; dup {
				out[at].Sources = append(out[at].Sources, r.Sources...)
				continue
			}
			seen[r.ID] = len(out)
			out = append(out, r)
		}
		if !progressed {
			return out
		}
	}
}

func applyDomainRules(resp *api.SearchResponse, req Request) *api.SearchResponse {
	if req.Vertical == "maps" {
		return resp
	}
	policy := NewHostPolicy(req.Rules, req.Tags, req.TagEffects, req.Lists)
	cp := *resp
	cp.Hidden = 0
	cp.Results = make([]api.Result, 0, len(resp.Results))
	type ranked struct {
		result api.Result
		tier   int
		key    float64
	}
	items := make([]ranked, 0, len(resp.Results))
	for i, r := range resp.Results {
		r.OriginalIndex = &i
		res := policy.Resolve(r.Host)
		r.Rule = res.Rule
		r.Tags = res.Tags
		// Every match is sent so the UI can re-apply the owner's rules when
		// they change; web/src/lib/site-tags.ts resultTags mirrors this.
		r.ListTags = res.ListTags
		action := res.Effect
		if r.Kind == api.ResultKindPlace {
			action = ""
			r.Rule = ""
			r.Tags = nil
			r.ListTags = nil
		}
		if action == api.DomainActionBlock {
			cp.Hidden++
			continue
		}
		if req.Vertical == provider.VerticalImages {
			action = ""
			r.Rule = ""
			r.Tags = nil
			r.ListTags = nil
		}
		r.Effect = action
		r.EffectTag = ""
		r.EffectSource = ""
		if action != "" {
			r.EffectTag = res.EffectTag
			r.EffectSource = res.EffectSource
		}
		item := ranked{result: r, tier: 1, key: float64(i)}
		switch action {
		case api.DomainActionPin:
			item.tier = 0
		case api.DomainActionRaise:
			item.key -= 4.5
		case api.DomainActionLower:
			item.tier = 2
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].tier != items[j].tier {
			return items[i].tier < items[j].tier
		}
		return items[i].key < items[j].key
	})
	for _, item := range items {
		cp.Results = append(cp.Results, item.result)
	}
	return &cp
}

// applyOmitDomains removes visible Web/News results matching search-scoped
// omitted hosts on a copy after permanent site rules. Matching uses
// urlnorm.HostMatches at DNS label boundaries.
func applyOmitDomains(resp *api.SearchResponse, req Request) *api.SearchResponse {
	if len(req.OmitDomains) == 0 || (req.Vertical != provider.VerticalWeb && req.Vertical != provider.VerticalNews) {
		return resp
	}
	domains := make([]string, 0, len(req.OmitDomains))
	for _, d := range req.OmitDomains {
		if norm := urlnorm.ASCIIHost(d); norm != "" {
			domains = append(domains, norm)
		}
	}
	if len(domains) == 0 {
		return resp
	}
	cp := *resp
	cp.Omitted = 0
	cp.Results = make([]api.Result, 0, len(resp.Results))
	for _, r := range resp.Results {
		if r.Kind != api.ResultKindPlace && hostOmitted(r.Host, domains) {
			cp.Omitted++
			continue
		}
		cp.Results = append(cp.Results, r)
	}
	return &cp
}

func hostOmitted(host string, domains []string) bool {
	h := urlnorm.ASCIIHost(host)
	if h == "" {
		return false
	}
	for _, domain := range domains {
		if urlnorm.HostMatches(h, domain) {
			return true
		}
	}
	return false
}

// Suggest returns autocomplete entries from the first provider that offers them.
func (s *Service) Suggest(ctx context.Context, text string) ([]string, error) {
	return s.SuggestScoped(ctx, "", text)
}

// SuggestScoped isolates suggestion cache and flights per principal scope.
func (s *Service) SuggestScoped(ctx context.Context, scope, text string) ([]string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{}, nil
	}
	key := scope + "\x00" + strings.ToLower(text)
	if v, ok := s.suggest.Get(key); ok {
		return v, nil
	}
	var (
		sg   provider.Suggester
		sgID int64
	)
	for _, in := range s.instancesFor(provider.VerticalWeb) {
		if isFallback(in.UseMode) {
			continue
		}
		if s.cooldownRemaining(in.ID) > 0 {
			continue
		}
		if x, ok := in.Provider.(provider.Suggester); ok {
			sg = x
			sgID = in.ID
			break
		}
	}
	if sg == nil {
		return []string{}, nil
	}
	v, err, _ := s.sf.Do("a\x00"+key, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		release, err := s.acquireScope(ctx, scope)
		if err != nil {
			return nil, err
		}
		defer release()
		got, err := sg.Suggest(ctx, text)
		var rl *provider.RateLimitedError
		if errors.As(err, &rl) {
			s.recordCooldown(sgID, rl.RetryAfter)
		}
		return got, err
	})
	if err != nil {
		return nil, err
	}
	list := v.([]string)
	if len(list) > 8 {
		list = list[:8]
	}
	s.suggest.Set(key, list, suggestTTL)
	return list, nil
}

func describe(err error) string {
	var rl *provider.RateLimitedError
	switch {
	case errors.Is(err, provider.ErrAuth):
		return "API key rejected"
	case errors.As(err, &rl):
		return "rate limited"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, provider.ErrUnavailable):
		return "unavailable"
	default:
		return "error"
	}
}

func appendUnique(dst []string, src ...string) []string {
	for _, s := range src {
		dup := false
		for _, d := range dst {
			if d == s {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, s)
		}
	}
	return dst
}

// Cursors are a base64url JSON map of provider instance ID → that
// provider's own opaque cursor, plus the page number under pageKey.
const pageKey = "page"

func encodeCursor(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	b, _ := json.Marshal(m)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ErrBadCursor is returned for malformed page cursors.
var ErrBadCursor = errors.New("invalid page cursor")

func decodeCursor(s string) (map[string]string, error) {
	m := map[string]string{}
	if s == "" {
		return m, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) > 2048 || json.Unmarshal(b, &m) != nil {
		return nil, ErrBadCursor
	}
	return m, nil
}

func (s *Service) recordStatus(id int64, took time.Duration, resp *provider.Response, err error) {
	now := s.now().UTC()
	st := api.ProviderStatus{State: api.ProviderStateOK, LatencyMs: took.Milliseconds(), CheckedAt: &now}
	switch {
	case errors.Is(err, context.Canceled):
		return
	case err != nil:
		st.State, st.Message = api.ProviderStateError, describe(err)
	case resp != nil && len(resp.Degraded) > 0:
		st.State = api.ProviderStateDegraded
		names := make([]string, 0, len(resp.Degraded))
		for _, d := range resp.Degraded {
			names = append(names, d.Engine)
		}
		st.Message = "Unresponsive engines: " + strings.Join(names, ", ")
	}
	s.statusMu.Lock()
	s.status[id] = st
	s.statusMu.Unlock()
}

// Status returns the last observed status of a provider instance.
func (s *Service) Status(id int64) api.ProviderStatus {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if st, ok := s.status[id]; ok {
		return st
	}
	return api.ProviderStatus{State: api.ProviderStateUnknown}
}
