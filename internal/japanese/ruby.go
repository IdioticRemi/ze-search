package japanese

import (
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
// over 食, and べる. When there is no way to divide the reading, it goes over
// everything from the first to the last kanji: 大人 has おとな as a whole.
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
	if way := likeliest(runs, kanji, divide(runs, kanji, read, 8)); way != nil {
		out := make([]api.RubyText, len(runs))
		for i, run := range runs {
			out[i] = api.RubyText{Text: run}
			if kanji[i] {
				out[i].Reading = way[i]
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

// likeliest picks one of the ways to divide a reading. One word in a thousand
// has several: 飼い犬 is か and いぬ, or かい and ぬ. A kanji has two kana most of
// the time. If that doesn't tell, the first い is the one that is written out,
// but の belongs to the word before: 物の怪 is もの and け.
func likeliest(runs []string, kanji []bool, ways [][]string) []string {
	var best []string
	least := math.Inf(1)
	for _, way := range ways {
		cost := 0.0
		for i, run := range runs {
			if kanji[i] {
				cost += math.Abs(float64(utf8.RuneCountInString(way[i]))/float64(utf8.RuneCountInString(run)) - 2)
			}
		}
		if cost < least || cost == least && slices.Contains(runs, "の") {
			best, least = way, cost
		}
	}
	return best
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
