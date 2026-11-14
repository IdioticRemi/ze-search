// Package bangs resolves `!shortcut` queries to redirect URLs and offers
// bang autocompletion.
//
// The built-in list is Kagi's community bang list (MIT licensed, see
// data/LICENSE.kagi-bangs), embedded at build time and refreshed with
// `go run ./tools/bangs-update`. User-defined bangs take precedence.
package bangs

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/IdioticRemi/ze-search/internal/api"
)

//go:embed data/kagi-bangs.json.gz
var kagiData []byte

// Reserved triggers are handled inside the app, never redirected.
var Reserved = map[string]bool{"ai": true}

// Featured triggers are suggested when the user has typed only "!".
var Featured = []string{"g", "w", "yt", "gh", "r", "ddg", "a", "imdb", "m", "so"}

var triggerRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

// ValidTrigger reports whether t is an acceptable custom bang trigger.
func ValidTrigger(t string) bool { return triggerRe.MatchString(t) && !Reserved[t] }

type flags struct{ openBase, encode, plus bool }

var defaultFlags = flags{openBase: true, encode: true, plus: true}

type entry struct {
	bang  api.Bang
	flags flags
}

// Index holds the built-in bangs.
type Index struct {
	byTrigger map[string]*entry
	triggers  []string // sorted, includes alias triggers
	entries   []*entry
}

var loadOnce = sync.OnceValues(func() (*Index, error) { return parse(kagiData) })

// Builtin returns the embedded Kagi bang index (parsed once).
func Builtin() (*Index, error) { return loadOnce() }

type kagiEntry struct {
	S   string   `json:"s"`
	D   string   `json:"d"`
	T   string   `json:"t"`
	U   string   `json:"u"`
	C   string   `json:"c"`
	TS  []string `json:"ts"`
	Fmt []string `json:"fmt"`
}

func parse(gz []byte) (*Index, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	var raw []kagiEntry
	if err := json.NewDecoder(zr).Decode(&raw); err != nil {
		return nil, err
	}
	ix := &Index{byTrigger: make(map[string]*entry, len(raw)*2)}
	for _, k := range raw {
		u, err := url.Parse(strings.ReplaceAll(k.U, "{{{s}}}", "q"))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || k.T == "" {
			continue
		}
		f := defaultFlags
		if k.Fmt != nil {
			f = flags{}
			for _, x := range k.Fmt {
				switch x {
				case "open_base_path":
					f.openBase = true
				case "url_encode_placeholder":
					f.encode = true
				case "url_encode_space_to_plus":
					f.plus = true
				}
			}
		}
		e := &entry{
			bang: api.Bang{
				Trigger:  strings.ToLower(k.T),
				Name:     k.S,
				Domain:   strings.TrimPrefix(k.D, "www."),
				Category: k.C,
				Source:   api.BangSourceKagi,
				URL:      strings.ReplaceAll(k.U, "{{{s}}}", "{q}"),
			},
			flags: f,
		}
		ix.entries = append(ix.entries, e)
		for _, t := range append([]string{k.T}, k.TS...) {
			t = strings.ToLower(t)
			if t == "" || Reserved[t] {
				continue
			}
			if _, dup := ix.byTrigger[t]; !dup {
				ix.byTrigger[t] = e
				ix.triggers = append(ix.triggers, t)
			}
		}
	}
	sort.Strings(ix.triggers)
	return ix, nil
}

// Len returns the number of built-in bangs.
func (ix *Index) Len() int { return len(ix.entries) }

func (ix *Index) lookup(trigger string, user []api.Bang) (api.Bang, flags, bool) {
	for _, b := range user {
		if b.Trigger == trigger {
			return b, defaultFlags, true
		}
	}
	if e, ok := ix.byTrigger[trigger]; ok {
		b := e.bang
		b.Trigger = trigger
		return b, e.flags, true
	}
	return api.Bang{}, flags{}, false
}

// Resolve finds a bang token (`!x` as the first or last word) in q and
// returns the redirect URL. A bare bang with no terms opens the site root.
func (ix *Index) Resolve(q string, user []api.Bang) (string, bool) {
	words := strings.Fields(q)
	if len(words) == 0 {
		return "", false
	}
	idx := -1
	switch {
	case isBang(words[0]):
		idx = 0
	case isBang(words[len(words)-1]):
		idx = len(words) - 1
	default:
		return "", false
	}
	trigger := strings.ToLower(strings.TrimPrefix(words[idx], "!"))
	if Reserved[trigger] {
		return "", false
	}
	b, f, ok := ix.lookup(trigger, user)
	if !ok {
		return "", false
	}
	rest := strings.Join(append(append([]string{}, words[:idx]...), words[idx+1:]...), " ")
	return expand(b.URL, rest, f), true
}

func expand(tmpl, query string, f flags) string {
	if query == "" && f.openBase {
		if u, err := url.Parse(strings.ReplaceAll(tmpl, "{q}", "")); err == nil {
			return u.Scheme + "://" + u.Host + "/"
		}
	}
	v := query
	if f.encode {
		v = url.QueryEscape(query)
		if !f.plus {
			v = strings.ReplaceAll(v, "+", "%20")
		}
	} else if f.plus {
		v = strings.ReplaceAll(query, " ", "+")
	}
	return strings.ReplaceAll(tmpl, "{q}", v)
}

func isBang(w string) bool { return len(w) > 1 && w[0] == '!' }

// Suggest returns bangs for a partially typed trigger (without the "!"),
// best matches first: exact trigger, shortest trigger prefixes, then names.
func (ix *Index) Suggest(prefix string, user []api.Bang, limit int) []api.Bang {
	prefix = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(prefix), "!"))
	out := make([]api.Bang, 0, limit)
	seen := map[string]bool{}
	add := func(b api.Bang) bool {
		if seen[b.Trigger] || len(out) >= limit {
			return len(out) < limit
		}
		seen[b.Trigger] = true
		out = append(out, b)
		return len(out) < limit
	}

	if prefix == "" {
		for _, b := range user {
			add(b)
		}
		for _, t := range Featured {
			if b, _, ok := ix.lookup(t, nil); ok && !add(b) {
				break
			}
		}
		return out
	}

	// User bangs first (exact, then prefix).
	for _, b := range user {
		if b.Trigger == prefix {
			add(b)
		}
	}
	for _, b := range user {
		if strings.HasPrefix(b.Trigger, prefix) {
			add(b)
		}
	}

	// Built-in trigger prefix matches, shortest first.
	i := sort.SearchStrings(ix.triggers, prefix)
	var cands []string
	for ; i < len(ix.triggers) && strings.HasPrefix(ix.triggers[i], prefix) && len(cands) < 500; i++ {
		cands = append(cands, ix.triggers[i])
	}
	sort.SliceStable(cands, func(a, b int) bool { return len(cands[a]) < len(cands[b]) })
	for _, t := range cands {
		// Suggest the canonical trigger even when an alias matched.
		b := ix.byTrigger[t].bang
		if !add(b) {
			return out
		}
	}

	// Then site names starting with the prefix ("!youtu" → YouTube).
	if len(prefix) >= 2 {
		for _, e := range ix.entries {
			if strings.HasPrefix(strings.ToLower(e.bang.Name), prefix) && !add(e.bang) {
				break
			}
		}
	}
	return out
}

// Search finds bangs by trigger, name, or domain (for the settings page).
func (ix *Index) Search(q string, user []api.Bang, limit int) []api.Bang {
	q = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(q), "!"))
	if q == "" {
		return ix.Suggest("", user, limit)
	}
	out := ix.Suggest(q, user, limit)
	seen := map[string]bool{}
	for _, b := range out {
		seen[b.Trigger] = true
	}
	for _, e := range ix.entries {
		if len(out) >= limit {
			break
		}
		if seen[e.bang.Trigger] {
			continue
		}
		if strings.Contains(strings.ToLower(e.bang.Name), q) || strings.Contains(e.bang.Domain, q) {
			seen[e.bang.Trigger] = true
			out = append(out, e.bang)
		}
	}
	return out
}

// Lookup resolves an exact trigger (or alias) to its bang, user bangs first.
// The returned bang keeps the trigger as typed.
func (ix *Index) Lookup(trigger string, user []api.Bang) (api.Bang, bool) {
	trigger = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(trigger), "!"))
	if trigger == "" || Reserved[trigger] {
		return api.Bang{}, false
	}
	b, _, ok := ix.lookup(trigger, user)
	return b, ok
}
