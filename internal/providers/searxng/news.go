package searxng

import (
	"strings"
	"time"
)

// Bing passes its source label through verbatim; only the observed absolute
// day/month/year shape is safe to interpret (assuming a day-first market).
// An unrecognized date must not discard the independently supplied publisher.
func parseNewsMetadata(s string) (*time.Time, string) {
	date, publisher, ok := strings.Cut(s, " | ")
	if !ok || strings.TrimSpace(date) == "" || cleanText(publisher) == "" {
		return nil, ""
	}
	t, err := time.Parse("02/01/2006", strings.TrimSpace(date))
	pub := cleanText(publisher)
	if err != nil {
		return nil, pub
	}
	if t.Year() < 1995 || t.After(time.Now().Add(24*time.Hour)) {
		return nil, pub
	}
	return &t, pub
}
