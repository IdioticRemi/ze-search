package search

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/store"
)

func init() {
	noopFactory := func(_, _ json.RawMessage) (provider.Provider, error) { return &stubProvider{}, nil }
	provider.Register(api.ProviderType{Type: "cmp_free", Name: "SearXNG", Metered: false}, noopFactory)
	provider.Register(api.ProviderType{Type: "cmp_free_alt", Name: "Marginalia", Metered: false}, noopFactory)
	provider.Register(api.ProviderType{Type: "cmp_paid", Name: "Brave Search", Metered: true}, noopFactory)
}

type policyStubProvider struct {
	stubProvider
	cacheable bool
	allowAI   bool
}

func (p *policyStubProvider) Cacheable() bool { return p.cacheable }
func (p *policyStubProvider) AllowAI() bool   { return p.allowAI }

type memUsageStore struct {
	deltas []store.ProviderUsageDelta
}

func (m *memUsageStore) FlushProviderUsage(_ context.Context, d []store.ProviderUsageDelta) error {
	m.deltas = append(m.deltas, d...)
	return nil
}

func (m *memUsageStore) ProviderUsageSince(_ context.Context, _ string) ([]store.ProviderUsageDelta, error) {
	return m.deltas, nil
}

func (m *memUsageStore) DeleteProviderUsage(_ context.Context, _ int64) error { return nil }
func (m *memUsageStore) PruneProviderUsage(_ context.Context, _ string) error { return nil }

func rawWebResult(id, rawURL, title, host string) api.Result {
	return api.Result{
		ID:         id,
		Kind:       api.ResultKindWeb,
		Title:      title,
		URL:        rawURL,
		Host:       host,
		DisplayURL: host,
		Sources:    []api.Source{{Provider: "stub"}},
	}
}

func findSourceByLabel(t *testing.T, sources []api.CompareSource, label string) api.CompareSource {
	t.Helper()
	for _, s := range sources {
		if s.Label == label {
			return s
		}
	}
	t.Fatalf("source %q not found in %+v", label, sources)
	return api.CompareSource{}
}

func TestCompareSourcesDefaultsAndDuplicateDisambiguation(t *testing.T) {
	sx1 := &stubProvider{verts: []provider.Vertical{provider.VerticalWeb}}
	sx2 := &stubProvider{verts: []provider.Vertical{provider.VerticalWeb}}
	brave := &policyStubProvider{stubProvider: stubProvider{verts: []provider.Vertical{provider.VerticalWeb}}, cacheable: false, allowAI: false}
	fb := &stubProvider{verts: []provider.Vertical{provider.VerticalWeb}}
	unk := &stubProvider{verts: []provider.Vertical{provider.VerticalWeb}}
	imgOnly := &stubProvider{verts: []provider.Vertical{provider.VerticalImages}}

	svc := NewService([]provider.Instance{
		{ID: 1, Name: "Home SearXNG", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: sx1},
		{ID: 2, Name: "Backup SearXNG", Type: "cmp_free", UseMode: api.ProviderUseFallback, Provider: sx2},
		{ID: 3, Name: "Brave Paid", Type: "cmp_paid", UseMode: api.ProviderUseAlways, Provider: brave},
		{ID: 4, Name: "Fallback Free", Type: "cmp_free_alt", UseMode: api.ProviderUseFallback, Provider: fb},
		{ID: 5, Name: "Unknown Type", Type: "cmp_unregistered", UseMode: api.ProviderUseAlways, Provider: unk},
		{ID: 6, Name: "Images Only", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: imgOnly},
	})

	noneSources := svc.CompareSources(false)
	if len(noneSources) != 5 {
		t.Fatalf("got %d web sources, want 5 (images-only excluded)", len(noneSources))
	}
	s1 := findSourceByLabel(t, noneSources, "Home SearXNG")
	s2 := findSourceByLabel(t, noneSources, "Backup SearXNG")
	sb := findSourceByLabel(t, noneSources, "Brave Paid")
	sf := findSourceByLabel(t, noneSources, "Fallback Free")
	su := findSourceByLabel(t, noneSources, "Unknown Type")

	if !s1.DefaultSelected || !s1.Cacheable || s1.Metered {
		t.Errorf("unexpected primary unmetered metadata: %+v", s1)
	}
	if s2.DefaultSelected || s2.UseMode != api.ProviderUseFallback {
		t.Errorf("fallback must not be default-selected: %+v", s2)
	}
	if sb.DefaultSelected || !sb.Metered || sb.Cacheable {
		t.Errorf("brave metered/no-cache must not be default-selected: %+v", sb)
	}
	if sf.DefaultSelected || sf.UseMode != api.ProviderUseFallback {
		t.Errorf("fallback free must not be default-selected: %+v", sf)
	}
	if su.DefaultSelected || !su.Metered {
		t.Errorf("unknown provider type must be treated as metered and not default-selected: %+v", su)
	}
	if s1.ID == s2.ID {
		t.Fatalf("duplicate provider types must have distinct opaque IDs")
	}

	// Key mode hides custom instance names while keeping duplicate types distinct.
	keySources := svc.CompareSources(true)
	if keySources[0].Label != "SearXNG 1" || keySources[1].Label != "SearXNG 2" {
		t.Fatalf("key-mode duplicate labels = %q, %q; want SearXNG 1, SearXNG 2", keySources[0].Label, keySources[1].Label)
	}
	for _, s := range keySources {
		if strings.Contains(s.Label, "Home") || strings.Contains(s.Label, "Backup") || strings.Contains(s.Label, "Paid") || strings.Contains(s.Label, "Unknown") {
			t.Errorf("key mode leaked instance name in %q", s.Label)
		}
	}
}

func TestCompareOverlapTrackingVariantsAndRanks(t *testing.T) {
	a := &stubProvider{results: []api.Result{
		rawWebResult("a1", "https://example.com/guide/?utm_source=feed&fbclid=abc#top", "Guide A", "example.com"),
		rawWebResult("a2", "https://only-a.example/post", "Only A", "only-a.example"),
		rawWebResult("a3", "https://shared.example/docs", "Docs A", "shared.example"),
	}}
	b := &stubProvider{results: []api.Result{
		rawWebResult("b1", "https://shared.example/docs/", "Docs B", "shared.example"),
		rawWebResult("b2", "https://only-b.example/item", "Only B", "only-b.example"),
		rawWebResult("b3", "http://www.example.com/guide?gclid=xyz", "Guide B", "example.com"),
	}}
	optOut := &stubProvider{results: []api.Result{
		rawWebResult("c1", "https://should-not-run.example", "Nope", "should-not-run.example"),
	}}

	svc := NewService([]provider.Instance{
		{ID: 1, Name: "Source A", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: a},
		{ID: 2, Name: "Source B", Type: "cmp_free_alt", UseMode: api.ProviderUseAlways, Provider: b},
		{ID: 3, Name: "Opt Out", Type: "cmp_free", UseMode: api.ProviderUseFallback, Provider: optOut},
	})
	sources := svc.CompareSources(false)
	idA := findSourceByLabel(t, sources, "Source A").ID
	idB := findSourceByLabel(t, sources, "Source B").ID

	resp, err := svc.Compare(context.Background(), CompareRequest{
		Text:       "  rust   axum ",
		Language:   "fr",
		SafeSearch: 2,
		TimeRange:  api.TimeRangeWeek,
		SourceIDs:  []string{idA, idB},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.calls.Load() != 1 || b.calls.Load() != 1 || optOut.calls.Load() != 0 {
		t.Fatalf("calls a=%d b=%d optOut=%d; want 1, 1, 0", a.calls.Load(), b.calls.Load(), optOut.calls.Load())
	}

	// Verify query parameters forwarded faithfully.
	for _, seen := range []provider.Query{a.seen[0], b.seen[0]} {
		if seen.Text != "rust axum" || seen.Language != "fr" || seen.SafeSearch != 2 || seen.TimeRange != api.TimeRangeWeek || seen.Vertical != provider.VerticalWeb {
			t.Errorf("forwarded query mismatch: %+v", seen)
		}
	}

	// Summary: 4 unique URLs total (guide, only-a, shared, only-b), 2 shared.
	if resp.Summary.TotalUniqueURLs != 4 || resp.Summary.SharedURLs != 2 || resp.Summary.AllSourcesShared != 2 {
		t.Fatalf("summary = %+v, want total=4 shared=2 all=2", resp.Summary)
	}

	colA, colB := resp.Sources[0], resp.Sources[1]
	if len(colA.Results) != 3 || len(colB.Results) != 3 {
		t.Fatalf("columns must not merge: lenA=%d lenB=%d", len(colA.Results), len(colB.Results))
	}
	if colA.Results[0].Overlap != api.CompareOverlapShared || colA.Results[0].OtherRanks[idB] != 3 {
		t.Errorf("A#1 tracking variant should match B#3: %+v", colA.Results[0])
	}
	if colA.Results[1].Overlap != api.CompareOverlapUnique || len(colA.Results[1].OtherRanks) != 0 {
		t.Errorf("A#2 should be unique: %+v", colA.Results[1])
	}
	if colB.Results[0].Overlap != api.CompareOverlapShared || colB.Results[0].OtherRanks[idA] != 3 {
		t.Errorf("B#1 should match A#3: %+v", colB.Results[0])
	}
	if colB.Results[2].OverlapKey != colA.Results[0].OverlapKey {
		t.Errorf("normalized overlap keys must match for tracking URL variants")
	}
	if colA.OverlapCount != 2 || colA.UniqueCount != 1 {
		t.Errorf("colA counts = shared:%d unique:%d, want 2, 1", colA.OverlapCount, colA.UniqueCount)
	}
}

func TestCompareSiteRulesLensOmitAndProviderRankPreserved(t *testing.T) {
	a := &stubProvider{results: []api.Result{
		rawWebResult("1", "https://blocked.example/1", "Blocked", "blocked.example"),
		rawWebResult("2", "https://normal.example/2", "Normal", "normal.example"),
		rawWebResult("3", "https://pinned.example/3", "Pinned", "pinned.example"),
		rawWebResult("4", "https://omitted.example/4", "Omitted", "omitted.example"),
		rawWebResult("5", "https://other-lens.example/5", "Outside lens", "other-lens.example"),
	}}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "A", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: a},
	})
	idA := svc.CompareSources(false)[0].ID

	resp, err := svc.Compare(context.Background(), CompareRequest{
		Text: "q",
		Rules: []api.DomainRule{
			{Domain: "blocked.example", Action: api.DomainActionBlock},
			{Domain: "pinned.example", Action: api.DomainActionPin},
		},
		OmitDomains: []string{"omitted.example"},
		LensDomains: []string{"blocked.example", "normal.example", "pinned.example", "omitted.example"},
		SourceIDs:   []string{idA},
	})
	if err != nil {
		t.Fatal(err)
	}
	col := resp.Sources[0]
	if col.Hidden != 1 || col.Omitted != 1 {
		t.Fatalf("hidden=%d omitted=%d, want 1, 1", col.Hidden, col.Omitted)
	}
	if len(col.Results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(col.Results), col.Results)
	}
	if col.Results[0].Result.Host != "pinned.example" || col.Results[0].Rank != 1 || col.Results[0].ProviderRank != 3 {
		t.Errorf("pinned row rank mismatch: %+v", col.Results[0])
	}
	if col.Results[1].Result.Host != "normal.example" || col.Results[1].Rank != 2 || col.Results[1].ProviderRank != 2 {
		t.Errorf("normal row rank mismatch: %+v", col.Results[1])
	}

	// Cached raw response must remain intact when rules change.
	resp2, err := svc.Compare(context.Background(), CompareRequest{
		Text:      "q",
		SourceIDs: []string{idA},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.calls.Load() != 1 {
		t.Fatalf("cacheable source queried %d times, want 1", a.calls.Load())
	}
	if len(resp2.Sources[0].Results) != 5 {
		t.Fatalf("cached raw results were mutated: got %d, want 5", len(resp2.Sources[0].Results))
	}
}

func TestComparePartialOutageCooldownRetryAndKeyModeRedaction(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	var failCalls atomic.Int32
	flaky := &stubProvider{fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
		n := failCalls.Add(1)
		if n == 1 {
			return nil, errors.New("secret-upstream-host:500 boom")
		}
		return &provider.Response{Results: []api.Result{rawWebResult("r1", "https://ok.example/1", "Recovered", "ok.example")}}, nil
	}}
	rl := &stubProvider{err: &provider.RateLimitedError{RetryAfter: 45 * time.Second}}
	okProv := &stubProvider{results: []api.Result{rawWebResult("r1", "https://ok.example/1", "OK", "ok.example")}}

	usage := &memUsageStore{}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "OK", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: okProv},
		{ID: 2, Name: "Flaky", Type: "cmp_free_alt", UseMode: api.ProviderUseAlways, Provider: flaky},
		{ID: 3, Name: "Limited", Type: "cmp_paid", UseMode: api.ProviderUseFallback, Provider: rl},
	})
	svc.now = func() time.Time { return now }
	svc.AttachUsageStore(usage)

	srcs := svc.CompareSources(false)
	idOK, idFlaky, idRL := srcs[0].ID, srcs[1].ID, srcs[2].ID

	// 1. First run: OK succeeds, Flaky errors, Limited returns 429 and starts cooldown.
	resp, err := svc.Compare(context.Background(), CompareRequest{
		Text:              "q",
		HideInstanceNames: true,
		SourceIDs:         []string{idOK, idFlaky, idRL},
		OptInSourceIDs:    []string{idRL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Summary.Succeeded != 1 || resp.Summary.Failed != 2 {
		t.Fatalf("summary = %+v, want succeeded=1 failed=2", resp.Summary)
	}
	if resp.Sources[1].State != api.CompareSourceError || resp.Sources[1].Message != "unavailable" {
		t.Errorf("key mode must redact error message: %+v", resp.Sources[1])
	}
	if strings.Contains(resp.Sources[1].Message, "secret-upstream-host") {
		t.Errorf("leaked private error text")
	}
	if resp.Sources[2].State != api.CompareSourceRateLimited || resp.Sources[2].RetryAfterS != 45 {
		t.Errorf("rate limited state mismatch: %+v", resp.Sources[2])
	}

	// 2. Retry while Limited is still on cooldown: Limited must NOT hit upstream.
	now = now.Add(15 * time.Second)
	resp2, err := svc.Compare(context.Background(), CompareRequest{
		Text:           "q",
		SourceIDs:      []string{idFlaky, idRL},
		OptInSourceIDs: []string{idRL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp2.Sources[0].State != api.CompareSourceOK || failCalls.Load() != 2 {
		t.Errorf("flaky error must not be cached and should recover on retry: %+v (calls=%d)", resp2.Sources[0], failCalls.Load())
	}
	if resp2.Sources[1].State != api.CompareSourceRateLimited || resp2.Sources[1].RetryAfterS != 30 {
		t.Errorf("expected cooldown skip with 30s remaining: %+v", resp2.Sources[1])
	}
	if rl.calls.Load() != 1 {
		t.Errorf("rate-limited provider called %d times during cooldown, want 1", rl.calls.Load())
	}

	// 3. After cooldown expires, retry calls Limited again.
	now = now.Add(31 * time.Second)
	_, err = svc.Compare(context.Background(), CompareRequest{Text: "q", SourceIDs: []string{idRL}, OptInSourceIDs: []string{idRL}})
	if err != nil {
		t.Fatal(err)
	}
	if rl.calls.Load() != 2 {
		t.Errorf("expected Limited to be retried after cooldown expired, calls=%d", rl.calls.Load())
	}

	// 4. Verify usage stats recorded for compare calls (including fallback count).
	stats, err := svc.UsageStats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats[1].Today.Requests != 1 || stats[2].Today.Requests != 2 || stats[3].Today.FallbackUsed != 2 {
		t.Errorf("unexpected usage stats: %+v", stats)
	}
}

func TestCompareRespectsCachingPolicyAndDoesNotPoisonSearchCache(t *testing.T) {
	sx := &stubProvider{results: []api.Result{rawWebResult("1", "https://sx.example/1", "SX", "sx.example")}}
	brave := &policyStubProvider{
		stubProvider: stubProvider{results: []api.Result{rawWebResult("2", "https://br.example/2", "BR", "br.example")}},
		cacheable:    false,
		allowAI:      false,
	}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "SX", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: sx},
		{ID: 2, Name: "Brave", Type: "cmp_paid", UseMode: api.ProviderUseAlways, Provider: brave},
	})
	srcs := svc.CompareSources(false)
	idSX, idBrave := srcs[0].ID, srcs[1].ID

	for range 2 {
		if _, err := svc.Compare(context.Background(), CompareRequest{
			Text:           "cats",
			SourceIDs:      []string{idSX, idBrave},
			OptInSourceIDs: []string{idBrave},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if sx.calls.Load() != 1 {
		t.Errorf("cacheable provider called %d times across 2 identical compares, want 1", sx.calls.Load())
	}
	if brave.calls.Load() != 2 {
		t.Errorf("non-cacheable provider (Brave) called %d times, want 2 (never cached)", brave.calls.Load())
	}

	// Ordinary search cache must remain untouched/empty.
	searchKey := strings.Join([]string{"web", "cats", "", "", "0", ""}, "\x00")
	if _, ok := svc.results.Get(searchKey); ok {
		t.Fatalf("compare poisoned ordinary Search cache")
	}

	// Calling ordinary Search still runs fresh instead of serving a compare entry.
	if _, err := svc.Search(context.Background(), web("cats")); err != nil {
		t.Fatal(err)
	}
	if sx.calls.Load() != 2 {
		t.Errorf("expected ordinary Search to miss cache after Compare; sx calls=%d, want 2", sx.calls.Load())
	}
}

func TestCompareRejectsUnknownOrEmptySourcesAndDuplicateTypesShareNoCache(t *testing.T) {
	sx1 := &stubProvider{results: []api.Result{rawWebResult("1", "https://one.example", "One", "one.example")}}
	sx2 := &stubProvider{results: []api.Result{rawWebResult("2", "https://two.example", "Two", "two.example")}}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "SX A", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: sx1},
		{ID: 2, Name: "SX B", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: sx2},
	})
	srcs := svc.CompareSources(false)
	if _, err := svc.Compare(context.Background(), CompareRequest{Text: "q"}); !errors.Is(err, ErrInvalidCompareSource) {
		t.Fatalf("empty sourceIds err=%v, want ErrInvalidCompareSource", err)
	}
	if _, err := svc.Compare(context.Background(), CompareRequest{Text: "q", SourceIDs: []string{"bogus"}}); !errors.Is(err, ErrInvalidCompareSource) {
		t.Fatalf("bogus sourceId err=%v, want ErrInvalidCompareSource", err)
	}

	resp, err := svc.Compare(context.Background(), CompareRequest{Text: "q", SourceIDs: []string{srcs[0].ID, srcs[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	gotURLs := []string{resp.Sources[0].Results[0].Result.URL, resp.Sources[1].Results[0].Result.URL}
	if !slices.Equal(gotURLs, []string{"https://one.example", "https://two.example"}) {
		t.Fatalf("duplicate provider types shared cached data: %v", gotURLs)
	}
}

func TestCompareOptInGuardAndKeyModeStripsEngineNames(t *testing.T) {
	item := rawWebResult("1", "https://ok.example/doc", "Doc", "ok.example")
	item.Sources = []api.Source{{Provider: "cmp_free", Engines: []string{"Internal Jira"}}}
	p := &stubProvider{fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
		return &provider.Response{
			Results:  []api.Result{item},
			Degraded: []api.Degraded{{Provider: "cmp_free", Engine: "Internal Wiki", Reason: "timeout"}},
		}, nil
	}}
	fb := &stubProvider{results: []api.Result{rawWebResult("2", "https://fb.example", "FB", "fb.example")}}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "Primary", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: p},
		{ID: 2, Name: "Backup", Type: "cmp_free", UseMode: api.ProviderUseFallback, Provider: fb},
	})
	srcs := svc.CompareSources(false)
	idPrimary, idFallback := srcs[0].ID, srcs[1].ID

	// Fallback source without OptInSourceIDs must be rejected before calling any provider.
	if _, err := svc.Compare(context.Background(), CompareRequest{Text: "q", SourceIDs: []string{idPrimary, idFallback}}); !errors.Is(err, ErrCompareSourceChanged) {
		t.Fatalf("missing opt-in err=%v, want ErrCompareSourceChanged", err)
	}
	if p.calls.Load() != 0 || fb.calls.Load() != 0 {
		t.Fatalf("providers called despite missing opt-in: p=%d fb=%d", p.calls.Load(), fb.calls.Load())
	}

	// Key mode must strip private SearXNG engine names from both results and degraded entries.
	resp, err := svc.Compare(context.Background(), CompareRequest{
		Text:              "q",
		HideInstanceNames: true,
		SourceIDs:         []string{idPrimary},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Sources[0].Results[0].Result.Sources[0].Engines) != 0 {
		t.Errorf("key mode leaked engine names on result: %+v", resp.Sources[0].Results[0].Result.Sources)
	}
	if resp.Sources[0].Degraded[0].Engine != "" || resp.Sources[0].Degraded[0].Reason != "unavailable" {
		t.Errorf("key mode leaked degraded engine info: %+v", resp.Sources[0].Degraded[0])
	}
}

func TestCompareSharedFlightSurvivesFirstCallerCancel(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	p := &stubProvider{fn: func(ctx context.Context, _ provider.Query) (*provider.Response, error) {
		close(started)
		select {
		case <-release:
			return &provider.Response{Results: []api.Result{rawWebResult("1", "https://ok.example/1", "OK", "ok.example")}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "Slow", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: p},
	})
	id := svc.CompareSources(false)[0].ID

	ctxA, cancelA := context.WithCancel(context.Background())
	errA := make(chan error, 1)
	go func() {
		_, err := svc.Compare(ctxA, CompareRequest{Text: "shared-flight", SourceIDs: []string{id}})
		errA <- err
	}()
	<-started

	respB := make(chan *api.CompareResponse, 1)
	errB := make(chan error, 1)
	go func() {
		resp, err := svc.Compare(context.Background(), CompareRequest{Text: "shared-flight", SourceIDs: []string{id}})
		if err != nil {
			errB <- err
			return
		}
		respB <- resp
	}()

	cancelA()
	if err := <-errA; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller A err=%v, want context.Canceled", err)
	}
	close(release)

	select {
	case err := <-errB:
		t.Fatalf("caller B failed after caller A cancelled: %v", err)
	case resp := <-respB:
		if resp.Sources[0].State != api.CompareSourceOK || len(resp.Sources[0].Results) != 1 {
			t.Fatalf("unexpected caller B result: %+v", resp.Sources[0])
		}
	}
	if p.calls.Load() != 1 {
		t.Fatalf("provider called %d times, want 1 (shared flight)", p.calls.Load())
	}
}

func TestCompareReloadPreventsStaleCacheRefill(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	oldP := &stubProvider{fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
		close(started)
		<-release
		return &provider.Response{Results: []api.Result{rawWebResult("old", "https://old.example", "Old", "old.example")}}, nil
	}}
	newP := &stubProvider{results: []api.Result{rawWebResult("new", "https://new.example", "New", "new.example")}}

	svc := NewService([]provider.Instance{
		{ID: 1, Name: "SX", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: oldP},
	})
	id := svc.CompareSources(false)[0].ID

	doneOld := make(chan error, 1)
	go func() {
		_, err := svc.Compare(context.Background(), CompareRequest{Text: "stale-test", SourceIDs: []string{id}})
		doneOld <- err
	}()
	<-started

	// Swap instance mid-flight: a concurrent post-reload request must NOT join
	// the old singleflight, and the old response must not refill compareCache.
	svc.SetInstances([]provider.Instance{
		{ID: 1, Name: "SX", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: newP},
	})
	duringResp, err := svc.Compare(context.Background(), CompareRequest{Text: "stale-test", SourceIDs: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	if duringResp.Sources[0].Results[0].Result.URL != "https://new.example" {
		t.Fatalf("post-reload caller joined stale flight: got %q, want https://new.example", duringResp.Sources[0].Results[0].Result.URL)
	}

	close(release)
	if err := <-doneOld; err != nil {
		t.Fatal(err)
	}

	afterResp, err := svc.Compare(context.Background(), CompareRequest{Text: "stale-test", SourceIDs: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	if afterResp.Sources[0].Results[0].Result.URL != "https://new.example" {
		t.Fatalf("got stale cached result %q, want https://new.example", afterResp.Sources[0].Results[0].Result.URL)
	}
}

func TestCompareScopeUsesOneSlotForThreeSourcesAndRetainsOnCancel(t *testing.T) {
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	mk := func(id string) *stubProvider {
		return &stubProvider{fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
			entered <- struct{}{}
			<-release
			return &provider.Response{Results: []api.Result{rawWebResult(id, "https://"+id+".example", id, id+".example")}}, nil
		}}
	}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "S1", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: mk("s1")},
		{ID: 2, Name: "S2", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: mk("s2")},
		{ID: 3, Name: "S3", Type: "cmp_free", UseMode: api.ProviderUseAlways, Provider: mk("s3")},
	})
	srcs := svc.CompareSources(false)
	ids := []string{srcs[0].ID, srcs[1].ID, srcs[2].ID}

	ctxA, cancelA := context.WithCancel(context.Background())
	errA := make(chan error, 1)
	go func() {
		_, err := svc.Compare(ctxA, CompareRequest{Scope: "prf_test", Text: "parallel", SourceIDs: ids})
		errA <- err
	}()
	// All 3 sources must enter concurrently under a single per-request admission slot.
	for range 3 {
		<-entered
	}
	cancelA()
	if err := <-errA; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller A err=%v, want context.Canceled", err)
	}

	// Slot stays held by detached work (1/2 used), so a second compare still gets slot 2/2.
	ctxB, cancelB := context.WithCancel(context.Background())
	errB := make(chan error, 1)
	go func() {
		_, err := svc.Compare(ctxB, CompareRequest{Scope: "prf_test", Text: "parallel-2", SourceIDs: ids})
		errB <- err
	}()
	for range 3 {
		<-entered
	}
	cancelB()
	if err := <-errB; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller B err=%v, want context.Canceled", err)
	}

	// Verify both slots remain held by the detached work until release closes.
	svc.scopeMu.Lock()
	inUse := len(svc.scopes["prf_test"].sem)
	svc.scopeMu.Unlock()
	if inUse != 2 {
		t.Fatalf("expected 2/2 scope slots retained by detached work, got %d", inUse)
	}

	// With both slots occupied by detached work, a pre-canceled caller must not start a new call.
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := svc.Compare(canceledCtx, CompareRequest{Scope: "prf_test", Text: "parallel-3", SourceIDs: ids}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled compare err=%v, want context.Canceled", err)
	}

	close(release)
}
