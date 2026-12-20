package server

import (
	"regexp"
	"strings"
)

var queryWords = regexp.MustCompile(`[\p{L}\p{N}]+`)

// Long phrases precede their suffixes. Unicode tokens provide word boundaries
// in the owner's languages (Go's regexp \b is ASCII-only).
var nearPhrases = []string{
	"bij mij in de buurt", "in meiner Nähe", "in der Nähe", "in de buurt",
	"close to me", "près de moi", "proche de moi", "à proximité",
	"around me", "near me", "nearby", "dichtbij",
}

// stripNearbyPhrase removes a "near me"-style phrase unless the query already
// names another location target. Used when an explicit map viewport replaces
// implicit proximity.
func stripNearbyPhrase(q string) (string, bool) {
	words := queryWords.FindAllStringIndex(q, -1)
	for _, phrase := range nearPhrases {
		parts := strings.Fields(phrase)
		for i := 0; i+len(parts) <= len(words); i++ {
			match := true
			for j, part := range parts {
				at := words[i+j]
				if !strings.EqualFold(q[at[0]:at[1]], part) {
					match = false
					break
				}
				if j > 0 && strings.TrimSpace(q[words[i+j-1][1]:at[0]]) != "" {
					match = false
					break
				}
			}
			if !match {
				continue
			}
			rest := strings.TrimSpace(q[:words[i][0]] + " " + q[words[i+len(parts)-1][1]:])
			rest = strings.Join(strings.Fields(rest), " ")
			// An additional location target wins over the implicit home area.
			if explicitPlace(rest) {
				return q, false
			}
			if len(queryWords.FindAllString(rest, -1)) == 0 {
				return "", true
			}
			return rest, true
		}
	}
	return q, false
}

func nearbyQuery(q, label string) (string, bool) {
	rest, matched := stripNearbyPhrase(q)
	if !matched {
		return q, false
	}
	if rest == "" || label == "" {
		return "", true
	}
	// The capped upstream experiment favoured "in" (60 nearby results)
	// over "near" (57) and a plain suffix (18).
	return rest + " in " + label, true
}

func explicitPlace(rest string) bool {
	words := queryWords.FindAllStringIndex(rest, -1)
	for i, at := range words {
		// A preposition needs a target and must be a standalone word, rather
		// than the “in” in walk-in/drive-in or an “in-store” modifier.
		if i+1 == len(words) || (at[0] > 0 && rest[at[0]-1] == '-') || (at[1] < len(rest) && rest[at[1]] == '-') {
			continue
		}
		switch strings.ToLower(rest[at[0]:at[1]]) {
		case "in", "near", "around", "at", "en", "à", "près", "proche", "nabij", "bij", "bei", "nähe", "van", "von":
			target := i + 1
			if target+1 < len(words) {
				switch strings.ToLower(rest[words[target][0]:words[target][1]]) {
				case "the", "this", "a", "an", "le", "la", "de", "het", "der", "den":
					target++
				}
			}
			// Time qualifiers are not another proximity target.
			switch strings.ToLower(rest[words[target][0]:words[target][1]]) {
			case "morning", "afternoon", "evening", "night", "matin", "soir", "ochtend", "middag", "avond", "morgen", "abend", "nacht":
				continue
			}
			return true
		}
	}
	return false
}
