package translate

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Japanese is typed without spaces, and is asked about in Japanese as well. The
// phrasings of the other languages don't fit either.

const (
	japaneseScript = `\p{Hiragana}\p{Katakana}\p{Han}ー々`
	// languageNames in Japanese, in the order of Languages.
	languageNames = `英語|フランス語|オランダ語|ドイツ語|スペイン語|イタリア語|ポルトガル語|日本語`
	please        = `(?:して(?:ください|下さい|くれ)?|する|す)?`
	// otherNames are not offered, but are translated from: "韓国語を英語に翻訳" is
	// a search for a translator.
	otherNames = `韓国語|中国語|外国語|[\p{Katakana}ー]+語`
)

var (
	// An ending typed right after Japanese: "ご覧下さい。in english".
	gluedEnding = regexp.MustCompile(`(?i)([` + japaneseScript + `。、！？」』）〜～♪…?!.)])((?:in|into|to|en|auf|ins|vers|naar)(?: het)? ?(?:` +
		func() string {
			var names []string
			for _, p := range phrasings {
				names = append(names, p.names...)
			}
			return strings.Join(names, "|")
		}() + `))$`)
	gluedVerb = regexp.MustCompile(`(?i)^(` + anyVerb + `)([「『` + japaneseScript + `])`)
	// "translate: どうぞ to english", also with the colon of a Japanese keyboard.
	verbColon = regexp.MustCompile(`(?i)^(` + anyVerb + `) ?[:：] ?`)
	// syntax is what only a search has. A link can be part of a sentence.
	syntax = regexp.MustCompile(`(?i)(?:^|\s)(?:!\S|-\S|(?:site|filetype|intitle|inurl|lang):)`)

	// どうぞ。英語で
	gluedAsk = regexp.MustCompile(`([。、！？!?」』…])((?:(?:` + languageNames + `)(?:で|訳)|英訳)$)`)

	// 猫を英語に翻訳して, 猫を英訳
	japaneseVerb = regexp.MustCompile(`^(.+?)(?:(?:を|は)? ?(` + languageNames + `)(?:に|へ) ?(?:翻訳|訳)|を ?英訳)` + please + `$`)
	// 猫は英語で何と言う, 猫は英語で何ですか
	japaneseSay = regexp.MustCompile(`^(.+?)(?:は|って|を) ?(` + languageNames + `)で(?:は)? ?(?:何|なん)(?:(?:と|て)(?:言う|いう|言います|いいます)(?:の|んですか|か)?|ですか|だろう)?$`)
	// 猫 英語で, 猫は英語で, お疲れ様です英語で, 猫の英訳: also how things are
	// searched for.
	japaneseAsk = regexp.MustCompile(`^(.+?)( |の|は|を|)(?:(` + languageNames + `)(で|訳)|英訳)$`)

	// sourceName is "日本語から" at the end of a text.
	sourceName   = regexp.MustCompile(`(?:を ?)?(` + languageNames + `|` + otherNames + `) ?から$`)
	languageName = regexp.MustCompile(`^(?:` + languageNames + `|` + otherNames + `)$`)
	// japaneseTools is like tools, for text in Japanese. It is the last word
	// of what is looked for: "名前を教えて" isn't about names.
	japaneseTools = regexp.MustCompile(`(?i)(?:pdf|ファイル|サイト|ページ|動画|アプリ|画像|写真|文書|書類|字幕|ソフト|ツール|文章|テキスト|音声|名前|論文|漫画|マンガ|アニメ|メール|ブラウザ|deepl|google|グーグル|自動|無料)(?:で|の)?$`)

	// sentenceEnd is how sentences end, and searches rarely do.
	sentenceEnd = regexp.MustCompile(`(?:です|でした|ます|ました|ません|ましょう|ください|下さい|だよ|だね|だった|んだ|だろう|でしょう|と思う|ている|てる|たい)[かねよ]{0,2}$`)
	// clause is a topic, object or subject with something said about it.
	clause = regexp.MustCompile(`.[はをが].{2,}|ない$|った$`)

	// bareVerbs ask for a translation without saying into which language. It is
	// the language of the verb.
	bareVerbs = func() map[string]*regexp.Regexp {
		out := map[string]*regexp.Regexp{}
		for code, verb := range map[string]string{"en": enVerb, "fr": frVerb, "nl": nlAsk + nlVerb, "de": deAsk + deVerb} {
			out[code] = regexp.MustCompile(`(?i)^` + verb + `(.+)$`)
		}
		return out
	}()
)

// anyVerb matches the verbs of all phrasings, without the space after them.
var anyVerb = func() string {
	verbs := []string{enVerb, frVerb, nlAsk + nlVerb, deAsk + deVerb}
	for i, verb := range verbs {
		verbs[i] = strings.TrimSuffix(verb, " ")
	}
	return `(?:` + strings.Join(verbs, "|") + `)`
}()

// unglue puts the space that the patterns expect between Japanese and the words
// around it.
func unglue(q string) string {
	q = gluedVerb.ReplaceAllString(verbColon.ReplaceAllString(q, "$1 "), "$1 $2")
	if !HasJapanese(q) {
		return q
	}
	return gluedAsk.ReplaceAllString(gluedEnding.ReplaceAllString(q, "$1 $2"), "$1 $2")
}

func japaneseCode(name string) string {
	if i := slices.Index(strings.Split(languageNames, "|"), name); i >= 0 {
		return Languages[i]
	}
	return "en" // 英訳
}

// isSentence reports whether text reads as something said, not as keywords.
func isSentence(text string) bool {
	trimmed := strings.TrimRight(text, "。！？!? ")
	return trimmed != text || sentenceEnd.MatchString(trimmed)
}

// forTool reports whether text names what a translator is looked for, as in
// "PDFを英語に翻訳". A sentence may well mention such a thing.
func forTool(text string) bool {
	return japaneseTools.MatchString(text) || !HasJapanese(text) && !isSentence(text) && tools.MatchString(fold(text))
}

// inJapanese recognises requests that are phrased in Japanese.
func inJapanese(q string) (Request, bool) {
	var text, name string
	var explicit, listed bool
	if m := japaneseVerb.FindStringSubmatch(q); m != nil {
		text, name, explicit = m[1], m[2], true
	} else if m := japaneseSay.FindStringSubmatch(q); m != nil {
		text, name, explicit = m[1], m[2], true
	} else if m := japaneseAsk.FindStringSubmatch(q); m != nil {
		text, name = m[1], m[3]
		// "の英訳" mostly looks for a published translation of a work.
		listed = m[2] == "の" && m[4] != "で"
		// Without anything in between, only after a sentence.
		if m[2] == "" && !isSentence(text) {
			return Request{}, false
		}
	} else {
		return Request{}, false
	}
	r := Request{From: Auto, To: japaneseCode(name), Phrasing: "ja"}
	if m := sourceName.FindStringSubmatchIndex(text); m != nil {
		if i := slices.Index(strings.Split(languageNames, "|"), text[m[2]:m[3]]); i >= 0 {
			r.From = Languages[i]
		}
		text = strings.TrimSpace(text[:m[0]])
	}
	r.Text = unquote(text)
	if r.From == Auto && HasJapanese(r.Text) {
		r.From = "ja"
	}
	// "日本語を英語に翻訳" is a search for a translator.
	if !strings.ContainsFunc(r.Text, unicode.IsLetter) || languageName.MatchString(r.Text) || r.From == r.To || syntax.MatchString(r.Text) || link.MatchString(r.Text) {
		return Request{}, false
	}
	switch {
	case explicit:
		// What is quoted is meant as it is.
		r.Clear = opened.MatchString(text) || !forTool(r.Text)
	case r.From != "ja":
		return Request{}, false
	default:
		r.Clear = !listed && isSentence(r.Text)
	}
	r.Word = r.Clear
	return r, true
}

// withoutLanguage recognises "translate どうぞ": only for Japanese, because
// "translate pdf" is a search.
func withoutLanguage(q string) (Request, bool) {
	for code, re := range bareVerbs {
		m := re.FindStringSubmatch(q)
		if m == nil {
			continue
		}
		text := unquote(m[1])
		// Hiragana makes it something said, whatever else it has in it: Latin
		// words, a link. Without, "translate -猫" is a search.
		if !syntax.MatchString(text) && !link.MatchString(text) && (hasHiragana(text) || allJapanese(text) && !operator.MatchString(text)) {
			return Request{Text: text, From: "ja", To: code, Phrasing: code, Clear: true, Word: true, Unnamed: true}, true
		}
	}
	return Request{}, false
}

func hasHiragana(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Hiragana, r) })
}

// sentence recognises a Japanese sentence searched on its own, which may well be
// there to be understood. It is never clear, so it is searched as usual, and can
// be generous. typed still has the punctuation at its end.
func sentence(typed, q string) (Request, bool) {
	text := unquote(q)
	punctuated := utf8.RuneCountInString(text) >= 3 && strings.ContainsAny(typed, "。、！？!?")
	// A search for a translator, which inJapanese turned down, is not a sentence.
	if !hasHiragana(text) || StartsWithVerb(q) || operator.MatchString(text) || japaneseVerb.MatchString(text) || !punctuated && !sentenceEnd.MatchString(text) && !clause.MatchString(text) {
		return Request{}, false
	}
	return Request{Text: text, From: "ja", To: "en", Phrasing: "ja", Bare: true, Unnamed: true}, true
}
