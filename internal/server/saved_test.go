package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// noCacheProvider stands in for a provider whose terms forbid storing results.
type noCacheProvider struct{ fakeProvider }

func (*noCacheProvider) Cacheable() bool { return false }
func (*noCacheProvider) AllowAI() bool   { return false }

func newSavedTestServer(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pub, _ := url.Parse("https://search.test")
	aiSvc, err := ai.NewService(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	sr := search.NewService([]provider.Instance{
		{ID: 1, Name: "Fake", Type: "fake", Provider: &fakeProvider{}},
		{ID: 2, Name: "Brave", Type: "brave", Provider: &noCacheProvider{}},
	})
	images := imgproxy.New([]byte(strings.Repeat("k", 32)), fakeImages{}, fakeImages{})
	srv, err := New(&config.Config{PublicURL: pub, Auth: config.AuthNone}, st, nil, sr, favicon.NewService(st), aiSvc, images,
		rates.New(st, &fakeRates{}, time.Now), pages.New(fakePages{}), paywall.New(&fakePaywallFetcher{}, time.Now),
		fstest.MapFS{"index.html": {Data: []byte(`<html><script id="ze-boot">1</script></html>`)}})
	if err != nil {
		t.Fatal(err)
	}
	return srv.Handler(), st
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func decodeBody[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func TestSavedLibraryAPI(t *testing.T) {
	h, _ := newSavedTestServer(t)
	fake := []api.Source{{Provider: "fake"}}
	published := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	// One of each kind; places keep coordinates, images keep the original only.
	inputs := []api.SavedInput{
		{Kind: api.SavedKindWeb, URL: "https://example.net/guide?utm_source=x", Title: "Guide", Snippet: "A guide", Sources: fake},
		{Kind: api.SavedKindNews, URL: "https://news.example/a", Title: "Article", Publisher: "Daily", Published: &published, Sources: fake},
		{Kind: api.SavedKindImage, URL: "https://photos.example/page", Title: "Photo", Image: &api.SavedImage{OriginalURL: "https://cdn.example/p.jpg", Width: 800, Height: 600}, Sources: fake},
		{Kind: api.SavedKindPlace, URL: "https://www.openstreetmap.org/node/1", Title: "Ramen bar", Place: &api.SavedPlace{Lat: 35.68, Lon: 139.76, Address: "Tokyo", Website: "javascript:alert(1)"}, Sources: fake},
		{Kind: api.SavedKindVideo, URL: "https://video.example/v/1", Title: "Walk", Video: &api.SavedVideo{DurationSec: 90, Author: "Ann"}, Sources: fake},
	}
	ids := map[api.SavedKind]int64{}
	for _, in := range inputs {
		w := do(h, "POST", "/api/saved", mustJSON(t, in), nil)
		if w.Code != http.StatusCreated {
			t.Fatalf("save %s = %d %s", in.Kind, w.Code, w.Body.String())
		}
		it := decodeBody[api.SavedItem](t, w.Body.Bytes())
		if it.Limited || it.Title != in.Title {
			t.Fatalf("save %s kept %+v", in.Kind, it)
		}
		ids[in.Kind] = it.ID
	}
	lib := decodeBody[api.SavedLibrary](t, do(h, "GET", "/api/saved", "", nil).Body.Bytes())
	if len(lib.Items) != 5 {
		t.Fatalf("library has %d items", len(lib.Items))
	}
	for _, it := range lib.Items {
		switch it.Kind {
		case api.SavedKindPlace:
			if it.Place == nil || it.Place.Lat != 35.68 || it.Place.Website != "" {
				t.Fatalf("place = %+v", it.Place)
			}
		case api.SavedKindImage:
			if it.Image == nil || it.Image.OriginalURL != "https://cdn.example/p.jpg" || it.Image.Width != 800 {
				t.Fatalf("image = %+v", it.Image)
			}
		case api.SavedKindWeb:
			if it.URL != "https://example.net/guide?utm_source=x" || it.Host != "example.net" {
				t.Fatalf("web = %+v", it)
			}
		}
	}

	// Duplicate saves (scheme, www., fragment, tracking params) are idempotent.
	dup := api.SavedInput{Kind: api.SavedKindWeb, URL: "http://www.example.net/guide/#top", Title: "Other", Sources: fake}
	w := do(h, "POST", "/api/saved", mustJSON(t, dup), nil)
	if got := decodeBody[api.SavedItem](t, w.Body.Bytes()); w.Code != http.StatusOK || got.ID != ids[api.SavedKindWeb] || got.Title != "Guide" {
		t.Fatalf("duplicate save = %d %s", w.Code, w.Body.String())
	}

	// Signed proxy URLs and unknown fields are rejected, not stored.
	for name, body := range map[string]string{
		"thumbnail":      `{"kind":"image","url":"https://a.example","image":{"originalUrl":"https://a.example/x.png","thumbnail":"/img?sig=1"},"sources":[]}`,
		"query":          `{"kind":"web","url":"https://a.example","query":"cats","sources":[]}`,
		"relative image": `{"kind":"image","url":"https://a.example","image":{"originalUrl":"/img?u=x&s=sig"},"sources":[]}`,
		"javascript":     `{"kind":"web","url":"javascript:alert(1)","sources":[]}`,
		"own proxy":      `{"kind":"image","url":"https://a.example","image":{"originalUrl":"https://example.com/img?u=x&s=sig"},"sources":[]}`,
		"own page":       `{"kind":"web","url":"https://EXAMPLE.com/search?q=x","sources":[]}`,
		"own port":       `{"kind":"web","url":"https://example.com:443/img?u=x&s=sig","sources":[]}`,
		"own root dot":   `{"kind":"web","url":"https://example.com./search?q=x","sources":[]}`,
		"credentials":    `{"kind":"web","url":"https://user:pw@a.example","sources":[]}`,
		"kind":           `{"kind":"podcast","url":"https://a.example","sources":[]}`,
		"notes":          mustJSON(t, api.SavedInput{Kind: api.SavedKindWeb, URL: "https://a.example", Notes: strings.Repeat("n", 4001)}),
		"tag comma":      mustJSON(t, api.SavedInput{Kind: api.SavedKindWeb, URL: "https://a.example", Tags: []string{"a,b"}}),
		"collection":     mustJSON(t, api.SavedInput{Kind: api.SavedKindWeb, URL: "https://a.example", CollectionIDs: []int64{999}}),
		"place":          mustJSON(t, api.SavedInput{Kind: api.SavedKindPlace, URL: "https://a.example", Place: &api.SavedPlace{Lat: 91}, Sources: fake}),
		"long url":       mustJSON(t, api.SavedInput{Kind: api.SavedKindWeb, URL: "https://a.example/" + strings.Repeat("a", 2048)}),
	} {
		if w := do(h, "POST", "/api/saved", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: save = %d %s, want 400", name, w.Code, w.Body.String())
		}
	}

	// Collections: share one item between two, rename, remove one (items stay).
	trip := decodeBody[api.SavedCollection](t, do(h, "POST", "/api/saved/collections", `{"name":"  Tokyo   trip "}`, nil).Body.Bytes())
	food := decodeBody[api.SavedCollection](t, do(h, "POST", "/api/saved/collections", `{"name":"Food"}`, nil).Body.Bytes())
	if trip.Name != "Tokyo trip" {
		t.Fatalf("collection name = %q", trip.Name)
	}
	if w := do(h, "POST", "/api/saved/collections", `{"name":"food"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate collection = %d", w.Code)
	}
	if w := do(h, "POST", "/api/saved/collections", `{"name":""}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("empty collection = %d", w.Code)
	}
	// Create-and-file is atomic: an unknown item creates nothing.
	if w := do(h, "POST", "/api/saved/collections", `{"name":"Ghost","itemId":999}`, nil); w.Code != http.StatusNotFound {
		t.Fatalf("file unknown item = %d", w.Code)
	}
	picks := decodeBody[api.SavedCollection](t, do(h, "POST", "/api/saved/collections", fmt.Sprintf(`{"name":"Picks","itemId":%d}`, ids[api.SavedKindVideo]), nil).Body.Bytes())
	lib0 := decodeBody[api.SavedLibrary](t, do(h, "GET", "/api/saved", "", nil).Body.Bytes())
	for _, c := range lib0.Collections {
		if c.Name == "Ghost" {
			t.Fatal("collection created for an unknown item")
		}
	}
	filed := false
	for _, it := range lib0.Items {
		if it.ID == ids[api.SavedKindVideo] {
			filed = len(it.CollectionIDs) == 1 && it.CollectionIDs[0] == picks.ID
		}
	}
	if !filed {
		t.Fatalf("video not filed in Picks: %+v", lib0.Items)
	}
	if w := do(h, "DELETE", fmt.Sprintf("/api/saved/collections/%d", picks.ID), "", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete picks = %d", w.Code)
	}
	place := ids[api.SavedKindPlace]
	w = do(h, "PATCH", fmt.Sprintf("/api/saved/%d", place), fmt.Sprintf(`{"notes":"Go early","tags":["#ramen","Ramen","# lunch"],"collectionIds":[%d,%d]}`, trip.ID, food.ID), nil)
	edited := decodeBody[api.SavedItem](t, w.Body.Bytes())
	if w.Code != http.StatusOK || edited.Notes != "Go early" || strings.Join(edited.Tags, ",") != "ramen,lunch" || len(edited.CollectionIDs) != 2 || edited.Title != "Ramen bar" {
		t.Fatalf("edit = %d %s", w.Code, w.Body.String())
	}
	// Single membership changes leave the others alone.
	w = do(h, "PATCH", fmt.Sprintf("/api/saved/%d", place), fmt.Sprintf(`{"removeCollectionIds":[%d]}`, food.ID), nil)
	if got := decodeBody[api.SavedItem](t, w.Body.Bytes()); len(got.CollectionIDs) != 1 || got.CollectionIDs[0] != trip.ID {
		t.Fatalf("remove membership = %s", w.Body.String())
	}
	w = do(h, "PATCH", fmt.Sprintf("/api/saved/%d", place), fmt.Sprintf(`{"addCollectionIds":[%d,%d]}`, food.ID, trip.ID), nil)
	if got := decodeBody[api.SavedItem](t, w.Body.Bytes()); len(got.CollectionIDs) != 2 {
		t.Fatalf("add membership = %s", w.Body.String())
	}
	if w := do(h, "PATCH", fmt.Sprintf("/api/saved/%d", place), `{"addCollectionIds":[999]}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("add unknown collection = %d", w.Code)
	}
	if w := do(h, "PATCH", fmt.Sprintf("/api/saved/%d", place), `{"title":"`+strings.Repeat("t", 301)+`"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("long title = %d", w.Code)
	}
	if w := do(h, "PUT", fmt.Sprintf("/api/saved/collections/%d", trip.ID), `{"name":"Japan"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "DELETE", fmt.Sprintf("/api/saved/collections/%d", food.ID), "", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete collection = %d", w.Code)
	}

	// Batch lookup echoes submitted URLs and marks annotated items.
	look := decodeBody[api.SavedLookupResponse](t, do(h, "POST", "/api/saved/lookup", mustJSON(t, api.SavedLookupRequest{URLs: []string{
		"https://openstreetmap.org/node/1", "https://cdn.example/p.jpg", "https://nope.example", "not a url",
	}}), nil).Body.Bytes())
	if len(look.Saved) != 2 || look.Saved[0].URL != "https://openstreetmap.org/node/1" || look.Saved[0].ID != place ||
		!look.Saved[0].Annotated || len(look.Saved[0].CollectionIDs) != 1 || look.Saved[1].ID != ids[api.SavedKindImage] || look.Saved[1].Annotated {
		t.Fatalf("lookup = %+v", look)
	}
	if w := do(h, "POST", "/api/saved/lookup", mustJSON(t, api.SavedLookupRequest{URLs: make([]string, 201)}), nil); w.Code != http.StatusBadRequest {
		t.Fatalf("oversized lookup = %d", w.Code)
	}

	// Remove an item.
	if w := do(h, "DELETE", fmt.Sprintf("/api/saved/%d", place), "", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", w.Code)
	}
	if w := do(h, "DELETE", fmt.Sprintf("/api/saved/%d", place), "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d", w.Code)
	}
	lib = decodeBody[api.SavedLibrary](t, do(h, "GET", "/api/saved", "", nil).Body.Bytes())
	if len(lib.Items) != 4 || len(lib.Collections) != 1 || lib.Collections[0].Name != "Japan" {
		t.Fatalf("library after removals = %+v", lib)
	}
}

func TestSavedRespectsProviderPolicy(t *testing.T) {
	h, _ := newSavedTestServer(t)
	for name, sources := range map[string][]api.Source{
		"brave":   {{Provider: "brave"}},
		"unknown": {{Provider: "gone"}},
		"none":    nil,
	} {
		in := api.SavedInput{
			Kind: api.SavedKindImage, URL: "https://" + name + ".example/page", Title: "Provider title", Snippet: "Provider snippet",
			Image: &api.SavedImage{OriginalURL: "https://" + name + ".example/i.png", Width: 10, Height: 10},
			Place: &api.SavedPlace{Lat: 1, Lon: 2}, Video: &api.SavedVideo{Author: "x"},
			Sources: sources, Notes: "my words", Tags: []string{"mine"},
		}
		w := do(h, "POST", "/api/saved", mustJSON(t, in), nil)
		it := decodeBody[api.SavedItem](t, w.Body.Bytes())
		if w.Code != http.StatusCreated || !it.Limited || it.Title != "" || it.Snippet != "" || it.Place != nil || it.Video != nil ||
			it.Image == nil || it.Image.OriginalURL == "" || it.Image.Width != 0 || it.Notes != "my words" || it.Tags[0] != "mine" {
			t.Fatalf("%s: limited save = %d %s", name, w.Code, w.Body.String())
		}
		// The owner may still title it themselves.
		w = do(h, "PATCH", fmt.Sprintf("/api/saved/%d", it.ID), `{"title":"My title"}`, nil)
		if got := decodeBody[api.SavedItem](t, w.Body.Bytes()); got.Title != "My title" || !got.Limited {
			t.Fatalf("%s: titled = %s", name, w.Body.String())
		}
	}
}

func TestSavedBangRouting(t *testing.T) {
	h, st := newSavedTestServer(t)
	for q, want := range map[string]string{
		"!saved":             "/saved",
		"!saved tokyo ramen": "/saved?q=tokyo+ramen",
		"tokyo !SAVED":       "/saved?q=tokyo",
	} {
		w := do(h, "GET", "/search?q="+url.QueryEscape(q), "", nil)
		if w.Code != http.StatusFound || w.Header().Get("Location") != want {
			t.Errorf("%q = %d %q, want %q", q, w.Code, w.Header().Get("Location"), want)
		}
	}
	// A leading bang wins over a trailing !saved.
	if w := do(h, "GET", "/search?q="+url.QueryEscape("!g cats !saved"), "", nil); w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "https://") {
		t.Fatalf("leading bang = %d %q", w.Code, w.Header().Get("Location"))
	}
	// `!ai` after `!saved` still lands in the library, never a provider search.
	loc := "/search?q=" + url.QueryEscape("!saved notes !ai")
	for range 3 {
		w := do(h, "GET", loc, "", nil)
		if w.Code != http.StatusFound {
			t.Fatalf("%s = %d, want a redirect", loc, w.Code)
		}
		if loc = w.Header().Get("Location"); strings.HasPrefix(loc, "/saved") {
			break
		}
	}
	if loc != "/saved?q=notes" {
		t.Fatalf("!saved with !ai ended at %q", loc)
	}
	// A bang in the middle is not a library search.
	if w := do(h, "GET", "/search?q="+url.QueryEscape("a !saved b"), "", nil); w.Code != http.StatusOK {
		t.Fatalf("mid-query bang = %d %s", w.Code, w.Header().Get("Location"))
	}
	// A custom bang with the same trigger keeps precedence.
	if err := st.UpsertBang(context.Background(), store.OwnerID, api.BangInput{Trigger: "saved", Name: "Mine", URL: "https://mine.example/?q={q}"}); err != nil {
		t.Fatal(err)
	}
	if w := do(h, "GET", "/search?q="+url.QueryEscape("!saved x"), "", nil); w.Code != http.StatusFound || w.Header().Get("Location") != "https://mine.example/?q=x" {
		t.Fatalf("custom bang = %d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestKeyModeSavedIsolationAndStaleTabs(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	ctx := context.Background()

	if rec := env.do("GET", "/api/saved", nil, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anon library = %d", rec.Code)
	}
	recA := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindOwner, Token: env.boot.OwnerClaimToken}, nil, nil)
	issuedA := decodeBody[api.IssuedKeyResponse](t, recA.Body.Bytes())
	cookieA := findCookie(recA.Result().Cookies(), profileCookieHTTPS)
	inv, _, err := env.st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recB := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindInvite, Token: inv}, nil, nil)
	issuedB := decodeBody[api.IssuedKeyResponse](t, recB.Body.Bytes())
	cookieB := findCookie(recB.Result().Cookies(), profileCookieHTTPS)
	hdrA := map[string]string{profileHeaderName: issuedA.ProfileID}
	hdrB := map[string]string{profileHeaderName: issuedB.ProfileID}

	in := api.SavedInput{Kind: api.SavedKindWeb, URL: "https://a-private.example/", Title: "A private", Sources: []api.Source{{Provider: "fake"}}}
	// Stale-tab guard: no header, or another profile's header, is refused.
	if rec := env.do("POST", "/api/saved", in, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("save without profile header = %d", rec.Code)
	}
	if rec := env.do("POST", "/api/saved", in, []*http.Cookie{cookieA}, hdrB); rec.Code != http.StatusConflict {
		t.Fatalf("save with stale profile header = %d", rec.Code)
	}
	if rec := env.do("GET", "/api/saved", nil, []*http.Cookie{cookieA}, hdrB); rec.Code != http.StatusConflict {
		t.Fatalf("read with stale profile header = %d", rec.Code)
	}
	rec := env.do("POST", "/api/saved", in, []*http.Cookie{cookieA}, hdrA)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	itemA := decodeBody[api.SavedItem](t, rec.Body.Bytes())
	collA := decodeBody[api.SavedCollection](t, env.do("POST", "/api/saved/collections", api.SavedCollectionInput{Name: "A trip"}, []*http.Cookie{cookieA}, hdrA).Body.Bytes())

	// Profile B sees nothing and can't touch A's ids.
	if lib := decodeBody[api.SavedLibrary](t, env.do("GET", "/api/saved", nil, []*http.Cookie{cookieB}, nil).Body.Bytes()); len(lib.Items) != 0 || len(lib.Collections) != 0 {
		t.Fatalf("B library = %+v", lib)
	}
	if look := decodeBody[api.SavedLookupResponse](t, env.do("POST", "/api/saved/lookup", api.SavedLookupRequest{URLs: []string{in.URL}}, []*http.Cookie{cookieB}, hdrB).Body.Bytes()); len(look.Saved) != 0 {
		t.Fatalf("B lookup = %+v", look)
	}
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", fmt.Sprintf("/api/saved/%d", itemA.ID), api.SavedUpdate{Notes: new(string)}},
		{"DELETE", fmt.Sprintf("/api/saved/%d", itemA.ID), nil},
		{"PUT", fmt.Sprintf("/api/saved/collections/%d", collA.ID), api.SavedCollectionInput{Name: "Hijack"}},
		{"DELETE", fmt.Sprintf("/api/saved/collections/%d", collA.ID), nil},
	} {
		if rec := env.do(tc.method, tc.path, tc.body, []*http.Cookie{cookieB}, hdrB); rec.Code != http.StatusNotFound {
			t.Errorf("B %s %s = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
	if rec := env.do("POST", "/api/saved", api.SavedInput{Kind: api.SavedKindWeb, URL: "https://b.example", CollectionIDs: []int64{collA.ID}}, []*http.Cookie{cookieB}, hdrB); rec.Code != http.StatusBadRequest {
		t.Fatalf("B used A's collection = %d", rec.Code)
	}
	// !saved resolves per profile: B's custom bang never applies to A.
	env.do("PUT", "/api/bangs/custom", api.BangInput{Trigger: "saved", URL: "https://b-only.example/?q={q}"}, []*http.Cookie{cookieB}, hdrB)
	if rec := env.do("GET", "/search?q=!saved+x", nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/saved?q=x" {
		t.Fatalf("A !saved = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := env.do("GET", "/search?q=!saved+x", nil, []*http.Cookie{cookieB}, nil); rec.Header().Get("Location") != "https://b-only.example/?q=x" {
		t.Fatalf("B !saved = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// Deleting A's profile works with a library present; the store test checks
	// the rows are gone.
	if rec := env.do("DELETE", "/api/auth/profile", nil, []*http.Cookie{cookieA}, hdrA); rec.Code != http.StatusNoContent {
		t.Fatalf("delete profile = %d %s", rec.Code, rec.Body.String())
	}
}
