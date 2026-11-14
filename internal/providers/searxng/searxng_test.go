package searxng

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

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
