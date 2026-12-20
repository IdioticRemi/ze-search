// Package nominatim adapts an explicitly configured self-hosted Nominatim
// geocoder instance for unbounded and bounded ("Search this area") Maps
// searches. No public geocoder URL is defaulted or ever contacted silently.
//
// Documented upstream contract (GET /search):
//   - q: search query text
//   - format=jsonv2
//   - addressdetails=1
//   - extratags=1
//   - limit=20
//   - accept-language: set when a specific language is requested (not auto/all)
//   - viewbox=<west>,<south>,<east>,<north>&bounded=1 (only on bounded searches)
package nominatim

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

const (
	Type             = "nominatim"
	defaultTimeoutMs = 8000
	defaultMaxConc   = 4
	defaultLimit     = 20
)

func init() {
	provider.Register(api.ProviderType{
		Type:        Type,
		Name:        "Nominatim",
		Description: "Self-hosted OpenStreetMap geocoder for Maps and bounded area search (\"Search this area\").",
		Verticals:   []string{string(provider.VerticalMaps)},
		PrivacyNote: "Queries and map viewport coordinates (when using Search this area) go only to your configured Nominatim instance. No public geocoder is used by default.",
	}, func(cfg, _ json.RawMessage) (provider.Provider, error) {
		var c Config
		if err := json.Unmarshal(cfg, &c); err != nil {
			return nil, fmt.Errorf("nominatim config: %w", err)
		}
		return New(c)
	})
}

type Config struct {
	URL string `json:"url"`
	// TimeoutMs bounds a single upstream request. Default 8000.
	TimeoutMs int `json:"timeoutMs,omitempty"`
	// MaxConcurrent bounds in-flight upstream requests. Default 4.
	MaxConcurrent int `json:"maxConcurrent,omitempty"`
}

type Client struct {
	base *url.URL
	http *http.Client
	sem  chan struct{}
}

func New(c Config) (*Client, error) {
	raw := strings.TrimRight(strings.TrimSpace(c.URL), "/")
	if raw == "" {
		return nil, fmt.Errorf("nominatim: url is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("nominatim: invalid url")
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = defaultTimeoutMs
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConc
	}
	if c.TimeoutMs < 1000 || c.TimeoutMs > 30000 {
		return nil, fmt.Errorf("nominatim: timeout must be between 1000 and 30000 ms")
	}
	if c.MaxConcurrent > 16 {
		return nil, fmt.Errorf("nominatim: at most 16 concurrent requests")
	}
	return &Client{
		base: u,
		http: &http.Client{
			Timeout: time.Duration(c.TimeoutMs) * time.Millisecond,
			// Never follow redirects: a cross-origin 3xx would carry q and
			// viewbox in Referer or send them to an unconfigured host.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		sem: make(chan struct{}, c.MaxConcurrent),
	}, nil
}

func (c *Client) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalMaps}
}

func (c *Client) SupportsBoundedMaps() bool { return true }

func (c *Client) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	if q.Vertical != provider.VerticalMaps {
		return nil, fmt.Errorf("nominatim: %w: %q", provider.ErrUnsupportedVertical, q.Vertical)
	}
	return c.search(ctx, q, nil)
}

func (c *Client) SearchBoundedMaps(ctx context.Context, q provider.Query, bounds api.MapBounds) (*provider.Response, error) {
	if q.Vertical != provider.VerticalMaps {
		return nil, fmt.Errorf("nominatim: %w: %q", provider.ErrUnsupportedVertical, q.Vertical)
	}
	norm, err := provider.NormalizeBounds(bounds)
	if err != nil {
		return nil, err
	}
	return c.search(ctx, q, &norm)
}

func (c *Client) search(ctx context.Context, q provider.Query, bounds *api.MapBounds) (*provider.Response, error) {
	if q.Cursor != "" {
		return nil, fmt.Errorf("nominatim: pagination cursor is not supported")
	}
	v := url.Values{}
	v.Set("q", q.Text)
	v.Set("format", "jsonv2")
	v.Set("addressdetails", "1")
	v.Set("extratags", "1")
	v.Set("limit", strconv.Itoa(defaultLimit))
	if q.Language != "" && q.Language != "auto" && q.Language != "all" {
		v.Set("accept-language", q.Language)
	}
	if bounds != nil {
		v.Set("viewbox", provider.FormatBounds(*bounds))
		v.Set("bounded", "1")
	}

	var raw []rawPlace
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		// JSON `null` decodes cleanly into a nil slice; never report it as a
		// valid cacheable empty area.
		return nil, fmt.Errorf("%w: unexpected empty response", provider.ErrUnavailable)
	}
	results := make([]api.Result, 0, len(raw))
	for _, p := range raw {
		if r, ok := toResult(p); ok {
			results = append(results, r)
		}
	}
	return &provider.Response{
		Results:     results,
		Answers:     []api.Answer{},
		Suggestions: []string{},
		Corrections: []string{},
		Degraded:    []api.Degraded{},
	}, nil
}

// Test verifies reachability (GET /status?format=json) and a bounded JSONv2
// search request. Only runs on explicit user action.
func (c *Client) Test(ctx context.Context) (*api.ProviderTestResult, error) {
	start := time.Now()
	var st struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
	}
	if err := c.getJSON(ctx, "/status", url.Values{"format": {"json"}}, &st); err != nil {
		return &api.ProviderTestResult{OK: false, Message: "Could not reach Nominatim: " + err.Error()}, nil
	}
	if st.Status != 0 {
		msg := "Nominatim reported an unhealthy status."
		if strings.TrimSpace(st.Message) != "" {
			msg = "Nominatim status: " + strings.TrimSpace(st.Message)
		}
		return &api.ProviderTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), Message: msg}, nil
	}
	var raw []rawPlace
	v := url.Values{
		"q":       {"ze-search connection test"},
		"format":  {"jsonv2"},
		"limit":   {"1"},
		"viewbox": {"0,0,1,1"},
		"bounded": {"1"},
	}
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return &api.ProviderTestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   "Nominatim is reachable but the jsonv2 bounded search endpoint failed.",
			Details:   []string{err.Error()},
		}, nil
	}
	if raw == nil {
		return &api.ProviderTestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   "Nominatim returned an unexpected empty response.",
		}, nil
	}
	return &api.ProviderTestResult{
		OK:        true,
		LatencyMs: time.Since(start).Milliseconds(),
		Message:   "Connected — bounded area search (jsonv2) is ready",
		Details:   []string{"Supports Maps and Search this area"},
	}, nil
}

func (c *Client) getJSON(ctx context.Context, path string, v url.Values, dst any) error {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	if v != nil {
		u.RawQuery = v.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ze-search/0.1 (+self-hosted)")

	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: timeout", provider.ErrUnavailable)
		}
		// Never embed raw *url.Error or net error strings: they may contain
		// configured hostnames, queries, or viewport coordinates.
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return fmt.Errorf("%w: timeout", provider.ErrUnavailable)
		}
		return fmt.Errorf("%w: transport error", provider.ErrUnavailable)
	}
	defer res.Body.Close()

	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		retry, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return &provider.RateLimitedError{RetryAfter: time.Duration(max(retry, 30)) * time.Second}
	case res.StatusCode >= 500:
		return fmt.Errorf("%w: upstream status %d", provider.ErrUnavailable, res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("nominatim: upstream status %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(dst)
}

// ---- upstream JSONv2 mapping ----

type rawAddress struct {
	HouseNumber  string `json:"house_number"`
	Road         string `json:"road"`
	Locality     string `json:"locality"`
	City         string `json:"city"`
	Town         string `json:"town"`
	Village      string `json:"village"`
	Municipality string `json:"municipality"`
	Hamlet       string `json:"hamlet"`
	Postcode     string `json:"postcode"`
	Country      string `json:"country"`
	CountryCode  string `json:"country_code"`
}

func (a rawAddress) locality() string {
	for _, s := range []string{a.Locality, a.City, a.Town, a.Village, a.Municipality, a.Hamlet} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

type rawPlace struct {
	OSMType     string            `json:"osm_type"`
	OSMID       int64             `json:"osm_id"`
	Lat         json.RawMessage   `json:"lat"`
	Lon         json.RawMessage   `json:"lon"`
	Category    string            `json:"category"`
	Type        string            `json:"type"`
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Address     rawAddress        `json:"address"`
	ExtraTags   map[string]string `json:"extratags"`
}

func coordinate(raw json.RawMessage, limit float64) (float64, bool) {
	s := string(raw)
	if len(raw) > 0 && raw[0] == '"' {
		if json.Unmarshal(raw, &s) != nil {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= limit
}

func joinParts(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func addressLine(a rawAddress) string {
	number := strings.TrimSpace(strings.Split(a.HouseNumber, ";")[0])
	locality := a.locality()
	numberFirst := false
	switch strings.ToLower(a.CountryCode) {
	case "us", "ca", "gb", "ie", "au", "nz", "fr":
		numberFirst = true
	}
	street, town := joinParts(" ", a.Road, number), joinParts(" ", a.Postcode, locality)
	if numberFirst {
		street, town = joinParts(" ", number, a.Road), joinParts(" ", locality, a.Postcode)
	}
	return joinParts(", ", street, town, a.Country)
}

func isWebURL(s string) bool {
	if s == "" || len(s) > 2048 {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http"
}

func validPhone(s string) bool {
	digits := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			digits++
			continue
		}
		if !strings.ContainsRune(" +-()", c) {
			return false
		}
	}
	return digits >= 6 && digits <= 20
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func toResult(p rawPlace) (api.Result, bool) {
	lat, latOK := coordinate(p.Lat, 90)
	lon, lonOK := coordinate(p.Lon, 180)
	title := strings.TrimSpace(p.Name)
	if title == "" {
		head, _, _ := strings.Cut(p.DisplayName, ",")
		title = strings.TrimSpace(head)
	}
	if !latOK || !lonOK || title == "" {
		return api.Result{}, false
	}

	identity := fmt.Sprintf("%.5f/%.5f/%s", lat, lon, title)
	objectURL := fmt.Sprintf("https://www.openstreetmap.org/?mlat=%f&mlon=%f", lat, lon)
	if p.OSMID > 0 && (p.OSMType == "node" || p.OSMType == "way" || p.OSMType == "relation") {
		identity = fmt.Sprintf("%s/%d", p.OSMType, p.OSMID)
		objectURL = "https://openstreetmap.org/" + identity
	}

	addr := addressLine(p.Address)
	if addr == "" && p.DisplayName != "" && !strings.EqualFold(strings.TrimSpace(p.DisplayName), title) {
		addr = strings.TrimSpace(p.DisplayName)
	}
	if strings.EqualFold(strings.TrimFunc(addr, unicode.IsSpace), title) {
		addr = ""
	}

	info := &api.PlaceInfo{
		Lat:         lat,
		Lon:         lon,
		Category:    strings.TrimSpace(p.Type),
		Address:     addr,
		Country:     strings.TrimSpace(p.Address.Country),
		CountryCode: strings.ToLower(strings.TrimSpace(p.Address.CountryCode)),
		Locality:    p.Address.locality(),
		IsAddress:   p.Address.Road != "" && (strings.TrimSpace(p.Name) == "" || strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(p.Address.Road))),
	}
	if p.ExtraTags != nil {
		info.OpeningHours = strings.TrimSpace(p.ExtraTags["opening_hours"])
		if site := firstNonEmpty(p.ExtraTags["website"], p.ExtraTags["contact:website"]); isWebURL(site) {
			info.Website = site
		}
		if phone := firstNonEmpty(p.ExtraTags["phone"], p.ExtraTags["contact:phone"]); validPhone(phone) {
			info.Phone = phone
		}
	}

	sum := sha256.Sum256([]byte(identity))
	return api.Result{
		ID:         "p" + hex.EncodeToString(sum[:8]),
		Kind:       api.ResultKindPlace,
		Title:      title,
		URL:        objectURL,
		Host:       "openstreetmap.org",
		DisplayURL: objectURL,
		Sources:    []api.Source{{Provider: Type, Engines: []string{Type}}},
		Place:      info,
	}, true
}
