package api

// JapaneseRequest carries the whole search query: the server decides whether
// it asks for a Japanese word.
type JapaneseRequest struct {
	Text string `json:"text"`
}

// JapaneseAnswer has no entries when the query doesn't ask for a Japanese
// word, the dictionary doesn't have it, or the feature is off.
type JapaneseAnswer struct {
	Entries []JapaneseEntry `json:"entries"`
}

// JapaneseEntry is one word or set phrase.
type JapaneseEntry struct {
	// Kanji is empty for words written in kana only.
	Kanji string `json:"kanji,omitempty"`
	Kana  string `json:"kana"`
	// Ruby is how the word is normally written, with the reading of its kanji.
	Ruby []RubyText `json:"ruby"`
	// Romaji is generated from Kana.
	Romaji string `json:"romaji"`
	// UsuallyKana marks words normally written in kana despite having kanji.
	UsuallyKana bool `json:"usuallyKana,omitempty"`
	// OtherReadings are further kana readings of Kanji.
	OtherReadings []string        `json:"otherReadings"`
	Senses        []JapaneseSense `json:"senses"`
}

type JapaneseSense struct {
	PartsOfSpeech []string `json:"partsOfSpeech"`
	Meanings      []string `json:"meanings"`
	// Notes say how the word is used, e.g. "polite" or "slang".
	Notes []string `json:"notes"`
}

type JapaneseProblem string

const (
	JapaneseProblemNetwork JapaneseProblem = "network"
	JapaneseProblemInvalid JapaneseProblem = "invalid"
	JapaneseProblemStorage JapaneseProblem = "storage"
)

// JapaneseStatus describes the optional Japanese dictionary download.
type JapaneseStatus struct {
	Enabled bool `json:"enabled"`
	// Updating is true while a download or a check for a newer one runs.
	Updating bool `json:"updating"`
	// Installed is true when lookups work, also after a failed update.
	Installed bool `json:"installed"`
	// Date is the day the installed dictionary was made, YYYY-MM-DD.
	Date      string `json:"date,omitempty"`
	Words     int    `json:"words,omitempty"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
	// Problem says why the last attempt failed; empty after a success.
	Problem JapaneseProblem `json:"problem,omitempty"`
	// Readings is true when the dictionary for readings above kanji is there.
	Readings bool `json:"readings"`
	// ReadingsProblem is like Problem, for that dictionary.
	ReadingsProblem JapaneseProblem `json:"readingsProblem,omitempty"`
}

type JapaneseSettingsInput struct {
	Enabled bool `json:"enabled"`
}

// RubyText is a piece of a word. Reading is hiragana to show over it, and empty
// when Text is kana or nothing certain is known.
type RubyText struct {
	Text    string `json:"text"`
	Reading string `json:"reading,omitempty"`
}

// ReadingsRequest asks how the kanji in a Japanese text are read.
type ReadingsRequest struct {
	Text string `json:"text"`
}

// ReadingsAnswer has the whole text, cut into words.
type ReadingsAnswer struct {
	// Available is false, without Words, when the dictionary for this isn't
	// installed.
	Available bool           `json:"available"`
	Words     []ReadingsWord `json:"words"`
}

type ReadingsWord struct {
	Ruby []RubyText `json:"ruby"`
	// Lookup is the dictionary form to look the word up with. It is empty for
	// particles, punctuation and other languages.
	Lookup string `json:"lookup,omitempty"`
}
