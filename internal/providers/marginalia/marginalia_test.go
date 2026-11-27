package marginalia

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

func TestRegistrationAndCapabilities(t *testing.T) {
	var found *api.ProviderType
	for _, pt := range provider.Types() {
		if pt.Type == Type {
			cp := pt
			found = &cp
			break
		}
	}
	if found == nil {
		t.Fatal("marginalia not registered")
	}
	if found.PrivacyNote == "" || found.PricingNote == "" || found.KeyURL == "" {
		t.Fatalf("missing metadata: %+v", found)
	}
	if len(found.Verticals) != 1 || found.Verticals[0] != string(provider.VerticalWeb) {
		t.Fatalf("verticals = %v, want [web]", found.Verticals)
	}

	// Empty secrets work (defaults to public key).
	c, err := New(Config{}, Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	if !c.isPublic || c.apiKey != publicAPIKey || cap(c.sem) != 1 {
		t.Fatalf("public config = isPublic:%v key:%q cap:%d", c.isPublic, c.apiKey, cap(c.sem))
	}
	if _, ok := any(c).(provider.Suggester); ok {
		t.Fatal("marginalia must not implement provider.Suggester")
	}
	if _, ok := any(c).(provider.Tester); !ok {
		t.Fatal("marginalia must implement provider.Tester")
	}
}

func TestConfigValidation(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  Config
	}{
		{"timeout too low", Config{TimeoutMs: 500}},
		{"timeout too high", Config{TimeoutMs: 9000}},
		{"too many concurrent", Config{MaxConcurrent: 5}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.cfg, Secrets{}); err == nil {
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
	var gotQuery, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotKey = r.Header.Get("API-Key")
		if r.URL.Path != "/search" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	c, err := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: "dedicated-key"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Search(context.Background(), provider.Query{
		Text:       "linear b",
		Vertical:   provider.VerticalWeb,
		SafeSearch: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotKey != "dedicated-key" {
		t.Fatalf("API-Key = %q", gotKey)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(resp.Results), resp.Results)
	}
	r0 := resp.Results[0]
	if r0.Title != "Linear B Script Notes" || r0.Host != "indie.example.org" || r0.ID == "" || strings.Contains(r0.DisplayURL, "utm_medium") {
		t.Fatalf("r0 = %+v", r0)
	}
	if len(r0.Sources) != 1 || r0.Sources[0].Provider != Type {
		t.Fatalf("sources = %+v, want provider %q", r0.Sources, Type)
	}
	// Only 3 raw results (< pageSize 20), so Next is empty.
	if resp.Next != "" || resp.Prev != "" {
		t.Fatalf("next=%q prev=%q, want both empty", resp.Next, resp.Prev)
	}
	for _, want := range []string{"query=linear+b", "count=20", "page=1", "nsfw=1"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query %q missing %q", gotQuery, want)
		}
	}

	// Full page of 20 results produces Next="2" and page 2 produces Prev="1".
	fullSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body rawResponse
		body.Query = r.URL.Query().Get("query")
		for i := range pageSize {
			body.Results = append(body.Results, struct {
				URL         string `json:"url"`
				Title       string `json:"title"`
				Description string `json:"description"`
			}{
				URL:         "https://site" + strconv.Itoa(i) + ".example/",
				Title:       "Site " + strconv.Itoa(i),
				Description: "Desc",
			})
		}
		json.NewEncoder(w).Encode(body)
	}))
	defer fullSrv.Close()
	cFull, _ := newWithBaseURL(fullSrv.URL, Config{}, Secrets{APIKey: "dedicated-key"})
	p1, err := cFull.Search(context.Background(), provider.Query{Text: "smallweb", Vertical: provider.VerticalWeb})
	if err != nil || p1.Next != "2" || p1.Prev != "" {
		t.Fatalf("p1 next=%q prev=%q err=%v", p1.Next, p1.Prev, err)
	}
	p2, err := cFull.Search(context.Background(), provider.Query{Text: "smallweb", Vertical: provider.VerticalWeb, Cursor: "2"})
	if err != nil || p2.Next != "3" || p2.Prev != "1" {
		t.Fatalf("p2 next=%q prev=%q err=%v", p2.Next, p2.Prev, err)
	}

	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: provider.VerticalVideos}); !errors.Is(err, provider.ErrUnsupportedVertical) {
		t.Fatalf("vertical err = %v", err)
	}
	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: provider.VerticalWeb, Cursor: "0"}); err == nil {
		t.Fatal("expected bad cursor error")
	}
}

func TestPublicKeyConcurrencyAndIntervalFailFast(t *testing.T) {
	fixture, _ := os.ReadFile("testdata/search.json")
	var hits atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var firstOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("API-Key") != publicAPIKey {
			t.Errorf("API-Key = %q, want %q", r.Header.Get("API-Key"), publicAPIKey)
		}
		hits.Add(1)
		firstOnce.Do(func() {
			close(started)
			<-release
		})
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	var clockMu sync.Mutex
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	c, err := newWithBaseURL(srv.URL, Config{MaxConcurrent: 4}, Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	// Start first request and block inside handler; concurrent second request must fail fast.
	done := make(chan error, 1)
	go func() {
		_, err := c.Search(context.Background(), provider.Query{Text: "one", Vertical: provider.VerticalWeb})
		done <- err
	}()
	<-started

	var rl *provider.RateLimitedError
	_, err = c.Search(context.Background(), provider.Query{Text: "concurrent", Vertical: provider.VerticalWeb})
	if !errors.As(err, &rl) {
		t.Fatalf("concurrent public call err = %v, want RateLimitedError", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first call err = %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1", hits.Load())
	}

	// Within 5 s interval: fails fast without calling upstream.
	clockMu.Lock()
	now = now.Add(2 * time.Second)
	clockMu.Unlock()
	_, err = c.Search(context.Background(), provider.Query{Text: "too-soon", Vertical: provider.VerticalWeb})
	if !errors.As(err, &rl) || rl.RetryAfter != 3*time.Second {
		t.Fatalf("within interval err = %v (rl=%+v), want 3s RetryAfter", err, rl)
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream called inside 5s interval: hits=%d", hits.Load())
	}

	// After 5 s elapses: allowed again.
	clockMu.Lock()
	now = now.Add(3 * time.Second)
	clockMu.Unlock()
	// Already-canceled context must NOT burn the 5s public interval.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Search(canceledCtx, provider.Query{Text: "canceled", Vertical: provider.VerticalWeb}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}
	if _, err := c.Search(context.Background(), provider.Query{Text: "after-wait", Vertical: provider.VerticalWeb}); err != nil {
		t.Fatalf("after 5s err = %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("upstream hits = %d, want 2", hits.Load())
	}
}

func TestSharedPublicLimiterAndPagesPagination(t *testing.T) {
	p1, err := New(Config{}, Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := New(Config{}, Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	if p1.pub != p2.pub || p1.pub != sharedPublicLimiter {
		t.Fatal("default public clients must share sharedPublicLimiter")
	}
	dedicated, err := New(Config{}, Secrets{APIKey: "dedicated-key"})
	if err != nil {
		t.Fatal(err)
	}
	if dedicated.pub != nil {
		t.Fatal("dedicated key client must not use public limiter")
	}

	// Explicit pages field overrides the len >= pageSize heuristic in both directions.
	fullResults := make([]map[string]any, pageSize)
	for i := range fullResults {
		fullResults[i] = map[string]any{"url": "https://example.org/p" + strconv.Itoa(i), "title": "T"}
	}
	for _, tt := range []struct {
		name     string
		body     string
		wantNext string
	}{
		{"full final page", `{"query":"q","page":1,"pages":1,"results":` + mustJSON(t, fullResults) + `}`, ""},
		{"short non-final page", `{"query":"q","page":1,"pages":3,"results":[{"url":"https://example.org/a","title":"A"}]}`, "2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			c, err := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: "k"})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := c.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalWeb})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Next != tt.wantNext {
				t.Fatalf("Next = %q, want %q", resp.Next, tt.wantNext)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestErrorsAndNoSecretLeakage(t *testing.T) {
	const secretKey = "marginalia-private-key-555"

	for _, tt := range []struct {
		name        string
		status      int
		retryAfter  string
		body        string
		wantAuth    bool
		wantRL      bool
		wantWait    time.Duration
		wantUnavail bool
	}{
		{"http 401", 401, "", `unauthorized ` + secretKey, true, false, 0, false},
		{"http 403", 403, "", `forbidden`, true, false, 0, false},
		{"http 429", 429, "20", `slow down`, false, true, 20 * time.Second, false},
		{"http 503 with retry-after", 503, "10", `rate limited`, false, true, 10 * time.Second, false},
		{"http 503 without retry-after", 503, "", `overloaded`, false, false, 0, true},
		{"http 500", 500, "", `boom`, false, false, 0, true},
		{"bad json", 200, "", `{{{`, false, false, 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.retryAfter != "" {
					w.Header().Set("Retry-After", tt.retryAfter)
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
				if !errors.As(err, &rl) || rl.RetryAfter != tt.wantWait {
					t.Fatalf("err = %v (rl=%+v), want RateLimitedError(%v)", err, rl, tt.wantWait)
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

	// Transport failure (closed server) wraps ErrUnavailable and never leaks API-Key.
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	cClosed, _ := newWithBaseURL(closedURL, Config{}, Secrets{APIKey: secretKey})
	if _, err := cClosed.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalWeb}); !errors.Is(err, provider.ErrUnavailable) || strings.Contains(err.Error(), secretKey) {
		t.Fatalf("closed server err = %v", err)
	}

	// Redirects must not be followed (would forward API-Key).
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

func TestLiveTestActionPublicDetails(t *testing.T) {
	fixture, _ := os.ReadFile("testdata/search.json")
	var gotCount string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCount = r.URL.Query().Get("count")
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	c, _ := newWithBaseURL(srv.URL, Config{}, Secrets{})
	res, err := c.Test(context.Background())
	if err != nil || !res.OK || gotCount != "1" || len(res.Details) == 0 {
		t.Fatalf("Test = %+v err=%v count=%q", res, err, gotCount)
	}
}
