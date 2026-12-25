// Package api holds the JSON wire types shared with the web frontend.
// TypeScript definitions are generated from this package with tygo
// (`vp run gen`); keep it free of behaviour and internal-only fields.
package api

import "time"

// ResultKind discriminates the typed payload of a Result. Unknown kinds must
// be rendered by the frontend as a generic web result.
type ResultKind string

const (
	ResultKindWeb   ResultKind = "web"
	ResultKindImage ResultKind = "image"
	ResultKindPlace ResultKind = "place"
	ResultKindVideo ResultKind = "video"
)

// Vertical is a kind of search. The empty value means web.
type Vertical string

const (
	VerticalWeb    Vertical = "web"
	VerticalImages Vertical = "images"
	VerticalMaps   Vertical = "maps"
	VerticalNews   Vertical = "news"
	VerticalVideos Vertical = "videos"
)

// MapBounds is a normalized WGS84 geographic bounding box for bounded place
// searches. South < North and West < East (dateline-crossing boxes are rejected).
type MapBounds struct {
	West  float64 `json:"west"`
	South float64 `json:"south"`
	East  float64 `json:"east"`
	North float64 `json:"north"`
}

type VerticalsResponse struct {
	Verticals     []Vertical `json:"verticals"`
	MapAreaSearch bool       `json:"mapAreaSearch,omitempty"`
}

// PlaceInfo is a text-only place answer; maps are explicit outbound links.
type PlaceInfo struct {
	Lat          float64 `json:"lat"`
	Lon          float64 `json:"lon"`
	Category     string  `json:"category,omitempty"`
	Address      string  `json:"address,omitempty"`
	OpeningHours string  `json:"openingHours,omitempty"`
	Phone        string  `json:"phone,omitempty"`
	Website      string  `json:"website,omitempty"`
	DistanceM    *int    `json:"distanceM,omitempty"`
	CountryCode  string  `json:"countryCode,omitempty"`
	Country      string  `json:"country,omitempty"`
	Locality     string  `json:"locality,omitempty"`
	IsAddress    bool    `json:"isAddress,omitempty"`
}

// ImageInfo is the payload of an image result. Result.URL, Host and Title
// describe the page the image appears on.
//
// Thumbnail and Src are same-origin proxy URLs in API responses (the browser
// never fetches image hosts directly). Src is empty when the original can't
// be proxied (e.g. plain http); OriginalURL is still offered as an explicit
// link.
type ImageInfo struct {
	Thumbnail   string `json:"thumbnail"`
	Src         string `json:"src,omitempty"`
	OriginalURL string `json:"originalUrl"`
	// Width and Height are the original's pixel size; 0 when unknown.
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Format string `json:"format,omitempty"`
}

// VideoInfo describes a video on Result.URL. Thumbnail is a signed same-origin
// proxy URL in API responses. Empty strings and zero numbers mean unknown.
type VideoInfo struct {
	Thumbnail   string `json:"thumbnail,omitempty"`
	DurationSec int    `json:"durationSec,omitempty"`
	Author      string `json:"author,omitempty"`
	Views       int64  `json:"views,omitempty"`
}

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
	Publisher  string     `json:"publisher,omitempty"`
	Sources    []Source   `json:"sources"`

	Rule DomainAction `json:"rule,omitempty"`
	// Effect is the effective ranking action on a visible result (pin, raise, or lower).
	Effect DomainAction `json:"effect,omitempty"`
	// EffectTag is set only when a tag supplied the ranking action.
	EffectTag DomainTag `json:"effectTag,omitempty"`
	// EffectSource is the matched rule domain, or the winning list ID when
	// EffectTag came from a list. An owner-supplied tag has no EffectSource.
	EffectSource string      `json:"effectSource,omitempty"`
	Tags         []DomainTag `json:"tags,omitempty"`
	// ListTags are the enabled bundled lists' matches for this site (each
	// list's longest match, one per tag), before the owner's tags and
	// dismissals are applied. Tags holds the outcome.
	ListTags []ListTag `json:"listTags,omitempty"`
	// OriginalIndex lets optimistic rule changes use the same page positions as the server.
	OriginalIndex *int `json:"originalIndex,omitempty"`
	// PaywallCheck is a short-lived opaque handle issued by the search handler
	// for eligible Web/News rows when per-article paywall checking is enabled.
	// Never stored in the shared search cache.
	PaywallCheck string `json:"paywallCheck,omitempty"`
	// Peek signs URL for POST /api/peek: only addresses the search handler
	// issued to this profile can be read. Never stored in the shared cache.
	Peek string `json:"peek,omitempty"`
	// Image is set when Kind is "image".
	Image *ImageInfo `json:"image,omitempty"`
	Place *PlaceInfo `json:"place,omitempty"`
	Video *VideoInfo `json:"video,omitempty"`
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
	// Image is a photo of the subject; URL is its source page. Browsers only
	// ever get a signed proxy path.
	Image string `json:"image,omitempty"`
	Facts []Fact `json:"facts,omitempty"`
}

// Fact is one labelled detail in an infobox, e.g. "Country": "Egypt".
type Fact struct {
	Label string `json:"label"`
	Value string `json:"value"`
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
// PrevFirst means Prev leads back to the first page, which is better reached
// without a cursor, so page 1 keeps a single URL.
type SearchResponse struct {
	Hidden int `json:"hidden"`
	// Omitted is the number of visible results on this page removed by the
	// search-scoped omit host filter (separate from permanent site rules).
	Omitted     int        `json:"omitted,omitempty"`
	Query       string     `json:"query"`
	Results     []Result   `json:"results"`
	Answers     []Answer   `json:"answers"`
	Infobox     *Infobox   `json:"infobox,omitempty"`
	Suggestions []string   `json:"suggestions"`
	Corrections []string   `json:"corrections"`
	Degraded    []Degraded `json:"degraded"`
	Next        string     `json:"next,omitempty"`
	Prev        string     `json:"prev,omitempty"`
	PrevFirst   bool       `json:"prevFirst,omitempty"`
	TookMs      int64      `json:"tookMs"`
	Hint        string     `json:"hint,omitempty"`
	// Translation is set on Web when the search could ask for one.
	Translation *Translation `json:"translation,omitempty"`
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
	// AIOnQuestion: queries ending in "?" get an AI answer automatically
	// (Kagi-style). Off means AI only runs on demand.
	AIOnQuestion bool      `json:"aiOnQuestion"`
	PlacesInWeb  bool      `json:"placesInWeb"`
	HomeArea     *HomeArea `json:"homeArea,omitempty"`
	// TranslateTo is the language to translate into when a request names none.
	// Empty follows the request: the language of its verb, or else English.
	TranslateTo string `json:"translateTo"`
	// Weather allows sending the rounded home area to Open-Meteo on demand. Off
	// by default.
	Weather bool `json:"weather"`
	// CurrencyRates controls on-demand ECB downloads.
	CurrencyRates bool                    `json:"currencyRates"`
	TagEffects    map[DomainTag]TagEffect `json:"tagEffects"`
	// TagLists are the ids of the bundled reputation lists the owner turned
	// on. Every list is off by default.
	TagLists []string `json:"tagLists"`
	// ArticlePaywallCheck controls opt-in per-article paywall metadata checks
	// ("off", "news", or "web_and_news"). Off by default.
	ArticlePaywallCheck ArticlePaywallCheck `json:"articlePaywallCheck"`
	// Peek allows reading a result's text through the server on request.
	Peek bool `json:"peek"`
	// Shortcuts are shown under the home page search box, in order. An empty
	// list hides the row.
	Shortcuts []Shortcut `json:"shortcuts"`
	// Frontends are applied by the browser when it renders a link; everything
	// else keeps the original address.
	Frontends []Frontend `json:"frontends"`
}

// Frontend opens links to a site in another address with the same structure,
// such as youtube.com in the owner's Invidious.
type Frontend struct {
	// Site is a domain, matched with its subdomains. youtube.com, reddit.com
	// and x.com also cover their other domains, such as youtu.be.
	Site string `json:"site"`
	// Origin is a scheme, host and optional port. The server never contacts
	// it, so private and plain-http addresses are allowed.
	Origin string `json:"origin"`
}

type ShortcutKind string

const (
	ShortcutKindBang ShortcutKind = "bang"
	ShortcutKindLens ShortcutKind = "lens"
	ShortcutKindLink ShortcutKind = "link"
)

// Shortcut is one home page shortcut. Only the field its kind uses is set. A
// bang or lens may since have been deleted; clients then hide the shortcut.
type Shortcut struct {
	Kind    ShortcutKind `json:"kind"`
	Label   string       `json:"label"`
	Trigger string       `json:"trigger,omitempty"`
	LensID  int64        `json:"lensId,omitempty"`
	// URL is opened by the browser and never fetched by the server, so private
	// and plain-http addresses are allowed.
	URL string `json:"url,omitempty"`
}

// ArticlePaywallCheck controls which verticals run opt-in per-article paywall checks.
type ArticlePaywallCheck string

const (
	ArticlePaywallCheckOff        ArticlePaywallCheck = "off"
	ArticlePaywallCheckNews       ArticlePaywallCheck = "news"
	ArticlePaywallCheckWebAndNews ArticlePaywallCheck = "web_and_news"
)

// PaywallChecksRequest is the body of POST /api/paywall-checks.
type PaywallChecksRequest struct {
	Handles []string `json:"handles"`
}

// PaywallChecksResponse lists submitted handles whose articles declare restricted access.
type PaywallChecksResponse struct {
	Restricted []string `json:"restricted"`
}

// PeekRequest is the body of POST /api/peek: a result's url and peek values.
// A POST keeps the address out of request URLs, and so out of proxy logs.
type PeekRequest struct {
	URL       string `json:"url"`
	Signature string `json:"signature"`
}

// PeekArticle is the readable text of a page, never HTML.
type PeekArticle struct {
	// Host the text came from, after redirects.
	Host string `json:"host"`
	// Published is the date the page declares, if any.
	Published *time.Time  `json:"published,omitempty"`
	Blocks    []PeekBlock `json:"blocks"`
	// Truncated: the page has more text than is shown.
	Truncated bool `json:"truncated"`
}

type PeekBlockKind string

const (
	PeekHeading   PeekBlockKind = "heading"
	PeekParagraph PeekBlockKind = "paragraph"
	PeekItem      PeekBlockKind = "item"
	PeekQuote     PeekBlockKind = "quote"
	PeekCode      PeekBlockKind = "code"
)

// PeekBlock is one block of an article, in page order. Text may contain line
// breaks; in code blocks all whitespace is significant.
type PeekBlock struct {
	Kind PeekBlockKind `json:"kind"`
	// Level is a heading's level (1-6) or a list item's nesting depth (from 1).
	Level int `json:"level,omitempty"`
	// Number is set for items of numbered lists.
	Number *int       `json:"number,omitempty"`
	Spans  []PeekSpan `json:"spans"`
}

// PeekSpan is a run of text; Href is an absolute http(s) URL when it is a link.
type PeekSpan struct {
	Text string `json:"text"`
	Href string `json:"href,omitempty"`
}

type DomainTag string

const (
	DomainTagPaywall     DomainTag = "paywall"
	DomainTagConsentWall DomainTag = "consent-wall"
	DomainTagUnreliable  DomainTag = "unreliable"
	DomainTagTrusted     DomainTag = "trusted"
)

type TagEffect string

const (
	TagEffectLabel TagEffect = "label"
	TagEffectLower TagEffect = "lower"
	TagEffectHide  TagEffect = "hide"
	TagEffectRaise TagEffect = "raise"
)

type Lens struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

type LensInput struct {
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

// ---- saved library ----

// SavedKind is what a saved item points at.
type SavedKind string

const (
	SavedKindWeb   SavedKind = "web"
	SavedKindNews  SavedKind = "news"
	SavedKindImage SavedKind = "image"
	SavedKindPlace SavedKind = "place"
	SavedKindVideo SavedKind = "video"
)

// SavedImage keeps the original image address, never a signed proxy URL, so
// an expired media signature can't break the bookmark.
type SavedImage struct {
	OriginalURL string `json:"originalUrl"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
}

// SavedPlace is the durable part of a place result. Distances depend on the
// home area at search time, so they are not kept.
type SavedPlace struct {
	Lat          float64 `json:"lat"`
	Lon          float64 `json:"lon"`
	Category     string  `json:"category,omitempty"`
	Address      string  `json:"address,omitempty"`
	OpeningHours string  `json:"openingHours,omitempty"`
	Phone        string  `json:"phone,omitempty"`
	Website      string  `json:"website,omitempty"`
}

type SavedVideo struct {
	DurationSec int    `json:"durationSec,omitempty"`
	Author      string `json:"author,omitempty"`
}

// SavedItem is a bookmark in the profile's library. It is never a copy of a
// search response: no query, signed proxy URL or provider identity is kept.
//
// Limited is set when the result came from a provider whose terms forbid
// keeping its content (such as Brave): only the address and what the owner
// typed (title, notes, tags) are stored.
type SavedItem struct {
	ID        int64       `json:"id"`
	Kind      SavedKind   `json:"kind"`
	URL       string      `json:"url"`
	Host      string      `json:"host"`
	Title     string      `json:"title"`
	Snippet   string      `json:"snippet,omitempty"`
	Publisher string      `json:"publisher,omitempty"`
	Published *time.Time  `json:"published,omitempty"`
	Image     *SavedImage `json:"image,omitempty"`
	Place     *SavedPlace `json:"place,omitempty"`
	Video     *SavedVideo `json:"video,omitempty"`
	Limited   bool        `json:"limited,omitempty"`
	Notes     string      `json:"notes"`
	Tags      []string    `json:"tags"`
	// CollectionIDs lists the collections holding the item. Every item is in
	// "All saved", which is not a collection.
	CollectionIDs []int64   `json:"collectionIds"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// SavedInput saves a search result. Saving the same address again returns
// the existing item and only adds it to any new CollectionIDs.
type SavedInput struct {
	Kind      SavedKind   `json:"kind"`
	URL       string      `json:"url"`
	Title     string      `json:"title"`
	Snippet   string      `json:"snippet,omitempty"`
	Publisher string      `json:"publisher,omitempty"`
	Published *time.Time  `json:"published,omitempty"`
	Image     *SavedImage `json:"image,omitempty"`
	Place     *SavedPlace `json:"place,omitempty"`
	Video     *SavedVideo `json:"video,omitempty"`
	// Sources decide whether the provider's content may be kept; they are
	// not stored.
	Sources       []Source `json:"sources"`
	Notes         string   `json:"notes,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	CollectionIDs []int64  `json:"collectionIds,omitempty"`
}

// SavedUpdate edits what the owner controls. Omitted fields are unchanged.
type SavedUpdate struct {
	Title         *string   `json:"title,omitempty"`
	Notes         *string   `json:"notes,omitempty"`
	Tags          *[]string `json:"tags,omitempty"`
	CollectionIDs *[]int64  `json:"collectionIds,omitempty"`
	// AddCollectionIDs and RemoveCollectionIDs change single memberships
	// without replacing others made meanwhile (another tab, a pending save).
	// Applied after CollectionIDs.
	AddCollectionIDs    []int64 `json:"addCollectionIds,omitempty"`
	RemoveCollectionIDs []int64 `json:"removeCollectionIds,omitempty"`
}

type SavedCollection struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

type SavedCollectionInput struct {
	Name string `json:"name"`
	// ItemID, on create, files that saved item in the new collection in the
	// same transaction.
	ItemID int64 `json:"itemId,omitempty"`
}

// SavedLibrary is the whole library, returned by GET /api/saved. Filtering
// and library search happen in the browser and never reach a provider.
type SavedLibrary struct {
	Items       []SavedItem       `json:"items"`
	Collections []SavedCollection `json:"collections"`
}

// SavedLookupRequest asks which of the visible results are saved. URLs are
// the result's address (the original image address for images).
type SavedLookupRequest struct {
	URLs []string `json:"urls"`
}

// SavedRef is the saved state of one looked-up URL, echoed as submitted.
type SavedRef struct {
	URL           string  `json:"url"`
	ID            int64   `json:"id"`
	CollectionIDs []int64 `json:"collectionIds"`
	// Annotated is set when removing the item would also delete notes or tags.
	Annotated bool `json:"annotated"`
}

type SavedLookupResponse struct {
	Saved []SavedRef `json:"saved"`
}

// DomainTags are the owner's tags for one domain. Dismissed tags suppress
// the same tag from every bundled list for the domain and its subdomains.
type DomainTags struct {
	Domain    string      `json:"domain"`
	Tags      []DomainTag `json:"tags"`
	Dismissed []DomainTag `json:"dismissed"`
}

// ListTag is a tag a bundled list gives to a result's site.
type ListTag struct {
	Tag DomainTag `json:"tag"`
	// List is the id of the list, see TagList.
	List string `json:"list"`
	// Domain is the list entry that matched: the host or one of its parents.
	Domain string `json:"domain"`
}

// TagList describes a bundled reputation list, returned by GET /api/tag-lists.
type TagList struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ShortName fits beside a tag in the site menu.
	ShortName   string      `json:"shortName"`
	Description string      `json:"description"`
	Source      string      `json:"source"`
	Licence     string      `json:"licence"`
	Generated   string      `json:"generated"`
	Domains     int         `json:"domains"`
	Tags        []DomainTag `json:"tags"`
}

// Rates are the ECB euro foreign exchange reference rates.
type Rates struct {
	// Base is always "EUR".
	Base string `json:"base"`
	// Date is the ECB's reference date, e.g. "2026-11-16" (the last working day).
	Date string `json:"date"`
	// Rates maps ISO 4217 codes to units per euro.
	Rates map[string]float64 `json:"rates"`
}

type DefineRequest struct {
	Word string `json:"word"`
}

// Definition answers a dictionary lookup. It has no groups when the dictionary
// doesn't know the word.
type Definition struct {
	// InflectedForm is the looked-up text when the groups define the word it is
	// a form of, e.g. "mice" for "mouse".
	InflectedForm string            `json:"inflectedForm,omitempty"`
	Groups        []DefinitionGroup `json:"groups"`
}

// DefinitionGroup is one word used as one part of speech. A lookup can match
// several words, e.g. "polish" and "Polish".
type DefinitionGroup struct {
	Word string `json:"word"`
	// PartOfSpeech is "noun", "verb", "adjective" or "adverb".
	PartOfSpeech string            `json:"partOfSpeech"`
	Senses       []DefinitionSense `json:"senses"`
}

type DefinitionSense struct {
	Definition string   `json:"definition"`
	Example    string   `json:"example,omitempty"`
	Synonyms   []string `json:"synonyms"`
}

// HomeArea is the owner's reference place for near-me searches and distances.
// Coordinates stay on the server and in the browser, except that Prefs.Weather
// lets the server send them to Open-Meteo, rounded to 0.1 degrees.
type HomeArea struct {
	Label       string  `json:"label"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	CountryCode string  `json:"countryCode,omitempty"`
	Country     string  `json:"country,omitempty"`
}

// Weather is the forecast for the home area. Times are Unix seconds, to be
// shown in TimeZone. Codes are WMO weather interpretation codes.
type Weather struct {
	Area     string `json:"area"`
	TimeZone string `json:"timeZone"`
	// Imperial means Fahrenheit and inches, instead of Celsius and millimetres.
	Imperial bool `json:"imperial"`
	// Now is the server's clock. The forecast itself may be 30 minutes old.
	Now     int64          `json:"now"`
	Current WeatherCurrent `json:"current"`
	Hours   []WeatherHour  `json:"hours"`
	// Days start today, or yesterday if midnight passed since the forecast.
	Days []WeatherDay `json:"days"`
}

type WeatherCurrent struct {
	Time        int64   `json:"time"`
	Temperature float64 `json:"temperature"`
	Code        int     `json:"code"`
	IsDay       bool    `json:"isDay"`
}

type WeatherHour struct {
	Time        int64   `json:"time"`
	Temperature float64 `json:"temperature"`
	Code        int     `json:"code"`
	IsDay       bool    `json:"isDay"`
	// RainChance is the probability of any precipitation, in percent.
	RainChance *int `json:"rainChance,omitempty"`
}

type WeatherDay struct {
	// Time is about midnight. Across a daylight-saving change it is an hour
	// off, so tell the date from noon, 12 hours later.
	Time          int64   `json:"time"`
	Code          int     `json:"code"`
	High          float64 `json:"high"`
	Low           float64 `json:"low"`
	RainChance    *int    `json:"rainChance,omitempty"`
	Precipitation float64 `json:"precipitation"`
	// Sunrise and Sunset are left out when the sun stays up or down all day.
	Sunrise int64 `json:"sunrise,omitempty"`
	Sunset  int64 `json:"sunset,omitempty"`
}

type DomainAction string

const (
	DomainActionBlock DomainAction = "block"
	DomainActionLower DomainAction = "lower"
	DomainActionRaise DomainAction = "raise"
	DomainActionPin   DomainAction = "pin"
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
	PrivacyNote string   `json:"privacyNote,omitempty"`
	PricingNote string   `json:"pricingNote,omitempty"`
	KeyURL      string   `json:"keyUrl,omitempty"`
	// Metered providers bill per request; background work (alerts) never uses them.
	Metered bool `json:"metered,omitempty"`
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

// ProviderUseMode controls when a configured provider instance is queried.
type ProviderUseMode string

const (
	ProviderUseAlways   ProviderUseMode = "always"
	ProviderUseFallback ProviderUseMode = "fallback"
)

// ProviderUsageWindow aggregates daily provider counters over a UTC window.
type ProviderUsageWindow struct {
	Requests     int64 `json:"requests"`
	Errors       int64 `json:"errors"`
	RateLimited  int64 `json:"rateLimited"`
	AuthErrors   int64 `json:"authErrors"`
	FallbackUsed int64 `json:"fallbackUsed"`
	AvgLatencyMs int64 `json:"avgLatencyMs,omitempty"`
}

// ProviderUsageStats holds aggregate usage counters for one provider instance.
// Only numeric counters are stored; never queries, URLs, or results.
type ProviderUsageStats struct {
	Today  ProviderUsageWindow `json:"today"`
	Days7  ProviderUsageWindow `json:"days7"`
	Days30 ProviderUsageWindow `json:"days30"`
}

// ProviderInstance is a configured provider. Secrets are never returned.
type ProviderInstance struct {
	ID         int64           `json:"id"`
	Type       string          `json:"type"`
	Name       string          `json:"name"`
	Enabled    bool            `json:"enabled"`
	UseMode    ProviderUseMode `json:"useMode"`
	Position   int             `json:"position"`
	Config     map[string]any  `json:"config"`
	HasSecrets bool            `json:"hasSecrets"`
	// SecretError is set when stored secrets can't be decrypted (e.g. after
	// ZE_SECRET_KEY changed or was unset); secrets must be re-entered.
	SecretError string              `json:"secretError,omitempty"`
	Status      ProviderStatus      `json:"status"`
	Usage       *ProviderUsageStats `json:"usage,omitempty"`
}

// ProviderInput creates or updates an instance. Omit Secrets to keep the
// stored ones unchanged.
type ProviderInput struct {
	Type    string            `json:"type"`
	Name    string            `json:"name"`
	Enabled bool              `json:"enabled"`
	UseMode ProviderUseMode   `json:"useMode,omitempty"`
	Config  map[string]any    `json:"config"`
	Secrets map[string]string `json:"secrets,omitempty"`
}

type ProvidersResponse struct {
	Types     []ProviderType     `json:"types"`
	Instances []ProviderInstance `json:"instances"`
	// EncryptionAvailable is false when ZE_AUTH=none and ZE_SECRET_KEY is unset:
	// provider secrets can't be stored (keyless providers still work).
	EncryptionAvailable bool `json:"encryptionAvailable"`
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

// ---- AI ----

// AIConfig is the redacted AI configuration returned to the client.
type AIConfig struct {
	Enabled bool   `json:"enabled"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	// MaxTokens caps answer length; 0 means the endpoint's default.
	MaxTokens int  `json:"maxTokens"`
	HasAPIKey bool `json:"hasApiKey"`
	// APIKeyError is set when a stored key can't be decrypted (e.g. after
	// ZE_SECRET_KEY changed); the key must be re-entered.
	APIKeyError string `json:"apiKeyError,omitempty"`
	// EncryptionAvailable is false when ZE_SECRET_KEY is unset: API keys
	// can't be stored (keyless endpoints such as a local Ollama still work).
	EncryptionAvailable bool `json:"encryptionAvailable"`
	// ReadPages adds "Go deeper": the server downloads the top result pages
	// (through internal/fetch) when the owner asks. Off by default.
	ReadPages bool `json:"readPages"`
}

// AIConfigInput updates the AI configuration. APIKey: omit to keep the stored
// key, "" to remove it, any other value to replace it.
type AIConfigInput struct {
	Enabled   bool    `json:"enabled"`
	BaseURL   string  `json:"baseUrl"`
	Model     string  `json:"model"`
	MaxTokens int     `json:"maxTokens"`
	APIKey    *string `json:"apiKey,omitempty"`
	ReadPages bool    `json:"readPages"`
}

// AIModelsRequest discovers models for a (possibly unsaved) endpoint. Omit
// APIKey to use the stored key.
type AIModelsRequest struct {
	BaseURL string  `json:"baseUrl"`
	APIKey  *string `json:"apiKey,omitempty"`
}

type AIModelsResponse struct {
	Models []string `json:"models"`
}

// AISource is a numbered result the answer may cite as [N].
type AISource struct {
	N     int    `json:"n"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Host  string `json:"host"`
}

// Server-sent events of GET /api/ai/answer, in order:
// "meta" (AIAnswerMeta) → "delta"* (AIAnswerDelta) → "done" | "error" (AIAnswerError).
// With deep=1, two "status" events (AIAnswerStatus) come before the first
// delta; if no page could be read, "done" follows them without any delta.
type AIAnswerMeta struct {
	Model   string     `json:"model"`
	Sources []AISource `json:"sources"`
	Cached  bool       `json:"cached"`
}

// AIAnswerStatus reports page reading for deep=1: first {"reading": n},
// then {"read": [source numbers]} once reading has ended.
type AIAnswerStatus struct {
	Reading int   `json:"reading,omitempty"`
	Read    []int `json:"read,omitzero" tstype:",optional"`
}

type AIAnswerDelta struct {
	Text string `json:"text"`
}

type AIAnswerError struct {
	Message string `json:"message"`
	Code    string `json:"code"`
}

// AIFollowUpRequest is the body of POST /api/ai/followup, which streams the
// same events as GET /api/ai/answer. The thread lives only in the browser,
// which sends it whole each time; the server rebuilds the sources from the
// (cached) search for q and time.
type AIFollowUpRequest struct {
	Q    string    `json:"q"`
	Time TimeRange `json:"time"`
	// Lens is the original search's lens id, if any, so the sources match.
	Lens string `json:"lens,omitempty"`
	// Lang is the original search's language override, if any, so the sources match.
	Lang string `json:"lang,omitempty"`
	// Omit is the original search's comma-separated omitted hostnames, if any, so the sources match.
	Omit string `json:"omit,omitempty"`
	// Web is set when the original search was asked for with "Search the web".
	Web bool `json:"web,omitempty"`
	// Messages alternate, start with the first assistant answer and end
	// with the new user question.
	Messages []AITurn `json:"messages"`
}

type AITurn struct {
	Role    string `json:"role"` // "assistant" or "user"
	Content string `json:"content"`
}

// AICapabilities is the profile-safe view of installation AI availability.
// It never exposes endpoint URLs, model config or credential metadata.
type AICapabilities struct {
	Enabled   bool `json:"enabled"`
	ReadPages bool `json:"readPages"`
}

// ---- auth, profiles & installation management ----

// AuthSession reports the current profile session state for the browser.
type AuthSession struct {
	AuthMode      string     `json:"authMode"` // "none" or "key"
	Authenticated bool       `json:"authenticated"`
	ProfileID     string     `json:"profileId,omitempty"`
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
}

// KeyLoginRequest submits a permanent profile or management key via POST body.
type KeyLoginRequest struct {
	Key string `json:"key"`
}

// AccessRequest exchanges a profile account key from the /access fragment shell.
type AccessRequest struct {
	Key                      string `json:"key"`
	ConfirmSwitch            bool   `json:"confirmSwitch,omitempty"`
	ExpectedCurrentProfileID string `json:"expectedCurrentProfileId,omitempty"`
}

// AccessResponse reports whether /access authenticated immediately or needs
// explicit confirmation before switching a signed-in browser to another profile.
type AccessResponse struct {
	Status           string `json:"status"` // "authenticated" or "confirm_switch"
	ProfileID        string `json:"profileId,omitempty"`
	CurrentProfileID string `json:"currentProfileId,omitempty"`
	TargetProfileID  string `json:"targetProfileId,omitempty"`
}

// ClaimPreviewRequest validates a one-time claim/invite/recovery token without
// consuming it.
type ClaimPreviewRequest struct {
	Kind  string `json:"kind"` // "owner_claim", "invite", or "recovery"
	Token string `json:"token"`
}

type ClaimPreviewResponse struct {
	Kind             string    `json:"kind"`
	ProfileID        string    `json:"profileId,omitempty"`
	ExpiresAt        time.Time `json:"expiresAt"`
	CurrentProfileID string    `json:"currentProfileId,omitempty"`
}

// ClaimRedeemRequest atomically consumes a one-time claim/invite/recovery token.
type ClaimRedeemRequest struct {
	Kind                     string `json:"kind"`
	Token                    string `json:"token"`
	ConfirmSwitch            bool   `json:"confirmSwitch,omitempty"`
	ExpectedCurrentProfileID string `json:"expectedCurrentProfileId,omitempty"`
}

// IssuedKeyResponse returns a newly issued permanent account key exactly once.
type IssuedKeyResponse struct {
	ProfileID  string `json:"profileId"`
	AccountKey string `json:"accountKey"`
}

// ManagementSession reports the current /manage session state.
type ManagementSession struct {
	AuthMode      string     `json:"authMode"` // "none" or "key"
	Authenticated bool       `json:"authenticated"`
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
}

// TabSettings is the installation-wide set of search tabs. Turned-off tabs are
// hidden for everyone; each device can still hide more. Web is always on.
type TabSettings struct {
	Disabled []Vertical `json:"disabled"`
	// Served lists the tabs some enabled provider serves (read-only).
	Served []Vertical `json:"served"`
}

type TabSettingsInput struct {
	Disabled []Vertical `json:"disabled"`
}

// SetupStep is a first-run setup wizard step.
type SetupStep string

const (
	SetupStepAuth      SetupStep = "auth"
	SetupStepProfile   SetupStep = "profile"
	SetupStepProviders SetupStep = "providers"
	SetupStepTabs      SetupStep = "tabs"
	SetupStepAI        SetupStep = "ai"
	SetupStepDone      SetupStep = "done"
)

// SetupEnvIssue is an environment variable that blocks ZE_AUTH=key.
type SetupEnvIssue struct {
	Var     string `json:"var"`
	Problem string `json:"problem"`
}

// SetupState is the first-run setup progress, stored on the server so a
// refresh or restart resumes where it left off.
type SetupState struct {
	// AuthMode is "none" or "key", or "" until chosen in the wizard.
	AuthMode string `json:"authMode"`
	// AuthFromEnv is set when ZE_AUTH chose the mode (the step is skipped).
	AuthFromEnv bool `json:"authFromEnv"`
	// KeyModeIssues lists what ZE_AUTH=key still needs (only while choosing).
	KeyModeIssues []SetupEnvIssue `json:"keyModeIssues"`
	Step          SetupStep       `json:"step"`
	// Key mode: the owner profile handle and whether its key was issued and saved.
	OwnerProfileID string `json:"ownerProfileId,omitempty"`
	ProfileClaimed bool   `json:"profileClaimed"`
	KeySaved       bool   `json:"keySaved"`
	// SearxngURL prefills the first provider from ZE_SEARXNG_URL.
	SearxngURL string `json:"searxngUrl,omitempty"`
	// SessionExpiresAt is when this browser's setup session ends.
	SessionExpiresAt time.Time `json:"sessionExpiresAt"`
}

// SetupSessionRequest exchanges the one-time link token from /setup#t=….
type SetupSessionRequest struct {
	Token string `json:"token"`
}

// SetupAuthModeRequest chooses the auth mode when ZE_AUTH is unset.
type SetupAuthModeRequest struct {
	Mode string `json:"mode"`
}

// SetupProfileRequest issues the owner's account key. Replace must be set to
// revoke a key that was already issued.
type SetupProfileRequest struct {
	Replace bool `json:"replace,omitempty"`
}

// SetupProgressInput moves the wizard and records the "I've saved it" check.
type SetupProgressInput struct {
	Step     SetupStep `json:"step"`
	KeySaved *bool     `json:"keySaved,omitempty"`
}

// ---- alerts (explicit search watches) ----

// WatchStatus is the outcome of a watch's most recent scheduled check.
type WatchStatus string

const (
	// WatchStatusPending: created, baseline not taken yet.
	WatchStatusPending WatchStatus = "pending"
	// WatchStatusOK: every eligible provider answered.
	WatchStatusOK WatchStatus = "ok"
	// WatchStatusPartial: some providers failed; their baseline is kept.
	WatchStatusPartial WatchStatus = "partial"
	// WatchStatusFailed: no provider answered; retried with backoff.
	WatchStatusFailed WatchStatus = "failed"
	// WatchStatusUnavailable: the tab is off or no eligible provider is configured.
	WatchStatusUnavailable WatchStatus = "unavailable"
)

// Watch is a profile-owned, explicitly created recurring Web or News query.
// It is never inferred from searches the user ran.
type Watch struct {
	ID       int64    `json:"id"`
	Query    string   `json:"query"`
	Vertical Vertical `json:"vertical"`
	// Providers are the provider types the owner confirmed (the only ones polled).
	Providers []string `json:"providers"`
	// Frequency is always "daily" for now.
	Frequency     string      `json:"frequency"`
	Paused        bool        `json:"paused"`
	Status        WatchStatus `json:"status"`
	LastCheckedAt *time.Time  `json:"lastCheckedAt,omitempty"`
	// NextCheckAt is omitted while paused.
	NextCheckAt *time.Time `json:"nextCheckAt,omitempty"`
	// CheckAvailableAt is when "Check now" is allowed again (omitted when it is).
	CheckAvailableAt *time.Time `json:"checkAvailableAt,omitempty"`
	// Due reports (by the server clock) that a check is queued or running.
	Due    bool `json:"due,omitempty"`
	Unread int  `json:"unread"`
	// LatestItemID is the newest inbox item this watch filed (0 for none).
	LatestItemID int64     `json:"latestItemId"`
	Items        int       `json:"items"`
	CreatedAt    time.Time `json:"createdAt"`
}

// WatchInput creates a watch. Confirm must be true: the client shows the exact
// query, frequency and provider implications before the user opts in.
type WatchInput struct {
	Query    string   `json:"query"`
	Vertical Vertical `json:"vertical"`
	Confirm  bool     `json:"confirm"`
	// Providers are the provider types the confirmation showed. Creation is
	// refused (providers_changed) when the eligible set differs by then.
	Providers []string `json:"providers"`
}

// WatchPatch pauses or resumes a watch.
type WatchPatch struct {
	Paused bool `json:"paused"`
}

// AlertProvider is a provider type a watch would query (types only: instance
// names are installation configuration).
type AlertProvider struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	PrivacyNote string `json:"privacyNote,omitempty"`
	// Reason is set on excluded providers: "metered", "fallback" or "retention".
	Reason string `json:"reason,omitempty"`
}

// AlertVertical reports whether watches can run on a vertical and which
// provider types they would contact.
type AlertVertical struct {
	Vertical  Vertical        `json:"vertical"`
	Available bool            `json:"available"`
	Reason    string          `json:"reason,omitempty"`
	Providers []AlertProvider `json:"providers"`
	// Excluded lists provider types skipped for watches (paid, fallback-only or
	// terms that forbid storing results).
	Excluded []AlertProvider `json:"excluded"`
}

// AlertsStatus describes whether this installation can store and run watches.
type AlertsStatus struct {
	Available bool `json:"available"`
	// Reason is set when Available is false: "storage_unprotected".
	Reason     string          `json:"reason,omitempty"`
	Frequency  string          `json:"frequency"`
	MaxWatches int             `json:"maxWatches"`
	Verticals  []AlertVertical `json:"verticals"`
}

// AlertsSummary is the cheap unread badge payload.
type AlertsSummary struct {
	Watches int `json:"watches"`
	Unread  int `json:"unread"`
}

// AlertItem is one newly discovered link in the in-app inbox.
type AlertItem struct {
	ID         int64      `json:"id"`
	WatchID    int64      `json:"watchId"`
	Query      string     `json:"query"`
	Vertical   Vertical   `json:"vertical"`
	Title      string     `json:"title"`
	URL        string     `json:"url"`
	Host       string     `json:"host"`
	DisplayURL string     `json:"displayUrl"`
	Snippet    string     `json:"snippet"`
	Published  *time.Time `json:"published,omitempty"`
	FoundAt    time.Time  `json:"foundAt"`
	Read       bool       `json:"read"`
}

// AlertItemsResponse is one page of the inbox, newest first.
type AlertItemsResponse struct {
	Items  []AlertItem `json:"items"`
	Unread int         `json:"unread"`
	// LatestID is the newest item of the profile (any watch, read or not),
	// from the same snapshot as Unread.
	LatestID int64 `json:"latestId"`
	// More reports older items beyond this page (request them with before=<last item id>).
	More bool `json:"more,omitempty"`
}

// AlertReadInput marks items read: explicit IDs, or every item (optionally of one watch).
type AlertReadInput struct {
	IDs     []int64 `json:"ids,omitempty"`
	All     bool    `json:"all,omitempty"`
	WatchID int64   `json:"watchId,omitempty"`
}
