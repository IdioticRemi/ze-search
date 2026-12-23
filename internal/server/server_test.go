package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

type fakeProvider struct {
	calls       int
	maps        bool
	last        provider.Query
	corrections []string
	suggestions []string
	// suggested records every text that reached autocomplete.
	suggested []string
	infobox   *api.Infobox
}

func (f *fakeProvider) Verticals() []provider.Vertical {
	if f.maps {
		return []provider.Vertical{provider.VerticalWeb, provider.VerticalMaps}
	}
	return []provider.Vertical{provider.VerticalWeb, provider.VerticalImages, provider.VerticalNews, provider.VerticalVideos}
}

func (f *fakeProvider) Search(_ context.Context, q provider.Query) (*provider.Response, error) {
	f.calls++
	f.last = q
	if q.Vertical == provider.VerticalMaps {
		return &provider.Response{Results: []api.Result{
			{ID: "far", Kind: api.ResultKindPlace, Place: &api.PlaceInfo{Lat: 0, Lon: 0}},
			{ID: "second", Kind: api.ResultKindPlace, Place: &api.PlaceInfo{Lat: 51.1, Lon: 3.72}},
			{ID: "first", Kind: api.ResultKindPlace, Place: &api.PlaceInfo{Lat: 51.05, Lon: 3.72}},
		}}, nil
	}
	if q.Vertical == provider.VerticalVideos {
		return &provider.Response{Results: []api.Result{
			{ID: "v1", Kind: api.ResultKindVideo, Title: "Video", URL: "https://a.example.com/watch?v=A", Host: "a.example.com", Video: &api.VideoInfo{Thumbnail: "https://img.example.com/t.png"}},
			{ID: "v2", Kind: api.ResultKindVideo, Title: "Blocked", URL: "https://blocked.org/watch?v=B", Host: "blocked.org", Video: &api.VideoInfo{Thumbnail: "https://img.example.com/b.png"}},
			{ID: "v3", Kind: api.ResultKindVideo, Title: "No thumbnail", URL: "https://a.example.com/watch?v=C", Host: "a.example.com", Video: &api.VideoInfo{}},
		}}, nil
	}
	if q.Vertical == provider.VerticalImages {
		return &provider.Response{Results: []api.Result{
			{ID: "i1", Kind: api.ResultKindImage, Title: "Cat", URL: "https://a.example.com/cats", Host: "a.example.com",
				Image: &api.ImageInfo{Thumbnail: "https://img.example.com/t.png", Src: "https://img.example.com/full.png", OriginalURL: "https://img.example.com/full.png", Width: 800, Height: 600}},
			{ID: "i2", Kind: api.ResultKindImage, Title: "Blocked", URL: "https://blocked.org/x", Host: "blocked.org",
				Image: &api.ImageInfo{Thumbnail: "https://img.example.com/b.png", OriginalURL: "https://img.example.com/b.png"}},
		}}, nil
	}
	if q.Text == "listed" {
		// Both bundled lists tag nytimes.com.
		return &provider.Response{Results: []api.Result{
			{ID: "n", Kind: api.ResultKindWeb, Title: "N", URL: "https://www.nytimes.com/x", Host: "nytimes.com"},
		}}, nil
	}
	prev := ""
	if q.Cursor != "" {
		prev = "1"
	}
	return &provider.Response{
		Infobox:     f.infobox,
		Corrections: f.corrections,
		Suggestions: f.suggestions,
		Results: []api.Result{
			{ID: "1", Kind: api.ResultKindWeb, Title: "A", URL: "https://a.example.com/", Host: "a.example.com"},
			{ID: "2", Kind: api.ResultKindWeb, Title: "B", URL: "https://blocked.org/x", Host: "blocked.org"},
		},
		Next: "2",
		Prev: prev,
	}, nil
}

func (f *fakeProvider) Suggest(_ context.Context, text string) ([]string, error) {
	f.suggested = append(f.suggested, text)
	return []string{text + " one", text + " two"}, nil
}

// fakeImages serves a tiny PNG for img.example.com and fails otherwise
// (tests never touch the network).
type fakeImages struct{}

func (fakeImages) Get(_ context.Context, u string) ([]byte, http.Header, error) {
	if !strings.HasPrefix(u, "https://img.example.com/") && !strings.HasPrefix(u, "https://imgs.search.brave.com/") {
		return nil, nil, errors.New("unreachable")
	}
	var buf bytes.Buffer
	png.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)))
	return buf.Bytes(), nil, nil
}

// fakePages serves an article for a.example.com and the page text for a
// private-looking page; anything else fails as internal/fetch would refuse it.
type fakePages struct{}

func (fakePages) Get(_ context.Context, u string) ([]byte, http.Header, error) {
	if u != "https://a.example.com/" {
		return nil, nil, errors.New("fetch: redirect to non-https " + u)
	}
	b, err := os.ReadFile("../pages/testdata/article.html")
	return b, http.Header{"Content-Type": {"text/html"}}, err
}

const bootJS = `console.log("boot")`

func newTestServer(t *testing.T) (http.Handler, *fakeProvider, *store.Store) {
	t.Helper()
	return newTestServerWithRates(t, &fakeRates{})
}

// fakeRates serves the ECB fixture when ok, fails otherwise, and counts
// requests (tests never touch the network).
type fakeRates struct {
	ok    bool
	calls int
}

func (f *fakeRates) Get(context.Context, string) ([]byte, http.Header, error) {
	f.calls++
	if !f.ok {
		return nil, nil, errors.New("unreachable")
	}
	b, err := os.ReadFile("../rates/testdata/eurofxref-daily.xml")
	return b, nil, err
}

type fakePaywallFetcher struct {
	calls          atomic.Int32
	pages          map[string]string
	redirectTo     *url.URL
	beforeRedirect func(context.Context) error
}

func (f *fakePaywallFetcher) GetPrefix(ctx context.Context, rawURL string, _ func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error) {
	f.calls.Add(1)
	if f.redirectTo != nil {
		if err := f.beforeRedirect(ctx); err != nil {
			return fetch.PrefixResponse{}, err
		}
		if err := checkRedirect(f.redirectTo); err != nil {
			return fetch.PrefixResponse{}, err
		}
		f.calls.Add(1)
		rawURL = f.redirectTo.String()
	}
	if body, ok := f.pages[rawURL]; ok {
		return fetch.PrefixResponse{
			Body:     []byte(body),
			Header:   http.Header{"Content-Type": {"text/html; charset=utf-8"}},
			FinalURL: rawURL,
		}, nil
	}
	return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: http.StatusNotFound}
}

func newTestServerWithRates(t *testing.T, rg rates.Getter) (http.Handler, *fakeProvider, *store.Store) {
	t.Helper()
	h, fp, st, _ := newTestServerFull(t, rg, &fakePaywallFetcher{})
	return h, fp, st
}

func newTestServerFull(t *testing.T, rg rates.Getter, pg paywall.Getter) (http.Handler, *fakeProvider, *store.Store, *paywall.Service) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fp := &fakeProvider{}
	pub, _ := url.Parse("https://search.test")
	cfg := &config.Config{PublicURL: pub, Auth: config.AuthNone}
	assets := fstest.MapFS{
		"index.html":        {Data: []byte(`<html><head><script id="ze-boot">` + bootJS + `</script></head></html>`)},
		"assets/app-abc.js": {Data: []byte("x")},
		"favicon.svg":       {Data: []byte("<svg/>")},
	}
	aiSvc, err := ai.NewService(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	images := imgproxy.New([]byte(strings.Repeat("k", 32)), fakeImages{}, fakeImages{})
	pw := paywall.New(pg, time.Now)
	srv, err := New(cfg, st, nil, search.NewService([]provider.Instance{{ID: 1, Name: "fake", Provider: fp}}), favicon.NewService(st), aiSvc, images, rates.New(st, rg, time.Now), pages.New(fakePages{}), pw, assets)
	if err != nil {
		t.Fatal(err)
	}
	return srv.Handler(), fp, st, pw
}

func do(h http.Handler, method, target string, body string, hdr map[string]string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestShellAndCSP(t *testing.T) {
	h, _, _ := newTestServer(t)
	for _, p := range []string{"/", "/search?q=x", "/settings"} {
		w := do(h, "GET", p, "", nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "ze-boot") {
			t.Fatalf("%s: code %d", p, w.Code)
		}
		sum := sha256.Sum256([]byte(bootJS))
		want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
			t.Fatalf("CSP %q missing boot hash %s", csp, want)
		}
	}
	if w := do(h, "GET", "/assets/app-abc.js", "", nil); !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("assets should be immutable, got %q", w.Header().Get("Cache-Control"))
	}
	if w := do(h, "GET", "/missing.png", "", nil); w.Code != 404 {
		t.Errorf("missing file: %d", w.Code)
	}
	if w := do(h, "POST", "/", "", nil); w.Code != 405 {
		t.Errorf("POST /: %d", w.Code)
	}
}

func TestBangRedirect(t *testing.T) {
	h, _, _ := newTestServer(t)
	w := do(h, "GET", "/search?q=%21w+rust", "", nil)
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || !strings.Contains(loc, "wikipedia.org") || !strings.Contains(loc, "rust") {
		t.Fatalf("got %d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestSearchAPIAppliesDomainRulesAndCaches(t *testing.T) {
	h, fp, _ := newTestServer(t)

	w := do(h, "POST", "/api/domain-rules", `{"domain":"https://www.blocked.org/page","action":"block"}`, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if w.Code != 200 {
		t.Fatalf("create rule: %d %s", w.Code, w.Body)
	}

	for range 2 {
		w = do(h, "GET", "/api/search?q=hello", "", nil)
		if w.Code != 200 {
			t.Fatalf("search: %d %s", w.Code, w.Body)
		}
	}
	var resp api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Results) != 1 || resp.Results[0].Host != "a.example.com" {
		t.Fatalf("results = %+v", resp.Results)
	}
	if strings.Contains(w.Body.String(), `"effect"`) || strings.Contains(w.Body.String(), `"effectTag"`) || strings.Contains(w.Body.String(), `"effectSource"`) {
		t.Fatalf("ordinary result includes ranking metadata: %s", w.Body)
	}
	if resp.Next == "" {
		t.Error("expected next cursor")
	}
	if fp.calls != 1 {
		t.Errorf("provider called %d times, want 1 (cache)", fp.calls)
	}
	for _, tt := range []struct {
		action string
		first  string
		count  int
	}{
		{"pin", "blocked.org", 2}, {"raise", "blocked.org", 2}, {"lower", "a.example.com", 2}, {"block", "a.example.com", 1},
	} {
		t.Run(tt.action, func(t *testing.T) {
			w := do(h, "POST", "/api/domain-rules", `{"domain":"blocked.org","action":"`+tt.action+`"}`, sameOriginHdr)
			if w.Code != 200 {
				t.Fatalf("save: %d %s", w.Code, w.Body)
			}
			w = do(h, "GET", "/api/search?q=hello", "", nil)
			var got api.SearchResponse
			json.Unmarshal(w.Body.Bytes(), &got)
			if len(got.Results) != tt.count || got.Results[0].Host != tt.first {
				t.Fatalf("results=%+v", got.Results)
			}
			for _, r := range got.Results {
				if r.Host == "blocked.org" && (string(r.Rule) != tt.action || r.Effect != r.Rule || r.EffectTag != "" || r.EffectSource != r.Host) {
					t.Errorf("ranking metadata=%+v", r)
				}
			}
			if fp.calls != 1 {
				t.Fatal("rules purged cache")
			}
		})
	}
	if w := do(h, "POST", "/api/domain-rules", `{"domain":"example.com","action":"boost"}`, sameOriginHdr); w.Code != 400 {
		t.Errorf("invalid action: %d", w.Code)
	}

	if w := do(h, "GET", "/api/search?q=hello&page="+resp.Next, "", nil); w.Code != 200 || fp.calls != 2 {
		t.Errorf("page 2: %d calls=%d", w.Code, fp.calls)
	} else if !strings.Contains(w.Body.String(), `"prevFirst":true`) {
		t.Errorf("page 2 should lead back to the plain first page: %s", w.Body)
	}
	if w := do(h, "GET", "/api/search?q=hello&page=garbage!", "", nil); w.Code != 400 {
		t.Errorf("bad cursor: %d", w.Code)
	}
	if w := do(h, "GET", "/api/search", "", nil); w.Code != 400 {
		t.Errorf("missing q: %d", w.Code)
	}
	t.Run("tag effects after cache", func(t *testing.T) {
		h, fp, _ := newTestServer(t)
		for _, tt := range []struct {
			effect    string
			wantFirst string
			hidden    int
		}{
			{"label", "a.example.com", 0}, {"lower", "blocked.org", 0}, {"hide", "blocked.org", 1}, {"label", "a.example.com", 0},
		} {
			w := do(h, "PUT", "/api/domain-tags", `{"domain":"example.com","tags":["paywall"]}`, sameOriginHdr)
			if w.Code != 200 {
				t.Fatal(w.Body)
			}
			w = do(h, "PUT", "/api/prefs", `{"language":"auto","tagEffects":{"paywall":"`+tt.effect+`"}}`, sameOriginHdr)
			if w.Code != 200 {
				t.Fatal(w.Body)
			}
			w = do(h, "GET", "/api/search?q=hello", "", nil)
			var got api.SearchResponse
			json.Unmarshal(w.Body.Bytes(), &got)
			if got.Hidden != tt.hidden || got.Results[0].Host != tt.wantFirst {
				t.Fatalf("response=%+v", got)
			}
			for _, r := range got.Results {
				if r.Host == "a.example.com" && (len(r.Tags) != 1 || r.Tags[0] != api.DomainTagPaywall) {
					t.Fatalf("tags=%+v", r)
				}
			}
			if fp.calls != 1 {
				t.Fatal("changing effects purged search cache")
			}
		}
	})
}

func TestDomainTagsAndEffectsAPI(t *testing.T) {
	h, _, _ := newTestServer(t)
	for _, tt := range []struct {
		body string
		code int
	}{
		{`{"domain":"https://www.example.com/path","tags":["paywall","paywall"]}`, 200},
		{`{"domain":"a.example","tags":["trusted","consent-wall"]}`, 200},
		{`{"domain":"bad host","tags":["trusted"]}`, 400},
		{`{"domain":"example.com","tags":["unknown"]}`, 400},
		{`{"domain":"example.com","tags":["trusted","unreliable"]}`, 400},
		{`{"domain":"example.com","tags":["unreliable","trusted"]}`, 400},
		{`{"domain":"d.example","tags":[],"dismissed":["paywall","paywall"]}`, 200},
		// A tab from before lists sends no dismissed: the stored one stays.
		{`{"domain":"d.example","tags":["trusted"]}`, 200},
		{`{"domain":"example.com","tags":["paywall"],"dismissed":["paywall"]}`, 400},
		{`{"domain":"example.com","tags":[],"dismissed":["unknown"]}`, 400},
	} {
		if w := do(h, "PUT", "/api/domain-tags", tt.body, sameOriginHdr); w.Code != tt.code {
			t.Errorf("%s: %d %s", tt.body, w.Code, w.Body)
		}
	}
	w := do(h, "GET", "/api/domain-tags", "", nil)
	var tags []api.DomainTags
	json.Unmarshal(w.Body.Bytes(), &tags)
	if w.Code != 200 || len(tags) != 3 || tags[0].Domain != "a.example" || tags[2].Domain != "example.com" || len(tags[2].Tags) != 1 || len(tags[1].Tags) != 1 || len(tags[1].Dismissed) != 1 {
		t.Fatalf("tags=%+v code=%d", tags, w.Code)
	}
	if w := do(h, "PUT", "/api/domain-tags", `{"domain":"example.com","tags":[]}`, sameOriginHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	w = do(h, "GET", "/api/domain-tags", "", nil)
	json.Unmarshal(w.Body.Bytes(), &tags)
	if len(tags) != 2 {
		t.Fatal(tags)
	}
	for _, tt := range []struct{ input, want string }{
		{"https://www。пример.рф./article", "xn--e1afmkfd.xn--p1ai"},
		{"www.www.publisher.example", "www.publisher.example"},
	} {
		w := do(h, "PUT", "/api/domain-tags", fmt.Sprintf(`{"domain":%q,"tags":[],"dismissed":["paywall"]}`, tt.input), sameOriginHdr)
		var site api.DomainTags
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &site) != nil || site.Domain != tt.want || !slices.Equal(site.Dismissed, []api.DomainTag{api.DomainTagPaywall}) {
			t.Fatalf("%s: %d %s", tt.input, w.Code, w.Body)
		}
	}
	// Setting a dismissed tag without sending dismissed replaces the dismissal.
	if w := do(h, "PUT", "/api/domain-tags", `{"domain":"d.example","tags":["paywall"]}`, sameOriginHdr); w.Code != 200 || !strings.Contains(w.Body.String(), `"dismissed":[]`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/domain-tags", `{"domain":"example.com","tags":["trusted"]}`, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != 403 {
		t.Errorf("cross-site: %d", w.Code)
	}
	for _, tag := range []string{"paywall", "consent-wall", "unreliable", "trusted", "unknown"} {
		for _, effect := range []string{"label", "lower", "hide", "raise", "unknown"} {
			want := 400
			if tag != "unknown" && (effect == "label" || tag == "trusted" && effect == "raise" || tag != "trusted" && (effect == "lower" || effect == "hide")) {
				want = 200
			}
			w := do(h, "PUT", "/api/prefs", `{"language":"auto","tagEffects":{"`+tag+`":"`+effect+`"}}`, sameOriginHdr)
			if w.Code != want {
				t.Fatalf("%s/%s: %d %s", tag, effect, w.Code, w.Body)
			}
			if want == 200 {
				var p api.Prefs
				json.Unmarshal(w.Body.Bytes(), &p)
				if len(p.TagEffects) != 4 || p.TagEffects[api.DomainTag(tag)] != api.TagEffect(effect) {
					t.Fatal(p)
				}
			}
		}
	}
}

func TestReputationLists(t *testing.T) {
	h, fp, _ := newTestServer(t)
	w := do(h, "GET", "/api/tag-lists", "", nil)
	var lists []api.TagList
	json.Unmarshal(w.Body.Bytes(), &lists)
	if w.Code != 200 || len(lists) != 2 || lists[0].ID != "wikipedia-rsp" || lists[1].ID != "bpc-paywalls" || lists[1].Domains < 100 || lists[0].Licence != "CC BY-SA 4.0" {
		t.Fatalf("lists=%+v", lists)
	}
	for _, tt := range []struct {
		body  string
		code  int
		lists string
	}{
		{`{"language":"auto","tagLists":"bpc-paywalls"}`, 400, ""},
		// Ids a later build no longer bundles are dropped, not an error.
		{`{"language":"auto","tagLists":["nope","bpc-paywalls","bpc-paywalls"]}`, 200, "bpc-paywalls"},
		// A tab from before lists existed keeps the current choice.
		{`{"language":"auto"}`, 200, "bpc-paywalls"},
		{`{"language":"auto","tagLists":[]}`, 200, ""},
	} {
		w := do(h, "PUT", "/api/prefs", tt.body, sameOriginHdr)
		var p api.Prefs
		json.Unmarshal(w.Body.Bytes(), &p)
		if w.Code != tt.code || (tt.code == 200 && strings.Join(p.TagLists, ",") != tt.lists) {
			t.Errorf("%s: %d %v", tt.body, w.Code, p.TagLists)
		}
	}
	search := func() api.Result {
		t.Helper()
		var got api.SearchResponse
		json.Unmarshal(do(h, "GET", "/api/search?q=listed", "", nil).Body.Bytes(), &got)
		if len(got.Results) != 1 {
			t.Fatalf("response=%+v", got)
		}
		return got.Results[0]
	}
	for _, tt := range []struct {
		name   string
		prefs  string
		tags   string
		want   string
		listed int
	}{
		{"off by default", "", "", "", 0},
		{"both lists", `["bpc-paywalls","wikipedia-rsp","bpc-paywalls"]`, "", "paywall,trusted", 2},
		{"dismissed", "", `{"domain":"nytimes.com","tags":[],"dismissed":["paywall"]}`, "trusted", 2},
		{"owner tag", "", `{"domain":"nytimes.com","tags":["paywall"],"dismissed":[]}`, "paywall,trusted", 2},
		{"turned off", `[]`, `{"domain":"nytimes.com","tags":[],"dismissed":[]}`, "", 0},
	} {
		if tt.prefs != "" {
			w := do(h, "PUT", "/api/prefs", `{"language":"auto","tagLists":`+tt.prefs+`}`, sameOriginHdr)
			var p api.Prefs
			json.Unmarshal(w.Body.Bytes(), &p)
			if w.Code != 200 || len(p.TagLists) > 2 {
				t.Fatalf("%s: prefs %d %+v", tt.name, w.Code, p)
			}
		}
		if tt.tags != "" {
			if w := do(h, "PUT", "/api/domain-tags", tt.tags, sameOriginHdr); w.Code != 200 {
				t.Fatalf("%s: %s", tt.name, w.Body)
			}
		}
		r := search()
		var got []string
		for _, tag := range r.Tags {
			got = append(got, string(tag))
		}
		if strings.Join(got, ",") != tt.want || len(r.ListTags) != tt.listed {
			t.Errorf("%s: tags=%v listed=%+v", tt.name, r.Tags, r.ListTags)
		}
		var effect api.DomainAction
		var cause api.DomainTag
		var source string
		if strings.Contains(tt.want, "trusted") {
			effect, cause = api.DomainActionRaise, api.DomainTagTrusted
			source = "wikipedia-rsp"
		}
		if r.Effect != effect || r.EffectTag != cause || r.EffectSource != source || r.Rule != "" {
			t.Errorf("%s: ranking metadata=%+v", tt.name, r)
		}
	}
	if fp.calls != 1 {
		t.Fatalf("lists changed the cached search: %d calls", fp.calls)
	}
}

func TestImageSearchIsProxied(t *testing.T) {
	h, _, _ := newTestServer(t)
	do(h, "POST", "/api/domain-rules", `{"domain":"blocked.org","action":"block"}`, map[string]string{"Sec-Fetch-Site": "same-origin"})

	var resp api.SearchResponse
	for range 2 { // the second answer comes from the cache: URLs must not be wrapped twice
		w := do(h, "GET", "/api/search?q=cats&type=images", "", nil)
		if w.Code != 200 {
			t.Fatalf("search: %d %s", w.Code, w.Body)
		}
		resp = api.SearchResponse{}
		json.Unmarshal(w.Body.Bytes(), &resp)
		if len(resp.Results) != 1 || resp.Results[0].Image == nil {
			t.Fatalf("results = %+v", resp.Results)
		}
		img := resp.Results[0].Image
		thumb, _ := url.Parse(img.Thumbnail)
		if thumb.Path != imgproxy.Path || thumb.Query().Get("u") != "https://img.example.com/t.png" || !strings.HasPrefix(img.Src, imgproxy.Path+"?") {
			t.Fatalf("image not proxied exactly once: %+v", img)
		}
		if img.OriginalURL != "https://img.example.com/full.png" {
			t.Errorf("original link = %q", img.OriginalURL)
		}
	}

	thumb := resp.Results[0].Image.Thumbnail
	w := do(h, "GET", thumb, "", map[string]string{"Sec-Fetch-Site": "same-origin"})
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("proxy: %d %v", w.Code, w.Header())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, max-age=86400" {
		t.Errorf("thumbnail Cache-Control = %q", cc)
	}
	// Brave-served thumbnails are Brave Search Results: never cached, even by the browser.
	brave := imgproxy.New([]byte(strings.Repeat("k", 32)), nil, nil).URL(imgproxy.Thumb, "https://imgs.search.brave.com/t.png")
	if w := do(h, "GET", brave, "", map[string]string{"Sec-Fetch-Site": "same-origin"}); w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("brave thumbnail: %d Cache-Control=%q", w.Code, w.Header().Get("Cache-Control"))
	}
	for name, c := range map[string]struct {
		target string
		site   string
		code   int
	}{
		"cross-site embed": {thumb, "cross-site", 403},
		"tampered url":     {strings.Replace(thumb, "t.png", "x.png", 1), "same-origin", 403},
		"mode swapped":     {strings.Replace(thumb, "m=t", "m=f", 1), "same-origin", 403},
	} {
		if w := do(h, "GET", c.target, "", map[string]string{"Sec-Fetch-Site": c.site}); w.Code != c.code {
			t.Errorf("%s: %d, want %d", name, w.Code, c.code)
		}
	}
	if w := do(h, "GET", "/api/search?q=cats&type=unknown", "", nil); w.Code != 400 {
		t.Errorf("unknown type: %d", w.Code)
	}
	if w := do(h, "GET", "/api/ai/answer?q=cats&type=images", "", nil); w.Code != 400 {
		t.Errorf("AI on images: %d", w.Code)
	}
}

func TestNewsSearch(t *testing.T) {
	h, fp, _ := newTestServer(t)
	do(h, "POST", "/api/domain-rules", `{"domain":"blocked.org","action":"block"}`, sameOriginHdr)
	w := do(h, "GET", "/api/search?q=space&type=news&time=week", "", nil)
	var resp api.SearchResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || len(resp.Results) != 1 || resp.Hidden != 1 || fp.last.Vertical != provider.VerticalNews || fp.last.TimeRange != api.TimeRangeWeek {
		t.Fatalf("response=%s query=%+v", w.Body, fp.last)
	}
	if w := do(h, "GET", "/api/ai/answer?q=space&type=news", "", nil); w.Code != 400 {
		t.Fatal("AI accepted news")
	}
}

func TestVideoSearchIsProxied(t *testing.T) {
	h, fp, _ := newTestServer(t)
	do(h, "POST", "/api/domain-rules", `{"domain":"blocked.org","action":"block"}`, sameOriginHdr)
	for range 2 {
		w := do(h, "GET", "/api/search?q=space&type=videos&time=week", "", nil)
		var resp api.SearchResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || len(resp.Results) != 2 || resp.Hidden != 1 {
			t.Fatalf("response: %d %s", w.Code, w.Body)
		}
		u, _ := url.Parse(resp.Results[0].Video.Thumbnail)
		if u.Path != imgproxy.Path || u.Query().Get("u") != "https://img.example.com/t.png" || u.Query().Get("s") == "" {
			t.Fatal("thumbnail not signed exactly once")
		}
		if resp.Results[1].Video.Thumbnail != "" {
			t.Fatal("missing thumbnail must remain empty")
		}
	}
	if fp.calls != 1 || fp.last.Vertical != provider.VerticalVideos || fp.last.TimeRange != api.TimeRangeWeek {
		t.Fatalf("calls=%d query=%+v", fp.calls, fp.last)
	}
	if w := do(h, "GET", "/api/ai/answer?q=space&type=videos", "", nil); w.Code != 400 {
		t.Fatal("AI accepted videos")
	}
}

func TestHomeAreaSearch(t *testing.T) {
	for _, tc := range []struct {
		name, q, vertical string
		home              bool
		upstream          string
		count             int
		hint              string
	}{
		{"rewrite", "pharmacy near me", "maps", true, "pharmacy in Ghent", 2, ""},
		{"missing", "pharmacy near me", "maps", false, "", 0, "home_area_required"},
		{"phrase alone", "near me", "maps", true, "", 0, ""},
		{"web unchanged", "pharmacy near me", "web", true, "pharmacy near me", 2, ""},
		{"explicit place", "pharmacy near me in antwerp", "maps", true, "pharmacy near me in antwerp", 3, ""},
		{"no home explicit place", "pharmacy near me in antwerp", "maps", false, "pharmacy near me in antwerp", 3, ""},
		{"ordinary maps", "pharmacy antwerp", "maps", true, "pharmacy antwerp", 3, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, fp, st := newTestServer(t)
			fp.maps = true
			prefs := store.DefaultPrefs()
			if tc.home {
				prefs.HomeArea = &api.HomeArea{Label: "Ghent", Lat: 51.05, Lon: 3.72}
			}
			if err := st.SetPrefs(context.Background(), store.OwnerID, prefs); err != nil {
				t.Fatal(err)
			}
			w := do(h, "GET", "/api/search?"+url.Values{"q": {tc.q}, "type": {tc.vertical}}.Encode(), "", nil)
			var resp api.SearchResponse
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if resp.Query != tc.q || resp.Hint != tc.hint || len(resp.Results) != tc.count {
				t.Fatalf("response=%+v", resp)
			}
			if tc.upstream == "" {
				if fp.calls != 0 {
					t.Fatal("unexpected upstream lookup")
				}
			} else if fp.calls != 1 || fp.last.Text != tc.upstream {
				t.Fatalf("calls=%d upstream=%q", fp.calls, fp.last.Text)
			}
			if tc.name == "rewrite" && (resp.Results[0].ID != "first" || resp.Results[0].Place.DistanceM == nil) {
				t.Fatal("nearby order/distance missing")
			}
			if tc.name == "ordinary maps" && resp.Results[0].ID != "far" {
				t.Fatal("ordinary maps reordered")
			}
			if strings.Contains(fp.last.Text, "51.05") || strings.Contains(fp.last.Text, "3.72") {
				t.Fatal("coordinates escaped upstream")
			}
		})
	}
}

func TestHomeAreaPrefsValidation(t *testing.T) {
	h, _, _ := newTestServer(t)
	for _, tc := range []struct {
		name, home string
		valid      bool
	}{
		{"clear", "null", true},
		{"trim", `{"label":" Ghent ","lat":51,"lon":3,"countryCode":"BE"}`, true},
		{"limits", `{"label":"東京","lat":-90,"lon":180}`, true},
		{"empty", `{"label":"  ","lat":0,"lon":0}`, false},
		{"long", `{"label":"` + strings.Repeat("é", 81) + `","lat":0,"lon":0}`, false},
		{"80 runes", `{"label":"` + strings.Repeat("é", 80) + `","lat":0,"lon":0}`, true},
		{"control", `{"label":"Gh\nent","lat":0,"lon":0}`, false},
		{"latitude", `{"label":"Ghent","lat":90.1,"lon":0}`, false},
		{"longitude", `{"label":"Ghent","lat":0,"lon":-180.1}`, false},
		{"country", `{"label":"Ghent","lat":0,"lon":0,"countryCode":"Belgium"}`, false},
		{"invalid UTF-8", `{"label":"` + string([]byte{0xff}) + `","lat":0,"lon":0}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","homeArea":`+tc.home+`}`, map[string]string{"Sec-Fetch-Site": "same-origin"})
			if tc.valid {
				if w.Code != 200 {
					t.Fatalf("%d %s", w.Code, w.Body)
				}
				get := do(h, "GET", "/api/prefs", "", nil)
				if get.Body.String() != w.Body.String() {
					t.Fatal("home area did not round trip")
				}
				if tc.name == "trim" && !strings.Contains(w.Body.String(), `"label":"Ghent"`) {
					t.Fatal("label untrimmed")
				}
			} else if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"invalid_prefs"`) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
	if validHomeArea(api.HomeArea{Label: string([]byte{0xff}), Lat: 0, Lon: 0}) {
		t.Fatal("invalid UTF-8 accepted")
	}
	for _, h := range []api.HomeArea{{Label: "Ghent", Lat: math.NaN()}, {Label: "Ghent", Lon: math.Inf(1)}} {
		if validHomeArea(h) {
			t.Fatal("non-finite coordinate accepted")
		}
	}
}

func TestCrossSiteMutationRejected(t *testing.T) {
	h, _, _ := newTestServer(t)
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		path := "/api/lenses"
		if method != "POST" {
			path += "/1"
		}
		if w := do(h, method, path, `{"name":"Forums","domains":["example.com"]}`, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != 403 {
			t.Fatalf("cross-site lens %s: %d", method, w.Code)
		}
	}
	w := do(h, "PUT", "/api/prefs", `{"safeSearch":2,"language":"en","openInNewTab":true,"favicons":true,"suggestions":true}`,
		map[string]string{"Sec-Fetch-Site": "cross-site"})
	if w.Code != 403 {
		t.Fatalf("cross-site PUT: %d", w.Code)
	}
	w = do(h, "PUT", "/api/prefs", `{"safeSearch":2,"language":"en","openInNewTab":true,"favicons":true,"suggestions":true}`,
		map[string]string{"Sec-Fetch-Site": "same-origin"})
	if w.Code != 200 {
		t.Fatalf("same-origin PUT: %d %s", w.Code, w.Body)
	}
	for _, enabled := range []bool{true, false} {
		prefs := store.DefaultPrefs()
		prefs.PlacesInWeb = enabled
		body, _ := json.Marshal(prefs)
		w = do(h, "PUT", "/api/prefs", string(body), map[string]string{"Sec-Fetch-Site": "same-origin"})
		if w.Code != 200 {
			t.Fatalf("save preference: %d %s", w.Code, w.Body)
		}
		w = do(h, "GET", "/api/prefs", "", nil)
		var got api.Prefs
		json.Unmarshal(w.Body.Bytes(), &got)
		if got.PlacesInWeb != enabled {
			t.Fatalf("places preference did not round-trip: %+v", got)
		}
	}
}

func TestSuggestAndOpenSearch(t *testing.T) {
	h, _, _ := newTestServer(t)
	w := do(h, "GET", "/suggest?q=go", "", nil)
	if w.Header().Get("Content-Type") != "application/x-suggestions+json" || !strings.Contains(w.Body.String(), `["go",["go one","go two"]]`) {
		t.Fatalf("suggest: %q %s", w.Header().Get("Content-Type"), w.Body)
	}
	w = do(h, "GET", "/opensearch.xml", "", nil)
	if !strings.Contains(w.Body.String(), `template="https://search.test/search?q={searchTerms}"`) {
		t.Fatalf("opensearch: %s", w.Body)
	}
}

// The address bar calls /suggest directly, so the server must keep credentials
// away from autocomplete whatever the web app does.
func TestSuggestNeverForwardsCredentials(t *testing.T) {
	b, err := os.ReadFile("testdata/sensitive-queries.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct{ Sensitive, Ordinary []string }
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Sensitive) == 0 || len(cases.Ordinary) == 0 {
		t.Fatal("no cases")
	}
	h, fp, _ := newTestServer(t)
	for _, q := range cases.Sensitive {
		w := do(h, "GET", "/suggest?q="+url.QueryEscape(q), "", nil)
		var got []any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || len(got) != 2 || len(got[1].([]any)) != 0 {
			t.Errorf("%q: %d %s, want an empty list", q, w.Code, w.Body)
		}
	}
	if len(fp.suggested) != 0 {
		t.Errorf("sent to autocomplete: %q", fp.suggested)
	}
	for _, q := range cases.Ordinary {
		do(h, "GET", "/suggest?q="+url.QueryEscape(q), "", nil)
	}
	if !slices.Equal(fp.suggested, cases.Ordinary) {
		t.Errorf("autocomplete got %q, want %q", fp.suggested, cases.Ordinary)
	}
}

func init() {
	provider.Register(api.ProviderType{Type: "fake", Name: "Fake", Verticals: []string{"web"}},
		func(cfg, sec json.RawMessage) (provider.Provider, error) {
			var c struct {
				Fail       bool `json:"fail"`
				RequireKey bool `json:"requireKey"`
			}
			json.Unmarshal(cfg, &c)
			if c.Fail {
				return nil, errors.New("bad config")
			}
			var s struct {
				APIKey string `json:"apiKey"`
			}
			json.Unmarshal(sec, &s)
			if c.RequireKey && s.APIKey == "" {
				return nil, errors.New("api key required")
			}
			return &fakeProvider{}, nil
		})
}

var sameOriginHdr = map[string]string{"Sec-Fetch-Site": "same-origin"}

func TestCustomBangsAndSuggest(t *testing.T) {
	h, _, _ := newTestServer(t)
	if w := do(h, "PUT", "/api/bangs/custom", `{"trigger":"!Zz","name":"","url":"https://zz.example/?s={q}"}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("put bang: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/bangs/custom", `{"trigger":"bad trigger","url":"https://x/"}`, sameOriginHdr); w.Code != 400 {
		t.Errorf("invalid bang accepted: %d", w.Code)
	}
	w := do(h, "GET", "/search?q=hello+%21zz", "", nil)
	if w.Header().Get("Location") != "https://zz.example/?s=hello" {
		t.Errorf("custom bang redirect: %q", w.Header().Get("Location"))
	}
	w = do(h, "GET", "/api/bangs?q=%21z", "", nil)
	var got []api.Bang
	json.Unmarshal(w.Body.Bytes(), &got)
	if len(got) == 0 || got[0].Trigger != "zz" || got[0].Source != api.BangSourceCustom {
		t.Errorf("bang suggest: %+v", got)
	}
	w = do(h, "GET", "/suggest?q=%21yt", "", nil)
	if !strings.Contains(w.Body.String(), `"!yt"`) {
		t.Errorf("address-bar bang suggest: %s", w.Body)
	}
	if w := do(h, "DELETE", "/api/bangs/custom/zz", "", sameOriginHdr); w.Code != 204 {
		t.Errorf("delete bang: %d", w.Code)
	}
}

func TestProviderCRUD(t *testing.T) {
	h, _, _ := newTestServer(t)
	w := do(h, "POST", "/api/providers", `{"type":"fake","name":"One","enabled":true,"config":{}}`, sameOriginHdr)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/providers", `{"type":"fake","name":"One","enabled":true,"config":{}}`, sameOriginHdr); w.Code != 409 {
		t.Errorf("duplicate name: %d", w.Code)
	}
	if w := do(h, "POST", "/api/providers", `{"type":"fake","name":"Two","enabled":true,"config":{"fail":true}}`, sameOriginHdr); w.Code != 400 {
		t.Errorf("invalid config accepted: %d", w.Code)
	}
	var resp api.ProvidersResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	w = do(h, "GET", "/api/providers", "", nil)
	json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Instances) != 1 || len(resp.Types) == 0 {
		t.Fatalf("list: %+v", resp)
	}
	id := resp.Instances[0].ID
	w = do(h, "PUT", "/api/providers/"+strconv.FormatInt(id, 10), `{"name":"Renamed","enabled":false,"config":{}}`, sameOriginHdr)
	json.Unmarshal(w.Body.Bytes(), &resp)
	if w.Code != 200 || resp.Instances[0].Name != "Renamed" || resp.Instances[0].Status.State != api.ProviderStateDisabled {
		t.Errorf("update: %d %+v", w.Code, resp.Instances)
	}
	if w := do(h, "POST", "/api/providers/test", `{"type":"fake","name":"x","config":{}}`, sameOriginHdr); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Errorf("test endpoint: %s", w.Body)
	}
	if w := do(h, "DELETE", "/api/providers/"+strconv.FormatInt(id, 10), "", sameOriginHdr); w.Code != 200 {
		t.Errorf("delete: %d", w.Code)
	}
}

func newTestServerWithBox(t *testing.T, st *store.Store, box *secrets.Box) http.Handler {
	t.Helper()
	pub, _ := url.Parse("https://search.test")
	cfg := &config.Config{PublicURL: pub, Auth: config.AuthNone}
	assets := fstest.MapFS{
		"index.html": {Data: []byte(`<html><head><script id="ze-boot">` + bootJS + `</script></head></html>`)},
	}
	aiSvc, err := ai.NewService(context.Background(), st, box)
	if err != nil {
		t.Fatal(err)
	}
	instances, err := LoadInstances(context.Background(), st, box)
	if err != nil {
		t.Fatal(err)
	}
	images := imgproxy.New([]byte(strings.Repeat("k", 32)), fakeImages{}, fakeImages{})
	srv, err := New(cfg, st, box, search.NewService(instances), favicon.NewService(st), aiSvc, images, rates.New(st, &fakeRates{}, time.Now), pages.New(fakePages{}), paywall.New(&fakePaywallFetcher{}, time.Now), assets)
	if err != nil {
		t.Fatal(err)
	}
	return srv.Handler()
}

func TestProviderSecretsSealingAndUseMode(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	// 1. Without ZE_SECRET_KEY (box == nil): keyless works, non-empty secrets refused.
	hNoKey := newTestServerWithBox(t, st, nil)
	w := do(hNoKey, "GET", "/api/providers", "", nil)
	var list api.ProvidersResponse
	json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != 200 || list.EncryptionAvailable {
		t.Fatalf("no-key list = %d %+v", w.Code, list)
	}
	if w := do(hNoKey, "POST", "/api/providers", `{"type":"fake","name":"Keyless","enabled":true,"config":{},"secrets":{}}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("keyless create without box: %d %s", w.Code, w.Body)
	}
	if w := do(hNoKey, "POST", "/api/providers", `{"type":"fake","name":"Keyed","enabled":true,"config":{"requireKey":true},"secrets":{"apiKey":"sk-secret-1"}}`, sameOriginHdr); w.Code != 400 || !strings.Contains(w.Body.String(), `"no_secret_key"`) {
		t.Fatalf("expected no_secret_key error without box, got %d %s", w.Code, w.Body)
	}
	if w := do(hNoKey, "POST", "/api/providers", `{"type":"fake","name":"BadMode","enabled":true,"useMode":"sometimes","config":{}}`, sameOriginHdr); w.Code != 400 {
		t.Fatalf("invalid useMode accepted: %d %s", w.Code, w.Body)
	}

	// 2. Legacy plaintext row is readable without a box, then sealed in place when a box starts up.
	plainID, err := st.CreateProviderInstance(ctx, store.ProviderInstance{
		Type: "fake", Name: "LegacyPlain", UseMode: api.ProviderUseFallback,
		Config: json.RawMessage(`{"requireKey":true}`), Secrets: json.RawMessage(`{"apiKey":"legacy-plain-key"}`), Enabled: true, Position: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if loaded, err := LoadInstances(ctx, st, nil); err != nil || len(loaded) != 2 {
		t.Fatalf("LoadInstances without box failed on legacy plaintext: %+v %v", loaded, err)
	}

	box1, err := secrets.New("first-secret-key-at-least-16")
	if err != nil {
		t.Fatal(err)
	}
	hBox1 := newTestServerWithBox(t, st, box1)
	rows, err := st.ProviderInstances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var legacyRow store.ProviderInstance
	for _, r := range rows {
		if r.ID == plainID {
			legacyRow = r
		}
	}
	if !secrets.IsSealed(string(legacyRow.Secrets)) || strings.Contains(string(legacyRow.Secrets), "legacy-plain-key") {
		t.Fatalf("legacy plaintext row was not sealed on startup: %q", string(legacyRow.Secrets))
	}

	// Save-path sealing: a plaintext row inserted after startup is sealed on PUT without secrets.
	savePlainID, err := st.CreateProviderInstance(ctx, store.ProviderInstance{
		Type: "fake", Name: "LegacySavePlain", UseMode: api.ProviderUseAlways,
		Config: json.RawMessage(`{"z":1,"requireKey":true}`), Secrets: json.RawMessage(`{"apiKey":"legacy-save-key"}`), Enabled: true, Position: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if w := do(hBox1, "PUT", "/api/providers/"+strconv.FormatInt(savePlainID, 10), `{"name":"LegacySavePlain","enabled":true,"config":{"requireKey":true,"z":1}}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("save-path sealing PUT: %d %s", w.Code, w.Body)
	}
	rows, _ = st.ProviderInstances(ctx)
	for _, r := range rows {
		if r.ID == savePlainID {
			if !secrets.IsSealed(string(r.Secrets)) || strings.Contains(string(r.Secrets), "legacy-save-key") {
				t.Fatalf("plaintext row was not sealed on save: %q", string(r.Secrets))
			}
		}
	}

	// 3. Create keyed provider with fallback useMode: stored sealed, never plaintext, never returned.
	w = do(hBox1, "POST", "/api/providers", `{"type":"fake","name":"Paid","enabled":true,"useMode":"fallback","config":{"requireKey":true},"secrets":{"apiKey":"sk-secret-2"}}`, sameOriginHdr)
	if w.Code != 200 {
		t.Fatalf("create keyed: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "sk-secret-2") {
		t.Fatalf("secret leaked in response: %s", w.Body)
	}
	var createdList api.ProvidersResponse
	json.Unmarshal(w.Body.Bytes(), &createdList)
	if !createdList.EncryptionAvailable {
		t.Fatalf("expected encryptionAvailable=true: %+v", createdList)
	}
	var paid api.ProviderInstance
	for _, inst := range createdList.Instances {
		if inst.Name == "Paid" {
			paid = inst
		}
	}
	if paid.ID == 0 || !paid.HasSecrets || paid.SecretError != "" || paid.UseMode != api.ProviderUseFallback {
		t.Fatalf("paid instance = %+v", paid)
	}
	rows, _ = st.ProviderInstances(ctx)
	for _, r := range rows {
		if r.ID == paid.ID {
			if !secrets.IsSealed(string(r.Secrets)) || strings.Contains(string(r.Secrets), "sk-secret-2") {
				t.Fatalf("stored secrets not sealed: %q", string(r.Secrets))
			}
		}
	}

	// Omitting useMode and secrets on PUT preserves both.
	w = do(hBox1, "PUT", "/api/providers/"+strconv.FormatInt(paid.ID, 10), `{"name":"PaidRenamed","enabled":true,"config":{"requireKey":true}}`, sameOriginHdr)
	if w.Code != 200 {
		t.Fatalf("update preserving secrets/useMode: %d %s", w.Code, w.Body)
	}
	var updatedList api.ProvidersResponse
	json.Unmarshal(w.Body.Bytes(), &updatedList)
	for _, inst := range updatedList.Instances {
		if inst.ID == paid.ID && (inst.UseMode != api.ProviderUseFallback || !inst.HasSecrets || inst.SecretError != "") {
			t.Fatalf("preserved instance = %+v", inst)
		}
	}

	// 4. Key change surfaces SecretError, skips broken provider on load, rejects enable/test, allows disable & re-entry.
	box2, err := secrets.New("second-different-secret-key-16")
	if err != nil {
		t.Fatal(err)
	}
	hBox2 := newTestServerWithBox(t, st, box2)
	w = do(hBox2, "GET", "/api/providers", "", nil)
	var brokenList api.ProvidersResponse
	json.Unmarshal(w.Body.Bytes(), &brokenList)
	var broken api.ProviderInstance
	for _, inst := range brokenList.Instances {
		if inst.ID == paid.ID {
			broken = inst
		}
	}
	if !broken.HasSecrets || broken.SecretError == "" {
		t.Fatalf("expected secretError after key change: %+v", broken)
	}
	if w := do(hBox2, "POST", "/api/providers/test", `{"id":`+strconv.FormatInt(paid.ID, 10)+`,"type":"fake","name":"PaidRenamed","config":{"requireKey":true}}`, sameOriginHdr); !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatalf("test with unreadable stored secret should fail: %s", w.Body)
	}
	if w := do(hBox2, "PUT", "/api/providers/"+strconv.FormatInt(paid.ID, 10), `{"name":"PaidRenamed","enabled":true,"config":{"requireKey":true}}`, sameOriginHdr); w.Code != 400 || !strings.Contains(w.Body.String(), `"secret_error"`) {
		t.Fatalf("enabling with unreadable stored secret should fail: %d %s", w.Code, w.Body)
	}
	if w := do(hBox2, "PUT", "/api/providers/"+strconv.FormatInt(paid.ID, 10), `{"name":"PaidRenamed","enabled":false,"config":{"requireKey":true}}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("disabling with unreadable stored secret should succeed: %d %s", w.Code, w.Body)
	}
	// Disabling also works when stored config JSON has different key ordering than map-marshaled input.
	if w := do(hBox2, "PUT", "/api/providers/"+strconv.FormatInt(savePlainID, 10), `{"name":"LegacySavePlain","enabled":false,"config":{"requireKey":true,"z":1}}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("disabling with unsorted stored config keys should succeed: %d %s", w.Code, w.Body)
	}
	// Re-entering secrets under box2 clears SecretError.
	w = do(hBox2, "PUT", "/api/providers/"+strconv.FormatInt(paid.ID, 10), `{"name":"PaidRenamed","enabled":true,"useMode":"always","config":{"requireKey":true},"secrets":{"apiKey":"sk-new-2"}}`, sameOriginHdr)
	if w.Code != 200 {
		t.Fatalf("re-entering secret failed: %d %s", w.Code, w.Body)
	}
	var recoveredList api.ProvidersResponse
	json.Unmarshal(w.Body.Bytes(), &recoveredList)
	for _, inst := range recoveredList.Instances {
		if inst.ID == paid.ID && (inst.SecretError != "" || !inst.HasSecrets || inst.UseMode != api.ProviderUseAlways) {
			t.Fatalf("recovered instance = %+v", inst)
		}
	}
}

type noAIProvider struct {
	calls atomic.Int32
}

func (p *noAIProvider) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb}
}
func (p *noAIProvider) Cacheable() bool { return false }
func (p *noAIProvider) AllowAI() bool   { return false }
func (p *noAIProvider) Search(_ context.Context, _ provider.Query) (*provider.Response, error) {
	p.calls.Add(1)
	return &provider.Response{Results: []api.Result{
		{ID: "b1", Kind: api.ResultKindWeb, Title: "Brave Result", URL: "https://brave-only.example/", Host: "brave-only.example", Sources: []api.Source{{Provider: "brave"}}},
	}}, nil
}

func TestAIAnswerExcludesNoAIProviders(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pub, _ := url.Parse("https://search.test")
	cfg := &config.Config{PublicURL: pub, Auth: config.AuthNone}
	aiSvc, err := ai.NewService(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("LLM should not be called when only non-AI provider results exist")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer llm.Close()
	if _, err := aiSvc.Update(ctx, api.AIConfigInput{Enabled: true, BaseURL: llm.URL, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	bp := &noAIProvider{}
	sr := search.NewService([]provider.Instance{{ID: 1, Name: "Brave", Type: "brave", Provider: bp}})
	srv, err := New(cfg, st, nil, sr, favicon.NewService(st), aiSvc, imgproxy.New([]byte(strings.Repeat("k", 32)), fakeImages{}, fakeImages{}), rates.New(st, &fakeRates{}, time.Now), pages.New(fakePages{}), paywall.New(&fakePaywallFetcher{}, time.Now), fstest.MapFS{"index.html": {Data: []byte("<html/>")}})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// Normal search returns Brave results.
	if w := do(h, "GET", "/api/search?q=hello%3F", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Brave Result") {
		t.Fatalf("search = %d %s", w.Code, w.Body)
	}
	if bp.calls.Load() != 1 {
		t.Fatalf("search calls = %d, want 1", bp.calls.Load())
	}

	// AI answer must neither query Brave again nor send Brave results to the LLM.
	w := do(h, "GET", "/api/ai/answer?q=hello%3F", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"no_results"`) {
		t.Fatalf("ai answer = %d %s", w.Code, w.Body)
	}
	if bp.calls.Load() != 1 {
		t.Fatalf("AI answer triggered a second Brave query: calls=%d", bp.calls.Load())
	}

	// Mixed always Brave + cacheable SearXNG: AI answer uses only SearXNG results
	// from the AI-safe cache without re-querying either provider.
	var llmPrompt atomic.Value
	llm2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		llmPrompt.Store(string(b))
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Answer [1]\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm2.Close()
	if _, err := aiSvc.Update(ctx, api.AIConfigInput{Enabled: true, BaseURL: llm2.URL, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	fp := &fakeProvider{}
	bp2 := &noAIProvider{}
	sr.SetInstances([]provider.Instance{
		{ID: 1, Name: "Fake", Type: "fake", UseMode: api.ProviderUseAlways, Provider: fp},
		{ID: 2, Name: "Brave", Type: "brave", UseMode: api.ProviderUseAlways, Provider: bp2},
	})
	if w := do(h, "GET", "/api/search?q=mixed%3F", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Brave Result") {
		t.Fatalf("mixed search = %d %s", w.Code, w.Body)
	}
	w = do(h, "GET", "/api/ai/answer?q=mixed%3F", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Answer [1]") {
		t.Fatalf("mixed ai answer = %d %s", w.Code, w.Body)
	}
	prompt, _ := llmPrompt.Load().(string)
	if strings.Contains(prompt, "Brave Result") || strings.Contains(prompt, "brave-only.example") {
		t.Fatalf("Brave result leaked into LLM prompt: %s", prompt)
	}
	if fp.calls != 1 || bp2.calls.Load() != 1 {
		t.Fatalf("mixed calls fake=%d brave=%d, want 1/1", fp.calls, bp2.calls.Load())
	}
}

func TestProviderUsageAPIAndDeleteCleanup(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.CreateProviderInstance(ctx, store.ProviderInstance{
		Type: "searxng", Name: "Primary", Config: json.RawMessage(`{"url":"http://127.0.0.1:1"}`), Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Auth: config.AuthNone, PublicURL: &url.URL{Scheme: "http", Host: "localhost:8080"}}
	sr := search.NewService([]provider.Instance{
		{ID: id, Name: "Primary", Type: "searxng", Provider: &fakeProvider{}},
	})
	sr.AttachUsageStore(st)
	aiSvc, err := ai.NewService(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, st, nil, sr, favicon.NewService(st), aiSvc, imgproxy.New([]byte(strings.Repeat("k", 32)), fakeImages{}, fakeImages{}), rates.New(st, &fakeRates{}, time.Now), pages.New(fakePages{}), paywall.New(&fakePaywallFetcher{}, time.Now), fstest.MapFS{"index.html": {Data: []byte("<html/>")}})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	if w := do(h, "GET", "/api/search?q=usage+check", "", nil); w.Code != 200 {
		t.Fatalf("search = %d %s", w.Code, w.Body)
	}
	w := do(h, "GET", "/api/providers", "", nil)
	if w.Code != 200 {
		t.Fatalf("providers = %d %s", w.Code, w.Body)
	}
	var list api.ProvidersResponse
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Instances) != 1 || list.Instances[0].Usage == nil || list.Instances[0].Usage.Today.Requests != 1 || list.Instances[0].Usage.Days30.Requests != 1 {
		t.Fatalf("usage missing or wrong: %+v", list.Instances)
	}

	// Delete provider clears both buffered and persisted usage counters.
	if err := sr.FlushUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if w := do(h, "DELETE", "/api/providers/"+strconv.FormatInt(id, 10), "", nil); w.Code != 200 {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	rows, err := st.ProviderUsageSince(ctx, "2000-01-01")
	if err != nil || len(rows) != 0 {
		t.Fatalf("expected 0 usage rows after delete, got %+v err=%v", rows, err)
	}
}

func TestBangLookup(t *testing.T) {
	h, _, _ := newTestServer(t)
	w := do(h, "GET", "/api/bangs/lookup?t=yt", "", nil)
	var b api.Bang
	json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != 200 || b.Trigger != "yt" || b.Name == "" {
		t.Fatalf("lookup yt: %d %+v", w.Code, b)
	}
	if w := do(h, "GET", "/api/bangs/lookup?t=definitely-not-a-bang", "", nil); w.Code != 404 {
		t.Errorf("unknown bang: %d", w.Code)
	}
	if w := do(h, "GET", "/api/bangs/lookup?t=ai", "", nil); w.Code != 404 {
		t.Errorf("reserved bang: %d", w.Code)
	}
}

func TestAIAnswerSSE(t *testing.T) {
	h, fp, st := newTestServer(t)
	// Disabled AI is a plain JSON 409, not a stream.
	if w := do(h, "GET", "/api/ai/answer?q=hello%3F", "", nil); w.Code != http.StatusConflict {
		t.Fatalf("disabled: %d", w.Code)
	}

	var lastLLM atomic.Value // the last chat request body
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		lastLLM.Store(string(b))
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Answer [1]\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()
	body := `{"enabled":true,"baseUrl":"` + llm.URL + `/v1","model":"m","maxTokens":0}`
	if w := do(h, "PUT", "/api/ai/config", body, sameOriginHdr); w.Code != 200 {
		t.Fatalf("config: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/domain-rules", `{"domain":"blocked.org","action":"pin"}`, sameOriginHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}

	for i, wantCached := range []bool{false, true} {
		w := do(h, "GET", "/api/ai/answer?q=hello%3F", "", nil)
		out := w.Body.String()
		if w.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("run %d: content type %q", i, w.Header().Get("Content-Type"))
		}
		metaIdx, deltaIdx, doneIdx := strings.Index(out, "event: meta"), strings.Index(out, "event: delta"), strings.Index(out, "event: done")
		if metaIdx < 0 || deltaIdx < metaIdx || doneIdx < deltaIdx || !strings.Contains(out, "Answer [1]") {
			t.Fatalf("run %d: bad event order:\n%s", i, out)
		}
		if strings.Contains(out, `"cached":true`) != wantCached {
			t.Errorf("run %d: cached flag wrong:\n%s", i, out)
		}
		if !strings.Contains(out, `"n":1`) {
			t.Errorf("run %d: sources missing", i)
		}
		if !strings.Contains(out, `"n":1,"title":"B"`) {
			t.Errorf("AI sources not reranked: %s", out)
		}
	}
	lens, err := st.CreateLens(context.Background(), store.OwnerID, api.LensInput{Name: "Docs", Domains: []string{"example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	wLens := do(h, "GET", "/api/ai/answer?q=hello%3F&lens="+strconv.FormatInt(lens.ID, 10), "", nil)
	if out := wLens.Body.String(); !strings.Contains(out, `"n":1,"title":"A"`) || strings.Contains(out, `"title":"B"`) || fp.last.Text != "hello? site:example.com" {
		t.Fatalf("lens AI=%s provider=%+v", out, fp.last)
	}
	// Follow-ups under a lens rebuild the same lens-scoped sources.
	lensID := strconv.FormatInt(lens.ID, 10)
	wFollow := do(h, "POST", "/api/ai/followup", `{"q":"hello?","lens":"`+lensID+`","messages":[{"role":"assistant","content":"a"},{"role":"user","content":"q"}]}`, sameOriginHdr)
	if out := wFollow.Body.String(); !strings.Contains(out, `"n":1,"title":"A"`) || strings.Contains(out, `"title":"B"`) || fp.last.Text != "hello? site:example.com" {
		t.Fatalf("lens follow-up=%s provider=%+v", out, fp.last)
	}
	if w := do(h, "POST", "/api/ai/followup", `{"q":"hello?","lens":"999999","messages":[{"role":"assistant","content":"a"},{"role":"user","content":"q"}]}`, sameOriginHdr); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_lens") {
		t.Fatalf("unknown lens follow-up: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/domain-tags", `{"domain":"blocked.org","tags":["unreliable"]}`, sameOriginHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	// The explicit pin still ranks B first, but AI must skip it even with label-only effects.
	if w := do(h, "PUT", "/api/prefs", `{"language":"auto","tagEffects":{"unreliable":"label"}}`, sameOriginHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	w := do(h, "GET", "/api/ai/answer?q=hello%3F", "", nil)
	if out := w.Body.String(); !strings.Contains(out, `"n":1,"title":"A"`) || strings.Contains(out, `"title":"B"`) {
		t.Fatalf("unreliable evidence was used: %s", out)
	}

	// Follow-ups: the server rebuilds the same sources and sends the thread in order.
	followUp := func(body string, hdr map[string]string) *httptest.ResponseRecorder {
		if hdr == nil {
			hdr = sameOriginHdr
		}
		return do(h, "POST", "/api/ai/followup", body, hdr)
	}
	w = followUp(`{"q":"hello?","time":"","messages":[{"role":"assistant","content":"Answer [1]"},{"role":"user","content":"why?"}]}`, nil)
	if out := w.Body.String(); w.Code != 200 || !strings.Contains(out, `"n":1,"title":"A"`) || !strings.Contains(out, "event: done") || strings.Contains(out, `"cached":true`) {
		t.Fatalf("follow-up: %d %s", w.Code, out)
	}
	var sent struct {
		Messages []ai.Message `json:"messages"`
	}
	json.Unmarshal([]byte(lastLLM.Load().(string)), &sent)
	if len(sent.Messages) != 4 || !strings.Contains(sent.Messages[1].Content, "[1] A") || strings.Contains(sent.Messages[1].Content, "[2]") ||
		sent.Messages[2] != (ai.Message{Role: "assistant", Content: "Answer [1]"}) || sent.Messages[3] != (ai.Message{Role: "user", Content: "why?"}) {
		t.Fatalf("upstream follow-up messages: %+v", sent.Messages)
	}
	turn := func(role, content string) string {
		b, _ := json.Marshal(api.AITurn{Role: role, Content: content})
		return string(b)
	}
	thread := func(turns ...string) string { return `{"q":"hello?","messages":[` + strings.Join(turns, ",") + `]}` }
	var six []string
	for range 6 {
		six = append(six, turn("assistant", "a"), turn("user", "q"))
	}
	for _, tt := range []struct{ name, body string }{
		{"empty", thread()},
		{"starts with a question", thread(turn("user", "q"))},
		{"ends with an answer", thread(turn("assistant", "a"), turn("user", "q"), turn("assistant", "a"))},
		{"not alternating", thread(turn("assistant", "a"), turn("assistant", "a"), turn("user", "q"))},
		{"unknown role", thread(turn("assistant", "a"), turn("system", "q"))},
		{"six follow-ups", thread(six...)},
		{"blank question", thread(turn("assistant", "a"), turn("user", "  \n "))},
		{"long question", thread(turn("assistant", "a"), turn("user", strings.Repeat("é", 501)))},
		{"long answer", thread(turn("assistant", strings.Repeat("a", 8001)), turn("user", "q"))},
		{"missing q", `{"q":" ","messages":[` + turn("assistant", "a") + "," + turn("user", "q") + `]}`},
		{"bad time", `{"q":"x","time":"decade","messages":[` + turn("assistant", "a") + "," + turn("user", "q") + `]}`},
	} {
		if w := followUp(tt.body, nil); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_followup") {
			t.Errorf("%s: %d %s", tt.name, w.Code, w.Body)
		}
	}
	if w := followUp(thread(six[2:]...), nil); w.Code != 200 {
		t.Errorf("five follow-ups must be allowed: %d %s", w.Code, w.Body)
	}
	if w := followUp(thread(turn("assistant", strings.Repeat("é", 8000)), turn("user", strings.Repeat("é", 500))), nil); w.Code != 200 {
		t.Errorf("limits are inclusive: %d %s", w.Code, w.Body)
	}
	if w := followUp(thread(turn("assistant", "a"), turn("user", "q")), map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != 403 {
		t.Errorf("cross-site follow-up: %d", w.Code)
	}
	// Go deeper: refused while the setting is off, then status events before the first token.
	aiCfg := func(readPages bool) {
		b := `{"enabled":true,"baseUrl":"` + llm.URL + `/v1","model":"m","maxTokens":0,"readPages":` + strconv.FormatBool(readPages) + `}`
		if w := do(h, "PUT", "/api/ai/config", b, sameOriginHdr); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	aiCfg(false)
	if w := do(h, "GET", "/api/ai/answer?q=hello%3F&deep=1", "", nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "pages_disabled") {
		t.Fatalf("deep with the setting off: %d %s", w.Code, w.Body)
	}
	aiCfg(true)
	lastLLM.Store("")
	for _, site := range []string{"cross-site", "same-site"} {
		if w := do(h, "GET", "/api/ai/answer?q=hello%3F&deep=1", "", map[string]string{"Sec-Fetch-Site": site}); w.Code != http.StatusForbidden {
			t.Errorf("%s deep request: %d", site, w.Code)
		}
	}
	if lastLLM.Load() != "" {
		t.Error("a refused deep request must not reach the model")
	}
	w = do(h, "GET", "/api/ai/answer?q=hello%3F&deep=1", "", map[string]string{"Sec-Fetch-Site": "same-origin"})
	out := w.Body.String()
	order := []string{"event: meta", `event: status` + "\n" + `data: {"reading":1}`, `event: status` + "\n" + `data: {"read":[1]}`, "event: delta", "event: done"}
	last := -1
	for _, ev := range order {
		i := strings.Index(out, ev)
		if i <= last {
			t.Fatalf("deep events out of order at %q:\n%s", ev, out)
		}
		last = i
	}
	if sent := lastLLM.Load().(string); !strings.Contains(sent, "begin page text [1]") || !strings.Contains(sent, "obtains TLS certificates") {
		t.Errorf("page text not sent to the model: %.300s", sent)
	}
	// When no page can be read, the browser keeps its snippet answer: no model call.
	if w := do(h, "PUT", "/api/domain-tags", `{"domain":"a.example.com","tags":["unreliable"]}`, sameOriginHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := do(h, "PUT", "/api/domain-tags", `{"domain":"blocked.org","tags":[]}`, sameOriginHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	lastLLM.Store("")
	out = do(h, "GET", "/api/ai/answer?q=hello%3F&deep=1", "", nil).Body.String()
	if !strings.Contains(out, `data: {"read":[]}`) || !strings.Contains(out, "event: done") || strings.Contains(out, "event: delta") || lastLLM.Load() != "" {
		t.Fatalf("unreadable pages must end without an answer:\n%s", out)
	}

	do(h, "PUT", "/api/ai/config", `{"enabled":false,"baseUrl":"`+llm.URL+`/v1","model":"m","maxTokens":0}`, sameOriginHdr)
	if w := followUp(thread(turn("assistant", "a"), turn("user", "q")), nil); w.Code != http.StatusConflict {
		t.Errorf("disabled follow-up: %d", w.Code)
	}
}

func TestAIBangRedirect(t *testing.T) {
	h, _, _ := newTestServer(t)
	w := do(h, "GET", "/search?q=%21ai+why+is+the+sky+blue", "", nil)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/search?ai=1&q=why+is+the+sky+blue" {
		t.Fatalf("got %d %q", w.Code, w.Header().Get("Location"))
	}
	w = do(h, "GET", "/search?q=%21ai+keyboard&lens=3&lang=nl", "", nil)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/search?ai=1&lang=nl&lens=3&q=keyboard" {
		t.Fatalf("scoped AI redirect: %d %q", w.Code, w.Header().Get("Location"))
	}
	w = do(h, "GET", "/search?q=%21ai+keyboard&lang=nl-BE", "", nil)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/search?ai=1&q=keyboard" {
		t.Fatalf("invalid lang AI redirect: %d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestAIFailuresNeverLogPrivateData(t *testing.T) {
	var logs strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)

	h, _, _ := newTestServer(t)
	// The endpoint echoes the user's question back in its error.
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":{"message":"bad prompt: `+strings.ReplaceAll(string(body), `"`, `'`)+`"}}`)
	}))
	defer llm.Close()
	do(h, "PUT", "/api/ai/config", `{"enabled":true,"baseUrl":"`+llm.URL+`/v1","model":"m","maxTokens":0}`, sameOriginHdr)

	w := do(h, "GET", "/api/ai/answer?q=my+very+private+question%3F", "", nil)
	if !strings.Contains(w.Body.String(), "event: error") {
		t.Fatalf("expected an error event:\n%s", w.Body)
	}
	if strings.Contains(logs.String(), "private question") {
		t.Errorf("question leaked into logs:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "code=ai_status") {
		t.Errorf("failure should still be logged by classification:\n%s", logs.String())
	}

	w = do(h, "POST", "/api/ai/followup", `{"q":"my very private question?","messages":[{"role":"assistant","content":"a very private answer"},{"role":"user","content":"a private follow-up"}]}`, sameOriginHdr)
	if !strings.Contains(w.Body.String(), "event: error") {
		t.Fatalf("expected a follow-up error event:\n%s", w.Body)
	}
	if out := logs.String(); strings.Contains(out, "private") || !strings.Contains(out, "ai follow-up failed") {
		t.Errorf("follow-up logs must hold the classification only:\n%s", out)
	}

	// Go deeper: fetch errors embed page URLs; neither they nor page text may be logged.
	do(h, "PUT", "/api/ai/config", `{"enabled":true,"baseUrl":"`+llm.URL+`/v1","model":"m","maxTokens":0,"readPages":true}`, sameOriginHdr)
	do(h, "GET", "/api/ai/answer?q=my+very+private+question%3F&deep=1", "", nil)
	if out := logs.String(); strings.Contains(out, "example.com") || strings.Contains(out, "blocked.org") || strings.Contains(out, "Caddy") || !strings.Contains(out, "pages read") {
		t.Errorf("page URLs or text leaked into logs:\n%s", out)
	}
}

// Stopping a follow-up in the browser aborts the fetch; the upstream model
// call must be cancelled with it.
func TestAIFollowUpDisconnectCancelsUpstream(t *testing.T) {
	h, _, _ := newTestServer(t)
	started, cancelled := make(chan struct{}), make(chan struct{})
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(cancelled)
	}))
	defer llm.Close()
	do(h, "PUT", "/api/ai/config", `{"enabled":true,"baseUrl":"`+llm.URL+`/v1","model":"m","maxTokens":0}`, sameOriginHdr)
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/ai/followup",
		strings.NewReader(`{"q":"hello?","messages":[{"role":"assistant","content":"a"},{"role":"user","content":"q"}]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-started
	cancel()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request still running after the client went away")
	}
}

func TestAvailableVerticals(t *testing.T) {
	h, _, _ := newTestServer(t)
	w := do(h, "GET", "/api/verticals", "", nil)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"verticals":["web","images","news","videos"]}` {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = do(h, "GET", "/api/search?q=test&type=unknown", "", nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "web or images") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	svc := search.NewService([]provider.Instance{{ID: 1, Provider: &fakeProvider{}}, {ID: 2, Provider: &fakeProvider{}}})
	srv := &Server{search: svc}
	for _, tc := range []struct {
		enabled bool
		want    string
	}{{true, `{"verticals":["web","images","news","videos"]}`}, {false, `{"verticals":[]}`}, {true, `{"verticals":["web","images","news","videos"]}`}} {
		if tc.enabled {
			svc.SetInstances([]provider.Instance{{ID: 1, Provider: &fakeProvider{}}})
		} else {
			svc.SetInstances(nil)
		}
		w = do(http.HandlerFunc(srv.handleVerticals), "GET", "/api/verticals", "", nil)
		if strings.TrimSpace(w.Body.String()) != tc.want {
			t.Fatalf("%s, want %s", w.Body, tc.want)
		}
	}
}

func TestRatesAPI(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ok       bool
		disabled bool
		code     int
		errCode  string
		fetches  int
	}{
		{name: "ok", ok: true, code: 200, fetches: 1},
		{name: "unavailable", code: 503, errCode: "rates_unavailable", fetches: 1},
		// Off means the ECB is never contacted.
		{name: "disabled", ok: true, disabled: true, code: 404, errCode: "rates_disabled", fetches: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rg := &fakeRates{ok: tc.ok}
			h, _, st := newTestServerWithRates(t, rg)
			if tc.disabled {
				p := store.DefaultPrefs()
				p.CurrencyRates = false
				if err := st.SetPrefs(context.Background(), store.OwnerID, p); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				w := do(h, "GET", "/api/rates", "", nil)
				if w.Code != tc.code {
					t.Fatalf("code %d, want %d: %s", w.Code, tc.code, w.Body)
				}
				if tc.errCode != "" {
					var e api.ErrorResponse
					json.Unmarshal(w.Body.Bytes(), &e)
					if e.Code != tc.errCode {
						t.Errorf("error code %q, want %q", e.Code, tc.errCode)
					}
					continue
				}
				if cc := w.Header().Get("Cache-Control"); cc != "private, max-age=3600" {
					t.Errorf("Cache-Control %q", cc)
				}
				var r api.Rates
				if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
					t.Fatal(err)
				}
				if r.Base != "EUR" || r.Date != "2026-11-16" || r.Rates["USD"] != 1.1014 {
					t.Errorf("rates = %+v", r)
				}
			}
			// The second request is served from the snapshot or the back-off.
			if rg.calls != tc.fetches {
				t.Errorf("%d ECB requests, want %d", rg.calls, tc.fetches)
			}
		})
	}
}

func TestLensesAPI(t *testing.T) {
	h, fp, st := newTestServer(t)
	for _, tt := range []struct{ body, code string }{
		{`{"name":"","domains":["example.com"]}`, "invalid_name"},
		{`{"name":"` + strings.Repeat("a", 31) + `","domains":["example.com"]}`, "invalid_name"},
		{`{"name":"Forums","domains":[]}`, "invalid_domains"},
		{`{"name":"Forums","domains":["not a domain"]}`, "invalid_domains"},
		{`{"name":"Forums","domains":["a.com","b.com","c.com","d.com","e.com","f.com","g.com","h.com","i.com","j.com","k.com"]}`, "invalid_domains"},
	} {
		w := do(h, "POST", "/api/lenses", tt.body, sameOriginHdr)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"`+tt.code+`"`) {
			t.Fatalf("validation: %d %s", w.Code, w.Body)
		}
	}
	w := do(h, "POST", "/api/lenses", `{"name":" Forums ","domains":["https://www.Example.com/path","example.com"]}`, sameOriginHdr)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var lens api.Lens
	json.Unmarshal(w.Body.Bytes(), &lens)
	if lens.Name != "Forums" || len(lens.Domains) != 1 || lens.Domains[0] != "example.com" {
		t.Fatal(lens)
	}
	path := "/api/lenses/" + strconv.FormatInt(lens.ID, 10)
	suffix := "&lens=" + strconv.FormatInt(lens.ID, 10)
	if w := do(h, "POST", "/api/lenses", `{"name":"Forums","domains":["a.com"]}`, sameOriginHdr); w.Code != 400 || !strings.Contains(w.Body.String(), "duplicate_name") {
		t.Fatal(w.Body)
	}
	if w := do(h, "GET", "/api/lenses", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Forums") {
		t.Fatal(w.Body)
	}
	for _, vertical := range []string{"", "&type=images"} {
		w := do(h, "GET", "/api/search?q=hello"+suffix+vertical, "", nil)
		var got api.SearchResponse
		json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != 200 || got.Query != "hello" || len(got.Results) != 1 || got.Results[0].Host != "a.example.com" || fp.last.Text != "hello site:example.com" {
			t.Fatalf("search=%s query=%+v", w.Body, fp.last)
		}
	}
	fp.corrections = []string{"hullo site:example.com", "hello site:example.com", "hey site:other.com", "hullo\t site:example.com"}
	fp.suggestions = []string{"help site:example.com", "related", "hello", "hmm SITE:other.com"}
	w = do(h, "GET", "/api/search?q=hello&time=week"+suffix, "", nil)
	var suggested api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &suggested)
	if strings.Join(suggested.Corrections, ",") != "hullo" || strings.Join(suggested.Suggestions, ",") != "help,related" {
		t.Fatalf("injected operators leaked: %s", w.Body)
	}
	w = do(h, "GET", "/api/search?q="+url.QueryEscape("hello site:example.com")+"&time=week", "", nil)
	var raw api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &raw)
	if len(raw.Corrections) != 4 || raw.Corrections[0] != "hullo site:example.com" {
		t.Fatalf("shared suggestions mutated: %s", w.Body)
	}
	if _, err := st.UpsertDomainRule(context.Background(), store.OwnerID, "example.com", api.DomainActionBlock); err != nil {
		t.Fatal(err)
	}
	w = do(h, "GET", "/api/search?q=hello"+suffix, "", nil)
	var blocked api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &blocked)
	if len(blocked.Results) != 0 || blocked.Hidden != 1 {
		t.Fatal(w.Body)
	}
	w = do(h, "GET", "/api/search?q="+url.QueryEscape("hello site:elsewhere.com")+suffix, "", nil)
	if w.Code != 200 || fp.last.Text != "hello site:elsewhere.com" {
		t.Fatal(w.Body)
	}
	if w := do(h, "PUT", path, `{"name":"Docs","domains":["blocked.org"]}`, sameOriginHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := do(h, "DELETE", path, "", sameOriginHdr); w.Code != 204 {
		t.Fatal(w.Body)
	}
	for _, id := range []string{strconv.FormatInt(lens.ID, 10), "-1", "abc", "0", "999999", ""} {
		for _, route := range []string{"/api/search", "/api/ai/answer"} {
			w := do(h, "GET", route+"?q=hello&lens="+id, "", nil)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_lens") {
				t.Fatalf("invalid: %d %s", w.Code, w.Body)
			}
		}
	}
	if w := do(h, "PUT", path, `{"name":"Gone","domains":["a.com"]}`, sameOriginHdr); w.Code != 404 {
		t.Fatal(w.Body)
	}
}

func TestArticlePaywallChecksEndToEnd(t *testing.T) {
	restrictedHTML := `<html><head><script type="application/ld+json">{"@type":"NewsArticle","url":"https://a.example.com/","isAccessibleForFree":false}</script></head></html>`
	freeHTML := `<html><head><script type="application/ld+json">{"@type":"NewsArticle","url":"https://blocked.org/x","isAccessibleForFree":true}</script></head></html>`
	pf := &fakePaywallFetcher{pages: map[string]string{
		"https://a.example.com/": restrictedHTML,
		"https://blocked.org/x":  freeHTML,
	}}
	h, _, st, _ := newTestServerFull(t, &fakeRates{}, pf)
	sameOriginHdr := map[string]string{"Sec-Fetch-Site": "same-origin"}

	// Default is off: search attaches no handles, POST does zero fetches.
	w := do(h, "GET", "/api/search?q=story", "", nil)
	var offResp api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &offResp)
	for _, r := range offResp.Results {
		if r.PaywallCheck != "" {
			t.Fatalf("expected no handle while off, got %q", r.PaywallCheck)
		}
	}
	w = do(h, "POST", "/api/paywall-checks", `{"handles":["forged"]}`, sameOriginHdr)
	if w.Code != 200 || w.Body.String() != "{\"restricted\":[]}\n" {
		t.Fatalf("off POST = %d %q", w.Code, w.Body.String())
	}
	if pf.calls.Load() != 0 {
		t.Fatalf("expected 0 fetches while off, got %d", pf.calls.Load())
	}

	// Cross-origin POST is rejected before any work.
	if w := do(h, "POST", "/api/paywall-checks", `{"handles":["x"]}`, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != 403 {
		t.Fatalf("cross-origin code = %d, want 403", w.Code)
	}

	// Malformed inputs return 400 (including trailing JSON data and >3 raw handles).
	for _, bad := range []string{`{}`, `{"handles":[""]}`, `{"handles":["a","a","a","a"]}`, `{"handles":["a","b","c","d"]}`, `{"handles":["a"],"url":"https://a.example.com/"}`, `{"handles":["a"]} trailing`, `{bad`} {
		if w := do(h, "POST", "/api/paywall-checks", bad, sameOriginHdr); w.Code != 400 {
			t.Fatalf("bad body %s -> %d, want 400", bad, w.Code)
		}
	}

	// Prefs validation rejects invalid enum values and preserves omitted field from stale tabs.
	if w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","articlePaywallCheck":"always"}`, sameOriginHdr); w.Code != 400 {
		t.Fatalf("invalid pref code = %d, want 400", w.Code)
	}
	if w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","articlePaywallCheck":"news"}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("enable news pref = %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "PUT", "/api/prefs", `{"safeSearch":1,"language":"auto"}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("stale tab PUT prefs = %d %s", w.Code, w.Body.String())
	}
	p, _ := st.Prefs(context.Background(), store.OwnerID)
	if p.ArticlePaywallCheck != api.ArticlePaywallCheckNews {
		t.Fatalf("stale tab reset articlePaywallCheck to %q", p.ArticlePaywallCheck)
	}

	// In news-only mode: Web gets no handles, News gets handles and detects restricted vs free.
	w = do(h, "GET", "/api/search?q=story", "", nil)
	var webResp api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &webResp)
	for _, r := range webResp.Results {
		if r.PaywallCheck != "" {
			t.Fatalf("web should not get handles in news-only mode")
		}
	}

	w = do(h, "GET", "/api/search?q=story&type=news", "", nil)
	var newsResp api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &newsResp)
	if len(newsResp.Results) != 2 || newsResp.Results[0].PaywallCheck == "" || newsResp.Results[1].PaywallCheck == "" {
		t.Fatalf("expected handles on news results: %+v", newsResp.Results)
	}
	hRestricted := newsResp.Results[0].PaywallCheck
	hFree := newsResp.Results[1].PaywallCheck

	// Images/videos/maps never attach handles even in web_and_news mode.
	do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","articlePaywallCheck":"web_and_news"}`, sameOriginHdr)
	for _, vertical := range []string{"images", "videos"} {
		w := do(h, "GET", "/api/search?q=story&type="+vertical, "", nil)
		var vResp api.SearchResponse
		json.Unmarshal(w.Body.Bytes(), &vResp)
		for _, r := range vResp.Results {
			if r.PaywallCheck != "" {
				t.Fatalf("%s should never attach paywall handles", vertical)
			}
		}
	}

	// POST resolves handles and returns only the restricted one.
	body, _ := json.Marshal(api.PaywallChecksRequest{Handles: []string{hRestricted, hFree}})
	w = do(h, "POST", "/api/paywall-checks", string(body), sameOriginHdr)
	var checkResp api.PaywallChecksResponse
	json.Unmarshal(w.Body.Bytes(), &checkResp)
	if w.Code != 200 || len(checkResp.Restricted) != 1 || checkResp.Restricted[0] != hRestricted {
		t.Fatalf("check = %d %+v, want [%s]", w.Code, checkResp, hRestricted)
	}
	if pf.calls.Load() != 2 {
		t.Fatalf("expected 2 fetches, got %d", pf.calls.Load())
	}

	// Turning preference off immediately returns empty without fetching even for valid handles.
	do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","articlePaywallCheck":"off"}`, sameOriginHdr)
	w = do(h, "POST", "/api/paywall-checks", string(body), sameOriginHdr)
	json.Unmarshal(w.Body.Bytes(), &checkResp)
	if w.Code != 200 || len(checkResp.Restricted) != 0 {
		t.Fatalf("stale client after disabling got %+v, want empty", checkResp)
	}
	if pf.calls.Load() != 2 {
		t.Fatalf("expected no extra fetch after disabling, got %d", pf.calls.Load())
	}
	for _, name := range []string{"block before first request", "dismissal before redirect"} {
		t.Run(name, func(t *testing.T) {
			pf := &fakePaywallFetcher{pages: map[string]string{"https://a.example.com/": restrictedHTML}}
			_, _, st, svc := newTestServerFull(t, &fakeRates{}, pf)
			ctx := t.Context()
			uid := store.OwnerID
			prefs := store.DefaultPrefs()
			prefs.ArticlePaywallCheck = api.ArticlePaywallCheckNews
			if err := st.SetPrefs(ctx, uid, prefs); err != nil {
				t.Fatal(err)
			}
			srv := &Server{store: st}
			reload := func(ctx context.Context) (paywall.Policy, error) {
				return srv.loadPaywallPolicy(ctx, uid)
			}
			policy, err := reload(ctx)
			if err != nil {
				t.Fatal(err)
			}
			results := svc.AttachHandles(uid, provider.VerticalNews, &api.SearchResponse{
				Results: []api.Result{{Kind: api.ResultKindWeb, URL: "https://a.example.com/"}},
			}, policy)
			handle := results.Results[0].PaywallCheck
			if handle == "" {
				t.Fatal("expected a handle before the live policy edit")
			}

			var wantCalls int32
			if name == "dismissal before redirect" {
				wantCalls = 1
				pf.redirectTo, err = url.Parse("https://www.a.example.com/")
				if err != nil {
					t.Fatal(err)
				}
				pf.pages[pf.redirectTo.String()] = restrictedHTML
				pf.beforeRedirect = func(ctx context.Context) error {
					return st.SetDomainTags(ctx, uid, api.DomainTags{
						Domain: "example.com", Dismissed: []api.DomainTag{api.DomainTagPaywall},
					})
				}
			} else if _, err := st.UpsertDomainRule(ctx, uid, "example.com", api.DomainActionBlock); err != nil {
				t.Fatal(err)
			}
			got := svc.Check(ctx, uid, []string{handle}, policy, reload)
			if len(got) != 0 || pf.calls.Load() != wantCalls {
				t.Fatalf("restricted=%v, publisher requests=%d, want %d", got, pf.calls.Load(), wantCalls)
			}
			current, err := reload(ctx)
			if err != nil || current.AllowsHost("a.example.com") {
				t.Fatalf("expected live policy to suppress host, err=%v", err)
			}
		})
	}
}

func TestSearchLanguageOverride(t *testing.T) {
	h, fp, st := newTestServer(t)

	if w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"fr","articlePaywallCheck":"off"}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("put prefs: %d %s", w.Code, w.Body)
	}

	if w := do(h, "GET", "/api/search?q=coffee", "", nil); w.Code != 200 {
		t.Fatalf("default search: %d %s", w.Code, w.Body)
	}
	if fp.last.Language != "fr" || fp.calls != 1 {
		t.Fatalf("default lang = %q calls = %d, want fr / 1", fp.last.Language, fp.calls)
	}

	wNL := do(h, "GET", "/api/search?q=coffee&lang=nl", "", nil)
	if wNL.Code != 200 || fp.last.Language != "nl" || fp.calls != 2 {
		t.Fatalf("nl override = %d lang=%q calls=%d", wNL.Code, fp.last.Language, fp.calls)
	}
	var nlResp api.SearchResponse
	json.Unmarshal(wNL.Body.Bytes(), &nlResp)
	if nlResp.Next == "" {
		t.Fatal("expected pagination cursor in nl search response")
	}

	// Prefs must remain unchanged after per-search override.
	var prefs api.Prefs
	json.Unmarshal(do(h, "GET", "/api/prefs", "", nil).Body.Bytes(), &prefs)
	if prefs.Language != "fr" {
		t.Fatalf("prefs mutated to %q", prefs.Language)
	}

	// Explicit override equal to the saved default hits the warm cache cleanly.
	if w := do(h, "GET", "/api/search?q=coffee&lang=fr", "", nil); w.Code != 200 || fp.calls != 2 {
		t.Fatalf("same-as-default override: code=%d calls=%d, want 200 / 2", w.Code, fp.calls)
	}

	for _, code := range []string{"auto", "all"} {
		if w := do(h, "GET", "/api/search?q=coffee&lang="+code, "", nil); w.Code != 200 || fp.last.Language != code {
			t.Fatalf("lang=%s: code=%d got=%q", code, w.Code, fp.last.Language)
		}
	}

	// Paging, verticals, and lenses preserve and pass the override.
	if w := do(h, "GET", "/api/search?q=coffee&lang=nl&page="+url.QueryEscape(nlResp.Next), "", nil); w.Code != 200 || fp.last.Language != "nl" {
		t.Fatalf("page 2 with lang=nl: code=%d lang=%q", w.Code, fp.last.Language)
	}
	for _, vertical := range []string{"news", "images", "videos"} {
		if w := do(h, "GET", "/api/search?q=coffee&type="+vertical+"&lang=nl", "", nil); w.Code != 200 || string(fp.last.Vertical) != vertical || fp.last.Language != "nl" {
			t.Fatalf("vertical=%s: code=%d got=%+v", vertical, w.Code, fp.last)
		}
	}
	lens, err := st.CreateLens(context.Background(), store.OwnerID, api.LensInput{Name: "Docs", Domains: []string{"example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if w := do(h, "GET", "/api/search?q=coffee&lens="+strconv.FormatInt(lens.ID, 10)+"&lang=nl", "", nil); w.Code != 200 || fp.last.Text != "coffee site:example.com" || fp.last.Language != "nl" {
		t.Fatalf("lens+lang: code=%d got=%+v", w.Code, fp.last)
	}

	// Maps vertical forwards language override.
	hMaps, fpMaps, _ := newTestServer(t)
	fpMaps.maps = true
	if w := do(hMaps, "GET", "/api/search?q=bakery&type=maps&lang=nl", "", nil); w.Code != 200 || fpMaps.last.Vertical != provider.VerticalMaps || fpMaps.last.Language != "nl" {
		t.Fatalf("maps+lang: code=%d got=%+v", w.Code, fpMaps.last)
	}

	// AI answer, Go deeper, and follow-ups forward the override.
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Answer [1]\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()
	if w := do(h, "PUT", "/api/ai/config", `{"enabled":true,"baseUrl":"`+llm.URL+`/v1","model":"m","maxTokens":0,"readPages":true}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("ai config: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/ai/answer?q=coffee%3F&lang=de", "", nil); w.Code != 200 || fp.last.Language != "de" || !strings.Contains(w.Body.String(), "event: done") {
		t.Fatalf("ai answer+lang: code=%d lang=%q body=%s", w.Code, fp.last.Language, w.Body.String())
	}
	if w := do(h, "GET", "/api/ai/answer?q=deep%3F&deep=1&lang=ja", "", sameOriginHdr); w.Code != 200 || fp.last.Language != "ja" || !strings.Contains(w.Body.String(), `data: {"read":[1]}`) {
		t.Fatalf("deep ai+lang: code=%d lang=%q body=%s", w.Code, fp.last.Language, w.Body.String())
	}
	if w := do(h, "POST", "/api/ai/followup", `{"q":"coffee?","time":"week","lang":"pt","messages":[{"role":"assistant","content":"a"},{"role":"user","content":"more?"}]}`, sameOriginHdr); w.Code != 200 || fp.last.Language != "pt" || !strings.Contains(w.Body.String(), "event: done") {
		t.Fatalf("followup+lang: code=%d lang=%q body=%s", w.Code, fp.last.Language, w.Body.String())
	}

	// Existing legacy saved preferences stay valid when no override is passed,
	// while non-allowlisted or malformed lang overrides fail cleanly before upstream work.
	if w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"nl-BE","articlePaywallCheck":"off"}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("legacy pref save: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/search?q=legacy", "", nil); w.Code != 200 || fp.last.Language != "nl-BE" {
		t.Fatalf("legacy pref search: code=%d lang=%q", w.Code, fp.last.Language)
	}

	callsBefore := fp.calls
	for _, raw := range []string{"lang=nl-BE", "lang=", "lang=xx", "lang=NL", "lang=nl&lang=fr"} {
		if w := do(h, "GET", "/api/search?q=blocked&"+raw, "", nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_lang") {
			t.Errorf("/api/search?%s = %d %s", raw, w.Code, w.Body)
		}
		if w := do(h, "GET", "/api/ai/answer?q=blocked%3F&"+raw, "", nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_lang") {
			t.Errorf("/api/ai/answer?%s = %d %s", raw, w.Code, w.Body)
		}
	}
	for _, badLang := range []string{"nl-BE", "xx", "NL"} {
		if w := do(h, "POST", "/api/ai/followup", `{"q":"coffee?","time":"week","lang":"`+badLang+`","messages":[{"role":"assistant","content":"a"},{"role":"user","content":"more?"}]}`, sameOriginHdr); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "unsupported language override") {
			t.Errorf("followup lang=%q = %d %s", badLang, w.Code, w.Body)
		}
	}
	if fp.calls != callsBefore {
		t.Fatalf("invalid language override triggered %d upstream calls", fp.calls-callsBefore)
	}
}

func TestSearchOmitAndOtherCoverageBangGuard(t *testing.T) {
	pf := &fakePaywallFetcher{
		pages: map[string]string{
			"https://a.example.com/": `<html><script type="application/ld+json">{"@type":"NewsArticle","url":"https://a.example.com/","isAccessibleForFree":false}</script></html>`,
			"https://blocked.org/x":  `<html><script type="application/ld+json">{"@type":"NewsArticle","url":"https://blocked.org/x","isAccessibleForFree":false}</script></html>`,
		},
	}
	h, fp, st, _ := newTestServerFull(t, &fakeRates{}, pf)

	if w := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","articlePaywallCheck":"web_and_news"}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("put prefs: %d %s", w.Code, w.Body)
	}
	if err := st.SetDomainTags(context.Background(), store.OwnerID, api.DomainTags{Domain: "blocked.org", Tags: []api.DomainTag{api.DomainTagTrusted}}); err != nil {
		t.Fatal(err)
	}

	// News search with omit excludes matching host + subdomains, keeps other publisher
	// with ordinary tags and paywall handles, and preserves punctuation/non-ASCII query text.
	headline := "Bruxelles & Gent: what changed?"
	w := do(h, "GET", "/api/search?q="+url.QueryEscape(headline)+"&type=news&omit=Example.COM.", "", nil)
	if w.Code != 200 {
		t.Fatalf("news omit: %d %s", w.Code, w.Body)
	}
	var resp api.SearchResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Query != headline || len(resp.Results) != 1 || resp.Results[0].Host != "blocked.org" || resp.Omitted != 1 || resp.Hidden != 0 || resp.Next == "" {
		t.Fatalf("unexpected filtered news response: %+v", resp)
	}
	if !slices.Contains(resp.Results[0].Tags, api.DomainTagTrusted) || resp.Results[0].PaywallCheck == "" {
		t.Fatalf("expected ordinary tags and paywall handle on remaining result: %+v", resp.Results[0])
	}

	// Removing omit reuses the warm shared cache (zero extra provider calls) and restores a.example.com.
	callsBefore := fp.calls
	wAll := do(h, "GET", "/api/search?q="+url.QueryEscape(headline)+"&type=news", "", nil)
	if wAll.Code != 200 || fp.calls != callsBefore {
		t.Fatalf("removing omit: code=%d calls=%d want %d", wAll.Code, fp.calls, callsBefore)
	}
	var allResp api.SearchResponse
	json.Unmarshal(wAll.Body.Bytes(), &allResp)
	if len(allResp.Results) != 2 || allResp.Omitted != 0 {
		t.Fatalf("expected both results restored, got %+v", allResp)
	}

	// AI answer and follow-up respect omit so omitted hosts are never cited.
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Answer [1]\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()
	if w := do(h, "PUT", "/api/ai/config", `{"enabled":true,"baseUrl":"`+llm.URL+`/v1","model":"m","maxTokens":0}`, sameOriginHdr); w.Code != 200 {
		t.Fatalf("ai config: %d %s", w.Code, w.Body)
	}
	wAI := do(h, "GET", "/api/ai/answer?q=test%3F&omit=example.com", "", nil)
	if wAI.Code != 200 || strings.Contains(wAI.Body.String(), "a.example.com") || !strings.Contains(wAI.Body.String(), "blocked.org") {
		t.Fatalf("ai answer with omit: %d %s", wAI.Code, wAI.Body)
	}
	wFollow := do(h, "POST", "/api/ai/followup", `{"q":"test?","time":"","omit":"example.com","messages":[{"role":"assistant","content":"a"},{"role":"user","content":"more?"}]}`, sameOriginHdr)
	if wFollow.Code != 200 || strings.Contains(wFollow.Body.String(), "a.example.com") || !strings.Contains(wFollow.Body.String(), "blocked.org") {
		t.Fatalf("ai followup with omit: %d %s", wFollow.Code, wFollow.Body)
	}

	// Malformed direct API omit filters return 400 without hitting upstream.
	callsBefore = fp.calls
	tooMany := "a1.com,a2.com,a3.com,a4.com,a5.com,a6.com,a7.com,a8.com,a9.com"
	for _, raw := range []string{
		"omit=",
		"omit=example.com,",
		"omit=,example.com",
		"omit=example.com..",
		"omit=example%252ecom",
		"omit=bad!host",
		"omit=https://example.com",
		"omit=127.0.0.1",
		"omit=localhost",
		"omit=example.com&omit=other.org",
		"omit=" + tooMany,
	} {
		if w := do(h, "GET", "/api/search?q=badomit&"+raw, "", nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_omit") {
			t.Errorf("/api/search?%s = %d %s", raw, w.Code, w.Body)
		}
	}
	if w := do(h, "POST", "/api/ai/followup", `{"q":"test?","time":"","omit":"bad!host","messages":[{"role":"assistant","content":"a"},{"role":"user","content":"more?"}]}`, sameOriginHdr); w.Code != http.StatusBadRequest {
		t.Errorf("followup invalid omit = %d %s", w.Code, w.Body)
	}
	if fp.calls != callsBefore {
		t.Fatalf("invalid omit triggered %d upstream calls", fp.calls-callsBefore)
	}

	// SPA-shell bang guard: headlines containing !bang or !ai with a valid omit
	// reach News as literal text (200 shell), while ordinary bang queries still redirect.
	for _, path := range []string{
		"/search?q=" + url.QueryEscape("!w Brussels vote") + "&type=news&omit=example.com",
		"/search?q=" + url.QueryEscape("Breaking news !g") + "&type=news&omit=example.com",
		"/search?q=" + url.QueryEscape("!ai EU summit") + "&type=news&omit=example.com",
		"/search?q=" + url.QueryEscape(headline) + "&type=news&omit=example.com",
	} {
		if w := do(h, "GET", path, "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ze-boot") {
			t.Errorf("GET %s = %d loc=%q, want 200 SPA shell", path, w.Code, w.Header().Get("Location"))
		}
	}
	if w := do(h, "GET", "/search?q="+url.QueryEscape("!w cats")+"&type=news", "", nil); w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "wikipedia.org") {
		t.Errorf("ordinary bang without omit must still redirect: %d loc=%q", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/search?q="+url.QueryEscape("!w cats")+"&type=images&omit=example.com", "", nil); w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "wikipedia.org") {
		t.Errorf("non-web/news vertical must not skip bang redirect: %d loc=%q", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/search?q="+url.QueryEscape("!ai hello"), "", nil); w.Code != http.StatusFound || w.Header().Get("Location") != "/search?ai=1&q=hello" {
		t.Errorf("ordinary !ai without omit must still redirect: %d loc=%q", w.Code, w.Header().Get("Location"))
	}
}
