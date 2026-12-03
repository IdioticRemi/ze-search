// Package marginalia adapts the Marginalia Search v2 API to the provider contract.
// An empty API key uses the shared "public" key with concurrency 1 and a
// fail-fast 5 s minimum interval between requests.
package marginalia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const (
	Type              = "marginalia"
	defaultBaseURL    = "https://api2.marginalia-search.com"
	publicAPIKey      = "public"
	publicMinInterval = 5 * time.Second
	defaultTimeoutMs  = 6000
	maxTimeoutMs      = 7000
	defaultMaxConc    = 2
	maxConcCap        = 4
	pageSize          = 20
	maxPage           = 50
	defaultRetryWait  = 15 * time.Second
)

func init() {
	provider.Register(api.ProviderType{
		Type:        Type,
		Name:        "Marginalia",
		Description: "Independent search engine focused on the small, non-commercial web.",
		Verticals:   []string{string(provider.VerticalWeb)},
		PricingNote: "Free for non-commercial use (email contact@marginalia-search.com for a key); shared public key is limited to 1 request per 5 s.",
		PrivacyNote: "One-person, non-commercial project. Free-key results are CC-BY-NC-SA 4.0.",
		KeyURL:      "https://about.marginalia-search.com/article/api/",
	}, func(cfg, sec json.RawMessage) (provider.Provider, error) {
		var c Config
		if len(cfg) > 0 {
			if err := json.Unmarshal(cfg, &c); err != nil {
				return nil, fmt.Errorf("marginalia config: %w", err)
			}
		}
		var s Secrets
		if len(sec) > 0 {
			if err := json.Unmarshal(sec, &s); err != nil {
				return nil, fmt.Errorf("marginalia secrets: %w", err)
			}
		}
		return New(c, s)
	})
}

type Config struct {
	// TimeoutMs bounds a single upstream request (1000-7000). Default 6000.
	TimeoutMs int `json:"timeoutMs,omitempty"`
	// MaxConcurrent bounds in-flight requests for dedicated keys (1-4). Default 2.
	// Ignored for the shared "public" key, which is always capped at 1.
	MaxConcurrent int `json:"maxConcurrent,omitempty"`
}

type Secrets struct {
	APIKey string `json:"apiKey,omitempty"`
}

type publicLimiter struct {
	sem     chan struct{}
	mu      sync.Mutex
	lastReq time.Time
}

func newPublicLimiter() *publicLimiter {
	return &publicLimiter{sem: make(chan struct{}, 1)}
}

// sharedPublicLimiter coordinates the shared Marginalia "public" key across
// live searches, reloads and Test requests targeting the production endpoint.
var sharedPublicLimiter = newPublicLimiter()

type Client struct {
	base     *url.URL
	apiKey   string
	isPublic bool
	http     *http.Client
	sem      chan struct{}
	pub      *publicLimiter
	now      func() time.Time
}

func New(c Config, s Secrets) (*Client, error) {
	cl, err := newWithBaseURL(defaultBaseURL, c, s)
	if tr, ok := fetch.StubTransport(); ok && err == nil {
		cl.http.Transport = tr
	}
	return cl, err
}

func newWithBaseURL(baseURL string, c Config, s Secrets) (*Client, error) {
	key := strings.TrimSpace(s.APIKey)
	isPublic := key == "" || key == publicAPIKey
	if isPublic {
		key = publicAPIKey
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = defaultTimeoutMs
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConc
	}
	if c.TimeoutMs < 1000 || c.TimeoutMs > maxTimeoutMs {
		return nil, fmt.Errorf("marginalia: timeout must be between 1000 and %d ms", maxTimeoutMs)
	}
	if c.MaxConcurrent > maxConcCap {
		return nil, fmt.Errorf("marginalia: at most %d concurrent requests", maxConcCap)
	}
	maxConc := c.MaxConcurrent
	var pub *publicLimiter
	if isPublic {
		maxConc = 1
		if strings.TrimRight(baseURL, "/") == defaultBaseURL {
			pub = sharedPublicLimiter
		} else {
			pub = newPublicLimiter()
		}
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("marginalia: invalid base url")
	}
	return &Client{
		base:     u,
		apiKey:   key,
		isPublic: isPublic,
		http: &http.Client{
			Timeout: time.Duration(c.TimeoutMs) * time.Millisecond,
			// Never follow redirects: Go forwards API-Key to redirect targets.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		sem: make(chan struct{}, maxConc),
		pub: pub,
		now: time.Now,
	}, nil
}

func (c *Client) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb}
}

func (c *Client) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	if q.Vertical != "" && q.Vertical != provider.VerticalWeb {
		return nil, fmt.Errorf("marginalia: %w: %q", provider.ErrUnsupportedVertical, q.Vertical)
	}
	page := 1
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 1 || n > maxPage {
			return nil, fmt.Errorf("marginalia: invalid cursor %q", q.Cursor)
		}
		page = n
	}

	v := url.Values{}
	v.Set("query", q.Text)
	v.Set("count", strconv.Itoa(pageSize))
	v.Set("page", strconv.Itoa(page))
	if q.SafeSearch > 0 {
		v.Set("nsfw", "1")
	} else {
		v.Set("nsfw", "0")
	}

	var raw rawResponse
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return nil, err
	}
	return toResponse(&raw, page), nil
}

// Test verifies reachability and credentials with one cheap single-result search.
func (c *Client) Test(ctx context.Context) (*api.ProviderTestResult, error) {
	started := c.now()
	v := url.Values{"query": {"marginalia"}, "count": {"1"}}
	var raw rawResponse
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return &api.ProviderTestResult{
			OK:        false,
			LatencyMs: c.now().Sub(started).Milliseconds(),
			Message:   testErrorMessage(err),
		}, nil
	}
	details := []string{}
	if c.isPublic {
		details = append(details, "Using shared public key (limited to 1 request per 5 s)")
	}
	if raw.License != "" {
		details = append(details, "License: "+raw.License)
	}
	return &api.ProviderTestResult{
		OK:        true,
		LatencyMs: c.now().Sub(started).Milliseconds(),
		Message:   fmt.Sprintf("Connected — Marginalia returned %d test result(s)", len(raw.Results)),
		Details:   details,
	}, nil
}

func testErrorMessage(err error) string {
	var rl *provider.RateLimitedError
	switch {
	case errors.Is(err, provider.ErrAuth):
		return "API key rejected by Marginalia."
	case errors.As(err, &rl):
		return "Marginalia rate limit reached; try again shortly."
	case errors.Is(err, provider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return "Could not reach Marginalia."
	default:
		return "Marginalia test failed."
	}
}

func (c *Client) acquireSlot(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.isPublic {
		select {
		case c.pub.sem <- struct{}{}:
		default:
			return nil, &provider.RateLimitedError{RetryAfter: publicMinInterval}
		}
		c.pub.mu.Lock()
		now := c.now()
		if !c.pub.lastReq.IsZero() {
			if elapsed := now.Sub(c.pub.lastReq); elapsed < publicMinInterval {
				c.pub.mu.Unlock()
				<-c.pub.sem
				return nil, &provider.RateLimitedError{RetryAfter: publicMinInterval - elapsed}
			}
		}
		c.pub.lastReq = now
		c.pub.mu.Unlock()
		return func() { <-c.pub.sem }, nil
	}

	select {
	case c.sem <- struct{}{}:
		return func() { <-c.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) getJSON(ctx context.Context, path string, v url.Values, dst *rawResponse) error {
	release, err := c.acquireSlot(ctx)
	if err != nil {
		return err
	}
	defer release()

	u := *c.base
	u.Path += path
	u.RawQuery = v.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("marginalia: %w: invalid request", provider.ErrUnavailable)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("API-Key", c.apiKey)
	req.Header.Set("User-Agent", "ze-search/0.1 (+self-hosted)")

	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("marginalia: %w: timeout", provider.ErrUnavailable)
		}
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return fmt.Errorf("marginalia: %w: timeout", provider.ErrUnavailable)
		}
		return fmt.Errorf("marginalia: %w: transport error", provider.ErrUnavailable)
	}
	defer res.Body.Close()

	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("marginalia: %w", provider.ErrAuth)
	case res.StatusCode == http.StatusTooManyRequests:
		return &provider.RateLimitedError{RetryAfter: parseRetryAfter(res.Header, c.now(), defaultRetryWait)}
	case res.StatusCode == http.StatusServiceUnavailable && strings.TrimSpace(res.Header.Get("Retry-After")) != "":
		return &provider.RateLimitedError{RetryAfter: parseRetryAfter(res.Header, c.now(), defaultRetryWait)}
	case res.StatusCode >= 500:
		return fmt.Errorf("marginalia: %w: upstream status %d", provider.ErrUnavailable, res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("marginalia: upstream status %d", res.StatusCode)
	}

	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(dst); err != nil {
		return fmt.Errorf("marginalia: %w: invalid response", provider.ErrUnavailable)
	}
	return nil
}

func toResponse(raw *rawResponse, page int) *provider.Response {
	out := &provider.Response{
		Results:     make([]api.Result, 0, len(raw.Results)),
		Answers:     []api.Answer{},
		Suggestions: []string{},
		Corrections: []string{},
		Degraded:    []api.Degraded{},
	}
	for _, item := range raw.Results {
		n, err := urlnorm.Parse(item.URL)
		if err != nil {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			continue
		}
		out.Results = append(out.Results, api.Result{
			ID:         n.ID,
			Kind:       api.ResultKindWeb,
			Title:      title,
			URL:        n.URL,
			Host:       n.Host,
			DisplayURL: n.Display,
			Snippet:    strings.TrimSpace(item.Description),
			Sources:    []api.Source{{Provider: Type}},
		})
	}
	hasMore := len(raw.Results) >= pageSize
	if raw.Pages > 0 {
		hasMore = page < raw.Pages
	}
	if len(out.Results) > 0 && hasMore && page < maxPage {
		out.Next = strconv.Itoa(page + 1)
	}
	if page > 1 {
		out.Prev = strconv.Itoa(page - 1)
	}
	return out
}

func parseRetryAfter(h http.Header, now time.Time, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(h.Get("Retry-After"))
	if raw == "" {
		return fallback
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return fallback
}

type rawResponse struct {
	Query   string `json:"query"`
	License string `json:"license"`
	Page    int    `json:"page,omitempty"`
	Pages   int    `json:"pages,omitempty"`
	Results []struct {
		URL         string `json:"url"`
		Title       string `json:"title"`
		Description string `json:"description"`
	} `json:"results"`
}
