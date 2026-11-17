package pages

import (
	"sort"
	"strings"
	"unicode"
)

// MaxPageChars bounds the text taken from one page; three pages make the
// 4,500-character total the prompt allows.
const MaxPageChars = 1500

var stopWords = map[string]bool{
	"and": true, "are": true, "but": true, "can": true, "did": true, "does": true, "for": true,
	"from": true, "had": true, "has": true, "have": true, "how": true, "into": true, "its": true,
	"not": true, "the": true, "that": true, "their": true, "them": true, "then": true, "there": true,
	"these": true, "they": true, "this": true, "was": true, "were": true, "what": true, "when": true,
	"where": true, "which": true, "who": true, "why": true, "will": true, "with": true, "you": true,
	"your": true, "about": true, "should": true, "would": true, "could": true, "than": true,
}

// terms lower-cases s and splits it on anything that isn't a letter or a
// digit (so "v5.2" and "2024" still count), dropping one- and two-letter
// words and stop words.
func terms(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len([]rune(w)) > 2 && !stopWords[w] {
			out[w] = true
		}
	}
	return out
}

// Select picks the passages most relevant to question, up to MaxPageChars,
// returned in page order. Relevance is the number of distinct question terms
// a passage contains, plus a small bonus when the heading right above it
// matches. The first substantial passage is always kept: it usually says
// what the page is, even when the page is in another language.
func Select(question string, passages []Passage) []string {
	q := terms(question)
	type cand struct {
		i     int
		score float64
	}
	var cands []cand
	first := -1
	// The matching terms of the latest heading. The bonus covers its whole
	// section, not only the passage right under it: on real pages a heading
	// often introduces several short paragraphs.
	heading := 0
	for i, p := range passages {
		hits := 0
		for t := range terms(p.Text) {
			if q[t] {
				hits++
			}
		}
		if p.Heading {
			heading = hits
			continue
		}
		if first < 0 && !p.Code {
			first = i
		}
		score := float64(hits)
		if hits > 0 && heading > 0 {
			score += 0.5
		}
		if score > 0 || i == first {
			cands = append(cands, cand{i, score})
		}
	}
	if first < 0 {
		return nil
	}
	// The first passage goes in first, then the best, earliest first.
	sort.SliceStable(cands, func(a, b int) bool {
		if (cands[a].i == first) != (cands[b].i == first) {
			return cands[a].i == first
		}
		return cands[a].score > cands[b].score
	})
	var picked []int
	used := 0
	for _, c := range cands {
		n := len([]rune(passages[c.i].Text))
		if c.i == first && n > MaxPageChars {
			n = MaxPageChars
		}
		if used+n > MaxPageChars {
			continue
		}
		used += n
		picked = append(picked, c.i)
	}
	sort.Ints(picked)
	out := make([]string, len(picked))
	for k, i := range picked {
		out[k] = clipRunes(passages[i].Text, MaxPageChars)
	}
	return out
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
