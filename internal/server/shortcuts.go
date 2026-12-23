package server

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
)

const (
	maxShortcuts          = 8
	maxShortcutLabelRunes = 40
	maxShortcutTrigger    = 32
	maxShortcutURLRunes   = 2048
)

// cleanShortcuts returns the list normalized for storage, or why it is
// invalid. Whether a bang or lens still exists is not checked: a shortcut
// outlives its target and must not block saving the rest of the list.
func cleanShortcuts(in []api.Shortcut) ([]api.Shortcut, string) {
	if in == nil {
		return nil, "shortcuts must be a list"
	}
	if len(in) > maxShortcuts {
		return nil, "use at most 8 shortcuts"
	}
	out := make([]api.Shortcut, 0, len(in))
	for _, s := range in {
		c := api.Shortcut{Kind: s.Kind, Label: strings.TrimSpace(s.Label)}
		if n := utf8.RuneCountInString(c.Label); n < 1 || n > maxShortcutLabelRunes || strings.ContainsFunc(c.Label, unicode.IsControl) {
			return nil, "shortcut names must be 1 to 40 characters"
		}
		switch s.Kind {
		case api.ShortcutKindBang:
			c.Trigger = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s.Trigger), "!"))
			if !validShortcutTrigger(c.Trigger) {
				return nil, "invalid shortcut bang"
			}
		case api.ShortcutKindLens:
			if c.LensID = s.LensID; c.LensID <= 0 {
				return nil, "invalid shortcut lens"
			}
		case api.ShortcutKindLink:
			c.URL = strings.TrimSpace(s.URL)
			if problem := shortcutURLProblem(c.URL); problem != "" {
				return nil, problem
			}
		default:
			return nil, "unknown shortcut kind"
		}
		out = append(out, c)
	}
	return out, ""
}

// validShortcutTrigger is looser than bangs.ValidTrigger, which only covers
// custom bangs: built-in triggers include "c++", "b&n" and "köket".
func validShortcutTrigger(t string) bool {
	return t != "" && utf8.RuneCountInString(t) <= maxShortcutTrigger &&
		!strings.ContainsFunc(t, func(r rune) bool { return r == '!' || unicode.IsSpace(r) || unicode.IsControl(r) })
}

// shortcutURLProblem only checks the URL's shape. The browser opens it and the
// server never fetches it, so private and plain-http hosts are fine.
func shortcutURLProblem(raw string) string {
	const invalid = "enter a full http:// or https:// address"
	if utf8.RuneCountInString(raw) > maxShortcutURLRunes {
		return "shortcut addresses can be at most 2048 characters"
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return invalid
	}
	if u.User != nil {
		return "remove the username and password from the address"
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return invalid
		}
	}
	return ""
}
