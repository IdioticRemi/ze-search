package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func putShortcuts(list string) string {
	return `{"safeSearch":0,"language":"auto","shortcuts":` + list + `}`
}

func TestShortcutValidation(t *testing.T) {
	h, _, _ := newTestServer(t)
	link := func(u string) string { return `[{"kind":"link","label":"x","url":"` + u + `"}]` }
	bang := func(trigger string) string {
		return `[{"kind":"bang","label":"x","trigger":"` + trigger + `"}]`
	}
	eight := strings.TrimSuffix(strings.Repeat(`{"kind":"bang","label":"x","trigger":"w"},`, 8), ",")
	for _, tc := range []struct {
		name, list string
		want       string // stored list; "" means rejected
	}{
		{"empty", `[]`, `[]`},
		{"null", `null`, ""},
		{"eight", `[` + eight + `]`, `[` + eight + `]`},
		{"nine", `[` + eight + `,{"kind":"bang","label":"x","trigger":"w"}]`, ""},
		{"unknown kind", `[{"kind":"widget","label":"x"}]`, ""},
		{"no label", `[{"kind":"bang","label":"  ","trigger":"w"}]`, ""},
		{"long label", `[{"kind":"bang","label":"` + strings.Repeat("é", 41) + `","trigger":"w"}]`, ""},
		{"control in label", `[{"kind":"bang","label":"a\nb","trigger":"w"}]`, ""},
		{"normalized", `[{"kind":"bang","label":" Wiki ","trigger":"!W","url":"javascript:alert(1)","lensId":3}]`, `[{"kind":"bang","label":"Wiki","trigger":"w"}]`},
		{"built-in with symbols", bang("c++"), bang("c++")},
		{"no trigger", bang("!"), ""},
		{"trigger with space", bang("a b"), ""},
		{"deleted lens", `[{"kind":"lens","label":"x","lensId":999}]`, `[{"kind":"lens","label":"x","lensId":999}]`},
		{"no lens", `[{"kind":"lens","label":"x"}]`, ""},
		{"private http", link("http://192.168.1.5:8096/web"), link("http://192.168.1.5:8096/web")},
		{"single label", link("http://nas"), link("http://nas")},
		{"ipv6", link("http://[fd00::1]:80/"), link("http://[fd00::1]:80/")},
		{"credentials", link("https://me:pw@example.com/"), ""},
		{"username", link("https://me@example.com/"), ""},
		{"script", link("javascript:alert(1)"), ""},
		{"no scheme", link("example.com"), ""},
		{"no host", link("https:///x"), ""},
		{"only a port", link("https://:80/"), ""},
		{"port out of range", link("https://example.com:70000/"), ""},
		{"long url", link("https://example.com/" + strings.Repeat("a", 2048)), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := do(h, "PUT", "/api/prefs", putShortcuts(tc.list), sameOriginHdr)
			if tc.want == "" {
				if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"invalid_prefs"`) {
					t.Fatalf("got %d %s, want invalid_prefs", w.Code, w.Body)
				}
				return
			}
			if w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if got := do(h, "GET", "/api/prefs", "", nil).Body.String(); !strings.Contains(got, `"shortcuts":`+tc.want) {
				t.Fatalf("stored %s, want shortcuts %s", got, tc.want)
			}
		})
	}
}

func TestShortcutsSurviveOlderTabs(t *testing.T) {
	h, _, _ := newTestServer(t)
	labels := func() string {
		t.Helper()
		var p api.Prefs
		if err := json.Unmarshal(do(h, "GET", "/api/prefs", "", nil).Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range p.Shortcuts {
			out = append(out, s.Label)
		}
		return strings.Join(out, ",")
	}
	oldTab := func() {
		t.Helper()
		if w := do(h, "PUT", "/api/prefs", `{"safeSearch":1,"language":"auto"}`, sameOriginHdr); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	oldTab()
	if got := labels(); got != "Wikipedia,YouTube,GitHub,Reddit" {
		t.Fatalf("defaults = %q", got)
	}
	for _, tc := range []struct{ list, want string }{
		{`[{"kind":"link","label":"NAS","url":"http://nas/"}]`, "NAS"},
		{`[]`, ""},
	} {
		if w := do(h, "PUT", "/api/prefs", putShortcuts(tc.list), sameOriginHdr); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		oldTab()
		if got := labels(); got != tc.want {
			t.Fatalf("after an older tab saved: %q, want %q", got, tc.want)
		}
	}
}

func TestBangLookupFailureIsNotADeletion(t *testing.T) {
	h, _, _ := newTestServer(t)
	if w := do(h, "PUT", "/api/bangs/custom", `{"trigger":"zzmine","url":"https://example.com/?q={q}"}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/bangs/lookup?t=zzmine", nil).WithContext(ctx))
	if w.Code != 500 {
		t.Fatalf("failed read = %d, want 500", w.Code)
	}
	if w := do(h, "GET", "/api/bangs/lookup?t=zzmine", "", nil); w.Code != 200 {
		t.Fatalf("retry = %d %s", w.Code, w.Body)
	}
}
