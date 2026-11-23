// Package searxng adapts a SearXNG instance's JSON API to the provider
// contract. It is deliberately gentle with the upstream: bounded concurrency,
// a hard timeout, and no automatic retries.
package searxng

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

const Type = "searxng"

func init() {
	provider.Register(api.ProviderType{
		Type:        Type,
		Name:        "SearXNG",
		Description: "Privacy-respecting metasearch engine. Requires the json output format to be enabled.",
		Verticals:   []string{string(provider.VerticalWeb), string(provider.VerticalImages), string(provider.VerticalMaps), string(provider.VerticalNews), string(provider.VerticalVideos)},
	}, func(cfg, _ json.RawMessage) (provider.Provider, error) {
		var c Config
		if err := json.Unmarshal(cfg, &c); err != nil {
			return nil, fmt.Errorf("searxng config: %w", err)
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
	u, err := url.Parse(strings.TrimRight(c.URL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("searxng: invalid url")
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = 8000
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = 4
	}
	if c.TimeoutMs < 1000 || c.TimeoutMs > 30000 {
		return nil, fmt.Errorf("searxng: timeout must be between 1000 and 30000 ms")
	}
	if c.MaxConcurrent > 16 {
		return nil, fmt.Errorf("searxng: at most 16 concurrent requests")
	}
	return &Client{
		base: u,
		http: &http.Client{Timeout: time.Duration(c.TimeoutMs) * time.Millisecond},
		sem:  make(chan struct{}, c.MaxConcurrent),
	}, nil
}

func (c *Client) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb, provider.VerticalImages, provider.VerticalMaps, provider.VerticalNews, provider.VerticalVideos}
}

// categories maps our verticals to SearXNG categories.
var categories = map[provider.Vertical]string{
	"":                      "general",
	provider.VerticalWeb:    "general",
	provider.VerticalImages: "images",
	provider.VerticalMaps:   "map",
	provider.VerticalNews:   "news",
	provider.VerticalVideos: "videos",
}

func (c *Client) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	category, ok := categories[q.Vertical]
	if !ok {
		return nil, fmt.Errorf("searxng: %w: %q", provider.ErrUnsupportedVertical, q.Vertical)
	}
	page := 1
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 1 || n > 50 {
			return nil, fmt.Errorf("searxng: invalid cursor %q", q.Cursor)
		}
		page = n
	}

	v := url.Values{}
	v.Set("q", q.Text)
	v.Set("format", "json")
	v.Set("categories", category)
	v.Set("pageno", strconv.Itoa(page))
	v.Set("safesearch", strconv.Itoa(q.SafeSearch))
	if q.Language != "" && q.Language != "auto" {
		v.Set("language", q.Language)
	}
	if q.Vertical != provider.VerticalMaps && q.TimeRange != api.TimeRangeAny {
		v.Set("time_range", string(q.TimeRange))
	}

	var raw rawResponse
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return nil, err
	}

	resp := raw.toResponse(q.Vertical)
	if q.Vertical != provider.VerticalMaps && len(resp.Results) > 0 && page < 50 {
		resp.Next = strconv.Itoa(page + 1)
	}
	if q.Vertical != provider.VerticalMaps && page > 1 {
		resp.Prev = strconv.Itoa(page - 1)
	}
	return resp, nil
}

// Test checks reachability (GET /config) and that the JSON search API is
// enabled with a single search request. Only runs on explicit user action.
func (c *Client) Test(ctx context.Context) (*api.ProviderTestResult, error) {
	start := time.Now()
	var cfg struct {
		Version string `json:"version"`
		Engines []struct {
			Enabled bool `json:"enabled"`
		} `json:"engines"`
		Autocomplete string `json:"autocomplete"`
	}
	if err := c.getJSON(ctx, "/config", nil, &cfg); err != nil {
		return &api.ProviderTestResult{OK: false, Message: "Could not reach SearXNG: " + err.Error()}, nil
	}
	enabled := 0
	for _, e := range cfg.Engines {
		if e.Enabled {
			enabled++
		}
	}
	var raw rawResponse
	v := url.Values{"q": {"ze-search connection test"}, "format": {"json"}, "categories": {"general"}}
	if err := c.getJSON(ctx, "/search", v, &raw); err != nil {
		return &api.ProviderTestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   "SearXNG is reachable but the JSON API failed. Add `json` to search.formats in settings.yml.",
			Details:   []string{err.Error()},
		}, nil
	}
	details := []string{
		fmt.Sprintf("Version %s", cfg.Version),
		fmt.Sprintf("%d engines enabled", enabled),
	}
	if cfg.Autocomplete != "" {
		details = append(details, "Autocomplete: "+cfg.Autocomplete)
	} else {
		details = append(details, "Autocomplete disabled (no search suggestions)")
	}
	if n := len(raw.UnresponsiveEngines); n > 0 {
		details = append(details, fmt.Sprintf("%d engine(s) currently unresponsive", n))
	}
	return &api.ProviderTestResult{
		OK:        true,
		LatencyMs: time.Since(start).Milliseconds(),
		Message:   fmt.Sprintf("Connected — %d results for a test query", len(raw.Results)),
		Details:   details,
	}, nil
}

func (c *Client) Suggest(ctx context.Context, text string) ([]string, error) {
	var raw json.RawMessage
	if err := c.getJSON(ctx, "/autocompleter", url.Values{"q": {text}}, &raw); err != nil {
		return nil, err
	}
	// OpenSearch format: ["query", ["s1", "s2", ...], ...]
	var os []json.RawMessage
	if err := json.Unmarshal(raw, &os); err == nil && len(os) >= 2 {
		var list []string
		if json.Unmarshal(os[1], &list) == nil {
			return list, nil
		}
	}
	// Some autocompleter backends return a plain list.
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("searxng: unexpected autocompleter response")
	}
	return list, nil
}

func (c *Client) getJSON(ctx context.Context, path string, v url.Values, dst any) error {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	u := *c.base
	u.Path += path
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
		// Never return raw *url.Error: its string embeds the upstream URL,
		// search query, lens domains and coordinates.
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			if ue.Timeout() {
				return fmt.Errorf("%w: timeout", provider.ErrUnavailable)
			}
			return fmt.Errorf("%w: %s failed: %v", provider.ErrUnavailable, ue.Op, ue.Err)
		}
		return fmt.Errorf("%w: request failed", provider.ErrUnavailable)
	}
	defer res.Body.Close()

	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		retry, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return &provider.RateLimitedError{RetryAfter: time.Duration(max(retry, 30)) * time.Second}
	case res.StatusCode >= 500:
		return fmt.Errorf("%w: upstream status %d", provider.ErrUnavailable, res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("searxng: upstream status %d (is the json format enabled?)", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(dst)
}

// ---- upstream JSON mapping ----

type rawResult struct {
	Latitude  json.RawMessage `json:"latitude"`
	Longitude json.RawMessage `json:"longitude"`
	MapType   string          `json:"type"`
	Address   mapAddress      `json:"address"`
	OSM       struct {
		Type string `json:"type"`
		ID   int64  `json:"id"`
	} `json:"osm"`
	Data []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"data"`
	Links []struct {
		URL      string `json:"url"`
		URLLabel string `json:"url_label"`
		Label    string `json:"label"`
	} `json:"links"`

	Thumbnail     string          `json:"thumbnail"`
	Length        json.RawMessage `json:"length"`
	Author        string          `json:"author"`
	Views         json.RawMessage `json:"views"`
	Metadata      string          `json:"metadata"`
	URL           string          `json:"url"`
	Title         string          `json:"title"`
	Content       string          `json:"content"`
	Engines       []string        `json:"engines"`
	PublishedDate *string         `json:"publishedDate"`
	// Image results (category "images").
	ImgSrc       string `json:"img_src"`
	ThumbnailSrc string `json:"thumbnail_src"`
	Resolution   string `json:"resolution"`
	ImgFormat    string `json:"img_format"`
}

type rawResponse struct {
	Results   []rawResult       `json:"results"`
	Answers   []json.RawMessage `json:"answers"`
	Infoboxes []struct {
		Infobox string `json:"infobox"`
		Content string `json:"content"`
		ID      string `json:"id"`
		URLs    []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"urls"`
	} `json:"infoboxes"`
	Suggestions         []string   `json:"suggestions"`
	Corrections         []string   `json:"corrections"`
	UnresponsiveEngines [][]string `json:"unresponsive_engines"`
}

func (r *rawResponse) toResponse(v provider.Vertical) *provider.Response {
	out := &provider.Response{
		Results:     make([]api.Result, 0, len(r.Results)),
		Answers:     []api.Answer{},
		Suggestions: nonNil(r.Suggestions),
		Corrections: nonNil(r.Corrections),
		Degraded:    []api.Degraded{},
	}
	for _, x := range r.Results {
		if v == provider.VerticalMaps {
			if res, ok := placeResult(x); ok {
				out.Results = append(out.Results, res)
			}
			continue
		}
		if v == provider.VerticalImages {
			if res, ok := imageResult(x); ok {
				out.Results = append(out.Results, res)
			}
			continue
		}
		n, err := urlnorm.Parse(x.URL)
		if err != nil || x.Title == "" {
			continue
		}
		res := api.Result{
			ID:         n.ID,
			Kind:       api.ResultKindWeb,
			Title:      cleanText(x.Title),
			URL:        n.URL,
			Host:       n.Host,
			DisplayURL: n.Display,
			Snippet:    cleanText(x.Content),
			Sources:    []api.Source{{Provider: Type, Engines: x.Engines}},
		}
		if x.PublishedDate != nil {
			if t, ok := parseDate(*x.PublishedDate); ok {
				res.Published = &t
			}
		}
		if v == provider.VerticalVideos {
			res.Kind = api.ResultKindVideo
			thumb := strings.TrimSpace(x.Thumbnail)
			if !isWebURL(thumb, true) {
				thumb = ""
			}
			res.Video = &api.VideoInfo{Thumbnail: thumb, DurationSec: parseDuration(x.Length), Author: cleanText(x.Author), Views: parseCount(x.Views)}
		}
		if v == provider.VerticalNews {
			date, publisher := parseNewsMetadata(x.Metadata)
			res.Publisher = publisher
			if x.PublishedDate == nil {
				res.Published = date
			}
		}
		out.Results = append(out.Results, res)
	}
	for _, a := range r.Answers {
		var s string
		if json.Unmarshal(a, &s) == nil && s != "" {
			out.Answers = append(out.Answers, api.Answer{Text: s})
			continue
		}
		var o struct {
			Answer string `json:"answer"`
			URL    string `json:"url"`
		}
		if json.Unmarshal(a, &o) == nil && o.Answer != "" {
			out.Answers = append(out.Answers, api.Answer{Text: o.Answer, URL: o.URL})
		}
	}
	if len(r.Infoboxes) > 0 {
		ib := r.Infoboxes[0]
		box := &api.Infobox{Title: ib.Infobox, Content: ib.Content, URL: ib.ID}
		for _, l := range ib.URLs {
			box.Links = append(box.Links, api.Link{Title: l.Title, URL: l.URL})
		}
		out.Infobox = box
	}
	for _, e := range r.UnresponsiveEngines {
		if len(e) == 0 {
			continue
		}
		d := api.Degraded{Provider: Type, Engine: e[0]}
		if len(e) > 1 {
			d.Reason = e[1]
		}
		out.Degraded = append(out.Degraded, d)
	}
	return out
}

func parseDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			if t.Year() < 1995 || t.After(time.Now().Add(24*time.Hour)) {
				return time.Time{}, false
			}
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// imageResult maps an image result. The grid needs an https thumbnail (the
// proxy only fetches https); the original may be http, in which case it is
// only offered as a link.
func imageResult(x rawResult) (api.Result, bool) {
	page, err := urlnorm.Parse(x.URL)
	if err != nil {
		return api.Result{}, false
	}
	img := strings.TrimSpace(x.ImgSrc)
	if !isWebURL(img, false) {
		img = ""
	}
	thumb := strings.TrimSpace(x.ThumbnailSrc)
	if !isWebURL(thumb, true) {
		thumb = ""
	}
	if thumb == "" && isWebURL(img, true) {
		thumb = img
	}
	if thumb == "" {
		return api.Result{}, false
	}
	original := img
	if original == "" {
		original = thumb
	}
	info := &api.ImageInfo{Thumbnail: thumb, OriginalURL: original, Format: imageFormat(x.ImgFormat)}
	if isWebURL(img, true) {
		info.Src = img
	}
	info.Width, info.Height = parseResolution(x.Resolution)

	title := cleanText(x.Title)
	if title == "" {
		title = page.Host
	}
	snippet := cleanText(x.Content)
	if snippet == title {
		snippet = ""
	}
	// Identity is the exact image URL: page-URL normalization (tracking
	// params, trailing slashes) could conflate distinct assets, and several
	// images often share one page.
	sum := sha256.Sum256([]byte(original))
	return api.Result{
		ID:         "i" + hex.EncodeToString(sum[:8]),
		Kind:       api.ResultKindImage,
		Title:      title,
		URL:        page.URL,
		Host:       page.Host,
		DisplayURL: page.Display,
		Snippet:    snippet,
		Sources:    []api.Source{{Provider: Type, Engines: x.Engines}},
		Image:      info,
	}, true
}

// isWebURL accepts absolute http(s) URLs without credentials; httpsOnly
// restricts to https.
func isWebURL(s string, httpsOnly bool) bool {
	if s == "" || len(s) > 2048 {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	return u.Scheme == "https" || (!httpsOnly && u.Scheme == "http")
}

var resolutionRe = regexp.MustCompile(`^\s*(\d{1,6})\s*[x×X*]\s*(\d{1,6})`)

// parseResolution reads "800x800", "4535×3004" or "2464 x 1643".
func parseResolution(s string) (int, int) {
	m := resolutionRe.FindStringSubmatch(s)
	if m == nil {
		return 0, 0
	}
	w, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	if w == 0 || h == 0 {
		return 0, 0
	}
	return w, h
}

// imageFormat normalizes "JPG", "image/jpeg" or "png" to "JPEG", "PNG".
func imageFormat(s string) string {
	s = strings.ToUpper(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "image/"))
	switch s {
	case "JPG":
		return "JPEG"
	case "SVG+XML":
		return "SVG"
	}
	if len(s) > 8 || strings.ContainsAny(s, " /;") {
		return ""
	}
	return s
}

// highlightMarks are private-use characters some engines (Bing) wrap around
// query matches.
var highlightMarks = strings.NewReplacer("\ue000", "", "\ue001", "")

func cleanText(s string) string {
	return strings.TrimSpace(highlightMarks.Replace(s))
}
