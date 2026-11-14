// Package api holds the JSON wire types shared with the web frontend.
// TypeScript definitions are generated from this package with tygo
// (`vp run gen`); keep it free of behaviour and internal-only fields.
package api

import "time"

// ResultKind discriminates the typed payload of a Result. Unknown kinds must
// be rendered by the frontend as a generic web result.
type ResultKind string

const (
	ResultKindWeb ResultKind = "web"
)

// Source records which provider (and, for meta-engines, which upstream
// engines) produced a result. Duplicates merged across providers keep all
// their sources.
type Source struct {
	Provider string   `json:"provider"`
	Engines  []string `json:"engines,omitempty"`
}

// Result is the common envelope every provider maps its results into.
type Result struct {
	ID         string     `json:"id"`
	Kind       ResultKind `json:"kind"`
	Title      string     `json:"title"`
	URL        string     `json:"url"`
	Host       string     `json:"host"`
	DisplayURL string     `json:"displayUrl"`
	Snippet    string     `json:"snippet"`
	Published  *time.Time `json:"published,omitempty"`
	Sources    []Source   `json:"sources"`
}

type Link struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Answer is a short direct answer (calculator, unit conversion, ...).
type Answer struct {
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
}

// Infobox is a knowledge-panel style summary about the query subject.
type Infobox struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	URL     string `json:"url,omitempty"`
	Links   []Link `json:"links,omitempty"`
}

// Degraded reports a provider or upstream engine that failed or was slow.
// Results from the other sources are still returned.
type Degraded struct {
	Provider string `json:"provider"`
	Engine   string `json:"engine,omitempty"`
	Reason   string `json:"reason"`
}

// TimeRange restricts results by publication date. Empty means any time.
type TimeRange string

const (
	TimeRangeAny   TimeRange = ""
	TimeRangeDay   TimeRange = "day"
	TimeRangeWeek  TimeRange = "week"
	TimeRangeMonth TimeRange = "month"
	TimeRangeYear  TimeRange = "year"
)

// SearchResponse is returned by GET /api/search.
//
// Next and Prev are opaque continuation cursors: pass them back verbatim as
// the `page` query parameter. They are empty when there is no such page.
type SearchResponse struct {
	Query       string     `json:"query"`
	Results     []Result   `json:"results"`
	Answers     []Answer   `json:"answers"`
	Infobox     *Infobox   `json:"infobox,omitempty"`
	Suggestions []string   `json:"suggestions"`
	Corrections []string   `json:"corrections"`
	Degraded    []Degraded `json:"degraded"`
	Next        string     `json:"next,omitempty"`
	Prev        string     `json:"prev,omitempty"`
	TookMs      int64      `json:"tookMs"`
}

// ErrorResponse is the body of every non-2xx JSON response.
type ErrorResponse struct {
	Error string `json:"error"`
	// Code is a stable machine-readable identifier, e.g. "upstream_unavailable".
	Code string `json:"code"`
}

// Prefs are the owner's server-side search preferences, shared by every
// device. Purely presentational choices (theme, density) stay device-local.
type Prefs struct {
	// SafeSearch: 0 off, 1 moderate, 2 strict.
	SafeSearch   int    `json:"safeSearch"`
	Language     string `json:"language"`
	OpenInNewTab bool   `json:"openInNewTab"`
	Favicons     bool   `json:"favicons"`
	Suggestions  bool   `json:"suggestions"`
}

type DomainAction string

const (
	DomainActionBlock DomainAction = "block"
)

type DomainRule struct {
	ID        int64        `json:"id"`
	Domain    string       `json:"domain"`
	Action    DomainAction `json:"action"`
	CreatedAt time.Time    `json:"createdAt"`
}

type DomainRuleInput struct {
	Domain string       `json:"domain"`
	Action DomainAction `json:"action"`
}

// BangSource tells where a bang comes from.
type BangSource string

const (
	BangSourceCustom BangSource = "custom"
	BangSourceKagi   BangSource = "kagi"
)

// Bang is a `!shortcut` that redirects the query to another site.
type Bang struct {
	Trigger  string     `json:"trigger"`
	Name     string     `json:"name"`
	Domain   string     `json:"domain"`
	Category string     `json:"category,omitempty"`
	Source   BangSource `json:"source"`
	// URL contains `{q}` where the encoded query is substituted.
	URL string `json:"url"`
}

// BangInput creates or replaces a custom bang.
type BangInput struct {
	Trigger string `json:"trigger"`
	Name    string `json:"name"`
	URL     string `json:"url"`
}

// ---- providers ----

// ProviderType describes a compiled-in provider implementation.
type ProviderType struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Verticals   []string `json:"verticals"`
}

type ProviderState string

const (
	ProviderStateUnknown  ProviderState = "unknown"
	ProviderStateOK       ProviderState = "ok"
	ProviderStateDegraded ProviderState = "degraded"
	ProviderStateError    ProviderState = "error"
	ProviderStateDisabled ProviderState = "disabled"
)

// ProviderStatus is the outcome of the most recent search through an
// instance since the server started.
type ProviderStatus struct {
	State     ProviderState `json:"state"`
	LatencyMs int64         `json:"latencyMs,omitempty"`
	Message   string        `json:"message,omitempty"`
	CheckedAt *time.Time    `json:"checkedAt,omitempty"`
}

// ProviderInstance is a configured provider. Secrets are never returned.
type ProviderInstance struct {
	ID         int64          `json:"id"`
	Type       string         `json:"type"`
	Name       string         `json:"name"`
	Enabled    bool           `json:"enabled"`
	Position   int            `json:"position"`
	Config     map[string]any `json:"config"`
	HasSecrets bool           `json:"hasSecrets"`
	Status     ProviderStatus `json:"status"`
}

// ProviderInput creates or updates an instance. Omit Secrets to keep the
// stored ones unchanged.
type ProviderInput struct {
	Type    string            `json:"type"`
	Name    string            `json:"name"`
	Enabled bool              `json:"enabled"`
	Config  map[string]any    `json:"config"`
	Secrets map[string]string `json:"secrets,omitempty"`
}

type ProvidersResponse struct {
	Types     []ProviderType     `json:"types"`
	Instances []ProviderInstance `json:"instances"`
}

type ProviderOrder struct {
	IDs []int64 `json:"ids"`
}

type ProviderTestResult struct {
	OK        bool     `json:"ok"`
	Message   string   `json:"message"`
	LatencyMs int64    `json:"latencyMs"`
	Details   []string `json:"details,omitempty"`
}
