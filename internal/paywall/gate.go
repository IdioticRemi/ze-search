package paywall

import (
	"context"
	"net/url"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const (
	// maxGateURLs and maxGateURL bound the addresses compared per article.
	maxGateURLs = 16
	maxGateURL  = 2048
)

// Gated reports whether a page declares its article as restricted, for
// showing the article's text rather than labelling a result. Classify needs
// strong evidence before it puts a label on a site; here a miss would reveal
// text the publisher hides. So a restricted article counts unless it names
// another page and the page also describes its own, unrestricted article.
// pageURLs are the addresses the page is known by, the one it was served
// from last.
func Gated(ctx context.Context, body []byte, contentType string, pageURLs ...string) (bool, error) {
	var base *url.URL
	pages := map[string]bool{}
	for _, raw := range pageURLs {
		u, err := url.Parse(raw)
		if err != nil {
			return false, err
		}
		base, pages[pageKey(u)] = u, true
	}
	restrictedElsewhere, ownIsOpen := false, false
	for _, raw := range extractJSONLD(decodeReader(body, contentType, true)) {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		doc, err := decodeJSONLD(raw)
		if err != nil {
			continue
		}
		for _, node := range withMainEntities(topLevelNodes(doc)) {
			if !hasSchemaType(node["@type"], isGatedKind) {
				continue
			}
			own := !namesAnotherPage(node, base, pages)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			verdict := nodeVerdict(node)
			restricted := verdict == articleRestricted || verdict == articleConflict
			switch {
			case restricted && own:
				return true, nil
			case restricted:
				restrictedElsewhere = true
			case own && hasSchemaType(node["@type"], func(name string) bool { return name != "WebPage" && isGatedKind(name) }):
				ownIsOpen = true
			}
		}
	}
	return restrictedElsewhere && !ownIsOpen, ctx.Err()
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

// namesAnotherPage reports whether node gives addresses and none is in pages.
// References like "#article" are not addresses. An article with too many or
// too long ones is taken as this page's.
func namesAnotherPage(node map[string]any, base *url.URL, pages map[string]bool) bool {
	named := false
	for i, raw := range collectIdentifiers(node) {
		if i == maxGateURLs || len(raw) > maxGateURL {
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
		if pages[key] {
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
