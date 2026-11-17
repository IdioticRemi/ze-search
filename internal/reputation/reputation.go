// Package reputation holds the bundled site reputation lists: other people's
// judgements about domains, mapped to our site tags. Every list is opt-in.
//
// The data is embedded at build time and refreshed by hand with
// `go run ./tools/reputation-update`. It is never fetched at runtime.
package reputation

import (
	"embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/IdioticRemi/ze-search/internal/api"
)

//go:embed data/*.json data/LICENSE.*
var dataFS embed.FS

// File is the on-disk format written by tools/reputation-update.
type File struct {
	Source    string `json:"source"`
	Licence   string `json:"licence"`
	Generated string `json:"generated"`
	// Revision identifies the upstream snapshot (wiki revisions, release version).
	Revision string                   `json:"revision"`
	Domains  map[string]api.DomainTag `json:"domains"`
}

// List is one bundled list, keyed by exact domain.
type List struct {
	Meta    api.TagList
	domains map[string]api.DomainTag
}

// Tag returns the list's tag for exactly this domain. Callers walk parents.
func (l *List) Tag(domain string) (api.DomainTag, bool) {
	t, ok := l.domains[domain]
	return t, ok
}

// Catalogue fixes the order, ids and copy shown in settings. The data file
// for each id is data/<id>.json.
var catalogue = []struct{ id, name, shortName, description string }{
	{
		"wikipedia-rsp", "Wikipedia perennial sources", "Wikipedia",
		"Wikipedia editors' consensus on citing a source. Deprecated sources are tagged Unreliable and generally reliable ones Trusted; the rest are left alone.",
	},
	{
		"bpc-paywalls", "Bypass Paywalls Clean", "Bypass Paywalls",
		"Sites a paywall-bypass browser extension supports. It includes registration walls and misses some hard paywalls.",
	},
}

var load = sync.OnceValues(func() ([]*List, error) {
	out := make([]*List, 0, len(catalogue))
	for _, c := range catalogue {
		b, err := dataFS.ReadFile("data/" + c.id + ".json")
		if err != nil {
			return nil, err
		}
		var f File
		if err := json.Unmarshal(b, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", c.id, err)
		}
		present := map[api.DomainTag]bool{}
		for _, t := range f.Domains {
			present[t] = true
		}
		tags := []api.DomainTag{}
		for _, t := range []api.DomainTag{api.DomainTagPaywall, api.DomainTagConsentWall, api.DomainTagUnreliable, api.DomainTagTrusted} {
			if present[t] {
				tags = append(tags, t)
			}
		}
		out = append(out, &List{
			Meta: api.TagList{
				ID: c.id, Name: c.name, ShortName: c.shortName, Description: c.description,
				Source: f.Source, Licence: f.Licence, Generated: f.Generated,
				Domains: len(f.Domains), Tags: tags,
			},
			domains: f.Domains,
		})
	}
	return out, nil
})

// All returns the bundled lists in display order. The data is validated by
// tests, so a load failure is a build defect.
func All() []*List {
	lists, err := load()
	if err != nil {
		panic("reputation: " + err.Error())
	}
	return lists
}

var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)

// ValidDomain reports whether d is a bare lower-case host name: no scheme,
// path, port, wildcard or "www." prefix. Tags apply to whole domains, so
// path-scoped list entries are not representable and must be dropped.
func ValidDomain(d string) bool {
	return len(d) <= 253 && domainRe.MatchString(d) && !strings.HasPrefix(d, "www.")
}

// Get returns the list with this id, or nil.
func Get(id string) *List {
	for _, l := range All() {
		if l.Meta.ID == id {
			return l
		}
	}
	return nil
}

// NewList builds an unbundled list, for tests of code that applies lists.
func NewList(id string, domains map[string]api.DomainTag) *List {
	return &List{Meta: api.TagList{ID: id, Domains: len(domains)}, domains: domains}
}
