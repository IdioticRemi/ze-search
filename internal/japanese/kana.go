package japanese

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/IdioticRemi/ze-search/internal/translate"
)

// HasJapanese reports whether s contains kana or kanji.
func HasJapanese(s string) bool { return translate.HasJapanese(s) }

func isJapanese(r rune) bool {
	return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han)
}

// hiragana turns katakana into hiragana, one rune for one rune.
func hiragana(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'ァ' && r <= 'ヶ' {
			return r - ('ァ' - 'ぁ')
		}
		return r
	}, s)
}

// foldJapanese maps spellings that should find each other to one key:
// katakana and hiragana, full and half width, with or without punctuation.
func foldJapanese(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || (unicode.IsPunct(r) && r != 'ー') || r == '~' {
			return -1
		}
		return unicode.ToLower(r)
	}, hiragana(norm.NFKC.String(s)))
}

// romajiToKana and kanaToRomaji are built from the same rows, so generated
// romaji can be typed back in.
var (
	romajiToKana = map[string]string{}
	kanaToRomaji = map[string]string{}
)

func init() {
	add := func(kana, romaji string, typed ...string) {
		kanaToRomaji[kana] = romaji
		for _, t := range append(typed, romaji) {
			if _, ok := romajiToKana[t]; !ok {
				romajiToKana[t] = kana
			}
		}
	}
	for _, row := range []struct{ kana, romaji string }{
		{"あ い う え お", "a i u e o"},
		{"か き く け こ", "ka ki ku ke ko"},
		{"が ぎ ぐ げ ご", "ga gi gu ge go"},
		{"さ し す せ そ", "sa shi su se so"},
		{"ざ じ ず ぜ ぞ", "za ji zu ze zo"},
		{"た ち つ て と", "ta chi tsu te to"},
		{"だ で ど", "da de do"},
		{"な に ぬ ね の", "na ni nu ne no"},
		{"は ひ ふ へ ほ", "ha hi fu he ho"},
		{"ば び ぶ べ ぼ", "ba bi bu be bo"},
		{"ぱ ぴ ぷ ぺ ぽ", "pa pi pu pe po"},
		{"ま み む め も", "ma mi mu me mo"},
		{"や ゆ よ", "ya yu yo"},
		{"ら り る れ ろ", "ra ri ru re ro"},
		{"わ ゔ", "wa vu"},
		// Sounds of loanwords.
		{"しぇ ちぇ じぇ", "she che je"},
		{"ふぁ ふぃ ふぇ ふぉ", "fa fi fe fo"},
		{"ゔぁ ゔぃ ゔぇ ゔぉ", "va vi ve vo"},
		{"つぁ つぃ つぇ つぉ", "tsa tsi tse tso"},
		{"うぃ うぇ", "wi we"},
	} {
		kana, romaji := strings.Fields(row.kana), strings.Fields(row.romaji)
		for i, k := range kana {
			add(k, romaji[i])
		}
	}
	for _, row := range []struct{ kana, romaji, typed string }{
		{"き", "ky", ""}, {"ぎ", "gy", ""}, {"し", "sh", "sy"}, {"じ", "j", "jy zy"}, {"ち", "ch", "ty cy"},
		{"に", "ny", ""}, {"ひ", "hy", ""}, {"び", "by", ""}, {"ぴ", "py", ""}, {"み", "my", ""}, {"り", "ry", ""},
	} {
		for small, vowel := range map[string]string{"ゃ": "a", "ゅ": "u", "ょ": "o"} {
			var typed []string
			for _, t := range strings.Fields(row.typed) {
				typed = append(typed, t+vowel)
			}
			add(row.kana+small, row.romaji+vowel, typed...)
		}
	}
	// Spellings that share a sound, and other ways to type a kana.
	add("を", "o", "wo")
	add("ぢ", "ji", "di")
	add("づ", "zu", "du", "dzu")
	add("てぃ", "ti")
	add("でぃ", "di")
	add("とぅ", "tu")
	add("どぅ", "du")
	add("うぉ", "wo")
	add("ゐ", "i")
	add("ゑ", "e")
	for typed, kana := range map[string]string{"si": "し", "ti": "ち", "tu": "つ", "hu": "ふ", "zi": "じ"} {
		romajiToKana[typed] = kana
	}
	for small, vowel := range map[string]string{"ぁ": "a", "ぃ": "i", "ぅ": "u", "ぇ": "e", "ぉ": "o", "ゃ": "ya", "ゅ": "yu", "ょ": "yo", "ゎ": "wa"} {
		kanaToRomaji[small] = vowel
	}
}

func isVowel(c byte) bool { return strings.IndexByte("aiueo", c) >= 0 }

// Romaji spells kana in Hepburn romaji with long vowels written out, the way
// people type them: ありがとう is "arigatou" and コーヒー "koohii".
func Romaji(kana string) string {
	rs := []rune(hiragana(norm.NFKC.String(kana)))
	var out strings.Builder
	double := false // after っ
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case 'っ':
			double = true
			continue
		case 'ー':
			if s := out.String(); s != "" && isVowel(s[len(s)-1]) {
				out.WriteByte(s[len(s)-1])
			}
			continue
		case '・':
			out.WriteByte(' ')
			continue
		}
		s := ""
		if i+1 < len(rs) {
			s = kanaToRomaji[string(rs[i:i+2])]
		}
		switch {
		case s != "":
			i++
		case rs[i] == 'ん':
			s = "n"
			if i+1 < len(rs) {
				if next := kanaToRomaji[string(rs[i+1])]; next != "" && (isVowel(next[0]) || next[0] == 'y') {
					s = "n'"
				}
			}
		default:
			if s = kanaToRomaji[string(rs[i])]; s == "" {
				s = string(rs[i])
			}
		}
		if double && s[0] >= 'a' && s[0] <= 'z' && !isVowel(s[0]) {
			if strings.HasPrefix(s, "ch") {
				out.WriteByte('t')
			} else {
				out.WriteByte(s[0])
			}
		}
		double = false
		out.WriteString(s)
	}
	return out.String()
}

// kanaFromRomaji converts typed romaji to hiragana. It returns false when s
// isn't romaji all the way through.
func kanaFromRomaji(s string) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		rest := s[i:]
		switch {
		case c == ' ' || c == '-' || c == '\'':
			i++
			continue
		case strings.HasPrefix(rest, "tch"), len(rest) > 1 && c == rest[1] && c >= 'a' && c <= 'z' && !isVowel(c) && c != 'n':
			out.WriteString("っ")
			i++
			continue
		case len(rest) > 1 && c == 'm' && (rest[1] == 'b' || rest[1] == 'p'): // "shimbun"
			out.WriteString("ん")
			i++
			continue
		}
		n := min(4, len(rest))
		for ; n > 0; n-- {
			if k, ok := romajiToKana[rest[:n]]; ok {
				out.WriteString(k)
				break
			}
		}
		if n == 0 {
			if c != 'n' {
				return "", false
			}
			out.WriteString("ん")
			n = 1
		}
		i += n
	}
	return out.String(), out.Len() > 0
}

// long vowels as people write them, and the kana spellings they can stand for.
var longVowels = []*strings.Replacer{
	strings.NewReplacer("ā", "aa", "ī", "ii", "ū", "uu", "ē", "ee", "ō", "ou", "â", "aa", "î", "ii", "û", "uu", "ê", "ei", "ô", "ou"),
	strings.NewReplacer("ā", "aa", "ī", "ii", "ū", "uu", "ē", "ei", "ō", "oo", "â", "aa", "î", "ii", "û", "uu", "ê", "ee", "ô", "oo"),
}

func normalRomaji(s string) string {
	return strings.ToLower(norm.NFC.String(strings.TrimSpace(s)))
}

// foldRomaji is the key of a romaji spelling.
func foldRomaji(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\'' {
			return -1
		}
		return r
	}, s)
}

// romajiReadings lists the hiragana s could stand for, likeliest first.
func romajiReadings(s string) []string {
	s = normalRomaji(s)
	var out []string
	add := func(k string) {
		for _, o := range out {
			if o == k {
				return
			}
		}
		out = append(out, k)
	}
	var kana []string
	for _, r := range longVowels {
		if k, ok := kanaFromRomaji(r.Replace(s)); ok {
			kana = append(kana, k)
		}
	}
	for _, k := range kana {
		add(k)
	}
	for _, k := range kana {
		add(withChouon(k)) // "koohii" and "kōhī" are こーひー
	}
	return out
}

// withChouon writes every long vowel with ー, as katakana words do.
func withChouon(kana string) string {
	rs := []rune(kana)
	var out strings.Builder
	last := byte(0) // vowel that the previous kana ends in
	for i, r := range rs {
		romaji := kanaToRomaji[string(r)]
		if i > 0 && len(romaji) == 1 && isVowel(romaji[0]) && (romaji[0] == last || romaji == "u" && last == 'o') {
			out.WriteRune('ー')
			continue
		}
		out.WriteRune(r)
		last = 0
		if romaji != "" {
			last = romaji[len(romaji)-1]
		}
	}
	return out.String()
}
