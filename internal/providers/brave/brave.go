// Package brave adapts the Brave Search Web API to the provider contract.
// Per Brave's Terms of Use (updated 1 Sep 2026), results opt out of server-side
// caching and AI grounding via provider.Policy.
package brave

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const (
	Type             = "brave"
	defaultBaseURL   = "https://api.search.brave.com"
	defaultTimeoutMs = 6000
	maxTimeoutMs     = 7000
	defaultMaxConc   = 2
	maxConcCap       = 8
	pageSize         = 20
	maxOffset        = 9
	defaultRetryWait = 30 * time.Second
)

func init() {
	provider.Register(api.ProviderType{
		Type:        Type,
		Name:        "Brave Search",
		Description: "Independent web index via the Brave Search API.",
		Verticals:   []string{string(provider.VerticalWeb)},
		PricingNote: "$5 per 1,000 requests, with $5/month free credit (about 1,000 searches). Card required. Free credit requires attribution.",
		PrivacyNote: "Query logs kept 90 days; zero retention is Enterprise only. Results are not cached or sent to AI answers to comply with Brave's terms.",
		KeyURL:      "https://api-dashboard.search.brave.com/",
	}, func(cfg, sec json.RawMessage) (provider.Provider, error) {
		var c Config
		if len(cfg) > 0 {
			if err := json.Unmarshal(cfg, &c); err != nil {
				return nil, fmt.Errorf("brave config: %w", err)
			}
		}
		var s Secrets
		if len(sec) > 0 {
			if err := json.Unmarshal(sec, &s); err != nil {
				return nil, fmt.Errorf("brave secrets: %w", err)
			}
		}
		return New(c, s)
	})
}

type Config struct {
	// TimeoutMs bounds a single upstream request (1000-7000). Default 6000.
	TimeoutMs int `json:"timeoutMs,omitempty"`
	// MaxConcurrent bounds in-flight upstream requests (1-8). Default 2.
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
	return newWithBaseURL(defaultBaseURL, c, s)
}

func newWithBaseURL(baseURL string, c Config, s Secrets) (*Client, error) {
	key := strings.TrimSpace(s.APIKey)
	if key == "" {
		return nil, errors.New("brave: API key is required")
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = defaultTimeoutMs
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConc
	}
	if c.TimeoutMs < 1000 || c.TimeoutMs > maxTimeoutMs {
		return nil, fmt.Errorf("brave: timeout must be between 1000 and %d ms", maxTimeoutMs)
	}
	if c.MaxConcurrent > maxConcCap {
		return nil, fmt.Errorf("brave: at most %d concurrent requests", maxConcCap)
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("brave: invalid base url")
	}
	return &Client{
		base:   u,
		apiKey: key,
		http: &http.Client{
			Timeout: time.Duration(c.TimeoutMs) * time.Millisecond,
			// Never follow redirects: Go forwards X-Subscription-Token to redirect targets.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		sem: make(chan struct{}, c.MaxConcurrent),
		now: time.Now,
	}, nil
}

func (c *Client) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb}
}

// Cacheable returns false: Brave's Terms of Use prohibit caching Search Results
// beyond transient per-request operation.
func (c *Client) Cacheable() bool { return false }

// AllowAI returns false: Brave's Terms of Use restrict using Search Results to
// feed or improve AI services without explicit rights.
func (c *Client) AllowAI() bool { return false }

func (c *Client) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	if q.Vertical != "" && q.Vertical != provider.VerticalWeb {
		return nil, fmt.Errorf("brave: %w: %q", provider.ErrUnsupportedVertical, q.Vertical)
	}
	offset := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 0 || n > maxOffset {
			return nil, fmt.Errorf("brave: invalid cursor %q", q.Cursor)
		}
		offset = n
	}

	v := url.Values{}
	v.Set("q", q.Text)
	v.Set("count", strconv.Itoa(pageSize))
	if offset > 0 {
		v.Set("offset", strconv.Itoa(offset))
	}
	v.Set("safesearch", mapSafeSearch(q.SafeSearch))
	if lang := mapSearchLang(q.Language); lang != "" {
		v.Set("search_lang", lang)
	}
	if f := mapFreshness(q.TimeRange); f != "" {
		v.Set("freshness", f)
	}

	var raw rawResponse
	if err := c.getJSON(ctx, "/res/v1/web/search", v, &raw); err != nil {
		return nil, err
	}
	return c.toResponse(&raw, offset), nil
}

// Test verifies the Brave Search subscription token with one single-result request.
func (c *Client) Test(ctx context.Context) (*api.ProviderTestResult, error) {
	started := c.now()
	v := url.Values{"q": {"brave"}, "count": {"1"}}
	var raw rawResponse
	if err := c.getJSON(ctx, "/res/v1/web/search", v, &raw); err != nil {
		return &api.ProviderTestResult{
			OK:        false,
			LatencyMs: c.now().Sub(started).Milliseconds(),
			Message:   testErrorMessage(err),
		}, nil
	}
	return &api.ProviderTestResult{
		OK:        true,
		LatencyMs: c.now().Sub(started).Milliseconds(),
		Message:   fmt.Sprintf("Connected — Brave returned %d test result(s)", len(raw.Web.Results)),
	}, nil
}

func testErrorMessage(err error) string {
	var rl *provider.RateLimitedError
	switch {
	case errors.Is(err, provider.ErrAuth):
		return "API key rejected by Brave Search."
	case errors.As(err, &rl):
		return "Brave Search rate limit or quota reached."
	case errors.Is(err, provider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return "Could not reach Brave Search."
	default:
		return "Brave Search test failed."
	}
}

func (c *Client) getJSON(ctx context.Context, path string, v url.Values, dst *rawResponse) error {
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
		return fmt.Errorf("brave: %w: invalid request", provider.ErrUnavailable)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", c.apiKey)
	req.Header.Set("User-Agent", "ze-search/0.1 (+self-hosted)")

	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("brave: %w: timeout", provider.ErrUnavailable)
		}
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return fmt.Errorf("brave: %w: timeout", provider.ErrUnavailable)
		}
		return fmt.Errorf("brave: %w: transport error", provider.ErrUnavailable)
	}
	defer res.Body.Close()

	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("brave: %w", provider.ErrAuth)
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusPaymentRequired:
		return &provider.RateLimitedError{RetryAfter: parseRateLimitWait(res.Header, c.now(), defaultRetryWait)}
	case res.StatusCode >= 500:
		return fmt.Errorf("brave: %w: upstream status %d", provider.ErrUnavailable, res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("brave: upstream status %d", res.StatusCode)
	}

	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(dst); err != nil {
		return fmt.Errorf("brave: %w: invalid response", provider.ErrUnavailable)
	}
	return nil
}

func (c *Client) toResponse(raw *rawResponse, offset int) *provider.Response {
	out := &provider.Response{
		Results:     make([]api.Result, 0, len(raw.Web.Results)),
		Answers:     []api.Answer{},
		Suggestions: []string{},
		Corrections: []string{},
		Degraded:    []api.Degraded{},
	}
	now := c.now()
	for _, item := range raw.Web.Results {
		n, err := urlnorm.Parse(item.URL)
		if err != nil {
			continue
		}
		title := cleanSnippet(item.Title)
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
			Snippet:    cleanSnippet(item.Description),
			Sources:    []api.Source{{Provider: Type}},
		}
		if t, ok := parsePageAge(item.PageAge, now); ok {
			r.Published = &t
		}
		out.Results = append(out.Results, r)
	}
	if raw.Query.MoreResultsAvailable && len(out.Results) > 0 && offset < maxOffset {
		out.Next = strconv.Itoa(offset + 1)
	}
	if offset > 0 {
		out.Prev = strconv.Itoa(offset - 1)
	}
	return out
}

func mapSafeSearch(level int) string {
	switch level {
	case 1:
		return "moderate"
	case 2:
		return "strict"
	default:
		return "off"
	}
}

func mapFreshness(tr api.TimeRange) string {
	switch tr {
	case api.TimeRangeDay:
		return "pd"
	case api.TimeRangeWeek:
		return "pw"
	case api.TimeRangeMonth:
		return "pm"
	case api.TimeRangeYear:
		return "py"
	default:
		return ""
	}
}

// Brave Search API official search_lang enum (api-dashboard.search.brave.com).
var braveSearchLangs = map[string]bool{
	"ar": true, "eu": true, "bn": true, "bg": true, "ca": true,
	"zh-hans": true, "zh-hant": true, "hr": true, "cs": true, "da": true,
	"nl": true, "en": true, "en-gb": true, "et": true, "fi": true,
	"fr": true, "gl": true, "de": true, "el": true, "gu": true,
	"he": true, "hi": true, "hu": true, "is": true, "it": true,
	"ja": true, "jp": true, "kn": true, "ko": true, "lv": true,
	"lt": true, "ms": true, "ml": true, "mr": true, "nb": true,
	"pl": true, "pt-br": true, "pt-pt": true, "pa": true, "ro": true,
	"ru": true, "sr": true, "sk": true, "sl": true, "es": true,
	"sv": true, "ta": true, "te": true, "th": true, "tr": true,
	"uk": true, "vi": true,
}

func mapSearchLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(lang, "_", "-")))
	if lang == "" || lang == "auto" || lang == "all" {
		return ""
	}
	if braveSearchLangs[lang] {
		return lang
	}
	switch lang {
	case "pt":
		return "pt-pt"
	case "no":
		return "nb"
	case "zh", "zh-cn", "zh-sg":
		return "zh-hans"
	case "zh-tw", "zh-hk", "zh-mo":
		return "zh-hant"
	}
	if strings.HasPrefix(lang, "zh-hant-") {
		return "zh-hant"
	}
	if i := strings.IndexByte(lang, '-'); i > 0 {
		primary := lang[:i]
		if primary == "pt" {
			return "pt-pt"
		}
		if primary == "zh" {
			return "zh-hans"
		}
		if primary == "no" {
			return "nb"
		}
		if braveSearchLangs[primary] {
			return primary
		}
	}
	return ""
}

func parseRateLimitWait(h http.Header, now time.Time, fallback time.Duration) time.Duration {
	if raw := strings.TrimSpace(h.Get("Retry-After")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
		if t, err := http.ParseTime(raw); err == nil {
			if d := t.Sub(now); d > 0 {
				return d
			}
		}
	}
	// Brave returns comma-separated window values, e.g. X-RateLimit-Remaining: "0, 950"
	// and X-RateLimit-Reset: "0, 2592000". Prefer the reset for a depleted window
	// (clamping 0s sub-second resets to 1s so we never fall through to the monthly window).
	resets := splitCSV(h.Get("X-RateLimit-Reset"))
	remaining := splitCSV(h.Get("X-RateLimit-Remaining"))
	var matched time.Duration
	for i, r := range resets {
		if i >= len(remaining) || remaining[i] != "0" {
			continue
		}
		secs, err := strconv.Atoi(r)
		if err != nil || secs < 0 {
			continue
		}
		if secs == 0 {
			secs = 1
		}
		if d := time.Duration(secs) * time.Second; d > matched {
			matched = d
		}
	}
	if matched > 0 {
		return matched
	}
	if len(remaining) == 0 {
		for _, r := range resets {
			if secs, err := strconv.Atoi(r); err == nil && secs > 0 {
				return time.Duration(secs) * time.Second
			}
		}
	}
	return fallback
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

func cleanSnippet(s string) string {
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(s)
}

func parsePageAge(s string, now time.Time) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			if t.Year() < 1995 || t.After(now.Add(24*time.Hour)) {
				return time.Time{}, false
			}
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

type rawResponse struct {
	Query struct {
		Original             string `json:"original"`
		MoreResultsAvailable bool   `json:"more_results_available"`
	} `json:"query"`
	Web struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
			PageAge     string `json:"page_age"`
		} `json:"results"`
	} `json:"web"`
}
