// Package brave adapts the Brave Search web, news, videos and images APIs to
// the provider contract. Per Brave's Terms of Use (updated 1 Sep 2026), results
// opt out of server-side caching and AI grounding via provider.Policy.
package brave

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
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
	// Brave's image search has no pagination; one larger page fills the grid.
	imagePageSize    = 100
	defaultRetryWait = 30 * time.Second
)

// endpoints lists the verticals Brave can serve, in provider.KnownVerticals order.
var endpoints = []struct {
	vertical provider.Vertical
	path     string
}{
	{provider.VerticalWeb, "/res/v1/web/search"},
	{provider.VerticalImages, "/res/v1/images/search"},
	{provider.VerticalNews, "/res/v1/news/search"},
	{provider.VerticalVideos, "/res/v1/videos/search"},
}

func endpointPath(v provider.Vertical) string {
	for _, e := range endpoints {
		if e.vertical == v {
			return e.path
		}
	}
	return ""
}

func init() {
	verticals := make([]string, len(endpoints))
	for i, e := range endpoints {
		verticals[i] = string(e.vertical)
	}
	provider.Register(api.ProviderType{
		Type:        Type,
		Name:        "Brave Search",
		Description: "Independent search index via the Brave Search API.",
		Verticals:   verticals,
		Metered:     true,
		PricingNote: "$5 per 1,000 requests, with $5/month free credit (about 1,000 searches). Each tab you enable bills its own searches. Card required. Free credit requires attribution.",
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
	// Verticals are the tabs this instance serves; each bills its own requests.
	// Absent means web only, so instances created before tabs existed never
	// start billing for other tabs after an upgrade.
	Verticals []string `json:"verticals,omitempty"`
}

type Secrets struct {
	APIKey string `json:"apiKey"`
}

type Client struct {
	base      *url.URL
	apiKey    string
	http      *http.Client
	sem       chan struct{}
	now       func() time.Time
	verticals []provider.Vertical
}

func parseVerticals(in []string) ([]provider.Vertical, error) {
	if in == nil {
		return []provider.Vertical{provider.VerticalWeb}, nil
	}
	for _, v := range in {
		if endpointPath(provider.Vertical(v)) == "" {
			return nil, fmt.Errorf("brave: unsupported tab %q", v)
		}
	}
	var out []provider.Vertical
	for _, e := range endpoints {
		if slices.Contains(in, string(e.vertical)) {
			out = append(out, e.vertical)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("brave: choose at least one tab")
	}
	return out, nil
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
	verticals, err := parseVerticals(c.Verticals)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("brave: invalid base url")
	}
	return &Client{
		base:      u,
		verticals: verticals,
		apiKey:    key,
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
	return slices.Clone(c.verticals)
}

// Cacheable returns false: Brave's Terms of Use prohibit caching Search Results
// beyond transient per-request operation.
func (c *Client) Cacheable() bool { return false }

// AllowAI returns false: Brave's Terms of Use restrict using Search Results to
// feed or improve AI services without explicit rights.
func (c *Client) AllowAI() bool { return false }

func (c *Client) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	vert := q.Vertical
	if vert == "" {
		vert = provider.VerticalWeb
	}
	if !slices.Contains(c.verticals, vert) {
		return nil, fmt.Errorf("brave: %w: %q", provider.ErrUnsupportedVertical, q.Vertical)
	}
	images := vert == provider.VerticalImages
	offset := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 0 || n > maxOffset || images {
			return nil, fmt.Errorf("brave: invalid cursor %q", q.Cursor)
		}
		offset = n
	}

	v := url.Values{}
	v.Set("q", q.Text)
	if lang := mapSearchLang(q.Language); lang != "" {
		v.Set("search_lang", lang)
	}
	if images {
		// Image search has no offset or freshness and only off/strict filtering.
		v.Set("count", strconv.Itoa(imagePageSize))
		v.Set("safesearch", mapImageSafeSearch(q.SafeSearch))
	} else {
		v.Set("count", strconv.Itoa(pageSize))
		if offset > 0 {
			v.Set("offset", strconv.Itoa(offset))
		}
		v.Set("safesearch", mapSafeSearch(q.SafeSearch))
		if f := mapFreshness(q.TimeRange); f != "" {
			v.Set("freshness", f)
		}
	}

	var raw rawResponse
	if err := c.getJSON(ctx, endpointPath(vert), v, &raw); err != nil {
		return nil, err
	}
	return c.toResponse(vert, &raw, offset), nil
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

func (c *Client) toResponse(vert provider.Vertical, raw *rawResponse, offset int) *provider.Response {
	items := raw.Results
	if vert == provider.VerticalWeb {
		items = raw.Web.Results
	}
	out := &provider.Response{
		Results:     make([]api.Result, 0, len(items)),
		Answers:     []api.Answer{},
		Suggestions: []string{},
		Corrections: []string{},
		Degraded:    []api.Degraded{},
	}
	now := c.now()
	for _, item := range items {
		if vert == provider.VerticalImages {
			if r, ok := imageResult(item); ok {
				out.Results = append(out.Results, r)
			}
			continue
		}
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
		switch vert {
		case provider.VerticalNews:
			r.Publisher = cleanSnippet(item.Profile.Name)
		case provider.VerticalVideos:
			author := cleanSnippet(item.Video.Creator)
			if author == "" {
				author = cleanSnippet(item.Video.Author.Name)
			}
			r.Kind = api.ResultKindVideo
			r.Video = &api.VideoInfo{
				Thumbnail:   httpsURL(item.Thumbnail.Src),
				DurationSec: parseDuration(item.Video.Duration),
				Author:      author,
				Views:       parseCount(item.Video.Views),
			}
		}
		out.Results = append(out.Results, r)
	}
	if vert == provider.VerticalImages {
		return out
	}
	// News and videos don't report more_results_available; a full page is the
	// only hint that another exists.
	more := raw.Query.MoreResultsAvailable
	if vert != provider.VerticalWeb {
		more = len(items) >= pageSize
	}
	if more && len(out.Results) > 0 && offset < maxOffset {
		out.Next = strconv.Itoa(offset + 1)
	}
	if offset > 0 {
		out.Prev = strconv.Itoa(offset - 1)
	}
	return out
}

// imageResult maps an image hit. The grid needs an https thumbnail (the image
// proxy only fetches https); an http original is only offered as a link.
func imageResult(item rawItem) (api.Result, bool) {
	page, err := urlnorm.Parse(item.URL)
	if err != nil {
		return api.Result{}, false
	}
	thumb := httpsURL(item.Thumbnail.Src)
	if thumb == "" {
		return api.Result{}, false
	}
	original := strings.TrimSpace(item.Properties.URL)
	if u, err := url.Parse(original); err != nil || len(original) > 2048 || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		original = ""
	}
	// OriginalURL stays empty without a real original: the thumbnail is a
	// Brave-hosted asset, not a destination to open or bookmark.
	info := &api.ImageInfo{Thumbnail: thumb, Src: httpsURL(original), OriginalURL: original}
	identity := original
	if identity == "" {
		identity = thumb
	}
	if item.Properties.Width > 0 && item.Properties.Height > 0 {
		info.Width, info.Height = item.Properties.Width, item.Properties.Height
	}
	title := cleanSnippet(item.Title)
	if title == "" {
		title = page.Host
	}
	// Identity is the exact image URL, as for SearXNG: several images often
	// share one page.
	sum := sha256.Sum256([]byte(identity))
	return api.Result{
		ID:         "i" + hex.EncodeToString(sum[:8]),
		Kind:       api.ResultKindImage,
		Title:      title,
		URL:        page.URL,
		Host:       page.Host,
		DisplayURL: page.Display,
		Sources:    []api.Source{{Provider: Type}},
		Image:      info,
	}, true
}

// httpsURL returns s if it is an absolute https URL without credentials.
func httpsURL(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 2048 {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return s
}

func scalarText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(string(raw))
}

func parseCount(raw json.RawMessage) int64 {
	n, err := strconv.ParseInt(scalarText(raw), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// parseDuration reads integer seconds, "m:ss" or "h:mm:ss". Malformed values
// stay unknown rather than failing the page.
func parseDuration(raw json.RawMessage) int {
	s := scalarText(raw)
	if s == "" || s == "null" {
		return 0
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0
	}
	var seconds int64
	for i, p := range parts {
		n, err := strconv.ParseInt(p, 10, 32)
		if err != nil || n < 0 || (i > 0 && n >= 60) || strings.HasPrefix(p, "+") {
			return 0
		}
		seconds = seconds*60 + n
		if seconds > 1<<31-1 {
			return 0
		}
	}
	return int(seconds)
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

// mapImageSafeSearch maps moderate to strict: image search only has off/strict.
func mapImageSafeSearch(level int) string {
	if level <= 0 {
		return "off"
	}
	return "strict"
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
	// Web search nests results under "web"; news, videos and images don't.
	Web struct {
		Results []rawItem `json:"results"`
	} `json:"web"`
	Results []rawItem `json:"results"`
}

type rawItem struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
	PageAge     string `json:"page_age"`
	Profile     struct {
		Name string `json:"name"`
	} `json:"profile"`
	Thumbnail struct {
		Src string `json:"src"`
	} `json:"thumbnail"`
	Properties struct {
		URL    string `json:"url"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	} `json:"properties"`
	Video struct {
		Duration json.RawMessage `json:"duration"`
		Views    json.RawMessage `json:"views"`
		Creator  string          `json:"creator"`
		Author   struct {
			Name string `json:"name"`
		} `json:"author"`
	} `json:"video"`
}
