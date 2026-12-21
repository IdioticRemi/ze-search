package api

// CompareSource describes an enabled Web provider instance available for
// side-by-side ranking comparison. It never exposes endpoints, config, secrets,
// or management-only identifiers.
type CompareSource struct {
	ID              string          `json:"id"`
	Type            string          `json:"type"`
	Label           string          `json:"label"`
	UseMode         ProviderUseMode `json:"useMode"`
	Metered         bool            `json:"metered"`
	Cacheable       bool            `json:"cacheable"`
	DefaultSelected bool            `json:"defaultSelected"`
	CooldownSec     int             `json:"cooldownSec,omitempty"`
}

// CompareSourcesResponse is returned by GET /api/compare/sources.
type CompareSourcesResponse struct {
	Sources []CompareSource `json:"sources"`
}

// CompareRequest is the body of POST /api/compare.
type CompareRequest struct {
	Q              string    `json:"q"`
	Time           TimeRange `json:"time,omitempty"`
	Lang           string    `json:"lang,omitempty"`
	Lens           string    `json:"lens,omitempty"`
	Omit           string    `json:"omit,omitempty"`
	SourceIDs      []string  `json:"sourceIds"`
	OptInSourceIDs []string  `json:"optInSourceIds,omitempty"`
}

// CompareOverlapKind classifies whether a result URL appeared in multiple
// queried sources or only one.
type CompareOverlapKind string

const (
	CompareOverlapShared CompareOverlapKind = "shared"
	CompareOverlapUnique CompareOverlapKind = "unique"
)

// CompareResult is one row inside a single provider column.
type CompareResult struct {
	Result           Result             `json:"result"`
	Rank             int                `json:"rank"`
	ProviderRank     int                `json:"providerRank"`
	OverlapKey       string             `json:"overlapKey"`
	Overlap          CompareOverlapKind `json:"overlap"`
	MatchedSourceIDs []string           `json:"matchedSourceIds"`
	OtherRanks       map[string]int     `json:"otherRanks,omitempty"`
}

// CompareSourceState is the outcome of querying one source during comparison.
type CompareSourceState string

const (
	CompareSourceOK          CompareSourceState = "ok"
	CompareSourceEmpty       CompareSourceState = "empty"
	CompareSourceError       CompareSourceState = "error"
	CompareSourceRateLimited CompareSourceState = "rate_limited"
)

// CompareSourceResult holds the unmerged ranking column for one source.
type CompareSourceResult struct {
	SourceID     string             `json:"sourceId"`
	Type         string             `json:"type"`
	Label        string             `json:"label"`
	UseMode      ProviderUseMode    `json:"useMode"`
	Metered      bool               `json:"metered"`
	Cacheable    bool               `json:"cacheable"`
	State        CompareSourceState `json:"state"`
	Message      string             `json:"message,omitempty"`
	RetryAfterS  int                `json:"retryAfterS,omitempty"`
	TookMs       int64              `json:"tookMs"`
	Hidden       int                `json:"hidden,omitempty"`
	Omitted      int                `json:"omitted,omitempty"`
	Results      []CompareResult    `json:"results"`
	Degraded     []Degraded         `json:"degraded,omitempty"`
	OverlapCount int                `json:"overlapCount"`
	UniqueCount  int                `json:"uniqueCount"`
}

// CompareSummary summarizes overlap and source health across a comparison run.
type CompareSummary struct {
	TotalUniqueURLs  int `json:"totalUniqueUrls"`
	SharedURLs       int `json:"sharedUrls"`
	AllSourcesShared int `json:"allSourcesShared"`
	Succeeded        int `json:"succeeded"`
	Failed           int `json:"failed"`
	Empty            int `json:"empty"`
	QueriedCount     int `json:"queriedCount"`
}

// CompareResponse is returned by POST /api/compare.
type CompareResponse struct {
	Query   string                `json:"query"`
	TookMs  int64                 `json:"tookMs"`
	Sources []CompareSourceResult `json:"sources"`
	Summary CompareSummary        `json:"summary"`
}
