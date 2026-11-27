package mojeek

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
		t.Fatal("mojeek not registered")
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
		t.Fatal("mojeek must not implement provider.Suggester")
	}
	if _, ok := any(c).(provider.Tester); !ok {
		t.Fatal("mojeek must implement provider.Tester")
	}
	if !provider.CanCache(c) || !provider.CanUseForAI(c) {
		t.Fatal("mojeek should default to cacheable and AI-allowed")
	}
}

func TestConfigAndSecretValidation(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  Config
		sec  Secrets
	}{
		{"missing key", Config{}, Secrets{}},
		{"whitespace key", Config{}, Secrets{APIKey: "   "}},
		{"timeout too low", Config{TimeoutMs: 500}, Secrets{APIKey: "k"}},
		{"timeout too high", Config{TimeoutMs: 8000}, Secrets{APIKey: "k"}},
		{"too many concurrent", Config{MaxConcurrent: 6}, Secrets{APIKey: "k"}},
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
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		if r.URL.Path != "/search" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("api_key") != "secret-mojeek-key" {
			t.Errorf("missing api_key")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	c, err := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: "secret-mojeek-key"})
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) }

	resp, err := c.Search(context.Background(), provider.Query{
		Text:       "golang",
		Vertical:   provider.VerticalWeb,
		Language:   "fr-BE",
		SafeSearch: 1,
		TimeRange:  api.TimeRangeWeek,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(resp.Results), resp.Results)
	}
	r0 := resp.Results[0]
	if r0.Title != "Documentation - The Go Programming Language" || r0.Host != "go.dev" || r0.ID == "" || strings.Contains(r0.DisplayURL, "utm_source") {
		t.Fatalf("r0 = %+v", r0)
	}
	if r0.Published == nil || r0.Published.Unix() != 1735689600 {
		t.Fatalf("r0.Published = %v", r0.Published)
	}
	if len(r0.Sources) != 1 || r0.Sources[0].Provider != Type {
		t.Fatalf("r0.Sources = %+v, want provider %q", r0.Sources, Type)
	}
	if resp.Next != "11" || resp.Prev != "" {
		t.Fatalf("next=%q prev=%q, want 11 / empty", resp.Next, resp.Prev)
	}
	for _, want := range []string{"fmt=json", "lb=FR", "lbb=100", "safe=1", "since=20261120", "s=1", "t=10"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query %q missing %q", gotQuery, want)
		}
	}

	// Page 2 sets s=11 and Prev=1.
	resp2, err := c.Search(context.Background(), provider.Query{Text: "golang", Vertical: provider.VerticalWeb, Cursor: "11"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotQuery, "s=11") || resp2.Prev != "1" || resp2.Next != "21" {
		t.Fatalf("page2 query=%q prev=%q next=%q", gotQuery, resp2.Prev, resp2.Next)
	}

	// Unsupported vertical & bad cursor rejected before HTTP call.
	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: provider.VerticalImages}); !errors.Is(err, provider.ErrUnsupportedVertical) {
		t.Fatalf("vertical err = %v", err)
	}
	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: provider.VerticalWeb, Cursor: "0"}); err == nil {
		t.Fatal("expected bad cursor error")
	}
}

func TestErrorsAndNoSecretLeakage(t *testing.T) {
	const secretKey = "mojeek-super-secret-token-999"

	for _, tt := range []struct {
		name        string
		status      int
		retryAfter  string
		body        string
		wantAuth    bool
		wantRL      bool
		wantUnavail bool
	}{
		{"http 401", 401, "", `{}`, true, false, false},
		{"http 403", 403, "", `{}`, true, false, false},
		{"http 429", 429, "45", `{}`, false, true, false},
		{"http 502", 502, "", `bad gateway`, false, false, true},
		{"status daily limit", 200, "", `{"response":{"status":"ERROR: Daily Limit Reached"}}`, false, true, false},
		{"status api key quota", 200, "", `{"response":{"status":"ERROR: API key quota exceeded"}}`, false, true, false},
		{"status invalid key", 200, "", `{"response":{"status":"ERROR: Invalid API Key ` + secretKey + `"}}`, true, false, false},
		{"bad json", 200, "", `not-json`, false, false, true},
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

			c, err := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: secretKey})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalWeb})
			if err == nil {
				t.Fatal("expected error")
			}
			if strings.Contains(err.Error(), secretKey) {
				t.Fatalf("secret key leaked in error: %q", err.Error())
			}
			var rl *provider.RateLimitedError
			if tt.wantAuth && !errors.Is(err, provider.ErrAuth) {
				t.Fatalf("err = %v, want ErrAuth", err)
			}
			if tt.wantRL && !errors.As(err, &rl) {
				t.Fatalf("err = %v, want RateLimitedError", err)
			}
			if tt.retryAfter == "45" && rl.RetryAfter != 45*time.Second {
				t.Fatalf("RetryAfter = %v, want 45s", rl.RetryAfter)
			}
			if tt.wantUnavail && !errors.Is(err, provider.ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
			}

			// Test() also never leaks the secret key.
			res, terr := c.Test(context.Background())
			if terr != nil || res.OK || strings.Contains(res.Message, secretKey) {
				t.Fatalf("Test = %+v err=%v", res, terr)
			}
		})
	}

	// Transport failure (closed server) must wrap ErrUnavailable and never leak api_key from the URL.
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	c, _ := newWithBaseURL(closedURL, Config{}, Secrets{APIKey: secretKey})
	_, err := c.Search(context.Background(), provider.Query{Text: "q", Vertical: provider.VerticalWeb})
	if !errors.Is(err, provider.ErrUnavailable) {
		t.Fatalf("refused err = %v, want ErrUnavailable", err)
	}
	if strings.Contains(err.Error(), secretKey) {
		t.Fatalf("secret key leaked in transport error: %q", err.Error())
	}

	// Redirects must not be followed (would leak api_key via Referer).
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
	var gotT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotT = r.URL.Query().Get("t")
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	c, _ := newWithBaseURL(srv.URL, Config{}, Secrets{APIKey: "k"})
	res, err := c.Test(context.Background())
	if err != nil || !res.OK || gotT != "1" {
		t.Fatalf("Test = %+v err=%v t=%q", res, err, gotT)
	}
}
