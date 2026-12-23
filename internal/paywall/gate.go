package paywall

import (
	"context"
	"net/url"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

// maxGateURLs bounds how many addresses of one article are compared.
const maxGateURLs = 16

// Gated reports whether a page declares its article as restricted, for
// showing the article's text rather than labelling a result. Classify needs
// strong evidence before it puts a label on a site; here a miss would reveal
// text the publisher hides, so one restricted article is enough unless it
// clearly names another page. pageURL is where the page was served from.
func Gated(ctx context.Context, body []byte, contentType, pageURL string) (bool, error) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return false, err
	}
	page := pageKey(base)
	articles, elsewhere := 0, 0
	for _, raw := range extractJSONLD(decodeReader(body, contentType, true)) {
		doc, err := decodeJSONLD(raw)
		if err != nil {
			continue
		}
		for _, node := range withMainEntities(topLevelNodes(doc)) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if !hasSchemaType(node["@type"], isGatedKind) {
				continue
			}
			if !hasSchemaType(node["@type"], func(name string) bool { return name == "WebPage" }) {
				articles++
			}
			if v := nodeVerdict(node); v != articleRestricted && v != articleConflict {
				continue
			}
			if !namesAnotherPage(ctx, node, base, page) {
				return true, ctx.Err()
			}
			elsewhere++
		}
	}
	// A page's only article is its own, whatever address it gives.
	return articles == 1 && elsewhere == 1, ctx.Err()
}

func withMainEntities(nodes []map[string]any) []map[string]any {
	out := nodes
	for _, node := range nodes {
		switch m := node["mainEntity"].(type) {
		case map[string]any:
			out = append(out, m)
		case []any:
			for _, item := range m {
				if obj, ok := item.(map[string]any); ok {
					out = append(out, obj)
				}
			}
		}
	}
	return out
}

func isGatedKind(name string) bool {
	return name == "WebPage" || name == "Report" || strings.HasSuffix(name, "Article") || strings.HasSuffix(name, "BlogPosting")
}

// namesAnotherPage reports whether node gives addresses and none is page.
// References like "#article" are not addresses. Comparing stops early, on the
// cautious side, for an article with too many of them.
func namesAnotherPage(ctx context.Context, node map[string]any, base *url.URL, page string) bool {
	named := false
	for i, raw := range collectIdentifiers(node) {
		if i == maxGateURLs || ctx.Err() != nil {
			return false
		}
		if strings.HasPrefix(raw, "#") {
			continue
		}
		ref, err := url.Parse(raw)
		if err != nil {
			continue
		}
		key := pageKey(base.ResolveReference(ref))
		if key == page {
			return false
		}
		named = named || key != ""
	}
	return named
}

// pageKey ignores the scheme, "www.", a trailing slash and tracking parameters.
func pageKey(u *url.URL) string {
	n, err := urlnorm.Parse(u.String())
	if err != nil {
		return ""
	}
	return n.Key
}
