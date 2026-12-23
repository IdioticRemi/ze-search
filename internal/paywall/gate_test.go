package paywall

import "testing"

func TestGated(t *testing.T) {
	ld := func(s string) string { return `<script type="application/ld+json">` + s + `</script>` }
	other := ld(`{"@type":"NewsArticle","url":"https://news.example/b","isAccessibleForFree":true}`)
	for name, c := range map[string]struct {
		page, html string
		want       bool
	}{
		"tracking parameters": {"https://www.news.example/a/?utm_source=x", ld(`{"@type":"NewsArticle","url":"http://news.example/a","isAccessibleForFree":false}`) + other, true},
		"unknown parameter":   {"https://news.example/a?ref=rss", ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}`), true},
		"article subtype":     {"https://news.example/a", ld(`{"@type":"ReportageNewsArticle","isAccessibleForFree":"False"}`), true},
		"restricted section":  {"https://news.example/a", ld(`{"@type":"Article","isAccessibleForFree":true,"hasPart":{"@type":"WebPageElement","isAccessibleForFree":false}}`), true},
		"free article":        {"https://news.example/a", ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":true}`), false},
		"another restricted":  {"https://news.example/b", ld(`{"@type":"NewsArticle","url":"https://news.example/a","isAccessibleForFree":false}`) + other, false},
		"no declaration":      {"https://news.example/a", "<p>text</p>", false},
	} {
		if got := Gated([]byte(c.html), "text/html", []string{c.page}); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
