package server

import (
	"regexp"
	"strings"
)

// Mirrors looksSensitiveQuery in web/src/lib/sensitive.ts. Both are tested
// against testdata/sensitive-queries.json, so add new patterns to all three.
var (
	base64URLRunRe = regexp.MustCompile(`[A-Za-z0-9_-]+`)
	sensitiveRes   = []*regexp.Regexp{
		// Account-key and claim-link parameters, and sign-in links.
		regexp.MustCompile(`(?i)(?:^|[\s/?&#])(?:k|t)=[A-Za-z0-9_-]{16,}`),
		regexp.MustCompile(`(?i)/(?:access|claim|invite|recover|setup)#`),
		// user:password@host
		regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]{0,30}://[^/\s:@]+:[^/\s@]+@`),
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`),
		// Also inside a longer name, as in DB_PASSWORD, and quoted, as in JSON.
		regexp.MustCompile(`(?i)(?:(?:\b|_)(?:password|passwd|passphrase|api[_-]?key|access[_-]?key|private[_-]?key|account[_ -]?key|recovery[_ -]?key|secret)|\b(?:invite[_ -]?token|claim[_ -]?token|token|auth_token|access_token))["']?\s*[:=]\s*(?:"(?:\\.|[^"\\]){4,200}"|'(?:\\.|[^'\\]){4,200}'|["']?[^\s"']{4,})`),
		// Code has many harmless names like pad_token, so the value has to look random.
		regexp.MustCompile(`(?i)_token["']?\s*[:=]\s*["']?(?:[A-Za-z_-]{1,200}[0-9]|[0-9]{1,200}[A-Za-z_-])[^\s"']*`),
		// Well-known key prefixes and JWTs.
		regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|(?:pk|sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`),
	}
)

// looksSensitive reports whether q contains an obvious credential, which must
// not be sent to autocomplete: the user hasn't chosen to search for it yet.
func looksSensitive(q string) bool {
	q = strings.Join(strings.Fields(q), " ")
	for _, run := range base64URLRunRe.FindAllString(q, -1) {
		// 43 characters is a 32-byte key, such as a ze-search account key.
		if len(run) == 43 && (run == q || charClasses(run) >= 2) {
			return true
		}
	}
	for _, re := range sensitiveRes {
		if re.MatchString(q) {
			return true
		}
	}
	return false
}

func charClasses(s string) int {
	n := 0
	for _, set := range []string{"abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789", "-_"} {
		if strings.ContainsAny(s, set) {
			n++
		}
	}
	return n
}
