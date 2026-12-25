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
	please        = `(?:して(?:ください|下さい|くれ)?|する)?`
)

var (
	// An ending typed right after Japanese: "ご覧下さい。in english".
	gluedEnding = regexp.MustCompile(`(?i)([` + japaneseScript + `。、！？」』])((?:in|into|to|en|auf|naar)(?: het)? ?(?:` +
		func() string {
			var names []string
			for _, p := range phrasings {
				names = append(names, p.names...)
			}
			return strings.Join(names, "|")
		}() + `))$`)
	gluedVerb = regexp.MustCompile(`(?i)^(translate)([「『` + japaneseScript + `])`)

	// 猫を英語に翻訳して, 猫を英訳
	japaneseVerb = regexp.MustCompile(`^(.+?)(?:(?:を|は)? ?(` + languageNames + `)(?:に|へ) ?(?:翻訳|訳)|を ?英訳)` + please + `$`)
	// 猫は英語で何と言う
	japaneseSay = regexp.MustCompile(`^(.+?)(?:は|って|を) ?(` + languageNames + `)で(?:は)? ?(?:何|なん)(?:と|て)(?:言う|いう|言います|いいます)(?:の|んですか|か)?$`)
	// 猫 英語で, 猫の英訳: also how things are searched for.
	japaneseAsk = regexp.MustCompile(`^(.+?)(?: |の)(?:(` + languageNames + `)(?:で|訳)|英訳)$`)

	languageName = regexp.MustCompile(`^(?:` + languageNames + `)$`)
	// japaneseTools is like tools, for text in Japanese.
	japaneseTools = regexp.MustCompile(`(?i)pdf|ファイル|サイト|ページ|動画|アプリ|画像|写真|文書|書類|字幕|ソフト|ツール|無料`)

	// sentenceEnd is how sentences end, and searches rarely do.
	sentenceEnd = regexp.MustCompile(`(?:です|でした|ます|ました|ません|ましょう|ください|下さい|だよ|だね|だった|んだ|だろう|でしょう|と思う|ている|てる|たい)[かねよ]?$`)

	// bareVerbs ask for a translation without saying into which language. It is
	// the language of the verb.
	bareVerbs = func() map[string]*regexp.Regexp {
		out := map[string]*regexp.Regexp{}
		for code, verb := range map[string]string{"en": enVerb, "fr": frVerb, "nl": nlAsk + nlVerb, "de": deAsk + deVerb} {
			out[code] = regexp.MustCompile(`(?i)^` + strings.TrimSuffix(verb, " ") + `(?: ?: ?| )(.+)$`)
		}
		return out
	}()
)

// unglue puts the space that the patterns expect between Japanese and the words
// around it.
func unglue(q string) string {
	return gluedVerb.ReplaceAllString(gluedEnding.ReplaceAllString(q, "$1 $2"), "$1 $2")
}

func japaneseCode(name string) string {
	if i := slices.Index(strings.Split(languageNames, "|"), name); i >= 0 {
		return Languages[i]
	}
	return "en" // 英訳
}

// inJapanese recognises requests that are phrased in Japanese.
func inJapanese(q string) (Request, bool) {
	for _, p := range []struct {
		re       *regexp.Regexp
		explicit bool
	}{{japaneseVerb, true}, {japaneseSay, true}, {japaneseAsk, false}} {
		m := p.re.FindStringSubmatch(q)
		if m == nil {
			continue
		}
		r := Request{Text: unquote(m[1]), From: Auto, To: japaneseCode(m[2]), Phrasing: "ja"}
		if HasJapanese(r.Text) {
			r.From = "ja"
		}
		// "日本語を英語に翻訳" is a search for a translator.
		if !strings.ContainsFunc(r.Text, unicode.IsLetter) || languageName.MatchString(r.Text) || r.From == r.To || operator.MatchString(r.Text) {
			return Request{}, false
		}
		if p.explicit {
			r.Clear = !japaneseTools.MatchString(r.Text) && !tools.MatchString(fold(r.Text))
		} else if r.From != "ja" {
			return Request{}, false
		} else {
			r.Clear = sentenceEnd.MatchString(r.Text)
		}
		r.Word = r.Clear
		return r, true
	}
	return Request{}, false
}

// withoutLanguage recognises "translate どうぞ": only for Japanese, because
// "translate pdf" is a search.
func withoutLanguage(q string) (Request, bool) {
	for code, re := range bareVerbs {
		m := re.FindStringSubmatch(q)
		if m == nil {
			continue
		}
		if text := unquote(m[1]); allJapanese(text) && !japaneseTools.MatchString(text) {
			return Request{Text: text, From: "ja", To: code, Phrasing: code, Clear: true, Word: true, Unnamed: true}, true
		}
	}
	return Request{}, false
}

// sentence recognises a Japanese sentence searched on its own, which may well be
// there to be understood. It is never clear, so it is searched as usual. typed
// still has the punctuation at its end.
func sentence(typed, q string) (Request, bool) {
	text := unquote(q)
	kana := strings.ContainsFunc(text, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana) })
	punctuated := utf8.RuneCountInString(text) >= 6 && strings.ContainsAny(typed, "。、！？")
	if !kana || !allJapanese(text) || operator.MatchString(text) || !punctuated && !sentenceEnd.MatchString(text) {
		return Request{}, false
	}
	return Request{Text: text, From: "ja", To: "en", Phrasing: "ja", Bare: true, Unnamed: true}, true
}
