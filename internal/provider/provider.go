// Package provider defines the contract between the search service and the
// concrete provider implementations (SearXNG today; YouTube, Spotify, ...
// later). Provider *types* are compiled in and registered here; provider
// *instances* are configured rows in the database.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
)

type Vertical = api.Vertical

const (
	VerticalWeb    = api.VerticalWeb
	VerticalImages = api.VerticalImages
	VerticalMaps   = api.VerticalMaps
	VerticalNews   = api.VerticalNews
	VerticalVideos = api.VerticalVideos
)

// ErrUnsupportedVertical is returned by providers asked for a vertical they
// don't serve.
var ErrUnsupportedVertical = errors.New("vertical not supported")

type Query struct {
	Text     string
	Vertical Vertical
	// Cursor is the opaque continuation token from a previous Response.
	// Empty means the first page.
	Cursor     string
	Language   string // BCP 47 tag or "auto"
	SafeSearch int    // 0 off, 1 moderate, 2 strict
	TimeRange  api.TimeRange
}

type Response struct {
	Results     []api.Result
	Answers     []api.Answer
	Infobox     *api.Infobox
	Suggestions []string
	Corrections []string
	// Degraded lists upstream engines that failed while the provider as a
	// whole still answered.
	Degraded []api.Degraded
	Next     string
	Prev     string
}

// Provider is one configured search source.
type Provider interface {
	Verticals() []Vertical
	Search(ctx context.Context, q Query) (*Response, error)
}

// Suggester is optionally implemented by providers that offer autocomplete.
type Suggester interface {
	Suggest(ctx context.Context, text string) ([]string, error)
}

// BoundedMapsSearcher is optionally implemented by providers that support
// genuine server-side bounding-box place searches strictly constrained to
// bounds. Providers that do not implement it are never called for bounded map
// searches and do not advertise area search.
type BoundedMapsSearcher interface {
	SupportsBoundedMaps() bool
	SearchBoundedMaps(ctx context.Context, q Query, bounds api.MapBounds) (*Response, error)
}

// CanSearchBoundedMaps reports whether p can execute bounded map searches.
func CanSearchBoundedMaps(p Provider) bool {
	b, ok := p.(BoundedMapsSearcher)
	return ok && b.SupportsBoundedMaps()
}

// Policy is optionally implemented by providers whose upstream terms restrict
// caching search results or sending them to AI models. Providers that do not
// implement Policy are both cacheable and eligible for AI grounding.
type Policy interface {
	Cacheable() bool
	AllowAI() bool
}

// CanCache reports whether results from p may be stored in the result cache.
func CanCache(p Provider) bool {
	if pol, ok := p.(Policy); ok {
		return pol.Cacheable()
	}
	return true
}

// CanUseForAI reports whether results from p may ground AI answers.
func CanUseForAI(p Provider) bool {
	if pol, ok := p.(Policy); ok {
		return pol.AllowAI()
	}
	return true
}

// RateLimitedError reports an upstream quota or rate limit. Callers must not
// retry before RetryAfter.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("rate limited (retry after %s)", e.RetryAfter)
}

// ErrUnavailable wraps transport-level failures (timeouts, 5xx, refused).
var ErrUnavailable = errors.New("provider unavailable")

// ErrAuth reports rejected provider credentials (HTTP 401/403).
var ErrAuth = errors.New("API key rejected")

// Instance is the runtime view of a configured provider.
type Instance struct {
	ID       int64
	Name     string
	Type     string
	UseMode  api.ProviderUseMode
	Provider Provider
}

// Tester is optionally implemented by providers that can verify their
// configuration with a cheap, explicit check.
type Tester interface {
	Test(ctx context.Context) (*api.ProviderTestResult, error)
}

// Factory builds a provider from its stored config and secrets JSON.
type Factory func(config, secrets json.RawMessage) (Provider, error)

type registration struct {
	info    api.ProviderType
	factory Factory
}

var (
	mu       sync.RWMutex
	registry = map[string]registration{}
)

// Register makes a provider type available. Call it from an init function.
func Register(info api.ProviderType, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[info.Type]; dup {
		panic("provider: duplicate type " + info.Type)
	}
	registry[info.Type] = registration{info, f}
}

func New(typ string, config, secrets json.RawMessage) (Provider, error) {
	mu.RLock()
	r, ok := registry[typ]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown provider type %q", typ)
	}
	return r.factory(config, secrets)
}

// TypeInfo returns the registered description of a provider type.
func TypeInfo(typ string) (api.ProviderType, bool) {
	mu.RLock()
	defer mu.RUnlock()
	r, ok := registry[typ]
	return r.info, ok
}

// IsMetered reports whether a provider type bills per request. Unknown types
// count as metered so background work never assumes they are free.
func IsMetered(typ string) bool {
	info, ok := TypeInfo(typ)
	return !ok || info.Metered
}

// Types lists registered provider types, sorted by name.
func Types() []api.ProviderType {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]api.ProviderType, 0, len(registry))
	for _, r := range registry {
		out = append(out, r.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
