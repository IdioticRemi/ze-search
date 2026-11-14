package bangs

import (
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func mustIndex(t *testing.T) *Index {
	t.Helper()
	ix, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if ix.Len() < 5000 {
		t.Fatalf("only %d bangs loaded", ix.Len())
	}
	return ix
}

func TestResolve(t *testing.T) {
	ix := mustIndex(t)
	user := []api.Bang{{Trigger: "g", URL: "https://example.org/?q={q}", Source: api.BangSourceCustom}}
	cases := []struct {
		q, want string
		ok      bool
	}{
		{"!g a&b", "https://example.org/?q=a%26b", true}, // user bang overrides built-in
		{"rust !unknown-bang-xyz", "", false},
		{"what is !w in vim", "", false},
		{"!ai explain this", "", false},
		{"!", "", false},
	}
	for _, c := range cases {
		got, ok := ix.Resolve(c.q, user)
		if ok != c.ok || got != c.want {
			t.Errorf("Resolve(%q) = %q, %v; want %q, %v", c.q, got, ok, c.want, c.ok)
		}
	}

	for _, q := range []string{"!w rust lang", "rust lang !W"} {
		got, ok := ix.Resolve(q, nil)
		if !ok || !strings.Contains(got, "wikipedia.org") || !strings.Contains(got, "rust") {
			t.Errorf("Resolve(%q) = %q", q, got)
		}
	}
	if got, ok := ix.Resolve("!yt", nil); !ok || !strings.HasPrefix(got, "https://www.youtube.com/") || strings.Contains(got, "{q}") {
		t.Errorf("bare !yt = %q", got)
	}
}

func TestSuggest(t *testing.T) {
	ix := mustIndex(t)
	got := ix.Suggest("yt", nil, 5)
	if len(got) == 0 || got[0].Trigger != "yt" {
		t.Fatalf("Suggest(yt) = %+v", got)
	}
	user := []api.Bang{{Trigger: "ytm", Name: "Mine", Source: api.BangSourceCustom}}
	got = ix.Suggest("yt", user, 5)
	if got[0].Trigger != "ytm" && got[1].Trigger != "ytm" {
		t.Errorf("user bang should rank first: %+v", got[:2])
	}
	if len(ix.Suggest("", nil, 8)) == 0 {
		t.Error("featured bangs empty")
	}
}

func TestExpandFlags(t *testing.T) {
	if got := expand("https://x.org/s/{q}", "a b", flags{encode: true}); got != "https://x.org/s/a%20b" {
		t.Errorf("no plus: %q", got)
	}
	if got := expand("https://x.org/s?q={q}", "a b", defaultFlags); got != "https://x.org/s?q=a+b" {
		t.Errorf("plus: %q", got)
	}
	if got := expand("https://x.org/s?q={q}", "", defaultFlags); got != "https://x.org/" {
		t.Errorf("base: %q", got)
	}
}
