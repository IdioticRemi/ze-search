package pages

import (
	"context"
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
)

// Elements that are never article text, on top of dropped.
var articleDropped = map[string]bool{
	"head": true, "button": true, "input": true, "select": true, "textarea": true, "dialog": true,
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
		return nil, err
	}
	// The parser reads in small chunks, so a passed deadline stops it.
	doc, err := html.Parse(ctxReader{ctx, r})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, ErrUnreadable // nested too deeply to be a real page
	}
	w := &articleWriter{base: final, out: &api.PeekArticle{Host: strings.TrimPrefix(final.Hostname(), "www."), Blocks: []api.PeekBlock{}}}
	w.readMeta(doc)
	w.walk(contentRoot(doc))
	w.flush()

	total := 0
	for _, b := range w.out.Blocks {
		for _, s := range b.Spans {
			total += utf8.RuneCountInString(s.Text)
		}
	}
	if total < minPage {
		return nil, ErrUnreadable
	}
	return w.out, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// contentRoot picks the largest article, unless the largest main holds more
// than twice its text (a page listing several articles); otherwise the page.
func contentRoot(doc *html.Node) *html.Node {
	best := map[string]*html.Node{}
	size := map[string]int{}
	var visit func(n *html.Node) int
	visit = func(n *html.Node) int {
		if n.Type == html.TextNode {
			return len(strings.TrimSpace(n.Data))
		}
		if skipped(n) {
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
	visit(doc)
	switch {
	case size["article"] > 0 && size["article"]*2 >= size["main"]:
		return best["article"]
	case size["main"] > 0:
		return best["main"]
	}
	return doc
}

// skipped reports elements that aren't content or that the page hides.
func skipped(n *html.Node) bool {
	if n.Type == html.CommentNode || n.Type == html.DoctypeNode {
		return true
	}
	if n.Type != html.ElementNode {
		return false
	}
	if dropped[n.Data] || articleDropped[n.Data] {
		return true
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden":
			return true
		case "aria-hidden":
			if strings.EqualFold(a.Val, "true") {
				return true
			}
		case "style":
			css := strings.ToLower(strings.Join(strings.Fields(a.Val), ""))
			if strings.Contains(css, "display:none") || strings.Contains(css, "visibility:hidden") {
				return true
			}
		}
	}
	return false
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
	ordered bool
	next    int
}

// articleWriter turns a node tree into blocks. Text collects in spans until a
// block element starts or ends.
type articleWriter struct {
	out  *api.PeekArticle
	base *url.URL
	size int // text and link bytes kept
	kept int // spans kept

	spans   []span
	href    string
	heading int
	pre     int // open <pre> elements
	quote   int // open <blockquote> elements
	cell    bool
	lists   []list
	// item is the list item the next block belongs to: its first block is
	// the item, later paragraphs join it as line breaks.
	item *api.PeekBlock
	done bool
}

func (w *articleWriter) walk(n *html.Node) {
	if w.done || skipped(n) {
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
		if w.heading > 0 && strings.HasPrefix(attr(n, "href"), "#") {
			return // a permalink to this heading ("#", "¶"), not its text
		}
		outer := w.href
		w.href = w.link(attr(n, "href"))
		w.children(n)
		w.href = outer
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
		w.children(n)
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
		l := list{ordered: tag == "ol", next: 1}
		if start, err := strconv.Atoi(attr(n, "start")); err == nil && start > 0 && start < 1_000_000 {
			l.next = start
		}
		w.lists = append(w.lists, l)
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
			w.item.Number = w.lists[i].next
			w.lists[i].next++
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
		if t, err := time.Parse(layout, s); err == nil && t.Year() > 1 {
			t = t.UTC()
			return &t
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
