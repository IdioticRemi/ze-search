package japanesetest

import (
	"regexp"
	"strings"
)

var reading = regexp.MustCompile(`\{([^|}]*)\|[^}]*\}`)

// Marked returns the lines of testdata/readings.txt, with readings marked as
// {kanji|reading}.
func Marked(file []byte) []string {
	var out []string
	for line := range strings.Lines(string(file)) {
		if line = strings.TrimSuffix(line, "\n"); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// Plain removes the marks.
func Plain(line string) string { return reading.ReplaceAllString(line, "$1") }

// Texts returns the plain lines of testdata/readings.txt.
func Texts(file []byte) []string {
	out := Marked(file)
	for i, line := range out {
		out[i] = Plain(line)
	}
	return out
}
