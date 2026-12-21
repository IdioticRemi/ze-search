package search

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

// ErrInvalidCompareSource is returned when a compare request selects no
// sources or references a source ID that is not an enabled Web instance.
var ErrInvalidCompareSource = errors.New("invalid comparison source")

// ErrCompareSourceChanged is returned when a selected source is fallback or
// metered and was not explicitly included in OptInSourceIDs.
var ErrCompareSourceChanged = errors.New("comparison source requires opt-in")

// CompareRequest requests an isolated, first-page Web ranking comparison
// across the explicitly selected provider instances.
type CompareRequest struct {
	Scope             string
	Text              string
	Language          string
	SafeSearch        int
	TimeRange         api.TimeRange
	Rules             []api.DomainRule
	Tags              []api.DomainTags
	TagEffects        map[api.DomainTag]api.TagEffect
	Lists             []*reputation.List
	LensDomains       []string
	OmitDomains       []string
	HideInstanceNames bool
	SourceIDs         []string
	OptInSourceIDs    []string
}

func (s *Service) compareSourceID(id int64) string {
	mac := hmac.New(sha256.New, s.compareSalt[:])
	_, _ = mac.Write([]byte("compare\x00"))
	_, _ = mac.Write([]byte(strconv.FormatInt(id, 10)))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

var knownProviderLabels = map[string]string{
	"searxng":    "SearXNG",
	"mojeek":     "Mojeek",
	"brave":      "Brave Search",
	"marginalia": "Marginalia",
}

func compareDisplayLabels(instances []provider.Instance, hideInstanceNames bool) []string {
	typeNames := map[string]string{}
	for _, info := range provider.Types() {
		typeNames[info.Type] = info.Name
	}
	base := make([]string, len(instances))
	counts := make(map[string]int, len(instances))
	for i, in := range instances {
		name := in.Name
		if hideInstanceNames || strings.TrimSpace(name) == "" {
			if dn, ok := typeNames[in.Type]; ok && dn != "" {
				name = dn
			} else if dn, ok := knownProviderLabels[strings.ToLower(in.Type)]; ok {
				name = dn
			} else {
				name = in.Type
			}
		}
		base[i] = name
		counts[name]++
	}
	seen := make(map[string]int, len(counts))
	labels := make([]string, len(instances))
	for i, b := range base {
		if counts[b] > 1 {
			seen[b]++
			labels[i] = fmt.Sprintf("%s %d", b, seen[b])
		} else {
			labels[i] = b
		}
	}
	return labels
}

// CompareSources lists enabled Web provider instances eligible for comparison
// without making any upstream calls.
func (s *Service) CompareSources(hideInstanceNames bool) []api.CompareSource {
	instances := s.instancesFor(provider.VerticalWeb)
	labels := compareDisplayLabels(instances, hideInstanceNames)
	out := make([]api.CompareSource, 0, len(instances))
	for i, in := range instances {
		metered := provider.IsMetered(in.Type)
		cacheable := provider.CanCache(in.Provider)
		fallback := isFallback(in.UseMode)
		cooldownSec := cooldownSeconds(s.cooldownRemaining(in.ID))
		useMode := in.UseMode
		if useMode == "" {
			useMode = api.ProviderUseAlways
		}
		out = append(out, api.CompareSource{
			ID:              s.compareSourceID(in.ID),
			Type:            in.Type,
			Label:           labels[i],
			UseMode:         useMode,
			Metered:         metered,
			Cacheable:       cacheable,
			DefaultSelected: !fallback && !metered,
			CooldownSec:     cooldownSec,
		})
	}
	return out
}

func cooldownSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	sec := int(math.Ceil(d.Seconds()))
	if sec < 1 {
		return 1
	}
	return sec
}

type compareRawOutcome struct {
	resp        *provider.Response
	err         error
	took        time.Duration
	rateLimited bool
	retryAfter  time.Duration
}

func (s *Service) compareInstancesAndGen() ([]provider.Instance, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	gen := s.compareGen.Load()
	var out []provider.Instance
	for _, in := range s.instances {
		for _, pv := range in.Provider.Verticals() {
			if pv == provider.VerticalWeb {
				out = append(out, in)
				break
			}
		}
	}
	return out, gen
}

// Compare runs an isolated first-page Web query against only the explicitly
// selected enabled instances and returns unmerged per-source rankings with
// URL-normalized overlap metadata. It never reads or writes s.results or s.suggest.
func (s *Service) Compare(ctx context.Context, r CompareRequest) (*api.CompareResponse, error) {
	start := s.now()
	r.Text = strings.Join(strings.Fields(r.Text), " ")
	instances, gen := s.compareInstancesAndGen()
	if len(instances) == 0 {
		return nil, ErrNoProviders
	}
	labels := compareDisplayLabels(instances, r.HideInstanceNames)

	wanted := make(map[string]struct{}, len(r.SourceIDs))
	for _, id := range r.SourceIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			wanted[id] = struct{}{}
		}
	}
	if len(wanted) == 0 {
		return nil, ErrInvalidCompareSource
	}

	optIn := make(map[string]struct{}, len(r.OptInSourceIDs))
	for _, id := range r.OptInSourceIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			optIn[id] = struct{}{}
		}
	}

	type selectedInst struct {
		inst     provider.Instance
		sourceID string
		label    string
	}
	var selected []selectedInst
	matched := make(map[string]bool, len(wanted))
	for i, in := range instances {
		sid := s.compareSourceID(in.ID)
		if _, ok := wanted[sid]; ok {
			selected = append(selected, selectedInst{inst: in, sourceID: sid, label: labels[i]})
			matched[sid] = true
		}
	}
	for id := range wanted {
		if !matched[id] {
			return nil, ErrInvalidCompareSource
		}
	}
	for _, sel := range selected {
		if isFallback(sel.inst.UseMode) || provider.IsMetered(sel.inst.Type) {
			if _, ok := optIn[sel.sourceID]; !ok {
				return nil, ErrCompareSourceChanged
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := s.acquireScope(ctx, r.Scope)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}

	var inflight sync.WaitGroup
	outcomes := make([]compareRawOutcome, len(selected))
	var wg sync.WaitGroup
	for i, sel := range selected {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcomes[i] = s.fetchCompareInstance(ctx, sel.inst, r, gen, &inflight)
		}()
	}
	wg.Wait()
	// Release synchronously on normal completion; only detach the WaitGroup
	// drain when the caller canceled early while upstream work may still run.
	if ctx.Err() == nil {
		inflight.Wait()
		release()
	} else {
		go func() {
			inflight.Wait()
			release()
		}()
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	sourceResults := make([]api.CompareSourceResult, len(selected))
	for i, sel := range selected {
		in := sel.inst
		o := outcomes[i]
		useMode := in.UseMode
		if useMode == "" {
			useMode = api.ProviderUseAlways
		}
		sr := api.CompareSourceResult{
			SourceID:  sel.sourceID,
			Type:      in.Type,
			Label:     sel.label,
			UseMode:   useMode,
			Metered:   provider.IsMetered(in.Type),
			Cacheable: provider.CanCache(in.Provider),
			TookMs:    o.took.Milliseconds(),
			Results:   []api.CompareResult{},
		}
		if o.err != nil {
			if o.rateLimited {
				sr.State = api.CompareSourceRateLimited
				sr.Message = "rate limited"
				sr.RetryAfterS = cooldownSeconds(o.retryAfter)
			} else {
				sr.State = api.CompareSourceError
				if r.HideInstanceNames {
					sr.Message = "unavailable"
				} else {
					sr.Message = describe(o.err)
				}
			}
			sourceResults[i] = sr
			continue
		}

		// Apply lens, site rules, and omit domains on a copy so cached raw
		// provider responses are never mutated.
		raw := o.resp
		if raw == nil {
			raw = &provider.Response{}
		}
		sr.Degraded = sanitizeCompareDegraded(raw.Degraded, in.Type, r.HideInstanceNames)

		filtered, hidden, omitted, provRanks := applyCompareFilters(raw.Results, r)
		if r.HideInstanceNames {
			filtered = stripCompareEngineNames(filtered)
		}
		sr.Hidden = hidden
		sr.Omitted = omitted
		if len(filtered) == 0 {
			sr.State = api.CompareSourceEmpty
		} else {
			sr.State = api.CompareSourceOK
		}
		sr.Results = make([]api.CompareResult, len(filtered))
		for idx, item := range filtered {
			sr.Results[idx] = api.CompareResult{
				Result:       item,
				Rank:         idx + 1,
				ProviderRank: provRanks[idx],
				OverlapKey:   compareOverlapKey(item),
			}
		}
		sourceResults[i] = sr
	}

	summary := annotateCompareOverlap(sourceResults)
	return &api.CompareResponse{
		Query:   r.Text,
		TookMs:  s.now().Sub(start).Milliseconds(),
		Sources: sourceResults,
		Summary: summary,
	}, nil
}

func (s *Service) fetchCompareInstance(ctx context.Context, in provider.Instance, r CompareRequest, gen uint64, inflight *sync.WaitGroup) compareRawOutcome {
	if rem := s.cooldownRemaining(in.ID); rem > 0 {
		s.statusMu.Lock()
		st, exists := s.status[in.ID]
		if !exists || st.State != api.ProviderStateError || st.Message != "rate limited" {
			now := s.now().UTC()
			s.status[in.ID] = api.ProviderStatus{State: api.ProviderStateError, Message: "rate limited", CheckedAt: &now}
		}
		s.statusMu.Unlock()
		return compareRawOutcome{
			err:         &provider.RateLimitedError{RetryAfter: rem},
			rateLimited: true,
			retryAfter:  rem,
		}
	}

	cacheable := provider.CanCache(in.Provider)
	cacheKey := strings.Join([]string{r.Scope, strconv.FormatInt(in.ID, 10), r.Text, r.Language, strconv.Itoa(r.SafeSearch), string(r.TimeRange)}, "\x00")
	if cacheable {
		if cached, ok := s.compareCache.Get(cacheKey); ok {
			if len(r.LensDomains) > 0 && len(cached.Degraded) > 0 && compareCacheTTL(cached, r.LensDomains) == 0 {
				s.compareCache.LimitTTL(cacheKey, 0)
			}
			return compareRawOutcome{resp: cached}
		}
	}

	call := func() (*provider.Response, time.Duration, error) {
		// Detach from the initiating caller's cancellation so aborting one
		// compare/retry never cancels a joining flight or drops usage accounting
		// for a request that already reached a metered upstream provider.
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerDeadline)
		defer cancel()
		started := s.now()
		resp, err := in.Provider.Search(wctx, provider.Query{
			Text:       r.Text,
			Vertical:   provider.VerticalWeb,
			Language:   r.Language,
			SafeSearch: r.SafeSearch,
			TimeRange:  r.TimeRange,
		})
		elapsed := s.now().Sub(started)
		var rl *provider.RateLimitedError
		if errors.As(err, &rl) {
			s.recordCooldown(in.ID, rl.RetryAfter)
		}
		s.recordStatus(in.ID, elapsed, resp, err)
		if !errors.Is(err, context.Canceled) {
			s.recordUsageIfActive(in.ID, elapsed, err, isFallback(in.UseMode))
		}
		if err != nil {
			slog.Warn("compare provider failed", "provider_id", in.ID, "reason", describe(err))
		}
		return resp, elapsed, err
	}

	type sfVal struct {
		resp    *provider.Response
		elapsed time.Duration
	}
	var (
		resp    *provider.Response
		elapsed time.Duration
		err     error
	)
	if !cacheable {
		if err := ctx.Err(); err != nil {
			return compareRawOutcome{err: err}
		}
		ch := make(chan struct {
			v   sfVal
			err error
		}, 1)
		inflight.Add(1)
		go func() {
			defer inflight.Done()
			got, took, gerr := call()
			ch <- struct {
				v   sfVal
				err error
			}{v: sfVal{resp: got, elapsed: took}, err: gerr}
		}()
		select {
		case res := <-ch:
			resp, elapsed, err = res.v.resp, res.v.elapsed, res.err
		case <-ctx.Done():
			return compareRawOutcome{err: ctx.Err()}
		}
	} else {
		// Include gen in the singleflight key so post-reload callers never join
		// a pre-reload instance's in-flight request.
		sfKey := strconv.FormatUint(gen, 10) + "\x00" + cacheKey
		ch := s.compareSF.DoChan(sfKey, func() (any, error) {
			if cached, ok := s.compareCache.Get(cacheKey); ok {
				return sfVal{resp: cached}, nil
			}
			got, took, gerr := call()
			if gerr != nil {
				return nil, gerr
			}
			ttl := compareCacheTTL(got, r.LensDomains)
			if ttl > 0 {
				s.mu.RLock()
				if s.compareGen.Load() == gen {
					s.compareCache.Set(cacheKey, got, ttl)
				}
				s.mu.RUnlock()
			}
			return sfVal{resp: got, elapsed: took}, nil
		})
		select {
		case res := <-ch:
			err = res.Err
			if err == nil {
				sv := res.Val.(sfVal)
				resp = sv.resp
				elapsed = sv.elapsed
				if len(r.LensDomains) > 0 && resp != nil && len(resp.Degraded) > 0 && compareCacheTTL(resp, r.LensDomains) == 0 {
					s.compareCache.LimitTTL(cacheKey, 0)
				}
			}
		case <-ctx.Done():
			// Caller left while the flight may still be running; keep the
			// per-request admission slot until the flight completes.
			inflight.Add(1)
			go func() {
				defer inflight.Done()
				<-ch
			}()
			return compareRawOutcome{err: ctx.Err()}
		}
	}

	if err != nil {
		var rl *provider.RateLimitedError
		if errors.As(err, &rl) {
			return compareRawOutcome{err: err, took: elapsed, rateLimited: true, retryAfter: rl.RetryAfter}
		}
		return compareRawOutcome{err: err, took: elapsed}
	}
	return compareRawOutcome{resp: resp, took: elapsed}
}

func compareCacheTTL(got *provider.Response, lensDomains []string) time.Duration {
	if len(got.Results) == 0 {
		if len(got.Degraded) > 0 {
			return 0
		}
		return emptyResultTTL
	}
	if len(lensDomains) == 0 {
		return resultTTL
	}
	for _, item := range got.Results {
		for _, domain := range lensDomains {
			if urlnorm.HostMatches(item.Host, domain) {
				return resultTTL
			}
		}
	}
	if len(got.Degraded) > 0 {
		return 0
	}
	return emptyResultTTL
}

func stripCompareEngineNames(results []api.Result) []api.Result {
	if len(results) == 0 {
		return results
	}
	out := make([]api.Result, len(results))
	for i, r := range results {
		if len(r.Sources) > 0 {
			srcs := make([]api.Source, len(r.Sources))
			for j, src := range r.Sources {
				srcs[j] = api.Source{Provider: src.Provider}
			}
			r.Sources = srcs
		}
		out[i] = r
	}
	return out
}

func sanitizeCompareDegraded(items []api.Degraded, providerType string, hideInstanceNames bool) []api.Degraded {
	if len(items) == 0 {
		return nil
	}
	out := make([]api.Degraded, len(items))
	for i, d := range items {
		if hideInstanceNames {
			out[i] = api.Degraded{Provider: providerType, Reason: "unavailable"}
		} else {
			out[i] = d
		}
	}
	return out
}

func applyCompareFilters(raw []api.Result, r CompareRequest) (results []api.Result, hidden, omitted int, providerRanks []int) {
	if len(raw) == 0 {
		return []api.Result{}, 0, 0, nil
	}
	// Track each surviving row's 1-based position in the raw provider output
	// across lens filtering, domain rule reordering, and omit filtering.
	lensFiltered := make([]api.Result, 0, len(raw))
	postLensProvRank := make([]int, 0, len(raw))
	for i, item := range raw {
		if len(r.LensDomains) > 0 {
			keep := false
			for _, domain := range r.LensDomains {
				if urlnorm.HostMatches(item.Host, domain) {
					keep = true
					break
				}
			}
			if !keep {
				continue
			}
		}
		lensFiltered = append(lensFiltered, item)
		postLensProvRank = append(postLensProvRank, i+1)
	}

	req := Request{
		Vertical:    provider.VerticalWeb,
		Rules:       r.Rules,
		Tags:        r.Tags,
		TagEffects:  r.TagEffects,
		Lists:       r.Lists,
		OmitDomains: r.OmitDomains,
	}
	tmp := &api.SearchResponse{Results: lensFiltered}
	ruled := applyDomainRules(tmp, req)
	final := applyOmitDomains(ruled, req)

	providerRanks = make([]int, len(final.Results))
	for i, item := range final.Results {
		if item.OriginalIndex != nil && *item.OriginalIndex >= 0 && *item.OriginalIndex < len(postLensProvRank) {
			providerRanks[i] = postLensProvRank[*item.OriginalIndex]
		} else {
			providerRanks[i] = i + 1
		}
	}
	return final.Results, final.Hidden, final.Omitted, providerRanks
}

func compareOverlapKey(r api.Result) string {
	if n, err := urlnorm.Parse(r.URL); err == nil {
		return n.ID
	}
	return r.ID
}

func annotateCompareOverlap(sources []api.CompareSourceResult) api.CompareSummary {
	type rankMap map[string]int
	keyRanks := map[string]rankMap{}
	keyOrder := []string{}
	sourceOrder := make([]string, len(sources))
	for i, sr := range sources {
		sourceOrder[i] = sr.SourceID
		for _, res := range sr.Results {
			rm, ok := keyRanks[res.OverlapKey]
			if !ok {
				rm = rankMap{}
				keyRanks[res.OverlapKey] = rm
				keyOrder = append(keyOrder, res.OverlapKey)
			}
			if _, exists := rm[sr.SourceID]; !exists {
				rm[sr.SourceID] = res.Rank
			}
		}
	}

	summary := api.CompareSummary{
		TotalUniqueURLs: len(keyOrder),
		QueriedCount:    len(sources),
	}
	for _, k := range keyOrder {
		n := len(keyRanks[k])
		if n >= 2 {
			summary.SharedURLs++
		}
		if len(sources) >= 2 && n == len(sources) {
			summary.AllSourcesShared++
		}
	}

	for i := range sources {
		sr := &sources[i]
		switch sr.State {
		case api.CompareSourceOK:
			summary.Succeeded++
		case api.CompareSourceEmpty:
			summary.Succeeded++
			summary.Empty++
		case api.CompareSourceError, api.CompareSourceRateLimited:
			summary.Failed++
		}
		seenShared := map[string]struct{}{}
		seenUnique := map[string]struct{}{}
		for j := range sr.Results {
			res := &sr.Results[j]
			rm := keyRanks[res.OverlapKey]
			matched := make([]string, 0, len(rm))
			var others map[string]int
			for _, sid := range sourceOrder {
				rank, ok := rm[sid]
				if !ok {
					continue
				}
				matched = append(matched, sid)
				if sid != sr.SourceID {
					if others == nil {
						others = map[string]int{}
					}
					others[sid] = rank
				}
			}
			res.MatchedSourceIDs = matched
			res.OtherRanks = others
			if len(matched) >= 2 {
				res.Overlap = api.CompareOverlapShared
				seenShared[res.OverlapKey] = struct{}{}
			} else {
				res.Overlap = api.CompareOverlapUnique
				seenUnique[res.OverlapKey] = struct{}{}
			}
		}
		sr.OverlapCount = len(seenShared)
		sr.UniqueCount = len(seenUnique)
	}
	return summary
}
