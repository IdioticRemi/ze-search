package brave

import (
	"context"
	"errors"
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
	if len(found.Verticals) != 1 || found.Verticals[0] != string(provider.VerticalWeb) {
		t.Fatalf("verticals = %v, want [web]", found.Verticals)
	}

	c, err := New(Config{}, Secrets{APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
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

			c, _ := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: secretKey})
			_, err := c.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalWeb})
			if err == nil {
				t.Fatal("expected error")
			}
			if strings.Contains(err.Error(), secretKey) {
				t.Fatalf("secret leaked in error: %q", err.Error())
			}
			var rl *provider.RateLimitedError
			if tt.wantAuth && !errors.Is(err, provider.ErrAuth) {
				t.Fatalf("err = %v, want ErrAuth", err)
			}
			if tt.wantRL {
				if !errors.As(err, &rl) {
					t.Fatalf("err = %v, want RateLimitedError", err)
				}
				if rl.RetryAfter != tt.wantWait {
					t.Fatalf("RetryAfter = %v, want %v", rl.RetryAfter, tt.wantWait)
				}
			}
			if tt.wantUnavail && !errors.Is(err, provider.ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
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
