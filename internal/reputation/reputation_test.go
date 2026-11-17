package reputation

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func TestEmbeddedLists(t *testing.T) {
	lists := All()
	if len(lists) != len(catalogue) {
		t.Fatalf("lists = %d", len(lists))
	}
	for _, l := range lists {
		m := l.Meta
		if m.Source == "" || m.ShortName == "" || m.Licence == "" || len(m.Generated) != len("2006-01-02") || m.Domains < 100 || len(m.Tags) == 0 {
			t.Errorf("%s: incomplete metadata %+v", m.ID, m)
		}
		b, err := dataFS.ReadFile("data/" + m.ID + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dataFS.ReadFile("data/LICENSE." + m.ID); err != nil {
			t.Errorf("%s: licence file missing", m.ID)
		}
		// encoding/json keeps the last of duplicate keys, so walk the tokens.
		dec := json.NewDecoder(bytes.NewReader(b))
		seen := map[string]bool{}
		depth, isKey := 0, true
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			if d, ok := tok.(json.Delim); ok {
				depth += map[json.Delim]int{'{': 1, '}': -1}[d]
				continue
			}
			if depth == 2 { // inside "domains"
				if s, _ := tok.(string); isKey && seen[s] {
					t.Errorf("%s: duplicate domain %q", m.ID, s)
				} else if isKey {
					seen[s] = true
				}
				isKey = !isKey
			}
		}
		if len(seen) != m.Domains {
			t.Errorf("%s: counted %d domains, loaded %d", m.ID, len(seen), m.Domains)
		}
		for d, tag := range l.domains {
			if !ValidDomain(d) {
				t.Errorf("%s: invalid domain %q", m.ID, d)
			}
			switch tag {
			case api.DomainTagPaywall, api.DomainTagConsentWall, api.DomainTagUnreliable, api.DomainTagTrusted:
			default:
				t.Errorf("%s: unknown tag %q for %s", m.ID, tag, d)
			}
		}
	}
	if Get("wikipedia-rsp") == nil || Get("nope") != nil {
		t.Fatal("Get")
	}
}

func TestValidDomain(t *testing.T) {
	for d, want := range map[string]bool{
		"example.com": true, "news.bbc.co.uk": true, "dailym.ai": true, "a-b.de": true,
		"": false, "com": false, "www.example.com": false, "Example.com": false,
		"dw.com/en": false, "*.example.com": false, "example.com:443": false, "-a.com": false,
	} {
		if ValidDomain(d) != want {
			t.Errorf("ValidDomain(%q) = %v", d, !want)
		}
	}
}

// Lookups run for every result on every search, once per parent domain and
// enabled list, so they must stay plain map reads.
func BenchmarkLookup(b *testing.B) {
	lists := All()
	hosts := []string{"www.nytimes.com", "edition.cnn.com", "example.org", "sub.deep.dailymail.co.uk"}
	for b.Loop() {
		for _, h := range hosts {
			for d := h; d != ""; {
				for _, l := range lists {
					l.Tag(d)
				}
				_, rest, ok := strings.Cut(d, ".")
				if !ok {
					break
				}
				d = rest
			}
		}
	}
}
