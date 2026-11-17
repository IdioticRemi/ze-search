package searxng

import (
	"strings"
	"time"
)

// Bing passes its source label through verbatim; only the observed absolute
// day/month/year shape is safe to interpret. Relative/localized text is ignored.
func parseNewsMetadata(s string) (*time.Time, string) {
	date, publisher, ok := strings.Cut(s, " | ")
	if !ok {
		return nil, ""
	}
	t, err := time.Parse("02/01/2006", strings.TrimSpace(date))
	if err != nil {
		return nil, ""
	}
	pub := cleanText(publisher)
	if t.Year() < 1995 || t.After(time.Now().Add(24*time.Hour)) {
		return nil, pub
	}
	return &t, pub
}
