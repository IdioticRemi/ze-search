package japanese

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MaxQuery is the longest query considered, in characters.
const MaxQuery = 200

// Kind is what a query asks for.
type Kind int

const (
	// None is an ordinary search.
	None Kind = iota
	// Word is a query that is a single Japanese word: "猫".
	Word
	// RomajiWord could be a Japanese word in romaji: "arigatou". It could also
	// be a word of another language, so it needs a match that rules that out.
	RomajiWord
	// ToJapanese asks for the Japanese of Text: "cat in japanese".
	ToJapanese
	// ToEnglish asks for the English of a Japanese Text: "猫 in english". Romaji
	// needs the same care as RomajiWord: "manga in english".
	ToEnglish
)

// Request is a recognised query.
type Request struct {
	Kind Kind
	Text string
	// Whole is set when a question that was left out of Text could belong to
	// it, as in "what's up in japanese".
	Whole string
}

const say = `(?:(?:how (?:do|would|can) (?:you|i|we) (?:say|write)|how to (?:say|write)|what is the word for|what is|what's|translate|say)\s+)?`

var (
	toJapanese = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^` + say + `(.+?)\s+in japanese$`),
		regexp.MustCompile(`(?i)^translate\s+(.+?)\s+(?:in)?to japanese$`),
		regexp.MustCompile(`(?i)^japanese (?:word |phrase )?for\s+(.+)$`),
	}
	toEnglish = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^` + say + `(.+?)\s+in english$`),
		regexp.MustCompile(`(?i)^translate\s+(.+?)\s+(?:in)?to english$`),
	}
	inJapanese = regexp.MustCompile(`(?i)^(.+?)\s+in japanese$`)
	latinText  = regexp.MustCompile(`^[a-zāīūēōâîûêô' ]+$`)
)

// Recognize decides from its shape whether a query asks for a Japanese word.
// It never looks anything up: "best books in japanese" has the shape of a
// request, and is an ordinary search because no dictionary has "best books".
func Recognize(q string) Request {
	if utf8.RuneCountInString(q) > MaxQuery || !utf8.ValidString(q) {
		return Request{}
	}
	q = strings.TrimSpace(strings.TrimRight(strings.Join(strings.Fields(norm.NFC.String(q)), " "), "?？!！。. "))
	if strings.HasPrefix(q, "!") {
		return Request{}
	}
	match := func(patterns []*regexp.Regexp) string {
		for _, re := range patterns {
			if m := re.FindStringSubmatch(q); m != nil {
				return unquote(m[1])
			}
		}
		return ""
	}
	if text := match(toJapanese); text != "" {
		whole := ""
		if m := inJapanese.FindStringSubmatch(q); m != nil && unquote(m[1]) != text {
			if w := unquote(m[1]); strings.HasPrefix(strings.ToLower(w), "what") {
				whole = w // "say goodbye" is not about saying
			}
		}
		return Request{Kind: ToJapanese, Text: text, Whole: whole}
	}
	if text := match(toEnglish); text != "" {
		// "books in english" is a search, whatever the dictionary has.
		if HasJapanese(text) || isRomaji(text) {
			return Request{Kind: ToEnglish, Text: text}
		}
		return Request{}
	}
	switch text := unquote(q); {
	case isJapaneseWord(text):
		return Request{Kind: Word, Text: text}
	case isRomajiWord(text):
		return Request{Kind: RomajiWord, Text: text}
	}
	return Request{}
}

func unquote(s string) string {
	return strings.TrimSpace(strings.Trim(s, `"'“”‘’「」『』`))
}

// isJapaneseWord accepts unbroken text with kana or kanji. Digits and Latin
// letters may be part of it: 1人, Tシャツ.
func isJapaneseWord(s string) bool {
	return HasJapanese(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return !(isJapanese(r) || unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("ー・々〆", r))
	})
}

func isRomaji(s string) bool {
	s = strings.ToLower(s)
	return latinText.MatchString(s) && len(romajiReadings(s)) > 0
}

// isRomajiWord needs five letters: shorter ones are too often English.
func isRomajiWord(s string) bool {
	return !strings.Contains(s, " ") && utf8.RuneCountInString(s) >= 5 && isRomaji(s)
}
