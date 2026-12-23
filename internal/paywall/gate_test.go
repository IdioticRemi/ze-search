package paywall

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGated(t *testing.T) {
	ld := func(s string) string { return `<script type="application/ld+json">` + s + `</script>` }
	other := ld(`{"@type":"NewsArticle","url":"https://news.example/b","isAccessibleForFree":true}`)
	for name, c := range map[string]struct {
		page, html string
		want       bool
	}{
		"tracking parameters":            {"https://www.news.example/a/?utm_source=x", ld(`{"@type":"NewsArticle","url":"http://news.example/a","isAccessibleForFree":false}`) + other, true},
		"unknown parameter":              {"https://news.example/a?ref=rss", ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}`), true},
		"article subtype":                {"https://news.example/a", ld(`{"@type":"ReportageNewsArticle","isAccessibleForFree":"False"}`), true},
		"restricted section":             {"https://news.example/a", ld(`{"@type":"Article","isAccessibleForFree":true,"hasPart":{"@type":"WebPageElement","isAccessibleForFree":false}}`), true},
		"also declared free":             {"https://news.example/a", ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":true}`) + ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}`), true},
		"declared twice":                 {"https://news.example/a", ld(`{"@type":"NewsArticle","isAccessibleForFree":false}`) + ld(`{"@type":"Article","@id":"#article","isAccessibleForFree":false}`), true},
		"unnamed beside a related story": {"https://news.example/a", ld(`{"@type":"NewsArticle","isAccessibleForFree":false}`) + other, true},
		"main entity":                    {"https://news.example/a", ld(`{"@type":"WebPage","mainEntity":{"@type":"NewsArticle","url":"/a","isAccessibleForFree":false}}`), true},
		"too many addresses":             {"https://news.example/a", ld(`{"@type":"NewsArticle","isAccessibleForFree":false,"url":["`+strings.Repeat(`x","`, 20)+`y"]}`) + other, true},
		"page and article agree": {"https://news.example/a?at_medium=RSS", ld(`{"@type":"WebPage","url":"https://news.example/a","isAccessibleForFree":false}`) +
			ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}`), true},
		"other canonical in main entity": {"https://news.example/a", ld(`{"@type":"WebPage","url":"/a","mainEntity":{"@type":"NewsArticle","url":"/2026/a","isAccessibleForFree":false}}`) + other, true},
		"restricted members page":        {"https://news.example/b", other + ld(`{"@type":"WebPage","url":"/members","isAccessibleForFree":false}`), false},
		"free article":                   {"https://news.example/a", ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":true}`), false},
		"another restricted":             {"https://news.example/b", ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}`) + other, false},
		"no declaration":                 {"https://news.example/a", "<p>text</p>", false},
	} {
		if got, err := Gated(t.Context(), []byte(c.html), "text/html", c.page); err != nil || got != c.want {
			t.Errorf("%s: got %v, %v", name, got, err)
		}
	}
}

func TestGatedMatchesTheAddressBeforeARedirect(t *testing.T) {
	page := `<script type="application/ld+json">[{"@type":"NewsArticle","url":"/story","isAccessibleForFree":false},{"@type":"NewsArticle","url":"/m/story"}]</script>`
	if got, err := Gated(t.Context(), []byte(page), "text/html", "https://news.example/story", "https://news.example/m/story"); err != nil || !got {
		t.Errorf("got %v, %v", got, err)
	}
}

// Hostile metadata stays cheap: addresses are capped, and ctx ends the rest.
func TestGatedBounds(t *testing.T) {
	var host strings.Builder
	for i := range 100_000 {
		host.WriteRune(rune(0x4e00 + i%20_000))
	}
	page := `<script type="application/ld+json">{"@type":"Article","isAccessibleForFree":false,"url":"https://` + host.String() + `/"}</script>`
	start := time.Now()
	if got, err := Gated(t.Context(), []byte(page), "text/html", "https://news.example/a"); err != nil || !got || time.Since(start) > 2*time.Second {
		t.Errorf("long hostname: %v, %v after %v", got, err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Gated(ctx, []byte(page), "text/html", "https://news.example/a"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
