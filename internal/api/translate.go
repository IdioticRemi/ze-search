package api

// Translation is what a search asks to translate, if it does.
type Translation struct {
	Text string `json:"text"`
	// From is a language code, or "auto" to let the service detect it.
	From string `json:"from"`
	To   string `json:"to"`
	// Held is set when nothing was searched, because the request was clear.
	Held bool `json:"held"`
	// Service is false when only the Japanese dictionary can answer.
	Service bool `json:"service"`
}

type TranslateRequest struct {
	Text string `json:"text"`
	From string `json:"from"`
	To   string `json:"to"`
}

type TranslationEngine string

const (
	TranslationEngineDictionary TranslationEngine = "dictionary"
	TranslationEngineService    TranslationEngine = "service"
)

// TranslateAnswer has either Text or Entries, depending on Engine.
type TranslateAnswer struct {
	Engine TranslationEngine `json:"engine"`
	// Text is plain text.
	Text string `json:"text"`
	// From is the detected language when the request said "auto" and the
	// service told, or else what was asked for.
	From    string          `json:"from"`
	To      string          `json:"to"`
	Entries []JapaneseEntry `json:"entries"`
}

// TranslateConfig is the installation's translation service.
type TranslateConfig struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type TranslateConfigInput struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type TranslateTestInput struct {
	URL string `json:"url"`
}

type TranslateTestResult struct {
	OK bool `json:"ok"`
	// Sample is Japanese, after a success.
	Sample  string `json:"sample,omitempty"`
	TookMs  int64  `json:"tookMs"`
	Message string `json:"message,omitempty"`
}
