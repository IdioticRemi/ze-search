package pages

import (
	"context"
	"errors"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/IdioticRemi/ze-search/internal/api"
)

const (
	// maxArticle bounds the text and link bytes of one article, and so what
	// one cached page holds. maxBlocks and maxSpans bound what the browser renders.
	maxArticle = 200_000
	maxBlocks  = 2_000
	maxSpans   = 6_000
	maxHref    = 2_048

	minShortArticle = 60
)

// Elements that are never article text, on top of dropped.
var articleDropped = map[string]bool{
	"title": true, "button": true, "label": true, "input": true, "select": true, "textarea": true, "dialog": true,
	"object": true, "embed": true, "video": true, "audio": true, "canvas": true, "figcaption": true,
	"annotation": true, "annotation-xml": true, "noembed": true, "noframes": true, "xmp": true,
}

// Elements that start and end a block of their own.
var articleBlocks = map[string]bool{
	"body": true, "article": true, "main": true, "section": true, "div": true, "p": true, "address": true,
	"center": true, "figure": true, "details": true, "summary": true, "fieldset": true, "hr": true,
	"dl": true, "dt": true, "dd": true, "ul": true, "ol": true, "li": true, "blockquote": true, "pre": true,
	"table": true, "caption": true, "thead": true, "tbody": true, "tfoot": true, "tr": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
}

// ExtractArticle returns a page's readable text as typed blocks, in page
// order. It shares Extract's view of what isn't content, but keeps short
// blocks, structure, code whitespace and links. Nothing in the result is
// HTML: every string is plain text or an absolute http(s) URL resolved
// against final, the address the page was served from.
func ExtractArticle(ctx context.Context, body []byte, contentType string, final *url.URL) (*api.PeekArticle, error) {
	r, err := decode(body, contentType)
	if err != nil {
		return nil, ErrUnreadable // an empty body, or a charset we don't know
	}
	doc, truncated, err := parseTree(ctx, r)
	if err != nil {
		return nil, err
	}
	w := &articleWriter{ctx: ctx, base: final, out: &api.PeekArticle{
		Host: strings.TrimPrefix(final.Hostname(), "www."), Blocks: []api.PeekBlock{}, Truncated: truncated,
	}}
	w.readMeta(doc)
	root := contentRoot(doc)
	w.walk(root)
	w.flush()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	total := 0
	for _, b := range w.out.Blocks {
		for _, s := range b.Spans {
			total += utf8.RuneCountInString(s.Text)
		}
	}
	// Short notices are fine when the page says they are an article.
	if total < minShortArticle || (total < minPage && root.Data != "article") {
		return nil, ErrUnreadable
	}
	return w.out, nil
}

// Formatting elements: their end tags never close a block opened inside them.
var formatting = map[string]bool{
	"b": true, "big": true, "code": true, "em": true, "font": true, "i": true, "s": true, "small": true,
	"span": true, "strike": true, "strong": true, "sub": true, "sup": true, "tt": true, "u": true,
}

// What each start tag ends besides closes, which "Go deeper" shares. Long
// menus without </option> would otherwise look like hostile nesting.
var articleCloses = map[string][]string{
	"a": {"a"}, "option": {"option"}, "optgroup": {"option", "optgroup"},
	"rt": {"rt", "rp"}, "rp": {"rt", "rp"},
	"tbody": {"td", "th", "tr", "thead", "tbody", "p"}, "tfoot": {"td", "th", "tr", "thead", "tbody", "p"},
	"hr": {"p"}, "figure": {"p"}, "fieldset": {"p"}, "details": {"p"}, "address": {"p"},
}

// Start tags that also end a link left open in what they close. Others, like
// a heading, may well be inside the link.
var endsLinks = map[string]bool{
	"p": true, "li": true, "dt": true, "dd": true, "td": true, "th": true, "tr": true, "tbody": true, "tfoot": true,
}

// The attributes articleWriter reads; the tree keeps no others.
var keptAttrs = map[string]bool{
	"href": true, "start": true, "reversed": true, "value": true, "content": true, "datetime": true,
	"property": true, "name": true, "itemprop": true,
}

// parseTree builds a plain tree of the page without what isn't content or is
// hidden. html.Parse would be more faithful, but it re-creates unclosed
// formatting elements in every block, so a small hostile page can grow into
// gigabytes. Here each token makes at most one node, and tokens, depth and
// time are bounded like in Extract.
func parseTree(ctx context.Context, r io.Reader) (doc *html.Node, truncated bool, err error) {
	z := html.NewTokenizer(r)
	doc = &html.Node{Type: html.DocumentNode}
	type open struct {
		*html.Node
		drop bool // this element, and so its subtree, is left out
	}
	stack := []open{{Node: doc}}
	dropDepth, containers, foreign := 0, 0, 0 // open elements of each kind
	popTo := func(n int) {
		for _, o := range stack[n:] {
			if o.drop {
				dropDepth--
			}
			switch o.Data {
			case "article", "main":
				containers--
			case "svg", "math":
				foreign--
			}
		}
		stack = stack[:n]
	}
	for n := 0; ; n++ {
		if n == maxTokens {
			return doc, true, nil
		}
		if n%1024 == 0 && ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		tt := z.Next()
		if tt == html.ErrorToken {
			if !errors.Is(z.Err(), io.EOF) {
				return nil, false, ErrUnreadable
			}
			return doc, false, nil
		}
		top := stack[len(stack)-1]
		switch tt {
		case html.TextToken:
			if dropDepth == 0 {
				top.AppendChild(&html.Node{Type: html.TextNode, Data: string(z.Text())})
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, more := z.TagName()
			el := &html.Node{Type: html.ElementNode, Data: string(name)}
			tag := el.Data
			drop := dropped[tag] || articleDropped[tag]
			switch tag {
			case "header":
				drop = containers == 0 // an article's own header has its standfirst
			case "form":
				drop = containers > 0 // some sites wrap the whole page in one
			}
			for more {
				var k, v []byte
				k, v, more = z.TagAttr()
				switch key := string(k); {
				case key == "hidden":
					drop = true
				case key == "aria-hidden":
					drop = drop || strings.EqualFold(string(v), "true")
				case key == "style":
					drop = drop || hidesElement(string(v))
				case keptAttrs[key]:
					el.Attr = append(el.Attr, html.Attribute{Key: key, Val: string(v)})
				}
			}
			// Optional end tags. Formatting and links left open inside the
			// element that ends here end with it.
			ends, alsoEnds := closes[tag], articleCloses[tag]
			for i := len(stack) - 1; i > 0 && (ends != nil || alsoEnds != nil); i-- {
				if last := stack[i].Data; slices.Contains(ends, last) || slices.Contains(alsoEnds, last) {
					popTo(i)
				} else if !formatting[last] && (last != "a" || (!endsLinks[tag] && dropDepth == 0)) {
					break
				}
			}
			if dropDepth == 0 && !drop {
				stack[len(stack)-1].AppendChild(el)
			}
			if foreign > 0 || tag == "svg" || tag == "math" {
				z.NextIsNotRawText() // <title/> and <style/> are ordinary there
			}
			if (tt == html.SelfClosingTagToken && (foreign > 0 || !rawText[tag])) || voids[tag] {
				continue
			}
			if len(stack) > maxDepth {
				return nil, false, ErrUnreadable
			}
			stack = append(stack, open{el, drop})
			if drop {
				dropDepth++
			}
			switch tag {
			case "article", "main":
				containers++
			case "svg", "math":
				foreign++
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			inline, crossed := formatting[tag] || (tag == "a" && dropDepth > 0), false
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].Data == tag {
					// A left-out icon must end, or it hides the rest of the page.
					if !crossed || stack[i].drop {
						popTo(i)
						break
					}
				}
				crossed = crossed || (inline && (articleBlocks[stack[i].Data] || stack[i].Data == "td" || stack[i].Data == "th"))
				if crossed && dropDepth == 0 {
					break
				}
			}
		}
	}
}

func hidesElement(style string) bool {
	for decl := range strings.SplitSeq(strings.ToLower(style), ";") {
		name, value, _ := strings.Cut(decl, ":")
		value, _, _ = strings.Cut(value, "!") // "! important"
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(name) {
		case "display":
			if value == "none" {
				return true
			}
		case "visibility":
			if value == "hidden" {
				return true
			}
		}
	}
	return false
}

// contentRoot picks the main element if it holds most of the page's text, and
// then the article that holds most of that. Text in links doesn't count: it
// is mostly navigation. A page of several articles, or one whose article is
// only a related story, is read whole.
func contentRoot(doc *html.Node) *html.Node {
	best := map[string]*html.Node{}
	size := map[string]int{}
	var visit func(n *html.Node) int
	visit = func(n *html.Node) int {
		if n.Type == html.TextNode {
			return len(strings.TrimSpace(n.Data))
		}
		if n.Data == "a" {
			return 0
		}
		total := 0
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			total += visit(c)
		}
		if (n.Data == "article" || n.Data == "main") && total > size[n.Data] {
			best[n.Data], size[n.Data] = n, total
		}
		return total
	}
	root, total := doc, visit(doc)
	if size["main"]*2 > total {
		root, total = best["main"], size["main"]
		for n := root.Parent; n != nil; n = n.Parent {
			if n.Data == "article" {
				return n // with its title and standfirst
			}
		}
		clear(size) // from here on, only articles inside main count
		visit(root)
	}
	if size["article"]*2 > total {
		root = best["article"]
	}
	return root
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// span collects one api.PeekSpan. Pages can split text into very many tiny
// nodes, so it grows in place instead of concatenating strings.
type span struct {
	text []byte
	href string
}

type list struct {
	ordered    bool
	next, step int
}

// articleWriter turns a node tree into blocks. Text collects in spans until a
// block element starts or ends.
type articleWriter struct {
	out  *api.PeekArticle
	ctx  context.Context
	base *url.URL
	size int // text and link bytes kept
	kept int // spans kept

	spans   []span
	raw     string // the open link's address, resolved once it has text
	href    string
	heading int
	// permalink: inside a heading's link to itself that has words in it.
	permalink bool
	pre       int // open <pre> elements
	quote     int // open <blockquote> elements
	cell      bool
	lists     []list
	// item is the list item the next block belongs to: its first block is
	// the item, later paragraphs join it as line breaks.
	item *api.PeekBlock
	done bool
}

func (w *articleWriter) walk(n *html.Node) {
	if w.done {
		return
	}
	if n.Type == html.TextNode {
		w.text(n.Data)
		return
	}
	tag := ""
	if n.Type == html.ElementNode {
		tag = n.Data
	}
	switch tag {
	case "br":
		w.lineBreak()
		return
	case "a":
		raw, href := w.raw, w.href
		w.raw, w.href = attr(n, "href"), ""
		if w.heading > 0 && strings.HasPrefix(w.raw, "#") {
			w.raw = "" // a permalink to this heading
			// Only the outermost link is checked, so each node is read once.
			if !w.permalink && !hasWord(n) {
				w.raw, w.href = raw, href
				return // just "#" or "¶"
			}
			defer func(outer bool) { w.permalink = outer }(w.permalink)
			w.permalink = true
		}
		w.children(n)
		w.raw, w.href = raw, href
		return
	case "td", "th":
		// Cells of a row share a line; one that holds blocks ends it.
		w.cell = len(w.spans) > 0
		w.children(n)
		w.cell = false
		return
	}
	if !articleBlocks[tag] {
		w.children(n)
		return
	}
	if w.pre > 0 && tag != "pre" {
		// Highlighters wrap each code line in an element.
		w.codeLine()
		w.children(n)
		w.codeLine()
		return
	}
	if w.heading > 0 {
		w.text(" ")
		w.children(n)
		w.text(" ")
		return
	}
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		w.flush()
		w.heading = int(tag[1] - '0')
		w.children(n)
		w.flush()
		w.heading = 0
	case "pre":
		w.flush()
		w.pre++
		w.children(n)
		w.flush()
		w.pre--
	case "blockquote":
		w.flush()
		w.quote++
		w.children(n)
		w.flush()
		w.quote--
	case "ul", "ol":
		w.flush()
		outer := w.item
		w.item = nil
		w.lists = append(w.lists, newList(n))
		w.children(n)
		w.flush()
		w.lists = w.lists[:len(w.lists)-1]
		w.item = outer
		if outer != nil {
			outer.Kind = "" // text after a nested list isn't a second item
		}
	case "li":
		w.flush()
		outer := w.item
		w.item = &api.PeekBlock{Kind: api.PeekItem, Level: max(1, len(w.lists))}
		if i := len(w.lists) - 1; i >= 0 && w.lists[i].ordered {
			if v, ok := listNumber(attr(n, "value")); ok {
				w.lists[i].next = v
			}
			number := w.lists[i].next
			w.item.Number = &number
			w.lists[i].next += w.lists[i].step
		}
		w.children(n)
		w.flush()
		w.item = outer
	default:
		if w.item != nil && w.item.Kind != "" {
			w.lineBreak()
			w.children(n)
			w.lineBreak()
			return
		}
		w.flush()
		w.children(n)
		w.flush()
	}
}

func newList(n *html.Node) list {
	l := list{ordered: n.Data == "ol", next: 1, step: 1}
	if slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "reversed" }) {
		l.next, l.step = 0, -1
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Data == "li" {
				l.next++
			}
		}
	}
	if start, ok := listNumber(attr(n, "start")); ok {
		l.next = start
	}
	return l
}

func listNumber(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return n, err == nil && n > -1_000_000 && n < 1_000_000
}

func hasWord(n *html.Node) bool {
	if n.Type == html.TextNode && strings.ContainsFunc(n.Data, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasWord(c) {
			return true
		}
	}
	return false
}

func (w *articleWriter) children(n *html.Node) {
	for c := n.FirstChild; c != nil && !w.done; c = c.NextSibling {
		w.walk(c)
	}
}

// last returns the final byte collected for the current block, or 0.
func (w *articleWriter) last() byte {
	if len(w.spans) == 0 {
		return 0
	}
	t := w.spans[len(w.spans)-1].text
	return t[len(t)-1]
}

func (w *articleWriter) text(s string) {
	if w.pre > 0 {
		w.add(s, "")
		return
	}
	var b strings.Builder
	space := w.last() == ' ' || w.last() == '\n' || w.last() == 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		b.WriteRune(r)
		space = false
	}
	if b.Len() == 0 {
		return
	}
	if w.cell && strings.TrimSpace(b.String()) != "" {
		w.cell = false
		w.add(" · ", "")
	}
	if w.raw != "" {
		w.raw, w.href = "", w.link(w.raw)
	}
	w.add(b.String(), w.href)
}

func (w *articleWriter) lineBreak() {
	if w.pre > 0 || (len(w.spans) > 0 && w.last() != '\n') {
		w.add("\n", "")
	}
}

func (w *articleWriter) codeLine() {
	if len(w.spans) > 0 && w.last() != '\n' {
		w.add("\n", "")
	}
}

// add appends text to the current block, stopping the page at its caps.
func (w *articleWriter) add(text, href string) {
	if w.done || text == "" {
		return
	}
	last := len(w.spans) - 1
	extend := last >= 0 && w.spans[last].href == href
	cost := len(text)
	if !extend {
		cost += len(href)
	}
	if w.size+cost > maxArticle || (!extend && w.kept >= maxSpans) {
		if room := maxArticle - w.size; href == "" && len(text) > room {
			for room > 0 && !utf8.RuneStart(text[room]) {
				room--
			}
			if text = text[:room]; text != "" {
				w.spans = append(w.spans, span{text: []byte(text)})
			}
		}
		w.done, w.out.Truncated = true, true
		return
	}
	w.size += cost
	if extend {
		w.spans[last].text = append(w.spans[last].text, text...)
		return
	}
	w.kept++
	w.spans = append(w.spans, span{text: []byte(text), href: href})
}

// flush ends the current block and keeps it if it has any text.
func (w *articleWriter) flush() {
	spans := make([]api.PeekSpan, len(w.spans))
	for i, s := range w.spans {
		spans[i] = api.PeekSpan{Text: string(s.text), Href: s.href}
	}
	w.spans, w.cell = nil, false
	block := api.PeekBlock{Kind: api.PeekParagraph}
	switch {
	case w.pre > 0:
		block.Kind = api.PeekCode
	case w.heading > 0:
		block.Kind, block.Level = api.PeekHeading, w.heading
	case w.item != nil && w.item.Kind != "":
		block = *w.item
	case w.quote > 0:
		block.Kind = api.PeekQuote
	}
	trim := func(s string) string { return strings.TrimRight(s, " \n") }
	if block.Kind == api.PeekCode {
		trim = func(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }
		if len(spans) > 0 {
			spans[0].Text = strings.TrimLeft(spans[0].Text, "\r\n")
		}
	}
	for len(spans) > 0 {
		last := &spans[len(spans)-1]
		if last.Text = trim(last.Text); last.Text != "" {
			break
		}
		spans = spans[:len(spans)-1]
	}
	spans = slices.DeleteFunc(spans, func(s api.PeekSpan) bool { return s.Text == "" })
	if len(spans) == 0 {
		return
	}
	if len(w.out.Blocks) >= maxBlocks {
		w.done, w.out.Truncated = true, true
		return
	}
	if block.Kind == api.PeekItem {
		w.item.Kind = "" // later blocks of this item are plain paragraphs
	}
	block.Spans = spans
	w.out.Blocks = append(w.out.Blocks, block)
}

// link resolves an href, or returns "" for anything but plain http(s).
func (w *articleWriter) link(raw string) string {
	if w.ctx.Err() != nil {
		w.done = true // ExtractArticle reports it
		return ""
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxHref {
		return ""
	}
	u, err := w.base.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	if s := u.String(); len(s) <= maxHref {
		return s
	}
	return ""
}

var dateMeta = map[string]bool{
	"article:published_time": true, "og:published_time": true, "og:article:published_time": true,
	"datepublished": true, "date": true, "dc.date": true, "dc.date.issued": true,
	"parsely-pub-date": true, "pubdate": true,
}

var dateLayouts = []string{
	time.RFC3339Nano, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04Z07:00",
	"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02",
}

// readMeta finds the publication date and <base href>.
func (w *articleWriter) readMeta(n *html.Node) {
	based := false
	var visit func(n *html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "base":
				if href := w.link(attr(n, "href")); href != "" && !based {
					if u, err := url.Parse(href); err == nil {
						w.base, based = u, true
					}
				}
			case "meta", "time":
				if w.out.Published != nil {
					break
				}
				value := attr(n, "content")
				if n.Data == "time" {
					value = attr(n, "datetime")
				}
				for _, key := range []string{"property", "name", "itemprop"} {
					if dateMeta[strings.ToLower(attr(n, key))] {
						w.out.Published = parseDate(value)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
}

func parseDate(s string) *time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			// JSON can't carry years beyond 9999.
			if t = t.UTC(); t.Year() > 1 && t.Year() <= 9999 {
				return &t
			}
		}
	}
	return nil
}

// trimPartialRune trims a multi-byte character cut in half by the size cap,
// which would otherwise make a UTF-8 page look like another charset.
func trimPartialRune(b []byte) []byte {
	for n := 1; n < utf8.UTFMax && n <= len(b); n++ {
		if tail := b[len(b)-n:]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				return b[:len(b)-n]
			}
			break
		}
	}
	return b
}
