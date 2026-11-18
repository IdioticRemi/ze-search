// Package search fans a query out to the configured provider instances,
// merges and deduplicates their results, applies domain rules, and caches
// responses so repeated searches never hit upstream twice.
package search

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const (
	providerDeadline = 7 * time.Second
	resultTTL        = 10 * time.Minute
	emptyResultTTL   = time.Minute
	suggestTTL       = 30 * time.Minute
)

// ErrAllFailed is returned when no provider produced a response.
var ErrAllFailed = errors.New("all providers failed")

// ErrNoProviders is returned when nothing serves the requested vertical.
var ErrNoProviders = errors.New("no provider configured for this vertical")

type Service struct {
	mu        sync.RWMutex
	instances []provider.Instance
	results   *cache.LRU[*api.SearchResponse]
	suggest   *cache.LRU[[]string]
	sf        singleflight.Group

	statusMu sync.Mutex
	status   map[int64]api.ProviderStatus
}

func NewService(instances []provider.Instance) *Service {
	return &Service{
		instances: instances,
		results:   cache.NewLRU[*api.SearchResponse](500),
		suggest:   cache.NewLRU[[]string](2000),
		status:    map[int64]api.ProviderStatus{},
	}
}

// SetInstances swaps the provider set and drops cached responses.
func (s *Service) SetInstances(instances []provider.Instance) {
	s.mu.Lock()
	s.instances = instances
	s.mu.Unlock()
	s.results.Purge()
	s.suggest.Purge()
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

type Request struct {
	Text       string
	Vertical   provider.Vertical
	Cursor     string // opaque composite cursor from a previous response
	Language   string
	SafeSearch int
	TimeRange  api.TimeRange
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
}

func (s *Service) Search(ctx context.Context, r Request) (*api.SearchResponse, error) {
	r.Text = strings.Join(strings.Fields(r.Text), " ")
	key := strings.Join([]string{string(r.Vertical), r.Text, r.Cursor, r.Language, strconv.Itoa(r.SafeSearch), string(r.TimeRange)}, "\x00")

	resp, ok := s.results.Get(key)
	if !ok {
		v, err, _ := s.sf.Do("s\x00"+key, func() (any, error) {
			// A caller can miss the cache just before a previous flight fills
			// it. Recheck here, and publish before releasing this flight.
			if cached, ok := s.results.Get(key); ok {
				return cached, nil
			}
			// Detach from the first caller's cancellation so a closed tab
			// doesn't fail the shared request for everyone else.
			ctx := context.WithoutCancel(ctx)
			resp, err := s.fanOut(ctx, r)
			if err != nil {
				return nil, err
			}
			ttl := responseTTL(applyLens(resp, r.LensDomains))
			if ttl > 0 {
				s.results.Set(key, resp, ttl)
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
		s.results.LimitTTL(key, responseTTL(resp))
	}
	return applyPlaceRules(applyDomainRules(resp, r), r.HomeArea, r.NearMe), nil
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

func (s *Service) fanOut(ctx context.Context, r Request) (*api.SearchResponse, error) {
	start := time.Now()
	instances := s.instancesFor(r.Vertical)
	if len(instances) == 0 {
		return nil, ErrNoProviders
	}
	cursors, err := decodeCursor(r.Cursor)
	if err != nil {
		return nil, err
	}

	type outcome struct {
		resp *provider.Response
		err  error
	}
	outcomes := make([]outcome, len(instances))
	var wg sync.WaitGroup
	for i, in := range instances {
		id := strconv.FormatInt(in.ID, 10)
		cur, has := cursors[id]
		if r.Cursor != "" && !has {
			continue // this provider has no further pages
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, providerDeadline)
			defer cancel()
			started := time.Now()
			resp, err := in.Provider.Search(ctx, provider.Query{
				Text: r.Text, Vertical: r.Vertical, Cursor: cur,
				Language: r.Language, SafeSearch: r.SafeSearch, TimeRange: r.TimeRange,
			})
			s.recordStatus(in.ID, time.Since(started), resp, err)
			outcomes[i] = outcome{resp, err}
		}()
	}
	wg.Wait()

	out := &api.SearchResponse{
		Query:       r.Text,
		Results:     []api.Result{},
		Answers:     []api.Answer{},
		Suggestions: []string{},
		Corrections: []string{},
		Degraded:    []api.Degraded{},
	}
	next, prev := map[string]string{}, map[string]string{}
	var lists [][]api.Result
	answered := 0
	var lastErr error
	for i, o := range outcomes {
		in := instances[i]
		if o.resp == nil && o.err == nil {
			continue // skipped (exhausted)
		}
		if o.err != nil {
			lastErr = o.err
			slog.Warn("provider failed", "provider", in.Name, "err", o.err)
			out.Degraded = append(out.Degraded, api.Degraded{Provider: in.Name, Reason: describe(o.err)})
			continue
		}
		answered++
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
	if answered == 0 {
		return nil, fmt.Errorf("%w: %w", ErrAllFailed, lastErr)
	}

	out.Results = merge(lists)
	out.Next = encodeCursor(next)
	out.Prev = encodeCursor(prev)
	out.TookMs = time.Since(start).Milliseconds()
	return out, nil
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

var oppositeTag = map[api.DomainTag]api.DomainTag{
	api.DomainTagTrusted:    api.DomainTagUnreliable,
	api.DomainTagUnreliable: api.DomainTagTrusted,
}

func applyDomainRules(resp *api.SearchResponse, req Request) *api.SearchResponse {
	if req.Vertical == "maps" {
		return resp
	}
	rules := make(map[string]api.DomainAction, len(req.Rules))
	for _, rule := range req.Rules {
		rules[rule.Domain] = rule.Action
	}
	tags := make(map[string]api.DomainTags, len(req.Tags))
	for _, site := range req.Tags {
		tags[site.Domain] = site
	}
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
		var action api.DomainAction
		var ruleDomain string
		collected := map[api.DomainTag]bool{}
		dismissed := map[api.DomainTag]bool{}
		var listed []api.ListTag
		matched := map[string]bool{} // per list: the longest match wins
		// Walk from the host towards its parents: the longest match wins.
		for host := r.Host; host != ""; {
			if a, ok := rules[host]; ok && action == "" {
				action = a
				ruleDomain = host
			}
			for _, tag := range tags[host].Tags {
				collected[tag] = true
			}
			for _, tag := range tags[host].Dismissed {
				dismissed[tag] = true
			}
			for _, l := range req.Lists {
				tag, ok := l.Tag(host)
				if !ok || matched[l.Meta.ID] {
					continue
				}
				matched[l.Meta.ID] = true
				if !slices.ContainsFunc(listed, func(t api.ListTag) bool { return t.Tag == tag }) {
					listed = append(listed, api.ListTag{Tag: tag, List: l.Meta.ID, Domain: host})
				}
			}
			_, rest, ok := strings.Cut(host, ".")
			if !ok {
				break
			}
			host = rest
		}
		r.Rule = action
		r.Tags = nil
		// Every match is sent so the UI can re-apply the owner's rules when
		// they change; web/src/lib/site-tags.ts resultTags mirrors this.
		r.ListTags = listed
		// The owner wins: their own tag, a dismissal on this domain or a
		// parent, or the opposite tag (trusted vs unreliable) all drop a
		// list's tag.
		var listedSources map[api.DomainTag]string
		if len(listed) != 0 {
			listedSources = make(map[api.DomainTag]string, len(listed))
		}
		for _, t := range listed {
			if !collected[t.Tag] && !dismissed[t.Tag] && !collected[oppositeTag[t.Tag]] {
				collected[t.Tag] = true
				listedSources[t.Tag] = t.List
			}
		}
		strongest := 0
		var strongestTag api.DomainTag
		for _, tag := range []api.DomainTag{api.DomainTagPaywall, api.DomainTagConsentWall, api.DomainTagUnreliable, api.DomainTagTrusted} {
			if !collected[tag] {
				continue
			}
			r.Tags = append(r.Tags, tag)
			effect := req.TagEffects[tag]
			strength := map[api.TagEffect]int{api.TagEffectHide: 3, api.TagEffectLower: 2, api.TagEffectRaise: 1}[effect]
			if strength > strongest {
				strongest = strength
				strongestTag = tag
			}
		}
		if action == "" {
			switch strongest {
			case 3:
				action = api.DomainActionBlock
			case 2:
				action = api.DomainActionLower
			case 1:
				action = api.DomainActionRaise
			}
		}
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
			if r.Rule != "" {
				r.EffectSource = ruleDomain
			} else {
				r.EffectTag = strongestTag
				r.EffectSource = listedSources[strongestTag]
			}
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

// Suggest returns autocomplete entries from the first provider that offers them.
func (s *Service) Suggest(ctx context.Context, text string) ([]string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{}, nil
	}
	key := strings.ToLower(text)
	if v, ok := s.suggest.Get(key); ok {
		return v, nil
	}
	var sg provider.Suggester
	for _, in := range s.instancesFor(provider.VerticalWeb) {
		if x, ok := in.Provider.(provider.Suggester); ok {
			sg = x
			break
		}
	}
	if sg == nil {
		return []string{}, nil
	}
	v, err, _ := s.sf.Do("a\x00"+key, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		return sg.Suggest(ctx, text)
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
// provider's own opaque cursor.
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
	now := time.Now().UTC()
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
