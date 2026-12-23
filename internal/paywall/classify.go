// Package paywall implements opt-in per-article paywall detection by inspecting
// Schema.org JSON-LD metadata on fetched result pages.
package paywall

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

type accessValue uint8

const (
	accessUnset accessValue = iota
	accessTrue
	accessFalse
	accessConflict
)

type accessConflictMarker struct{}

type articleVerdict uint8

const (
	articleUnknown articleVerdict = iota
	articleFree
	articleRestricted
	articleConflict
)

type articleNode struct {
	hasIdentifier bool
	matchesURL    bool
	verdict       articleVerdict
}

// Classify reports whether the HTML document declares restricted access for the
// checked article via Schema.org JSON-LD isAccessibleForFree metadata.
//
// candidateURLs should hold the checked URL and, when a redirect occurred, the
// final document URL last (used as the base for relative references). When
// truncated is true, only closed <script> blocks with an explicit URL match
// can produce a positive verdict; the identifier-less fallback is disabled.
func Classify(body []byte, contentType string, candidateURLs []string, truncated bool) bool {
	if len(body) == 0 || len(candidateURLs) == 0 {
		return false
	}
	base, targets := prepareTargets(candidateURLs, normalizeComparableURL)
	if base == nil || len(targets) == 0 {
		return false
	}

	r := decodeReader(body, contentType, truncated)
	blocks := extractJSONLD(r)
	if len(blocks) == 0 {
		return false
	}

	var articles []articleNode
	for _, raw := range blocks {
		doc, err := decodeJSONLD(raw)
		if err != nil {
			continue // malformed JSON-LD blocks are skipped independently
		}
		for _, node := range topLevelNodes(doc) {
			if !hasArticleType(node["@type"]) {
				continue
			}
			hasID, matched := matchArticle(node, base, targets, normalizeComparableURL)
			articles = append(articles, articleNode{
				hasIdentifier: hasID,
				matchesURL:    matched,
				verdict:       nodeVerdict(node),
			})
		}
	}
	if len(articles) == 0 {
		return false
	}

	var matchedRestricted, matchedFree, matchedConflict, matchedCount int
	for _, a := range articles {
		if !a.matchesURL {
			continue
		}
		matchedCount++
		switch a.verdict {
		case articleRestricted:
			matchedRestricted++
		case articleFree:
			matchedFree++
		case articleConflict:
			matchedConflict++
		}
	}
	if matchedCount > 0 {
		return matchedRestricted > 0 && matchedFree == 0 && matchedConflict == 0
	}
	if truncated {
		return false
	}
	return len(articles) == 1 && !articles[0].hasIdentifier && articles[0].verdict == articleRestricted
}

func decodeReader(body []byte, contentType string, truncated bool) io.Reader {
	// Avoid misdetecting UTF-8 as windows-1252 when a truncated prefix ends
	// mid-rune, or when the first KiB is ASCII (see internal/pages/extract.go).
	sample := body
	if truncated {
		sample = trimIncompleteUTF8(sample)
	}
	var r io.Reader = bytes.NewReader(body)
	if _, params, _ := mime.ParseMediaType(contentType); params["charset"] != "" || !utf8.Valid(sample) {
		if cr, err := charset.NewReader(bytes.NewReader(body), contentType); err == nil {
			r = cr
		}
	}
	return r
}

func trimIncompleteUTF8(b []byte) []byte {
	// Drop up to 3 trailing bytes if they form a truncated UTF-8 sequence.
	for i := 1; i <= 3 && i <= len(b); i++ {
		if utf8.RuneStart(b[len(b)-i]) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return b[:len(b)-i]
			}
			return b
		}
	}
	return b
}

// extractJSONLD returns the raw text of every closed inline
// <script type="application/ld+json"> element.
func extractJSONLD(r io.Reader) []string {
	z := html.NewTokenizer(r)
	var out []string
	var inScript bool
	var buf strings.Builder

	for {
		switch z.Next() {
		case html.ErrorToken:
			// Unclosed <script> at EOF (including truncated prefixes) is discarded.
			return out
		case html.StartTagToken:
			name, hasAttr := z.TagName()
			if !bytes.EqualFold(name, []byte("script")) {
				continue
			}
			isLD := false
			hasSrc := false
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				if bytes.EqualFold(k, []byte("src")) {
					hasSrc = true
				} else if bytes.EqualFold(k, []byte("type")) {
					mt, _, err := mime.ParseMediaType(string(v))
					if err == nil && strings.EqualFold(mt, "application/ld+json") {
						isLD = true
					}
				}
			}
			if isLD && !hasSrc {
				inScript = true
				buf.Reset()
			}
		case html.TextToken:
			if inScript {
				buf.Write(z.Text())
			}
		case html.EndTagToken:
			if !inScript {
				continue
			}
			name, _ := z.TagName()
			if bytes.EqualFold(name, []byte("script")) {
				if s := strings.TrimSpace(buf.String()); s != "" {
					out = append(out, s)
				}
				inScript = false
				buf.Reset()
			}
		}
	}
}

// topLevelNodes extracts candidate JSON-LD objects from a top-level object,
// array, and direct @graph entries without recursing into nested properties.
func topLevelNodes(doc any) []map[string]any {
	var out []map[string]any
	addObj := func(m map[string]any) {
		out = append(out, m)
		switch g := m["@graph"].(type) {
		case []any:
			for _, item := range g {
				if obj, ok := item.(map[string]any); ok {
					out = append(out, obj)
				}
			}
		case map[string]any:
			out = append(out, g)
		}
	}
	switch v := doc.(type) {
	case map[string]any:
		addObj(v)
	case []any:
		for _, item := range v {
			if obj, ok := item.(map[string]any); ok {
				addObj(obj)
			}
		}
	}
	return out
}

func hasArticleType(raw any) bool {
	return hasSchemaType(raw, isArticleTypeName)
}

func hasWebPageElementType(raw any) bool {
	return hasSchemaType(raw, func(name string) bool { return name == "WebPageElement" })
}

func isArticleTypeName(name string) bool {
	return name == "Article" || name == "NewsArticle" || name == "BlogPosting"
}

func hasSchemaType(raw any, match func(string) bool) bool {
	check := func(s string) bool {
		return match(schemaTypeName(s))
	}
	switch v := raw.(type) {
	case string:
		return check(v)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && check(s) {
				return true
			}
		}
	}
	return false
}

// schemaTypeName returns the bare Schema.org type name for bare identifiers
// and http(s)://schema.org/<Type> URLs, or "" for anything else.
func schemaTypeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, ":") && !strings.Contains(s, "/") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	if !strings.EqualFold(u.Hostname(), "schema.org") || u.Port() != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	name := strings.TrimPrefix(u.Path, "/")
	if name == "" || strings.Contains(name, "/") {
		return ""
	}
	return name
}

// decodeJSONLD parses a JSON-LD block while detecting conflicting duplicate
// isAccessibleForFree keys within the same JSON object (which standard
// map unmarshaling silently overwrites).
func decodeJSONLD(raw string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	val, err := decodeJSONValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, io.ErrUnexpectedEOF
	}
	return val, nil
}

const maxJSONDepth = 64

func decodeJSONValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxJSONDepth {
		return nil, io.ErrUnexpectedEOF
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := make(map[string]any)
		for dec.More() {
			kTok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := kTok.(string)
			if !ok {
				return nil, io.ErrUnexpectedEOF
			}
			v, err := decodeJSONValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			if key == "isAccessibleForFree" {
				if prev, exists := obj[key]; exists {
					if parseAccess(prev) != parseAccess(v) {
						obj[key] = accessConflictMarker{}
						continue
					}
				}
			}
			obj[key] = v
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return obj, nil
	case '[':
		var arr []any
		for dec.More() {
			v, err := decodeJSONValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return arr, nil
	default:
		return nil, io.ErrUnexpectedEOF
	}
}

func nodeVerdict(node map[string]any) articleVerdict {
	topAccess := parseAccess(node["isAccessibleForFree"])
	if topAccess == accessConflict {
		return articleConflict
	}
	partRestricted, partConflict := inspectParts(node["hasPart"])
	if partConflict {
		return articleConflict
	}
	// Per Issue #42 and Schema.org flexible sampling: a marked restricted
	// hasPart WebPageElement qualifies even if the surrounding article is
	// marked isAccessibleForFree: true.
	if partRestricted {
		return articleRestricted
	}
	switch topAccess {
	case accessFalse:
		return articleRestricted
	case accessTrue:
		return articleFree
	default:
		return articleUnknown
	}
}

func inspectParts(raw any) (restricted, conflict bool) {
	checkPart := func(m map[string]any) {
		if !hasWebPageElementType(m["@type"]) {
			return
		}
		switch parseAccess(m["isAccessibleForFree"]) {
		case accessFalse:
			restricted = true
		case accessConflict:
			conflict = true
		}
	}
	switch v := raw.(type) {
	case map[string]any:
		checkPart(v)
	case []any:
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				checkPart(m)
			}
		}
	}
	return restricted, conflict
}

func parseAccess(raw any) accessValue {
	switch v := raw.(type) {
	case accessConflictMarker:
		return accessConflict
	case bool:
		if v {
			return accessTrue
		}
		return accessFalse
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "false":
			return accessFalse
		case "true":
			return accessTrue
		}
	}
	return accessUnset
}

func prepareTargets(candidateURLs []string, normalize func(*url.URL) string) (*url.URL, map[string]struct{}) {
	var base *url.URL
	targets := make(map[string]struct{}, len(candidateURLs))
	for _, raw := range candidateURLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme == "" || u.Host == "" {
			continue
		}
		base = u
		if norm := normalize(u); norm != "" {
			targets[norm] = struct{}{}
		}
	}
	return base, targets
}

func matchArticle(node map[string]any, base *url.URL, targets map[string]struct{}, normalize func(*url.URL) string) (hasID bool, matched bool) {
	// Any non-nil identifier field (even an unrecognized shape) disables the
	// identifier-less single-article fallback.
	for _, key := range []string{"url", "@id", "mainEntityOfPage"} {
		if v, exists := node[key]; exists && v != nil {
			hasID = true
			break
		}
	}
	ids := collectIdentifiers(node)
	if len(ids) == 0 {
		return hasID, false
	}
	for _, raw := range ids {
		ref, err := url.Parse(raw)
		if err != nil {
			continue
		}
		// Fragment-only references (e.g. "@id": "#promo" inside @graph) resolve
		// to the document base itself and must never count as a URL match.
		if ref.Scheme == "" && ref.Host == "" && ref.Path == "" && ref.RawQuery == "" {
			continue
		}
		resolved := base.ResolveReference(ref)
		if norm := normalize(resolved); norm != "" {
			if _, ok := targets[norm]; ok {
				return true, true
			}
		}
	}
	return true, false
}

func collectIdentifiers(node map[string]any) []string {
	var out []string
	addStr := func(v any) {
		if s, ok := v.(string); ok {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	addStrOrSlice := func(v any) {
		switch x := v.(type) {
		case string:
			addStr(x)
		case []any:
			for _, item := range x {
				addStr(item)
			}
		}
	}
	addMainEntity := func(v any) {
		switch x := v.(type) {
		case string:
			addStr(x)
		case map[string]any:
			addStr(x["@id"])
			addStrOrSlice(x["url"])
		}
	}

	addStrOrSlice(node["url"])
	addStr(node["@id"])
	switch m := node["mainEntityOfPage"].(type) {
	case []any:
		for _, item := range m {
			addMainEntity(item)
		}
	default:
		addMainEntity(m)
	}
	return out
}

// normalizeComparableURL strips fragments, lowercases scheme and host, removes
// default ports, and normalizes empty paths to "/" while preserving path and query.
func normalizeComparableURL(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := urlnorm.ASCIIHost(u.Hostname())
	if host == "" {
		return ""
	}
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	hostPort := host
	if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	if port != "" {
		hostPort += ":" + port
	}
	cp := url.URL{
		Scheme:   scheme,
		Host:     hostPort,
		Path:     u.Path,
		RawPath:  u.RawPath,
		RawQuery: u.RawQuery,
	}
	if cp.Path == "" {
		cp.Path = "/"
	}
	return cp.String()
}
