package paywall

import (
	"net/url"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

// Gated reports whether a page declares its article as restricted, for
// showing the article's text rather than labelling a result. Classify needs
// strong evidence before it puts a label on a site; here a miss would reveal
// text the publisher hides, so any reasonable sign is enough: URLs match
// despite tracking parameters, "www." or a trailing slash, every kind of
// article counts, and a page's only article counts whatever URL it names.
func Gated(body []byte, contentType string, pageURLs []string) bool {
	base, targets := prepareTargets(pageURLs, pageKey)
	if base == nil {
		return false
	}
	articles, only := 0, articleUnknown
	restricted, disputed := false, false
	for _, raw := range extractJSONLD(decodeReader(body, contentType, true)) {
		doc, err := decodeJSONLD(raw)
		if err != nil {
			continue
		}
		for _, node := range topLevelNodes(doc) {
			if !hasSchemaType(node["@type"], isArticleKind) {
				continue
			}
			articles++
			only = nodeVerdict(node)
			if _, matched := matchArticle(node, base, targets, pageKey); matched {
				restricted = restricted || only == articleRestricted
				disputed = disputed || only == articleFree || only == articleConflict
			}
		}
	}
	if restricted {
		return !disputed
	}
	return articles == 1 && only == articleRestricted
}

func isArticleKind(name string) bool {
	return strings.HasSuffix(name, "Article") || strings.HasSuffix(name, "BlogPosting")
}

func pageKey(u *url.URL) string {
	n, err := urlnorm.Parse(u.String())
	if err != nil {
		return ""
	}
	return n.Key
}
