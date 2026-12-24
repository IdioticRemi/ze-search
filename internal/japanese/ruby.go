package japanese

import (
	"slices"
	"strings"
	"unicode"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// isKanji also accepts the signs that are read as part of a kanji word: 時々,
// 三ヶ月, 〆切.
func isKanji(r rune) bool {
	return unicode.Is(unicode.Han, r) || strings.ContainsRune("々〆ヶヵ", r)
}

func hasKanji(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) || r == '〆' })
}

// ruby puts the reading of a word over its kanji only: 食べる read たべる is た
// over 食, and べる. When there is no way or more than one way to divide the
// reading, it goes over everything from the first to the last kanji instead of
// a guess: 大人 has おとな as a whole.
//
// The texts of the result always add up to word.
func ruby(word, reading string) []api.RubyText {
	if !hasKanji(word) || reading == "" {
		return []api.RubyText{{Text: word}}
	}
	// Digits belong to the kanji after them: 1人 is ひとり.
	var runs []string
	var kanji []bool
	for _, r := range word {
		k := isKanji(r) || unicode.IsDigit(r)
		if n := len(runs); n > 0 && kanji[n-1] == k {
			runs[n-1] += string(r)
		} else {
			runs, kanji = append(runs, string(r)), append(kanji, k)
		}
	}
	read := []rune(hiragana(reading))
	if ways := divide(runs, kanji, read, 2); len(ways) == 1 {
		out := make([]api.RubyText, len(runs))
		for i, run := range runs {
			out[i] = api.RubyText{Text: run}
			if kanji[i] {
				out[i].Reading = ways[0][i]
			}
		}
		return out
	}

	// Leave out the kana around the kanji if the reading has them too.
	first, last := slices.Index(kanji, true), len(runs)-1
	for !kanji[last] {
		last--
	}
	before, after := strings.Join(runs[:first], ""), strings.Join(runs[last+1:], "")
	middle, ok := strings.CutPrefix(string(read), hiragana(before))
	if ok {
		middle, ok = strings.CutSuffix(middle, hiragana(after))
	}
	if !ok || middle == "" {
		return []api.RubyText{{Text: word, Reading: string(read)}}
	}
	var out []api.RubyText
	if before != "" {
		out = append(out, api.RubyText{Text: before})
	}
	out = append(out, api.RubyText{Text: strings.Join(runs[first:last+1], ""), Reading: middle})
	if after != "" {
		out = append(out, api.RubyText{Text: after})
	}
	return out
}

// divide lists the ways, up to limit, to spread a reading over the runs of a
// word: kana runs are read as they are written, and a kanji has at least one
// kana.
func divide(runs []string, kanji []bool, read []rune, limit int) [][]string {
	if len(runs) == 0 {
		if len(read) == 0 {
			return [][]string{nil}
		}
		return nil
	}
	run := []rune(runs[0])
	least, most := len(run), len(run)
	if kanji[0] {
		most = len(read)
	}
	var out [][]string
	for n := least; n <= min(most, len(read)) && len(out) < limit; n++ {
		if !kanji[0] && string(read[:n]) != hiragana(runs[0]) {
			break
		}
		for _, rest := range divide(runs[1:], kanji[1:], read[n:], limit-len(out)) {
			out = append(out, append([]string{string(read[:n])}, rest...))
		}
	}
	return out
}
