// Package mojeek adapts the Mojeek Search JSON API to the provider contract.
// Bounded concurrency, hard timeout within the search budget, and no retries.
package mojeek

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
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const (
	Type             = "mojeek"
	defaultBaseURL   = "https://api.mojeek.com"
	defaultTimeoutMs = 6000
	maxTimeoutMs     = 7000
	defaultMaxConc   = 2
	maxConcCap       = 5
	pageSize         = 10
	maxStartOffset   = 500
	defaultRetryWait = 60 * time.Second
)

func init() {
	provider.Register(api.ProviderType{
		Type:        Type,
		Name:        "Mojeek",
		Description: "Independent UK web index with no user tracking.",
		Verticals:   []string{string(provider.VerticalWeb)},
		Metered:     true,
		PricingNote: "About £2 per 1,000 requests, pay as you go; card required, no auto-charge.",
		PrivacyNote: "No tracking. API queries kept up to 90 days solely to fix faults; zero retention only on custom plans.",
		KeyURL:      "https://www.mojeek.com/services/search/web-search-api/",
	}, func(cfg, sec json.RawMessage) (provider.Provider, error) {
		var c Config
		if len(cfg) > 0 {
			if err := json.Unmarshal(cfg, &c); err != nil {
				return nil, fmt.Errorf("mojeek config: %w", err)
			}
		}
		var s Secrets
		if len(sec) > 0 {
			if err := json.Unmarshal(sec, &s); err != nil {
				return nil, fmt.Errorf("mojeek secrets: %w", err)
			}
		}
		return New(c, s)
	})
}

type Config struct {
	// TimeoutMs bounds a single upstream request (1000-7000). Default 6000.
	TimeoutMs int `json:"timeoutMs,omitempty"`
	// MaxConcurrent bounds in-flight upstream requests (1-5). Default 2.
	MaxConcurrent int `json:"maxConcurrent,omitempty"`
}

type Secrets struct {
	APIKey string `json:"apiKey"`
}

type Client struct {
	base   *url.URL
	apiKey string
	http   *http.Client
	sem    chan struct{}
	now    func() time.Time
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
	if key == "" {
		return nil, errors.New("mojeek: API key is required")
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = defaultTimeoutMs
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConc
	}
	if c.TimeoutMs < 1000 || c.TimeoutMs > maxTimeoutMs {
		return nil, fmt.Errorf("mojeek: timeout must be between 1000 and %d ms", maxTimeoutMs)
	}
	if c.MaxConcurrent > maxConcCap {
		return nil, fmt.Errorf("mojeek: at most %d concurrent requests", maxConcCap)
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("mojeek: invalid base url")
	}
	return &Client{
		base:   u,
		apiKey: key,
		http: &http.Client{
			Timeout: time.Duration(c.TimeoutMs) * time.Millisecond,
			// Never follow redirects: Referer on HTTPS redirects can leak api_key from the query string.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		sem: make(chan struct{}, c.MaxConcurrent),
		now: time.Now,
	}, nil
}

func (c *Client) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb}
}

func (c *Client) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	if q.Vertical != "" && q.Vertical != provider.VerticalWeb {
		return nil, fmt.Errorf("mojeek: %w: %q", provider.ErrUnsupportedVertical, q.Vertical)
	}
	start := 1
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 1 || n > maxStartOffset {
			return nil, fmt.Errorf("mojeek: invalid cursor %q", q.Cursor)
		}
		start = n
	}

	v := url.Values{}
	v.Set("api_key", c.apiKey)
	v.Set("q", q.Text)
	v.Set("fmt", "json")
	v.Set("t", strconv.Itoa(pageSize))
	v.Set("s", strconv.Itoa(start))
	v.Set("date", "1")
	if q.SafeSearch > 0 {
		v.Set("safe", "1")
	}
	if lang := isoLangUpper(q.Language); lang != "" {
		v.Set("lb", lang)
		v.Set("lbb", "100")
	}
	if since := mapTimeRange(q.TimeRange, c.now()); since != "" {
		v.Set("since", since)
	}

	var raw rawEnvelope
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return nil, err
	}
	return c.toResponse(&raw, start), nil
}

// Test verifies the Mojeek API key with one cheap single-result search.
func (c *Client) Test(ctx context.Context) (*api.ProviderTestResult, error) {
	started := c.now()
	v := url.Values{
		"api_key": {c.apiKey},
		"q":       {"mojeek"},
		"fmt":     {"json"},
		"t":       {"1"},
		"s":       {"1"},
	}
	var raw rawEnvelope
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return &api.ProviderTestResult{
			OK:        false,
			LatencyMs: c.now().Sub(started).Milliseconds(),
			Message:   testErrorMessage(err),
		}, nil
	}
	return &api.ProviderTestResult{
		OK:        true,
		LatencyMs: c.now().Sub(started).Milliseconds(),
		Message:   fmt.Sprintf("Connected — Mojeek returned %d test result(s)", len(raw.Response.Results)),
	}, nil
}

func testErrorMessage(err error) string {
	var rl *provider.RateLimitedError
	switch {
	case errors.Is(err, provider.ErrAuth):
		return "API key rejected by Mojeek."
	case errors.As(err, &rl):
		return "Mojeek rate limit or quota reached."
	case errors.Is(err, provider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return "Could not reach Mojeek."
	default:
		return "Mojeek test failed."
	}
}

func (c *Client) getJSON(ctx context.Context, path string, v url.Values, dst *rawEnvelope) error {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	u := *c.base
	u.Path += path
	u.RawQuery = v.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("mojeek: %w: invalid request", provider.ErrUnavailable)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ze-search/0.1 (+self-hosted)")

	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("mojeek: %w: timeout", provider.ErrUnavailable)
		}
		// Never wrap raw *url.Error: Mojeek passes api_key in the query string.
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return fmt.Errorf("mojeek: %w: timeout", provider.ErrUnavailable)
		}
		return fmt.Errorf("mojeek: %w: transport error", provider.ErrUnavailable)
	}
	defer res.Body.Close()

	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("mojeek: %w", provider.ErrAuth)
	case res.StatusCode == http.StatusTooManyRequests:
		return &provider.RateLimitedError{RetryAfter: parseRetryAfter(res.Header, c.now(), defaultRetryWait)}
	case res.StatusCode >= 500:
		return fmt.Errorf("mojeek: %w: upstream status %d", provider.ErrUnavailable, res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("mojeek: upstream status %d", res.StatusCode)
	}

	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(dst); err != nil {
		return fmt.Errorf("mojeek: %w: invalid response", provider.ErrUnavailable)
	}
	status := strings.TrimSpace(dst.Response.Status)
	if status != "OK" {
		return classifyStatusError(status)
	}
	return nil
}

func classifyStatusError(status string) error {
	low := strings.ToLower(status)
	switch {
	// Check quota/rate limits before key/auth so messages like "API key quota exceeded"
	// trigger rate-limit cooldowns rather than a false "API key rejected".
	case strings.Contains(low, "limit") || strings.Contains(low, "quota") || strings.Contains(low, "credit") || strings.Contains(low, "too many"):
		return &provider.RateLimitedError{RetryAfter: defaultRetryWait}
	case strings.Contains(low, "key") || strings.Contains(low, "auth") || strings.Contains(low, "unauthorized") || strings.Contains(low, "forbidden"):
		return fmt.Errorf("mojeek: %w", provider.ErrAuth)
	default:
		return fmt.Errorf("mojeek: %w: upstream error", provider.ErrUnavailable)
	}
}

func (c *Client) toResponse(raw *rawEnvelope, start int) *provider.Response {
	out := &provider.Response{
		Results:     make([]api.Result, 0, len(raw.Response.Results)),
		Answers:     []api.Answer{},
		Suggestions: []string{},
		Corrections: []string{},
		Degraded:    []api.Degraded{},
	}
	now := c.now()
	for _, item := range raw.Response.Results {
		n, err := urlnorm.Parse(item.URL)
		if err != nil {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			continue
		}
		r := api.Result{
			ID:         n.ID,
			Kind:       api.ResultKindWeb,
			Title:      title,
			URL:        n.URL,
			Host:       n.Host,
			DisplayURL: n.Display,
			Snippet:    strings.TrimSpace(item.Desc),
			Sources:    []api.Source{{Provider: Type}},
		}
		if ts := pickTimestamp(item.PDate, item.Timestamp, now); ts != nil {
			r.Published = ts
		}
		out.Results = append(out.Results, r)
	}

	returned := raw.Response.Head.Return
	if returned <= 0 {
		returned = len(raw.Response.Results)
	}
	nextStart := start + returned
	hasMore := len(out.Results) > 0 && returned >= pageSize && nextStart <= maxStartOffset
	if raw.Response.Head.Results > 0 && nextStart > raw.Response.Head.Results {
		hasMore = false
	}
	if hasMore {
		out.Next = strconv.Itoa(nextStart)
	}
	if start > 1 {
		out.Prev = strconv.Itoa(max(1, start-pageSize))
	}
	return out
}

func pickTimestamp(pdate, modified int64, now time.Time) *time.Time {
	for _, unix := range []int64{pdate, modified} {
		if unix <= 0 {
			continue
		}
		t := time.Unix(unix, 0).UTC()
		if t.Year() >= 1995 && !t.After(now.Add(24*time.Hour)) {
			return &t
		}
	}
	return nil
}

func isoLangUpper(lang string) string {
	lang = strings.TrimSpace(lang)
	if lang == "" || lang == "auto" || lang == "all" {
		return ""
	}
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	if len(lang) != 2 {
		return ""
	}
	for i := range 2 {
		c := lang[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return ""
		}
	}
	return strings.ToUpper(lang)
}

func mapTimeRange(tr api.TimeRange, now time.Time) string {
	switch tr {
	case api.TimeRangeDay:
		return "day"
	case api.TimeRangeWeek:
		return now.UTC().AddDate(0, 0, -7).Format("20060102")
	case api.TimeRangeMonth:
		return "month"
	case api.TimeRangeYear:
		return "year"
	default:
		return ""
	}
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

type rawEnvelope struct {
	Response struct {
		Status string `json:"status"`
		Head   struct {
			Query   string `json:"query"`
			Start   int    `json:"start"`
			Return  int    `json:"return"`
			Results int    `json:"results"`
		} `json:"head"`
		Results []struct {
			URL       string `json:"url"`
			Title     string `json:"title"`
			Desc      string `json:"desc"`
			Timestamp int64  `json:"timestamp"`
			PDate     int64  `json:"pdate"`
		} `json:"results"`
	} `json:"response"`
}
