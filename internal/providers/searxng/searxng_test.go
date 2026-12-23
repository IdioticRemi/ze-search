package searxng

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

func TestNewsMetadata(t *testing.T) {
	for _, published := range []*string{nil, new("2025-01-02")} {
		r := rawResponse{Results: []rawResult{{URL: "https://example.com/story", Title: "Story", Metadata: "18/04/2024 | Outlet", PublishedDate: published}}}
		got := r.toResponse(provider.VerticalNews).Results[0]
		want := "2024-04-18"
		if published != nil {
			want = "2025-01-02"
		}
		if got.Publisher != "Outlet" || got.Published == nil || got.Published.Format("2006-01-02") != want {
			t.Fatalf("news: %+v", got)
		}
		if r.toResponse(provider.VerticalWeb).Results[0].Publisher != "" {
			t.Fatal("news metadata leaked to web")
		}
	}
	for _, tc := range []struct{ input, date, publisher string }{
		{"18/04/2024 | Yahoo Finance", "2024-04-18", "Yahoo Finance"},
		{"03/04/2024 | Outlet", "2024-04-03", "Outlet"},
		{"1 hour ago | Space.com", "", "Space.com"},
		{"2024-04-18 | Outlet", "", "Outlet"},
		{"31/02/2024 | Outlet", "", "Outlet"},
		{" | Outlet", "", ""},
		{"1 hour ago | ", "", ""},
		{"01/01/1994 | Outlet", "", "Outlet"},
		{"01/01/2099 | Outlet", "", "Outlet"},
		{"", "", ""},
	} {
		d, p := parseNewsMetadata(tc.input)
		date := ""
		if d != nil {
			date = d.Format("2006-01-02")
		}
		if date != tc.date || p != tc.publisher {
			t.Errorf("%q: %q, %q", tc.input, date, p)
		}
	}
	for _, date := range []string{"1994-01-01", "2099-01-01", time.Now().Add(48 * time.Hour).Format(time.RFC3339)} {
		if _, ok := parseDate(date); ok {
			t.Errorf("accepted %q", date)
		}
	}
}

func TestNewsFixture(t *testing.T) {
	body, err := os.ReadFile("testdata/news.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("categories") != "news" || r.URL.Query().Get("time_range") != "week" {
			t.Error("wrong news parameters")
		}
		w.Write(body)
	}))
	defer srv.Close()
	c, _ := New(Config{URL: srv.URL})
	resp, err := c.Search(context.Background(), provider.Query{Text: "space", Vertical: provider.VerticalNews, TimeRange: api.TimeRangeWeek})
	if err != nil || len(resp.Results) != 6 || len(resp.Degraded) != 1 || resp.Next != "2" {
		t.Fatalf("response=%+v err=%v", resp, err)
	}
	if resp.Results[0].Publisher != "Space.com" || resp.Results[0].Published != nil {
		t.Fatalf("relative metadata must retain publisher without guessing age: %+v", resp.Results[0])
	}
	// Absolute metadata and missing dates aren't present in this live sample.
	// Exercise them separately without inventing upstream fixture data.
	date := "2025-01-02"
	raw := rawResponse{Results: []rawResult{
		{URL: "https://a.example/1", Title: "A", Metadata: "18/04/2024 | Outlet"},
		{URL: "https://a.example/2", Title: "B", Metadata: "18/04/2024 | Outlet", PublishedDate: &date},
		{URL: "https://a.example/3", Title: "C"},
	}}
	got := raw.toResponse(provider.VerticalNews).Results
	if got[0].Published.Format("2006-01-02") != "2024-04-18" || got[0].Publisher != "Outlet" || got[1].Published.Format("2006-01-02") != date || got[2].Published != nil {
		t.Fatalf("results=%+v", got)
	}
	if raw.toResponse(provider.VerticalWeb).Results[0].Publisher != "" {
		t.Fatal("metadata applied outside news")
	}
}

func TestVideoFixture(t *testing.T) {
	body, err := os.ReadFile("testdata/videos.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("categories") != "videos" || q.Get("time_range") != "week" || q.Get("safesearch") != "2" {
			t.Error("wrong video parameters")
		}
		w.Write(body)
	}))
	defer srv.Close()
	c, _ := New(Config{URL: srv.URL})
	resp, err := c.Search(context.Background(), provider.Query{Text: "space", Vertical: provider.VerticalVideos, TimeRange: api.TimeRangeWeek, SafeSearch: 2})
	if err != nil || len(resp.Results) != 8 || resp.Next != "2" {
		t.Fatalf("response: %+v, %v", resp, err)
	}
	if v := resp.Results[0].Video; v == nil || v.DurationSec != 2722 || v.Author != "Fedi.Video on PeerTube" || v.Views != 172 {
		t.Fatalf("video: %+v", v)
	}
	for _, r := range resp.Results {
		if r.Kind != api.ResultKindVideo || r.Video == nil {
			t.Fatal("missing video payload")
		}
	}
}

func TestVideoFields(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`"1:00"`, 60}, {`"1:02:03"`, 3723}, {`42`, 42}, {`"42"`, 42}, {`"0:00"`, 0}, {`null`, 0}, {`""`, 0}, {`"live"`, 0}, {`-1`, 0}, {`1.5`, 0}, {`"1:60"`, 0}, {`"1:02:60"`, 0}, {`"1:2:3:4"`, 0}, {`"99999999999999"`, 0}, {`{}`, 0},
	} {
		if got := parseDuration(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("duration %s: %d want %d", tc.raw, got, tc.want)
		}
	}
	for _, tc := range []struct {
		raw  string
		want int64
	}{{`123`, 123}, {`"456"`, 456}, {`null`, 0}, {`"many"`, 0}, {`-1`, 0}, {`1.2`, 0}, {`"9223372036854775808"`, 0}} {
		if got := parseCount(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("views %s: %d", tc.raw, got)
		}
	}
	var ids []string
	for _, thumb := range []string{"", "http://example.com/thumb.jpg", "javascript:alert(1)", "https://example.com/thumb.jpg"} {
		raw := rawResponse{Results: []rawResult{{URL: "https://youtube.com/watch?v=A", Title: "A", Thumbnail: thumb}, {URL: "https://youtube.com/watch?v=B", Title: "B"}}}
		got := raw.toResponse(provider.VerticalVideos).Results
		if len(got) != 2 || got[0].ID == got[1].ID {
			t.Fatalf("distinct videos lost: %+v", got)
		}
		if (got[0].Video.Thumbnail != "") != strings.HasPrefix(thumb, "https:") {
			t.Errorf("thumbnail %q", thumb)
		}
		ids = append(ids, got[0].ID)
	}
	for _, id := range ids {
		if id != ids[0] {
			t.Fatal("thumbnail changed video identity")
		}
	}
}

func TestMapsVerticalFixture(t *testing.T) {
	body, err := os.ReadFile("testdata/maps.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("categories") != "map" || r.URL.Query().Has("time_range") {
			t.Errorf("wrong map parameters")
		}
		w.Write(body)
	}))
	defer srv.Close()
	c, _ := New(Config{URL: srv.URL})
	resp, err := c.Search(context.Background(), provider.Query{Text: "bakery ghent", Vertical: provider.VerticalMaps, TimeRange: api.TimeRangeWeek})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 5 || resp.Next != "" || resp.Prev != "" {
		t.Fatalf("response: %+v", resp)
	}
	if p := resp.Results[0].Place; p == nil || p.Lat != 51.0445594 || p.Lon != 3.7266116 || p.Address != "Sint-Pietersnieuwstraat 99, 9000 Ghent, Belgium" || p.OpeningHours != "Mo-Sa 11:00-18:00" || p.Country != "Belgium" || p.CountryCode != "be" || p.Locality != "Ghent" {
		t.Fatalf("shop: %+v", p)
	}
	if p := resp.Results[2].Place; p.Website != "https://www.kultur-gent.com/" || p.Phone != "+32 9 430 07 00" {
		t.Fatalf("contacts: %+v", p)
	}
	if p := resp.Results[3].Place; p.Lat != 51.0538286 {
		t.Fatalf("numeric city coordinate: %+v", p)
	}
	if resp.Results[4].Place.Lat != 51.05 {
		t.Fatal("polygon must use latitude, not geometry")
	}
}

func TestPlaceAddressOrder(t *testing.T) {
	for _, tc := range []struct{ country, want string }{
		{"be", "Main Street 9, 12345 Springfield, Country"},
		{"de", "Main Street 9, 12345 Springfield, Country"},
		{"us", "9 Main Street, Springfield 12345, Country"},
		{"ca", "9 Main Street, Springfield 12345, Country"},
		{"gb", "9 Main Street, Springfield 12345, Country"},
		{"ie", "9 Main Street, Springfield 12345, Country"},
		{"au", "9 Main Street, Springfield 12345, Country"},
		{"nz", "9 Main Street, Springfield 12345, Country"},
		{"fr", "9 Main Street, Springfield 12345, Country"},
	} {
		t.Run(tc.country, func(t *testing.T) {
			got := addressLine(mapAddress{Name: "Shop", HouseNumber: "9;9A", Road: "Main Street", Locality: "Springfield", Postcode: "12345", Country: "Country", CountryCode: tc.country})
			if got != tc.want {
				t.Fatalf("%q, want %q", got, tc.want)
			}
		})
	}
}

func TestPlaceReferenceAddress(t *testing.T) {
	for _, tc := range []struct {
		name, road, category string
		address              bool
	}{
		{"", "Hauptstraße", "Wohnstraße", true},
		{"Hauptstraße", "Hauptstraße", "Wohnstraße", true},
		{"", "Rue de la Loi", "Rue résidentielle", true},
		{"Bakery", "Main Street", "bakery", false},
		{"Ghent", "", "city", false},
	} {
		t.Run(tc.name+tc.category, func(t *testing.T) {
			r, ok := placeResult(rawResult{Title: tc.name + " place", Latitude: json.RawMessage(`51`), Longitude: json.RawMessage(`3`), MapType: tc.category, Address: mapAddress{Name: tc.name, Road: tc.road, Locality: "Ghent"}})
			if !ok || r.Place.IsAddress != tc.address || r.Place.Locality != "Ghent" {
				t.Fatalf("place=%+v", r.Place)
			}
		})
	}
}

func TestPlaceValidation(t *testing.T) {
	for _, tc := range []struct {
		lat, lon string
		valid    bool
	}{
		{`"51"`, `3`, true}, {`0`, `0`, true}, {`90`, `180`, true}, {`-90`, `-180`, true},
		{`null`, `3`, false}, {`"bad"`, `3`, false}, {`"NaN"`, `3`, false}, {`"Inf"`, `3`, false}, {`91`, `3`, false}, {`51`, `181`, false},
	} {
		t.Run(tc.lat+tc.lon, func(t *testing.T) {
			var raw rawResult
			if err := json.Unmarshal([]byte(`{"title":"Place","latitude":`+tc.lat+`,"longitude":`+tc.lon+`}`), &raw); err != nil {
				t.Fatal(err)
			}
			_, ok := placeResult(raw)
			if ok != tc.valid {
				t.Fatalf("valid=%v", ok)
			}
		})
	}
	for _, tc := range []struct {
		phone string
		valid bool
	}{
		{"+32 (9) 430-07-00", true}, {"123456", true}, {"12345", false}, {"123456789012345678901", false}, {"javascript:123456", false}, {"123456 ext 3", false},
	} {
		if validPhone(tc.phone) != tc.valid {
			t.Errorf("phone %q", tc.phone)
		}
	}
	var raw rawResult
	json.Unmarshal([]byte(`{"title":"Place","latitude":51,"longitude":3,"links":[{"url":"javascript:alert(1)","url_label":"javascript:alert(1)"},{"url":"tel:123abc456","url_label":"123abc456"}]}`), &raw)
	r, _ := placeResult(raw)
	if r.Place.Website != "" || r.Place.Phone != "" {
		t.Fatal("unsafe contacts survived")
	}
	json.Unmarshal([]byte(`{"title":"Place","latitude":51,"longitude":3,"links":[{"label":"Mastodon","url":"https://social.example/@shop","url_label":"https://social.example/@shop"}]}`), &raw)
	r, _ = placeResult(raw)
	if r.Place.Website != "" {
		t.Fatal("social contact became Website")
	}
	first := r.ID
	raw.Longitude = json.RawMessage(`3.00000001`)
	r, _ = placeResult(raw)
	if r.ID != first {
		t.Fatal("fallback coordinate rounding changed identity")
	}
}

func fixtureServer(t *testing.T, status int, body string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" && r.URL.Query().Get("format") != "json" {
			t.Errorf("format=json not requested: %s", r.URL.RawQuery)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSearchMapsFixture(t *testing.T) {
	body, err := os.ReadFile("testdata/search.json")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := fixtureServer(t, 200, string(body)).Search(context.Background(), provider.Query{Text: "rust axum", Cursor: "2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("want 2 results (unsafe URL and empty title dropped), got %d", len(resp.Results))
	}
	if r := resp.Results[0]; r.Host != "docs.rs" || len(r.Sources) != 1 || len(r.Sources[0].Engines) != 2 {
		t.Errorf("result 0 = %+v", r)
	}
	if resp.Results[1].Published == nil {
		t.Error("publishedDate not parsed")
	}
	if len(resp.Answers) != 2 || resp.Answers[1].URL == "" {
		t.Errorf("answers = %+v", resp.Answers)
	}
	if resp.Infobox == nil || len(resp.Infobox.Links) != 1 {
		t.Errorf("infobox = %+v", resp.Infobox)
	}
	if len(resp.Degraded) != 1 || resp.Degraded[0].Engine != "brave" {
		t.Errorf("degraded = %+v", resp.Degraded)
	}
	if resp.Next != "3" || resp.Prev != "1" {
		t.Errorf("cursors next=%q prev=%q", resp.Next, resp.Prev)
	}
}

func TestInfoboxPhotoAndFacts(t *testing.T) {
	body, err := os.ReadFile("testdata/infobox.json")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := fixtureServer(t, 200, string(body)).Search(context.Background(), provider.Query{Text: "cairo"})
	if err != nil {
		t.Fatal(err)
	}
	box := resp.Infobox
	if box == nil || !strings.HasPrefix(box.Image, "https://upload.wikimedia.org/") || box.URL != "https://en.wikipedia.org/wiki/Cairo" {
		t.Fatalf("infobox = %+v", box)
	}
	var labels []string
	for _, f := range box.Facts {
		labels = append(labels, f.Label)
	}
	// Non-string, empty, unlabelled and repeated attributes are dropped.
	want := []string{"Inception", "Country", "Head of government", "Official language", "Population", "Area", "Postal code", "Native name", "Twinned with"}
	if !slices.Equal(labels, want) {
		t.Errorf("labels = %q, want %q", labels, want)
	}
	if long := box.Facts[8].Value; utf8.RuneCountInString(long) > maxFactValue || !strings.HasSuffix(long, "…") {
		t.Errorf("long value not clipped: %q", long)
	}
}

func TestInfoboxVariants(t *testing.T) {
	var many []string
	for i := range 40 {
		many = append(many, fmt.Sprintf(`{"label":"L%d","value":"v"}`, i))
	}
	for name, tc := range map[string]struct {
		fields string
		image  string
		facts  int
	}{
		"unchanged":       {`"content":"c"`, "", 0},
		"photo only":      {`"img_src":"https://img.example/p.jpg"`, "https://img.example/p.jpg", 0},
		"facts only":      {`"img_src":null,"attributes":["odd",{"label":" A ","value":"\ue0001\ue001"}]`, "", 1},
		"http photo":      {`"img_src":"http://img.example/p.jpg"`, "", 0},
		"capped":          {`"attributes":[` + strings.Join(many, ",") + `]`, "", maxFacts},
		"malformed extra": {`"img_src":{"a":1},"attributes":{"a":1}`, "", 0},
		"unsafe page":     {`"id":"javascript:alert(1)"`, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			resp, err := fixtureServer(t, 200, `{"infoboxes":[{"infobox":"T",`+tc.fields+`}]}`).Search(context.Background(), provider.Query{Text: "x"})
			if err != nil {
				t.Fatal(err)
			}
			box := resp.Infobox
			if box == nil || box.Title != "T" || box.Image != tc.image || len(box.Facts) != tc.facts || box.URL != "" {
				t.Fatalf("infobox = %+v", box)
			}
			if name == "facts only" && box.Facts[0] != (api.Fact{Label: "A", Value: "1"}) {
				t.Errorf("fact not cleaned: %+v", box.Facts[0])
			}
		})
	}
}

func TestSearchMapsImagesFixture(t *testing.T) {
	body, err := os.ReadFile("testdata/images.json")
	if err != nil {
		t.Fatal(err)
	}
	var category string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		category = r.URL.Query().Get("categories")
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	c, _ := New(Config{URL: srv.URL})
	resp, err := c.Search(context.Background(), provider.Query{Text: "red panda", Vertical: provider.VerticalImages})
	if err != nil {
		t.Fatal(err)
	}
	if category != "images" {
		t.Errorf("categories = %q", category)
	}
	if len(resp.Results) != 5 {
		t.Fatalf("want 5 results (data: thumbnail and unsafe page dropped), got %d", len(resp.Results))
	}
	type want struct {
		w, h       int
		format     string
		src, thumb bool // proxyable original / thumbnail is the original
	}
	cases := []want{
		{4535, 3004, "JPEG", true, false},
		{2464, 1643, "JPEG", true, false},
		{800, 800, "PNG", true, false},
		{660, 598, "", false, false}, // http original: link only
		{0, 0, "PNG", true, true},    // no thumbnail: original used in thumb mode
	}
	for i, wnt := range cases {
		r := resp.Results[i]
		im := r.Image
		if r.Kind != api.ResultKindImage || im == nil {
			t.Fatalf("result %d = %+v", i, r)
		}
		if im.Width != wnt.w || im.Height != wnt.h || (wnt.format != "" && im.Format != wnt.format) {
			t.Errorf("result %d: %dx%d %q", i, im.Width, im.Height, im.Format)
		}
		if (im.Src != "") != wnt.src || (im.Thumbnail == im.OriginalURL) != wnt.thumb || im.OriginalURL == "" {
			t.Errorf("result %d image = %+v", i, im)
		}
	}
	if resp.Results[4].Title != "example.org" {
		t.Errorf("empty title should fall back to host, got %q", resp.Results[4].Title)
	}
	if resp.Results[0].Snippet != "" {
		t.Errorf("snippet equal to title (after removing highlight marks) should be dropped: %q", resp.Results[0].Snippet)
	}
	if resp.Results[0].ID == resp.Results[1].ID || resp.Results[0].Host != "commons.wikimedia.org" {
		t.Errorf("ids/hosts: %+v", resp.Results[:2])
	}

	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: "unknown"}); !errors.Is(err, provider.ErrUnsupportedVertical) {
		t.Errorf("unsupported vertical: %v", err)
	}
}

func TestSearchErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		check  func(error) bool
	}{
		{"rate limited", 429, func(err error) bool {
			var rl *provider.RateLimitedError
			return errors.As(err, &rl)
		}},
		{"upstream down", 502, func(err error) bool { return errors.Is(err, provider.ErrUnavailable) }},
		{"json disabled", 403, func(err error) bool { return err != nil && !errors.Is(err, provider.ErrUnavailable) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := fixtureServer(t, c.status, "nope").Search(context.Background(), provider.Query{Text: "x"})
			if !c.check(err) {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
	if _, err := fixtureServer(t, 200, "{}").Search(context.Background(), provider.Query{Text: "x", Cursor: "bogus"}); err == nil {
		t.Error("invalid cursor accepted")
	}
}

func TestSuggestFormats(t *testing.T) {
	for name, body := range map[string]string{
		"opensearch": `["rus", ["rust", "rustdesk"]]`,
		"plain list": `["rust", "rustdesk"]`,
	} {
		got, err := fixtureServer(t, 200, body).Suggest(context.Background(), "rus")
		if err != nil || len(got) != 2 || got[0] != "rust" {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
}

func TestSearchLanguageParam(t *testing.T) {
	var gotHas bool
	var gotLang string
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotHas = r.URL.Query().Has("language")
		gotLang = r.URL.Query().Get("language")
		if r.URL.Path == "/autocompleter" {
			_, _ = w.Write([]byte(`["koffie", ["koffie"]]`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()

	c, err := New(Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		vertical provider.Vertical
		lang     string
		wantHas  bool
		wantLang string
	}{
		{"explicit nl on web", provider.VerticalWeb, "nl", true, "nl"},
		{"explicit nl on news", provider.VerticalNews, "nl", true, "nl"},
		{"explicit nl on images", provider.VerticalImages, "nl", true, "nl"},
		{"explicit nl on videos", provider.VerticalVideos, "nl", true, "nl"},
		{"explicit nl on maps", provider.VerticalMaps, "nl", true, "nl"},
		{"explicit all", provider.VerticalWeb, "all", true, "all"},
		{"auto omits language", provider.VerticalWeb, "auto", false, ""},
		{"empty omits language", provider.VerticalWeb, "", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotHas, gotLang, gotPath = false, "", ""
			if _, err := c.Search(context.Background(), provider.Query{
				Text:     "koffie",
				Vertical: tc.vertical,
				Language: tc.lang,
			}); err != nil {
				t.Fatal(err)
			}
			if gotPath != "/search" || gotHas != tc.wantHas || gotLang != tc.wantLang {
				t.Fatalf("path=%q hasLanguage=%v lang=%q, want /search has=%v lang=%q", gotPath, gotHas, gotLang, tc.wantHas, tc.wantLang)
			}
		})
	}

	gotHas, gotLang, gotPath = false, "", ""
	if _, err := c.Suggest(context.Background(), "koffie"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/autocompleter" || gotHas {
		t.Fatalf("suggest sent language=%q (has=%v)", gotLang, gotHas)
	}
}
