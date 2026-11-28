package brave

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

func TestRegistrationAndPolicy(t *testing.T) {
	var found *api.ProviderType
	for _, pt := range provider.Types() {
		if pt.Type == Type {
			cp := pt
			found = &cp
			break
		}
	}
	if found == nil {
		t.Fatal("brave not registered")
	}
	if found.PrivacyNote == "" || found.PricingNote == "" || found.KeyURL == "" {
		t.Fatalf("missing metadata: %+v", found)
	}
	if got := strings.Join(found.Verticals, ","); got != "web,images,news,videos" {
		t.Fatalf("type verticals = %v, want web,images,news,videos", got)
	}

	c, err := New(Config{}, Secrets{APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	// Instances saved before tabs existed have no "verticals" and must stay web-only.
	legacy, err := provider.New(Type, []byte(`{"timeoutMs":5000}`), []byte(`{"apiKey":"k"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := legacy.Verticals(); len(got) != 1 || got[0] != provider.VerticalWeb {
		t.Fatalf("legacy instance verticals = %v, want [web]", got)
	}
	// The search guard runs against a local stub so a regression never reaches Brave.
	hits := 0
	stub := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer stub.Close()
	legacyClient, err := newWithBaseURL(stub.URL, Config{TimeoutMs: 5000}, Secrets{APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacyClient.Search(context.Background(), provider.Query{Text: "x", Vertical: provider.VerticalNews}); !errors.Is(err, provider.ErrUnsupportedVertical) || hits != 0 {
		t.Fatalf("legacy news search err = %v hits=%d, want ErrUnsupportedVertical without a request", err, hits)
	}
	picked, err := provider.New(Type, []byte(`{"verticals":["videos","web","news","videos"]}`), []byte(`{"apiKey":"k"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := picked.Verticals(); len(got) != 3 || got[0] != provider.VerticalWeb || got[1] != provider.VerticalNews || got[2] != provider.VerticalVideos {
		t.Fatalf("picked verticals = %v, want [web news videos]", got)
	}
	if _, ok := any(c).(provider.Suggester); ok {
		t.Fatal("brave must not implement provider.Suggester")
	}
	if _, ok := any(c).(provider.Tester); !ok {
		t.Fatal("brave must implement provider.Tester")
	}
	if provider.CanCache(c) {
		t.Fatal("brave must opt out of caching per Brave Terms of Use")
	}
	if provider.CanUseForAI(c) {
		t.Fatal("brave must opt out of AI grounding per Brave Terms of Use")
	}
}

func TestConfigAndSecretValidation(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  Config
		sec  Secrets
	}{
		{"missing key", Config{}, Secrets{}},
		{"timeout too low", Config{TimeoutMs: 500}, Secrets{APIKey: "k"}},
		{"timeout too high", Config{TimeoutMs: 9000}, Secrets{APIKey: "k"}},
		{"too many concurrent", Config{MaxConcurrent: 9}, Secrets{APIKey: "k"}},
		{"no tabs", Config{Verticals: []string{}}, Secrets{APIKey: "k"}},
		{"unsupported tab", Config{Verticals: []string{"web", "maps"}}, Secrets{APIKey: "k"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.cfg, tt.sec); err == nil {
				t.Fatalf("expected error for %s", tt.name)
			}
		})
	}
}

func TestSearchMappingParamsAndPagination(t *testing.T) {
	fixture, err := os.ReadFile("testdata/search.json")
	if err != nil {
		t.Fatal(err)
	}
	var gotQuery, gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotToken = r.Header.Get("X-Subscription-Token")
		if r.URL.Path != "/res/v1/web/search" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	c, err := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: "secret-brave-token"})
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) }

	resp, err := c.Search(context.Background(), provider.Query{
		Text:       "rust async",
		Vertical:   provider.VerticalWeb,
		Language:   "nl-BE",
		SafeSearch: 2,
		TimeRange:  api.TimeRangeMonth,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotToken != "secret-brave-token" {
		t.Fatalf("X-Subscription-Token = %q", gotToken)
	}
	if strings.Contains(gotQuery, "secret-brave-token") {
		t.Fatal("token must be sent in header, not query")
	}
	if len(resp.Results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(resp.Results), resp.Results)
	}
	r0 := resp.Results[0]
	if r0.Title != "Asynchronous Programming in & Rust" || r0.Snippet != "Learn async programming & futures in Rust." {
		t.Fatalf("HTML not cleaned: title=%q snippet=%q", r0.Title, r0.Snippet)
	}
	if r0.Published == nil || r0.Published.Format("2006-01-02") != "2026-10-15" {
		t.Fatalf("r0.Published = %v", r0.Published)
	}
	if resp.Results[1].Published != nil {
		t.Fatalf("relative page_age should not be parsed as timestamp: %v", resp.Results[1].Published)
	}
	if len(r0.Sources) != 1 || r0.Sources[0].Provider != Type {
		t.Fatalf("sources = %+v, want provider %q", r0.Sources, Type)
	}
	if resp.Next != "1" || resp.Prev != "" {
		t.Fatalf("next=%q prev=%q, want 1 / empty", resp.Next, resp.Prev)
	}
	for _, want := range []string{"count=20", "freshness=pm", "safesearch=strict", "search_lang=nl"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query %q missing %q", gotQuery, want)
		}
	}

	// Offset 9 is max: Next must be empty, Prev must be "8".
	respLast, err := c.Search(context.Background(), provider.Query{Text: "rust", Vertical: provider.VerticalWeb, Cursor: "9"})
	if err != nil {
		t.Fatal(err)
	}
	if respLast.Next != "" || respLast.Prev != "8" || !strings.Contains(gotQuery, "offset=9") {
		t.Fatalf("last page next=%q prev=%q query=%q", respLast.Next, respLast.Prev, gotQuery)
	}

	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: provider.VerticalNews}); !errors.Is(err, provider.ErrUnsupportedVertical) {
		t.Fatalf("vertical err = %v", err)
	}
	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: provider.VerticalWeb, Cursor: "10"}); err == nil {
		t.Fatal("expected out-of-range offset error")
	}

	// Explicit search_lang mapping against Brave's supported enum.
	for _, tt := range []struct {
		in   string
		want string
	}{
		{"pt", "pt-pt"},
		{"pt-BR", "pt-br"},
		{"ja", "ja"},
		{"en-GB", "en-gb"},
		{"zh-TW", "zh-hant"},
		{"no", "nb"},
		{"auto", ""},
		{"xx-unknown", ""},
	} {
		if got := mapSearchLang(tt.in); got != tt.want {
			t.Errorf("mapSearchLang(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

var allTabs = []string{"web", "images", "news", "videos"}

func TestVerticalEndpoints(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name       string
		q          provider.Query
		path       string
		fixture    string
		wantParams []string // exact key=value pairs
		absent     []string // keys that must not be sent
		wantNext   string
		wantPrev   string
		check      func(t *testing.T, rs []api.Result)
	}{
		{
			name:       "news",
			q:          provider.Query{Text: "climate summit", Vertical: provider.VerticalNews, TimeRange: api.TimeRangeDay, SafeSearch: 1, Language: "fr-BE"},
			path:       "/res/v1/news/search",
			fixture:    "news.json",
			wantParams: []string{"count=20", "freshness=pd", "safesearch=moderate", "search_lang=fr"},
			absent:     []string{"offset"},
			check: func(t *testing.T, rs []api.Result) {
				if len(rs) != 2 {
					t.Fatalf("got %d results, want 2", len(rs))
				}
				r := rs[0]
				if r.Kind != api.ResultKindWeb || r.Title != "Leaders reach climate deal & set targets" || r.Snippet != "Negotiators agreed on new emissions targets." {
					t.Fatalf("r0 = %+v", r)
				}
				if r.Publisher != "Example News" || r.Published == nil || !r.Published.Equal(time.Date(2026, 11, 27, 9, 15, 0, 0, time.UTC)) {
					t.Fatalf("publisher=%q published=%v", r.Publisher, r.Published)
				}
				if rs[1].Publisher != "" || rs[1].Published != nil {
					t.Fatalf("r1 without profile/page_age = %+v", rs[1])
				}
			},
		},
		{
			name:       "news last page",
			q:          provider.Query{Text: "climate", Vertical: provider.VerticalNews, Cursor: "9"},
			path:       "/res/v1/news/search",
			fixture:    "news.json",
			wantParams: []string{"offset=9", "safesearch=off"},
			absent:     []string{"freshness", "search_lang"},
			wantPrev:   "8",
		},
		{
			name:       "videos",
			q:          provider.Query{Text: "go generics", Vertical: provider.VerticalVideos, TimeRange: api.TimeRangeYear, SafeSearch: 2, Cursor: "2"},
			path:       "/res/v1/videos/search",
			fixture:    "videos.json",
			wantParams: []string{"count=20", "offset=2", "freshness=py", "safesearch=strict"},
			wantPrev:   "1",
			check: func(t *testing.T, rs []api.Result) {
				if len(rs) != 3 {
					t.Fatalf("got %d results, want 3", len(rs))
				}
				for _, r := range rs {
					if r.Kind != api.ResultKindVideo || r.Video == nil {
						t.Fatalf("not a video result: %+v", r)
					}
				}
				want := api.VideoInfo{Thumbnail: "https://imgs.search.brave.com/video-thumb.jpg", DurationSec: 642, Author: "Gopher Academy", Views: 125000}
				if *rs[0].Video != want || rs[0].Title != "Go generics in & 10 minutes" || rs[0].Published == nil {
					t.Fatalf("r0 = %+v video=%+v", rs[0], *rs[0].Video)
				}
				// Non-https thumbnails are dropped; author falls back to the author name.
				if want := (api.VideoInfo{DurationSec: 3723, Author: "Conference Talks"}); *rs[1].Video != want {
					t.Fatalf("r1 video = %+v", *rs[1].Video)
				}
				if *rs[2].Video != (api.VideoInfo{}) {
					t.Fatalf("malformed metadata must stay unknown: %+v", *rs[2].Video)
				}
			},
		},
		{
			name:       "images",
			q:          provider.Query{Text: "aurora borealis", Vertical: provider.VerticalImages, TimeRange: api.TimeRangeWeek, SafeSearch: 1, Language: "nb"},
			path:       "/res/v1/images/search",
			fixture:    "images.json",
			wantParams: []string{"count=100", "safesearch=strict", "search_lang=nb"},
			absent:     []string{"offset", "freshness"},
			check: func(t *testing.T, rs []api.Result) {
				if len(rs) != 2 {
					t.Fatalf("got %d results, want 2 (no https thumbnail skipped)", len(rs))
				}
				r := rs[0]
				want := api.ImageInfo{
					Thumbnail:   "https://imgs.search.brave.com/aurora-thumb.jpg",
					Src:         "https://cdn.photos.example.com/aurora-full.jpg",
					OriginalURL: "https://cdn.photos.example.com/aurora-full.jpg",
					Width:       4000, Height: 2667,
				}
				if r.Kind != api.ResultKindImage || r.Image == nil || *r.Image != want {
					t.Fatalf("r0 = %+v image=%+v", r, r.Image)
				}
				if r.Title != "Aurora over & Tromsø" || r.Host != "photos.example.com" || !strings.HasPrefix(r.ID, "i") {
					t.Fatalf("r0 = %+v", r)
				}
				// An http original is linked but never loaded; an empty title falls back to the host.
				img := rs[1].Image
				if img.Src != "" || img.OriginalURL != "http://blog.example.org/lights.png" || img.Width != 0 || rs[1].Title != "blog.example.org" {
					t.Fatalf("r1 = %+v image=%+v", rs[1], *img)
				}
			},
		},
		{
			name:       "images safe search off",
			q:          provider.Query{Text: "aurora", Vertical: provider.VerticalImages},
			path:       "/res/v1/images/search",
			fixture:    "images.json",
			wantParams: []string{"safesearch=off"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fixture, err := os.ReadFile("testdata/" + tt.fixture)
			if err != nil {
				t.Fatal(err)
			}
			var got *http.Request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r
				w.Header().Set("Content-Type", "application/json")
				w.Write(fixture)
			}))
			defer srv.Close()
			c, err := newWithBaseURL(srv.URL, Config{Verticals: allTabs}, Secrets{APIKey: "k"})
			if err != nil {
				t.Fatal(err)
			}
			c.now = func() time.Time { return now }
			resp, err := c.Search(context.Background(), tt.q)
			if err != nil {
				t.Fatal(err)
			}
			if got.URL.Path != tt.path || got.Header.Get("X-Subscription-Token") != "k" {
				t.Fatalf("path=%q token=%q", got.URL.Path, got.Header.Get("X-Subscription-Token"))
			}
			params := got.URL.Query()
			for _, kv := range tt.wantParams {
				k, v, _ := strings.Cut(kv, "=")
				if params.Get(k) != v {
					t.Errorf("%s = %q, want %q", k, params.Get(k), v)
				}
			}
			for _, k := range tt.absent {
				if params.Has(k) {
					t.Errorf("%s must not be sent, got %q", k, params.Get(k))
				}
			}
			// Fixtures hold fewer than a full page, so there is never a next page.
			if resp.Next != tt.wantNext || resp.Prev != tt.wantPrev {
				t.Errorf("next=%q prev=%q, want %q/%q", resp.Next, resp.Prev, tt.wantNext, tt.wantPrev)
			}
			if tt.check != nil {
				tt.check(t, resp.Results)
			}
		})
	}

	t.Run("full page offers next until the offset cap", func(t *testing.T) {
		items := make([]string, pageSize)
		for i := range items {
			items[i] = fmt.Sprintf(`{"title":"t%d","url":"https://n%d.example.com/"}`, i, i)
		}
		body := `{"results":[` + strings.Join(items, ",") + `]}`
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(body)) }))
		defer srv.Close()
		c, _ := newWithBaseURL(srv.URL, Config{Verticals: allTabs}, Secrets{APIKey: "k"})
		for _, v := range []provider.Vertical{provider.VerticalNews, provider.VerticalVideos} {
			resp, err := c.Search(context.Background(), provider.Query{Text: "q", Vertical: v})
			if err != nil || resp.Next != "1" {
				t.Fatalf("%s: next=%q err=%v, want 1", v, resp.Next, err)
			}
			resp, err = c.Search(context.Background(), provider.Query{Text: "q", Vertical: v, Cursor: "9"})
			if err != nil || resp.Next != "" || resp.Prev != "8" {
				t.Fatalf("%s at offset 9: next=%q prev=%q err=%v, want none/8", v, resp.Next, resp.Prev, err)
			}
		}
	})

	t.Run("images reject cursors", func(t *testing.T) {
		c, _ := newWithBaseURL("http://127.0.0.1:1", Config{Verticals: allTabs}, Secrets{APIKey: "k"})
		if _, err := c.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalImages, Cursor: "1"}); err == nil || errors.Is(err, provider.ErrUnavailable) {
			t.Fatalf("err = %v, want invalid cursor without a request", err)
		}
	})

	t.Run("unselected tab is never queried", func(t *testing.T) {
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
		defer srv.Close()
		c, _ := newWithBaseURL(srv.URL, Config{Verticals: []string{"web", "news"}}, Secrets{APIKey: "k"})
		for _, v := range []provider.Vertical{provider.VerticalImages, provider.VerticalVideos, provider.VerticalMaps} {
			if _, err := c.Search(context.Background(), provider.Query{Text: "q", Vertical: v}); !errors.Is(err, provider.ErrUnsupportedVertical) {
				t.Errorf("%s: err = %v, want ErrUnsupportedVertical", v, err)
			}
		}
		if hits != 0 {
			t.Fatalf("upstream hit %d times, want 0", hits)
		}
	})
}

func TestErrorsRateLimitHeadersAndNoSecretLeakage(t *testing.T) {
	const secretKey = "BSA-super-secret-token-777"

	for _, tt := range []struct {
		name        string
		status      int
		headers     map[string]string
		body        string
		wantAuth    bool
		wantRL      bool
		wantWait    time.Duration
		wantUnavail bool
	}{
		{"http 401", 401, nil, `{"error":"invalid token ` + secretKey + `"}`, true, false, 0, false},
		{"http 403", 403, nil, `{}`, true, false, 0, false},
		{"http 429 retry-after", 429, map[string]string{"Retry-After": "12"}, `{}`, false, true, 12 * time.Second, false},
		{"http 429 x-ratelimit-reset csv depleted", 429, map[string]string{"X-RateLimit-Remaining": "0, 999", "X-RateLimit-Reset": "2, 2592000"}, `{}`, false, true, 2 * time.Second, false},
		{"http 429 x-ratelimit-reset zero burst", 429, map[string]string{"X-RateLimit-Remaining": "0, 950", "X-RateLimit-Reset": "0, 2592000"}, `{}`, false, true, 1 * time.Second, false},
		{"http 429 x-ratelimit-reset monthly depleted", 429, map[string]string{"X-RateLimit-Remaining": "1, 0", "X-RateLimit-Reset": "1, 300"}, `{}`, false, true, 300 * time.Second, false},
		{"http 402 quota", 402, nil, `{}`, false, true, defaultRetryWait, false},
		{"http 503", 503, nil, `unavailable`, false, false, 0, true},
		{"bad json", 200, nil, `{broken`, false, false, 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tt.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			c, _ := newWithBaseURL(srv.URL, Config{Verticals: allTabs}, Secrets{APIKey: secretKey})
			for _, v := range allTabs {
				_, err := c.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.Vertical(v)})
				if err == nil {
					t.Fatalf("%s: expected error", v)
				}
				if strings.Contains(err.Error(), secretKey) {
					t.Fatalf("%s: secret leaked in error: %q", v, err.Error())
				}
				var rl *provider.RateLimitedError
				if tt.wantAuth && !errors.Is(err, provider.ErrAuth) {
					t.Fatalf("%s: err = %v, want ErrAuth", v, err)
				}
				if tt.wantRL {
					if !errors.As(err, &rl) {
						t.Fatalf("%s: err = %v, want RateLimitedError", v, err)
					}
					if rl.RetryAfter != tt.wantWait {
						t.Fatalf("%s: RetryAfter = %v, want %v", v, rl.RetryAfter, tt.wantWait)
					}
				}
				if tt.wantUnavail && !errors.Is(err, provider.ErrUnavailable) {
					t.Fatalf("%s: err = %v, want ErrUnavailable", v, err)
				}
			}
			res, terr := c.Test(context.Background())
			if terr != nil || res.OK || strings.Contains(res.Message, secretKey) {
				t.Fatalf("Test = %+v err=%v", res, terr)
			}
		})
	}

	// Transport failure (closed server) wraps ErrUnavailable and never leaks token.
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	cClosed, _ := newWithBaseURL(closedURL, Config{}, Secrets{APIKey: secretKey})
	if _, err := cClosed.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalWeb}); !errors.Is(err, provider.ErrUnavailable) || strings.Contains(err.Error(), secretKey) {
		t.Fatalf("closed server err = %v", err)
	}

	// Redirects must not be followed (would forward X-Subscription-Token).
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redir.Close()
	cRedir, _ := newWithBaseURL(redir.URL, Config{}, Secrets{APIKey: secretKey})
	if _, err := cRedir.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalWeb}); err == nil {
		t.Fatal("expected error on redirect")
	}
	if targetHits != 0 {
		t.Fatalf("redirect target received %d request(s), want 0", targetHits)
	}
}

func TestLiveTestAction(t *testing.T) {
	fixture, _ := os.ReadFile("testdata/search.json")
	var gotCount string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCount = r.URL.Query().Get("count")
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	c, _ := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: "k"})
	res, err := c.Test(context.Background())
	if err != nil || !res.OK || gotCount != "1" {
		t.Fatalf("Test = %+v err=%v count=%q", res, err, gotCount)
	}
}
