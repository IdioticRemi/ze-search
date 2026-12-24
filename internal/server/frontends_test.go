package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestFrontendValidation(t *testing.T) {
	h, _, _ := newTestServer(t)
	rule := func(site, origin string) string { return fmt.Sprintf(`{"site":%q,"origin":%q}`, site, origin) }
	many := func(n int) string {
		var rules []string
		for i := range n {
			rules = append(rules, rule(fmt.Sprintf("s%d.example", i), "http://nas"))
		}
		return strings.Join(rules, ",")
	}
	for _, tc := range []struct {
		name, list string
		want       string // stored list; "" means rejected
	}{
		{"empty", "", " "},
		{"twenty", many(20), many(20)},
		{"twenty-one", many(21), ""},
		{"normalized", rule(" https://WWW.YouTube.com/feed ", " HTTPS://Inv.Example:443/ "), rule("youtube.com", "https://inv.example")},
		{"alias", rule("youtu.be", "http://nas:3000"), rule("youtube.com", "http://nas:3000")},
		{"private address", rule("x.com", "http://192.168.1.5:80"), rule("x.com", "http://192.168.1.5")},
		{"ipv6", rule("x.com", "http://[fd00::1]:8080/"), rule("x.com", "http://[fd00::1]:8080")},
		{"own subdomain", rule("reddit.com", "https://old.reddit.com"), rule("reddit.com", "https://old.reddit.com")},
		{"lookalike destination", rule("x.com", "https://nitterx.com"), rule("x.com", "https://nitterx.com")},
		{"no site", rule("", "http://nas"), ""},
		{"top-level domain", rule("www.com", "http://nas"), ""},
		{"site is an address", rule("10.0.0.1", "http://nas"), ""},
		{"no scheme", rule("x.com", "nas:3000"), ""},
		{"script", rule("x.com", "javascript:alert(1)"), ""},
		{"credentials", rule("x.com", "https://me:pw@nas"), ""},
		{"path", rule("x.com", "https://nas/nitter"), ""},
		{"query", rule("x.com", "https://nas?"), ""},
		{"fragment", rule("x.com", "https://nas/#"), ""},
		{"port out of range", rule("x.com", "https://nas:70000"), ""},
		{"number as host", rule("x.com", "https://nas.123"), ""},
		{"host with symbols", rule("x.com", "https://na;s"), ""},
		{"duplicate", rule("x.com", "http://a") + "," + rule("twitter.com", "http://b"), ""},
		{"itself", rule("x.com", "https://www.x.com"), ""},
		{"itself by another name", rule("x.com", "https://twitter.com"), ""},
		{"loop", rule("a.example", "https://b.example") + "," + rule("b.example", "https://a.example"), ""},
		{"loop through a subdomain", rule("a.example", "https://mobile.twitter.com") + "," + rule("x.com", "http://a.example"), ""},
		{"port ends a chain", rule("a.example", "https://b.example:81") + "," + rule("b.example", "https://a.example"), rule("a.example", "https://b.example:81") + "," + rule("b.example", "https://a.example")},
		{"chain", rule("a.example", "https://b.example") + "," + rule("b.example", "https://c.example"), rule("a.example", "https://b.example") + "," + rule("b.example", "https://c.example")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","frontends":[`+tc.list+`]}`, sameOriginHdr)
			if tc.want == "" {
				if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"invalid_prefs"`) {
					t.Fatalf("got %d %s, want invalid_prefs", w.Code, w.Body)
				}
				return
			}
			if w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			want := `"frontends":[` + strings.TrimSpace(tc.want) + `]`
			if got := do(h, "GET", "/api/prefs", "", nil).Body.String(); !strings.Contains(got, want) {
				t.Fatalf("stored %s, want %s", got, want)
			}
		})
	}
}

func TestFrontendsSurviveOlderTabs(t *testing.T) {
	h, _, _ := newTestServer(t)
	const list = `"frontends":[{"site":"x.com","origin":"http://nas"}]`
	for _, fields := range []string{"," + list, ""} {
		if w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto"`+fields+`}`, sameOriginHdr); w.Code != 200 || !strings.Contains(w.Body.String(), list) {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}
