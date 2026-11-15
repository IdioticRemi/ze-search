package searxng

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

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

	if _, err := c.Search(context.Background(), provider.Query{Text: "x", Vertical: "videos"}); !errors.Is(err, provider.ErrUnsupportedVertical) {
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
