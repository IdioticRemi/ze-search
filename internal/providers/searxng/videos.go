package searxng

import (
	"encoding/json"
	"strconv"
	"strings"
)

func scalarText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(string(raw))
}

func parseCount(raw json.RawMessage) int64 {
	s := scalarText(raw)
	if s == "" || strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// Engines send either integer seconds or m:ss / h:mm:ss. Malformed values
// stay unknown rather than allowing one engine's field to reject the page.
func parseDuration(raw json.RawMessage) int {
	s := scalarText(raw)
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0
	}
	var seconds int64
	for i, p := range parts {
		if p == "" || strings.IndexFunc(p, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return 0
		}
		n, err := strconv.ParseInt(p, 10, 32)
		if err != nil || (i > 0 && n >= 60) {
			return 0
		}
		seconds = seconds*60 + n
		if seconds > 1<<31-1 {
			return 0
		}
	}
	return int(seconds)
}
