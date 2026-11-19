package paywall

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func TestClassify(t *testing.T) {
	restrictedFixture := readFixture(t, "restricted.html")
	freeBannersFixture := readFixture(t, "free_with_banners.html")
	hasPartFixture := readFixture(t, "has_part_graph.html")

	tests := []struct {
		name      string
		html      []byte
		urls      []string
		truncated bool
		want      bool
	}{
		{
			name: "boolean false on mainEntityOfPage object",
			html: restrictedFixture,
			urls: []string{"https://news.example/2026/investigation"},
			want: true,
		},
		{
			name: "free sibling on same host with English and French banners and nested restricted article",
			html: freeBannersFixture,
			urls: []string{"https://news.example/2026/weather"},
			want: false,
		},
		{
			name: "malformed block then valid graph with typed array, relative fragment @id and restricted hasPart",
			html: hasPartFixture,
			urls: []string{"https://news.example/2026/opinion"},
			want: true,
		},
		{
			name: "string false trimmed case-insensitive on BlogPosting http schema URL",
			html: []byte(`<script type="application/ld+json">{"@type":"http://schema.org/BlogPosting","url":"https://blog.example/post?id=7","isAccessibleForFree":"  FALSE "}</script>`),
			urls: []string{"https://blog.example/post?id=7"},
			want: true,
		},
		{
			name: "top-level array with Article and single object hasPart",
			html: []byte(`<script type="application/ld+json">[{"@type":"Organization","name":"Paper"},{"@type":"Article","mainEntityOfPage":"https://news.example/a","hasPart":{"@type":"WebPageElement","isAccessibleForFree":false}}]</script>`),
			urls: []string{"https://news.example/a"},
			want: true,
		},
		{
			name: "mismatched URL rejects article even if restricted",
			html: restrictedFixture,
			urls: []string{"https://news.example/2026/other-story"},
			want: false,
		},
		{
			name: "query parameter difference does not match",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://news.example/article?id=1","isAccessibleForFree":false}</script>`),
			urls: []string{"https://news.example/article?id=2"},
			want: false,
		},
		{
			name: "single identifier-less article accepted on complete document",
			html: []byte(`<script type="application/ld+json">{"@type":"Article","isAccessibleForFree":false}</script>`),
			urls: []string{"https://news.example/any"},
			want: true,
		},
		{
			name:      "single identifier-less article rejected on truncated prefix",
			html:      []byte(`<script type="application/ld+json">{"@type":"Article","isAccessibleForFree":false}</script>`),
			urls:      []string{"https://news.example/any"},
			truncated: true,
			want:      false,
		},
		{
			name:      "explicit URL match accepted on truncated prefix with closed script",
			html:      append(slices.Clone(restrictedFixture), 0xE2, 0x80), // trailing partial UTF-8 rune
			urls:      []string{"https://news.example/2026/investigation"},
			truncated: true,
			want:      true,
		},
		{
			name:      "unclosed script on truncated prefix ignored",
			html:      []byte(`<script type="application/ld+json">{"@type":"Article","url":"https://news.example/a","isAccessibleForFree":false}`),
			urls:      []string{"https://news.example/a"},
			truncated: true,
			want:      false,
		},
		{
			name: "ambiguous graph with two identifier-less articles rejected",
			html: []byte(`<script type="application/ld+json">{"@graph":[{"@type":"Article","isAccessibleForFree":false},{"@type":"Article","isAccessibleForFree":true}]}</script>`),
			urls: []string{"https://news.example/a"},
			want: false,
		},
		{
			name: "conflicting matching articles rejected",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":true}</script><script type="application/ld+json">{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}</script>`),
			urls: []string{"https://news.example/a"},
			want: false,
		},
		{
			name: "unrelated nested article inside non-article container ignored",
			html: []byte(`<script type="application/ld+json">{"@type":"WebPage","mentions":{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}}</script>`),
			urls: []string{"https://news.example/a"},
			want: false,
		},
		{
			name: "external ld+json script with src ignored",
			html: []byte(`<script type="application/ld+json" src="/meta.json">{"@type":"Article","url":"https://news.example/a","isAccessibleForFree":false}</script>`),
			urls: []string{"https://news.example/a"},
			want: false,
		},
		{
			name: "free metadata returns false",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://news.example/free","isAccessibleForFree":true}</script>`),
			urls: []string{"https://news.example/free"},
			want: false,
		},
		{
			name: "subscribe banners with no metadata return false",
			html: []byte(`<html><body><div>Subscribe to continue reading. Abonnez-vous pour lire la suite.</div></body></html>`),
			urls: []string{"https://news.example/banner"},
			want: false,
		},
		{
			name: "redirected final www URL matches JSON-LD",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://www.news.example/story","isAccessibleForFree":false}</script>`),
			urls: []string{"https://news.example/story", "https://www.news.example/story"},
			want: true,
		},
		{
			name: "fragment-only @id in @graph promo does not match current page",
			html: []byte(`<script type="application/ld+json">{"@graph":[{"@type":"NewsArticle","@id":"#promo","url":"https://news.example/other","isAccessibleForFree":false}]}</script>`),
			urls: []string{"https://news.example/free"},
			want: false,
		},
		{
			name:      "fragment-only @id alone is not an explicit URL match on truncated prefix",
			html:      []byte(`<script type="application/ld+json">{"@type":"NewsArticle","@id":"#article","isAccessibleForFree":false}</script>`),
			urls:      []string{"https://news.example/any"},
			truncated: true,
			want:      false,
		},
		{
			name: "unrecognized identifier shape disables identifier-less fallback",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","mainEntityOfPage":123,"isAccessibleForFree":false}</script>`),
			urls: []string{"https://news.example/any"},
			want: false,
		},
		{
			name: "duplicate conflicting isAccessibleForFree keys in same object rejected",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":true,"isAccessibleForFree":false}</script>`),
			urls: []string{"https://news.example/a"},
			want: false,
		},
		{
			name: "duplicate identical isAccessibleForFree keys in same object accepted",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false,"isAccessibleForFree":"FALSE"}</script>`),
			urls: []string{"https://news.example/a"},
			want: true,
		},
		{
			name: "IDNA Unicode URL matches punycode JSON-LD URL",
			html: []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://xn--bcher-kva.example/story","isAccessibleForFree":false}</script>`),
			urls: []string{"https://bücher.example/story"},
			want: true,
		},
		{
			name:      "IDNA trailing fullwidth dot in JSON-LD matches canonical URL",
			html:      []byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"https://bücher.example。/story","isAccessibleForFree":false}</script>`),
			urls:      []string{"https://xn--bcher-kva.example/story"},
			truncated: true,
			want:      true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.html, "text/html; charset=utf-8", tc.urls, tc.truncated)
			if got != tc.want {
				t.Errorf("Classify() = %v, want %v", got, tc.want)
			}
		})
	}
}

type fakeClock struct {
	mu  sync.Mutex
	cur time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{cur: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.cur = c.cur.Add(d)
	c.mu.Unlock()
}

type fakeGetter struct {
	fn    func(ctx context.Context, rawURL string, acceptMedia func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error)
	calls atomic.Int32
}

func (g *fakeGetter) GetPrefix(ctx context.Context, rawURL string, acceptMedia func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error) {
	g.calls.Add(1)
	return g.fn(ctx, rawURL, acceptMedia, checkRedirect)
}

func restrictedResp(rawURL string) fetch.PrefixResponse {
	body := `<html><head><script type="application/ld+json">{"@type":"NewsArticle","url":"` + rawURL + `","isAccessibleForFree":false}</script></head></html>`
	return fetch.PrefixResponse{
		Body:     []byte(body),
		Header:   http.Header{"Content-Type": {"text/html; charset=utf-8"}},
		FinalURL: rawURL,
	}
}

func freeResp(rawURL string) fetch.PrefixResponse {
	body := `<html><head><script type="application/ld+json">{"@type":"NewsArticle","url":"` + rawURL + `","isAccessibleForFree":true}</script></head></html>`
	return fetch.PrefixResponse{
		Body:     []byte(body),
		Header:   http.Header{"Content-Type": {"text/html"}},
		FinalURL: rawURL,
	}
}

func TestAttachHandlesSelectionAndImmutability(t *testing.T) {
	clk := newFakeClock()
	svc := New(&fakeGetter{}, clk.Now)

	orig := &api.SearchResponse{
		Results: []api.Result{
			{ID: "http", Kind: api.ResultKindWeb, URL: "http://plain.example/1", Host: "plain.example"},
			{ID: "creds", Kind: api.ResultKindWeb, URL: "https://u:p@creds.example/1", Host: "creds.example"},
			{ID: "port", Kind: api.ResultKindWeb, URL: "https://port.example:8443/1", Host: "port.example"},
			{ID: "loopback", Kind: api.ResultKindWeb, URL: "https://127.0.0.1/1", Host: "127.0.0.1"},
			{ID: "bench", Kind: api.ResultKindWeb, URL: "https://198.18.0.1/1", Host: "198.18.0.1"},
			{ID: "idna-dismissed", Kind: api.ResultKindWeb, URL: "https://bücher.example/1", Host: "bücher.example"},
			{ID: "tagged", Kind: api.ResultKindWeb, URL: "https://tagged.example/1", Host: "tagged.example", Tags: []api.DomainTag{api.DomainTagPaywall}},
			{ID: "dismissed", Kind: api.ResultKindWeb, URL: "https://sub.dismissed.example/1", Host: "sub.dismissed.example"},
			{ID: "double-www-dismissed", Kind: api.ResultKindWeb, URL: "https://www.www.one.example/1", Host: "www.one.example"},
			{ID: "place", Kind: api.ResultKindPlace, URL: "https://place.example/1", Host: "place.example"},
			{ID: "ok1", Kind: api.ResultKindWeb, URL: "https://one.example/a#sec1", Host: "one.example"},
			{ID: "dup1", Kind: api.ResultKindWeb, URL: "https://one.example/a#sec2", Host: "one.example"},
			{ID: "ok2", Kind: api.ResultKindWeb, URL: "https://two.example/b?p=1", Host: "two.example"},
			{ID: "ok3", Kind: api.ResultKindWeb, URL: "https://three.example/c", Host: "three.example"},
			{ID: "ok4", Kind: api.ResultKindWeb, URL: "https://four.example/d", Host: "four.example"},
		},
	}

	policy := Policy{
		Scope: api.ArticlePaywallCheckWebAndNews,
		Tags: []api.DomainTags{
			{Domain: "dismissed.example", Dismissed: []api.DomainTag{api.DomainTagPaywall}},
			{Domain: "www.one.example", Dismissed: []api.DomainTag{api.DomainTagPaywall}},
			{Domain: "xn--bcher-kva.example", Dismissed: []api.DomainTag{api.DomainTagPaywall}},
		},
	}

	// Scope off or excluded vertical attaches nothing.
	offPolicy := policy
	offPolicy.Scope = api.ArticlePaywallCheckOff
	if got := svc.AttachHandles(1, provider.VerticalWeb, orig, offPolicy); got != orig {
		t.Fatal("expected untouched response when scope is off")
	}
	newsOnly := policy
	newsOnly.Scope = api.ArticlePaywallCheckNews
	if got := svc.AttachHandles(1, provider.VerticalWeb, orig, newsOnly); got != orig {
		t.Fatal("expected untouched response for web when scope is news-only")
	}
	if got := svc.AttachHandles(1, provider.VerticalImages, orig, policy); got != orig {
		t.Fatal("expected untouched response for images")
	}

	out := svc.AttachHandles(1, provider.VerticalWeb, orig, policy)
	if out == orig {
		t.Fatal("expected copied response")
	}
	// Original cached response must remain untouched.
	for _, r := range orig.Results {
		if r.PaywallCheck != "" {
			t.Fatalf("mutated cached result %s", r.ID)
		}
	}

	var gotIDs []string
	for _, r := range out.Results {
		if r.PaywallCheck != "" {
			gotIDs = append(gotIDs, r.ID)
		}
	}
	wantIDs := []string{"ok1", "ok2", "ok3"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("selected IDs = %v, want %v", gotIDs, wantIDs)
	}
}

func TestHandleBoundsAndLivePolicyRecheck(t *testing.T) {
	clk := newFakeClock()
	g := &fakeGetter{fn: func(_ context.Context, u string, _ func(string) bool, _ fetch.RedirectCheck) (fetch.PrefixResponse, error) {
		return restrictedResp(u), nil
	}}
	svc := New(g, clk.Now)

	policy := Policy{Scope: api.ArticlePaywallCheckWebAndNews}
	resp := svc.AttachHandles(1, provider.VerticalWeb, &api.SearchResponse{
		Results: []api.Result{{ID: "1", Kind: api.ResultKindWeb, URL: "https://one.example/a", Host: "one.example"}},
	}, policy)
	h := resp.Results[0].PaywallCheck

	// Forged handle and foreign user cause zero fetches.
	if got := svc.Check(context.Background(), 1, []string{"forged-handle"}, policy, nil); len(got) != 0 {
		t.Fatalf("forged got %v", got)
	}
	if got := svc.Check(context.Background(), 2, []string{h}, policy, nil); len(got) != 0 {
		t.Fatalf("foreign user got %v", got)
	}
	// Scope turned off or narrowed to news-only causes zero fetches for a web handle.
	if got := svc.Check(context.Background(), 1, []string{h}, Policy{Scope: api.ArticlePaywallCheckOff}, nil); len(got) != 0 {
		t.Fatalf("disabled got %v", got)
	}
	if got := svc.Check(context.Background(), 1, []string{h}, Policy{Scope: api.ArticlePaywallCheckNews}, nil); len(got) != 0 {
		t.Fatalf("news-only on web handle got %v", got)
	}
	if g.calls.Load() != 0 {
		t.Fatalf("expected 0 fetches, got %d", g.calls.Load())
	}

	// Populate cache while enabled.
	if got := svc.Check(context.Background(), 1, []string{h}, policy, nil); !slices.Equal(got, []string{h}) {
		t.Fatalf("enabled got %v, want [%s]", got, h)
	}
	if g.calls.Load() != 1 {
		t.Fatalf("expected 1 fetch, got %d", g.calls.Load())
	}

	// Dismissing Paywall, tagging Paywall via list, or blocking suppresses even cached positives.
	dismissed := Policy{
		Scope: api.ArticlePaywallCheckWebAndNews,
		Tags:  []api.DomainTags{{Domain: "one.example", Dismissed: []api.DomainTag{api.DomainTagPaywall}}},
	}
	if got := svc.Check(context.Background(), 1, []string{h}, dismissed, nil); len(got) != 0 {
		t.Fatalf("dismissed got %v, want empty", got)
	}
	listed := Policy{
		Scope: api.ArticlePaywallCheckWebAndNews,
		Lists: []*reputation.List{reputation.NewList("bpc", map[string]api.DomainTag{"one.example": api.DomainTagPaywall})},
	}
	if got := svc.Check(context.Background(), 1, []string{h}, listed, nil); len(got) != 0 {
		t.Fatalf("listed paywall got %v, want empty", got)
	}
	blocked := Policy{
		Scope: api.ArticlePaywallCheckWebAndNews,
		Rules: []api.DomainRule{{Domain: "one.example", Action: api.DomainActionBlock}},
	}
	if got := svc.Check(context.Background(), 1, []string{h}, blocked, nil); len(got) != 0 {
		t.Fatalf("blocked got %v, want empty", got)
	}

	// Handle expires after 5 minutes.
	clk.Advance(6 * time.Minute)
	if got := svc.Check(context.Background(), 1, []string{h}, policy, nil); len(got) != 0 {
		t.Fatalf("expired handle got %v, want empty", got)
	}
	if g.calls.Load() != 1 {
		t.Fatalf("expired handle should not fetch, calls = %d", g.calls.Load())
	}
}

func TestCacheTTLsAndHostCooldowns(t *testing.T) {
	clk := newFakeClock()
	var mode atomic.Int32 // 0=restricted, 1=500, 2=429, 3=403, 4=non-html, 5=redirect-blocked, 6=truncated-miss, 7=429-overflow, 8=429-httpdate
	g := &fakeGetter{fn: func(_ context.Context, u string, _ func(string) bool, _ fetch.RedirectCheck) (fetch.PrefixResponse, error) {
		switch mode.Load() {
		case 0:
			return restrictedResp(u), nil
		case 1:
			return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: 500}
		case 2:
			return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: 429, RetryAfter: "1800"} // 30m
		case 3:
			return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: 403, RetryAfter: "1800"} // 30m
		case 4:
			return fetch.PrefixResponse{}, fetch.ErrMediaType
		case 5:
			return fetch.PrefixResponse{}, fetch.ErrRedirectBlocked
		case 6:
			return fetch.PrefixResponse{Body: []byte("<html>no meta"), Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: u, Truncated: true}, nil
		case 7:
			return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: 429, RetryAfter: "99999999999999999999"} // overflow clamp to 1h
		case 8:
			return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: 429, RetryAfter: clk.Now().Add(20 * time.Minute).UTC().Format(http.TimeFormat)}
		default:
			return freeResp(u), nil
		}
	}}
	svc := New(g, clk.Now)
	policy := Policy{Scope: api.ArticlePaywallCheckNews}

	issue := func(raw string) string {
		r := svc.AttachHandles(1, provider.VerticalNews, &api.SearchResponse{
			Results: []api.Result{{ID: "x", Kind: api.ResultKindWeb, URL: raw, Host: "h"}},
		}, policy)
		return r.Results[0].PaywallCheck
	}

	// 1h cache hit (also shared across bare root vs trailing slash) and expiry.
	h1 := issue("https://one.example")
	h1Slash := issue("https://one.example/")
	if got := svc.Check(context.Background(), 1, []string{h1}, policy, nil); !slices.Equal(got, []string{h1}) {
		t.Fatalf("first check = %v", got)
	}
	if got := svc.Check(context.Background(), 1, []string{h1Slash}, policy, nil); !slices.Equal(got, []string{h1Slash}) {
		t.Fatalf("canonical root cache hit = %v", got)
	}
	if g.calls.Load() != 1 {
		t.Fatalf("expected 1 call on cache hit, got %d", g.calls.Load())
	}
	clk.Advance(61 * time.Minute)
	h1b := issue("https://one.example/")
	svc.Check(context.Background(), 1, []string{h1b}, policy, nil)
	if g.calls.Load() != 2 {
		t.Fatalf("expected refetch after 1h expiry, got %d", g.calls.Load())
	}

	// Transient 500 gets 1m cooldown.
	mode.Store(1)
	h2 := issue("https://two.example/err")
	svc.Check(context.Background(), 1, []string{h2}, policy, nil)
	svc.Check(context.Background(), 1, []string{h2}, policy, nil)
	if g.calls.Load() != 3 {
		t.Fatalf("expected cooldown suppress second 500 call, got %d", g.calls.Load())
	}
	clk.Advance(61 * time.Second)
	mode.Store(0)
	if got := svc.Check(context.Background(), 1, []string{h2}, policy, nil); !slices.Equal(got, []string{h2}) {
		t.Fatalf("expected retry after 1m cooldown to succeed, got %v", got)
	}

	// 429 triggers host cooldown honoring Retry-After (30m) across sibling URLs and Unicode/punycode equivalents,
	// and the triggering URL itself recovers right after the 30m cooldown ends.
	mode.Store(2)
	before := g.calls.Load()
	svc.Check(context.Background(), 1, []string{issue("https://bücher.example/a")}, policy, nil)
	svc.Check(context.Background(), 1, []string{issue("https://www.xn--bcher-kva.example/b")}, policy, nil)
	if g.calls.Load() != before+1 {
		t.Fatalf("expected host cooldown on 429 to skip punycode sibling URL")
	}
	clk.Advance(20 * time.Minute)
	svc.Check(context.Background(), 1, []string{issue("https://bücher.example/a")}, policy, nil)
	if g.calls.Load() != before+1 {
		t.Fatalf("expected 30m Retry-After cooldown still active at 20m")
	}
	clk.Advance(11 * time.Minute)
	mode.Store(0)
	ha := issue("https://bücher.example/a")
	if got := svc.Check(context.Background(), 1, []string{ha}, policy, nil); !slices.Equal(got, []string{ha}) {
		t.Fatalf("expected triggering URL to recover right after 30m Retry-After, got %v", got)
	}

	// 429 with huge numeric Retry-After clamps cleanly to 1h (no overflow).
	mode.Store(7)
	before = g.calls.Load()
	svc.Check(context.Background(), 1, []string{issue("https://overflow.example/a")}, policy, nil)
	clk.Advance(50 * time.Minute)
	svc.Check(context.Background(), 1, []string{issue("https://overflow.example/a")}, policy, nil)
	if g.calls.Load() != before+1 {
		t.Fatalf("expected overflow Retry-After clamped to 1h, still cooling at 50m")
	}
	clk.Advance(11 * time.Minute)
	mode.Store(0)
	hov := issue("https://overflow.example/a")
	if got := svc.Check(context.Background(), 1, []string{hov}, policy, nil); !slices.Equal(got, []string{hov}) {
		t.Fatalf("expected overflow host to recover after 1h cap, got %v", got)
	}

	// 429 with HTTP-date Retry-After honors the date.
	mode.Store(8)
	before = g.calls.Load()
	svc.Check(context.Background(), 1, []string{issue("https://httpdate.example/a")}, policy, nil)
	clk.Advance(15 * time.Minute)
	svc.Check(context.Background(), 1, []string{issue("https://httpdate.example/a")}, policy, nil)
	if g.calls.Load() != before+1 {
		t.Fatalf("expected HTTP-date Retry-After still active at 15m")
	}
	clk.Advance(6 * time.Minute)
	mode.Store(0)
	hd := issue("https://httpdate.example/a")
	if got := svc.Check(context.Background(), 1, []string{hd}, policy, nil); !slices.Equal(got, []string{hd}) {
		t.Fatalf("expected HTTP-date host to recover at 21m, got %v", got)
	}

	// 403 triggers host cooldown honoring Retry-After (30m) and recovers after for the same URL too.
	mode.Store(3)
	before = g.calls.Load()
	svc.Check(context.Background(), 1, []string{issue("https://cf.example/a")}, policy, nil)
	svc.Check(context.Background(), 1, []string{issue("https://cf.example/b")}, policy, nil)
	if g.calls.Load() != before+1 {
		t.Fatalf("expected 403 host cooldown to skip sibling URL")
	}
	clk.Advance(20 * time.Minute)
	svc.Check(context.Background(), 1, []string{issue("https://cf.example/a")}, policy, nil)
	if g.calls.Load() != before+1 {
		t.Fatalf("expected 403 Retry-After (30m) still active at 20m")
	}
	clk.Advance(11 * time.Minute)
	mode.Store(0)
	hcf := issue("https://cf.example/a")
	if got := svc.Check(context.Background(), 1, []string{hcf}, policy, nil); !slices.Equal(got, []string{hcf}) {
		t.Fatalf("expected 403 URL to recover after 30m Retry-After, got %v", got)
	}

	// Non-HTML, blocked redirect, and truncated miss are cached for 1h.
	for _, tc := range []struct {
		m int32
		u string
	}{
		{4, "https://media.example/doc.pdf"},
		{5, "https://redir.example/a"},
		{6, "https://big.example/a"},
	} {
		mode.Store(tc.m)
		before = g.calls.Load()
		h := issue(tc.u)
		svc.Check(context.Background(), 1, []string{h}, policy, nil)
		clk.Advance(2 * time.Minute)
		svc.Check(context.Background(), 1, []string{h}, policy, nil)
		if g.calls.Load() != before+1 {
			t.Fatalf("mode %d should stay cached for 1h, calls delta = %d", tc.m, g.calls.Load()-before)
		}
	}
}

func TestCoalescingConcurrencyCapsAndDeterministicPriority(t *testing.T) {
	clk := newFakeClock()
	started := make(chan string, 10)
	release := make(chan struct{})

	g := &fakeGetter{fn: func(_ context.Context, u string, _ func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error) {
		started <- u
		<-release
		return restrictedResp(u), nil
	}}
	svc := New(g, clk.Now)
	policy := Policy{Scope: api.ArticlePaywallCheckNews}

	// 1. Coalescing: two concurrent requests for the same URL share one fetch,
	// and cancelling the first caller does not cancel the second.
	resp := svc.AttachHandles(1, provider.VerticalNews, &api.SearchResponse{
		Results: []api.Result{{ID: "1", Kind: api.ResultKindWeb, URL: "https://coal.example/a", Host: "coal.example"}},
	}, policy)
	h := resp.Results[0].PaywallCheck

	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan []string, 1)
	done2 := make(chan []string, 1)
	go func() { done1 <- svc.Check(ctx1, 1, []string{h}, policy, nil) }()
	<-started
	go func() { done2 <- svc.Check(context.Background(), 1, []string{h}, policy, nil) }()

	// Cancel caller 1 while flight is still running.
	cancel1()
	<-done1
	close(release)
	if got := <-done2; !slices.Equal(got, []string{h}) {
		t.Fatalf("coalesced second caller got %v, want [%s]", got, h)
	}
	if g.calls.Load() != 1 {
		t.Fatalf("coalesced calls = %d, want 1", g.calls.Load())
	}

	// 2. Same-host deterministic priority: rank 0 wins even when POST array is reversed;
	// rank 1 is skipped without caching a failure, and wins on the next check once rank 0 is cached.
	release = make(chan struct{})
	g.calls.Store(0)
	pair := svc.AttachHandles(1, provider.VerticalNews, &api.SearchResponse{
		Results: []api.Result{
			{ID: "r0", Kind: api.ResultKindWeb, URL: "https://paper.example/first", Host: "paper.example"},
			{ID: "r1", Kind: api.ResultKindWeb, URL: "https://www.paper.example/second", Host: "paper.example"},
		},
	}, policy)
	hFirst, hSecond := pair.Results[0].PaywallCheck, pair.Results[1].PaywallCheck

	close(release)
	got := svc.Check(context.Background(), 1, []string{hSecond, hFirst}, policy, nil)
	if !slices.Equal(got, []string{hFirst}) {
		t.Fatalf("same-host cold batch got %v, want highest-ranked [%s]", got, hFirst)
	}
	if u := <-started; u != "https://paper.example/first" {
		t.Fatalf("fetched %q first, want rank-0 URL", u)
	}
	if g.calls.Load() != 1 {
		t.Fatalf("same-host calls = %d, want 1", g.calls.Load())
	}

	// Next check: rank 0 is cached, so rank 1 now wins the single host slot.
	got = svc.Check(context.Background(), 1, []string{hFirst, hSecond}, policy, nil)
	if !slices.Equal(got, []string{hFirst, hSecond}) {
		t.Fatalf("second batch got %v, want both handles", got)
	}
	if u := <-started; u != "https://www.paper.example/second" {
		t.Fatalf("second batch fetched %q, want rank-1 URL", u)
	}

	// 3. Global concurrency cap of 4: 5th host is skipped without caching a failure.
	release = make(chan struct{})
	g.calls.Store(0)
	hosts := []string{"h1.example", "h2.example", "h3.example", "h4.example", "h5.example"}
	handles := make([]string, len(hosts))
	for i, host := range hosts {
		r := svc.AttachHandles(1, provider.VerticalNews, &api.SearchResponse{
			Results: []api.Result{{ID: host, Kind: api.ResultKindWeb, URL: "https://" + host + "/a", Host: host}},
		}, policy)
		handles[i] = r.Results[0].PaywallCheck
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(handle string) {
			defer wg.Done()
			svc.Check(context.Background(), 1, []string{handle}, policy, nil)
		}(handles[i])
	}
	for i := 0; i < 4; i++ {
		<-started
	}
	// All 4 global slots are busy: 5th host must skip immediately.
	if got := svc.Check(context.Background(), 1, []string{handles[4]}, policy, nil); len(got) != 0 {
		t.Fatalf("5th host while full got %v, want empty", got)
	}
	if g.calls.Load() != 4 {
		t.Fatalf("calls while full = %d, want 4", g.calls.Load())
	}
	close(release)
	wg.Wait()
	// Capacity skip left no failure entry, so 5th host succeeds once capacity frees up.
	if got := svc.Check(context.Background(), 1, []string{handles[4]}, policy, nil); !slices.Equal(got, []string{handles[4]}) {
		t.Fatalf("5th host after release got %v, want [%s]", got, handles[4])
	}
}

func TestRedirectPolicySameHostWWWAndLiveReload(t *testing.T) {
	clk := newFakeClock()
	var checkedTargets []error
	var liveScope atomic.Value
	liveScope.Store(api.ArticlePaywallCheckNews)

	g := &fakeGetter{fn: func(_ context.Context, u string, _ func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error) {
		for _, target := range []string{
			"https://www.news.example/story",
			"https://other.example/story",
			"https://sub.news.example/story",
		} {
			parsed, _ := url.Parse(target)
			checkedTargets = append(checkedTargets, checkRedirect(parsed))
		}
		// Simulate opt-out saved while hop 1 was in flight: next redirect must fail closed.
		liveScope.Store(api.ArticlePaywallCheckOff)
		parsed, _ := url.Parse("https://www.news.example/story")
		checkedTargets = append(checkedTargets, checkRedirect(parsed))
		return restrictedResp("https://www.news.example/story"), nil
	}}
	svc := New(g, clk.Now)
	policy := Policy{Scope: api.ArticlePaywallCheckNews}
	r := svc.AttachHandles(1, provider.VerticalNews, &api.SearchResponse{
		Results: []api.Result{{ID: "1", Kind: api.ResultKindWeb, URL: "https://news.example/story", Host: "news.example"}},
	}, policy)

	reload := func(context.Context) (Policy, error) {
		return Policy{Scope: liveScope.Load().(api.ArticlePaywallCheck)}, nil
	}
	got := svc.Check(context.Background(), 1, []string{r.Results[0].PaywallCheck}, policy, reload)
	if len(got) != 1 {
		t.Fatalf("expected positive on same-host www redirect, got %v", got)
	}
	if checkedTargets[0] != nil {
		t.Errorf("www variant should be allowed, got %v", checkedTargets[0])
	}
	if !errors.Is(checkedTargets[1], fetch.ErrRedirectBlocked) {
		t.Errorf("other host should be blocked, got %v", checkedTargets[1])
	}
	if !errors.Is(checkedTargets[2], fetch.ErrRedirectBlocked) {
		t.Errorf("subdomain should be blocked, got %v", checkedTargets[2])
	}
	if !errors.Is(checkedTargets[3], errPolicyDenied) {
		t.Errorf("redirect after live opt-out should return errPolicyDenied, got %v", checkedTargets[3])
	}

	// Verify pre-GET live policy recheck aborts before dialing or caching.
	var calls atomic.Int32
	g2 := &fakeGetter{fn: func(_ context.Context, u string, _ func(string) bool, _ fetch.RedirectCheck) (fetch.PrefixResponse, error) {
		calls.Add(1)
		return restrictedResp(u), nil
	}}
	svc2 := New(g2, clk.Now)
	r2 := svc2.AttachHandles(1, provider.VerticalNews, &api.SearchResponse{
		Results: []api.Result{{ID: "1", Kind: api.ResultKindWeb, URL: "https://precheck.example/story", Host: "precheck.example"}},
	}, policy)
	h2 := r2.Results[0].PaywallCheck
	reloadOff := func(context.Context) (Policy, error) { return Policy{Scope: api.ArticlePaywallCheckOff}, nil }
	if got := svc2.Check(context.Background(), 1, []string{h2}, policy, reloadOff); len(got) != 0 {
		t.Fatalf("pre-GET opt-out got %v, want empty", got)
	}
	if calls.Load() != 0 {
		t.Fatalf("pre-GET opt-out started %d fetches, want 0", calls.Load())
	}
	if got := svc2.Check(context.Background(), 1, []string{h2}, policy, nil); !slices.Equal(got, []string{h2}) {
		t.Fatalf("re-enabled check after pre-GET opt-out got %v, want [%s]", got, h2)
	}

	// Verify mid-request opt-out on redirect aborts without poisoning the 1h verdict cache.
	var redirectCalls atomic.Int32
	g3 := &fakeGetter{fn: func(_ context.Context, u string, _ func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error) {
		if redirectCalls.Add(1) == 1 {
			parsed, _ := url.Parse("https://www.recheck.example/story")
			return fetch.PrefixResponse{}, checkRedirect(parsed)
		}
		return restrictedResp(u), nil
	}}
	svc3 := New(g3, clk.Now)
	r3 := svc3.AttachHandles(1, provider.VerticalNews, &api.SearchResponse{
		Results: []api.Result{{ID: "1", Kind: api.ResultKindWeb, URL: "https://recheck.example/story", Host: "recheck.example"}},
	}, policy)
	h3 := r3.Results[0].PaywallCheck
	var reloadSeq atomic.Int32
	reloadMidOff := func(context.Context) (Policy, error) {
		if reloadSeq.Add(1) == 1 {
			return policy, nil
		}
		return Policy{Scope: api.ArticlePaywallCheckOff}, nil
	}
	if got := svc3.Check(context.Background(), 1, []string{h3}, policy, reloadMidOff); len(got) != 0 {
		t.Fatalf("denied redirect got %v, want empty", got)
	}
	if got := svc3.Check(context.Background(), 1, []string{h3}, policy, nil); !slices.Equal(got, []string{h3}) {
		t.Fatalf("re-enabled check after policy denial got %v, want [%s]", got, h3)
	}

	// Verify Unicode dot in www。bücher.example preserves the www. fetch host while sharing policy key.
	cleanURL, _, normHost, ok := eligibleURL("https://www。bücher.example/story")
	if !ok || cleanURL != "https://www.xn--bcher-kva.example/story" || normHost != "xn--bcher-kva.example" {
		t.Fatalf("eligibleURL Unicode dot = (%q, %q, %v)", cleanURL, normHost, ok)
	}
}
