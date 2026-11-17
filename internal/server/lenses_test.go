package server

import (
	"strings"
	"testing"
)

func TestRewriteLensQuery(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		domains    []string
		want       string
	}{
		{"single", "keyboard", []string{"reddit.com"}, "keyboard site:reddit.com"},
		{"several", "keyboard", []string{"reddit.com", "lobste.rs"}, "keyboard site:reddit.com OR site:lobste.rs"},
		{"existing", "keyboard site:example.com", []string{"reddit.com"}, "keyboard site:example.com"},
		{"negative existing", "keyboard -SITE:example.com", []string{"reddit.com"}, "keyboard -SITE:example.com"},
		{"long", strings.Repeat("q", 512), []string{strings.Repeat("a", 250) + ".com", strings.Repeat("b", 250) + ".com"}, strings.Repeat("q", 512)},
		{"no domains", "keyboard", nil, "keyboard"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := rewriteLensQuery(tt.text, tt.domains); got != tt.want || len(got) > 900 {
				t.Fatalf("got=%q want=%q", got, tt.want)
			}
		})
	}
}
