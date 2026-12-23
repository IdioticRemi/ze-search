package pages

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

// Passage is one block of page text, in page order.
type Passage struct {
	Text string
	// Heading and Code passages are kept even when short.
	Heading bool
	Code    bool
}

const (
	minPassage = 40  // shorter paragraphs are mostly UI chrome
	minPage    = 200 // less than this in total: client-rendered or a wall
	maxDepth   = 256 // deeper nesting makes the page unreadable (pathological markup)
	maxTokens  = 200_000
	// maxKept bounds what one cached page holds; selection needs far less.
	maxKept = 100_000
	// maxPassage bounds one passage, for the same reason.
	maxPassage = 10_000
)

// ErrUnreadable: the page yielded too little text to be worth sending.
var ErrUnreadable = errors.New("pages: no readable text")

// Elements whose content is never page text.
var dropped = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true, "svg": true, "iframe": true,
	"nav": true, "header": true, "footer": true, "aside": true, "form": true,
}

// Elements that form a passage.
var blocks = map[string]bool{
	"p": true, "li": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"pre": true, "blockquote": true, "td": true, "dd": true,
}

// Elements whose content the tokenizer always reads as raw text.
var rawText = map[string]bool{
	"script": true, "style": true, "noscript": true, "iframe": true, "textarea": true,
	"title": true, "xmp": true, "noembed": true, "noframes": true,
}

// An element with an optional end tag is closed by these siblings; any
// block start closes an open <p>.
var closes = func() map[string][]string {
	m := map[string][]string{
		"li": {"li", "p"}, "dd": {"dd", "dt", "p"}, "dt": {"dd", "dt", "p"},
		"td": {"td", "th", "p"}, "th": {"td", "th", "p"}, "tr": {"td", "th", "tr", "p"},
	}
	for _, t := range []string{"p", "div", "ul", "ol", "dl", "table", "pre", "blockquote",
		"h1", "h2", "h3", "h4", "h5", "h6", "section", "article", "main", "nav", "header", "footer", "aside", "form"} {
		m[t] = []string{"p"}
	}
	return m
}()

var voids = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

type openTag struct {
	name      string
	drop      bool // this element (and so its subtree) is not page text
	container int  // article/main index, or -1
}

type found struct {
	Passage
	containers []int // the article/main elements it sits in
}

// decode returns the page as UTF-8. Without a declared charset,
// charset.NewReader guesses windows-1252 when the first KiB is plain ASCII,
// mangling UTF-8 text further down. Valid UTF-8 with no charset parameter is
// therefore taken as UTF-8; a <meta> charset still wins through
// charset.NewReader for anything else.
func decode(body []byte, contentType string) (io.Reader, error) {
	r := bytes.NewReader(body)
	if _, params, _ := mime.ParseMediaType(contentType); params["charset"] != "" || !utf8.Valid(body) {
		return charset.NewReader(r, contentType)
	}
	return r, nil
}

// Extract returns the passages of an HTML page, deliberately simply: drop
// non-content elements and hidden ones, prefer the largest article or main,
// and collect block-level text. No JavaScript runs, so client-rendered pages
// yield little and are reported as ErrUnreadable. Pages are read as UTF-8
// unless they declare another charset (header or <meta>), which is converted.
func Extract(ctx context.Context, body []byte, contentType string) ([]Passage, error) {
	r, err := decode(body, contentType)
	if err != nil {
		return nil, err
	}
	z := html.NewTokenizer(r)
	var (
		stack      []openTag
		dropDepth  int // open dropped elements
		containers int
		cur        *found
		buf        strings.Builder
		out        []found
		kept       int
	)
	flush := func() {
		if cur != nil {
			cur.Text = strings.Join(strings.Fields(buf.String()), " ")
			// One huge <p> must not fill the page cache: selection never
			// sends more than MaxPageChars of a page anyway.
			cur.Text = clipRunes(cur.Text, maxPassage)
			if kept < maxKept && cur.Text != "" && (cur.Heading || cur.Code || len([]rune(cur.Text)) >= minPassage) {
				kept += len(cur.Text)
				out = append(out, *cur)
			}
		}
		cur = nil
		buf.Reset()
	}
	pop := func() {
		if stack[len(stack)-1].drop {
			dropDepth--
		}
		stack = stack[:len(stack)-1]
	}
	openContainers := func() []int {
		var ids []int
		for _, t := range stack {
			if t.container >= 0 {
				ids = append(ids, t.container)
			}
		}
		return ids
	}

	for n := 0; n < maxTokens; n++ {
		if n%4096 == 0 && ctx.Err() != nil {
			return nil, ctx.Err() // the reading deadline passed; stop working
		}
		tt := z.Next()
		if tt == html.ErrorToken {
			if !errors.Is(z.Err(), io.EOF) {
				return nil, z.Err()
			}
			break
		}
		switch tt {
		case html.TextToken:
			if dropDepth == 0 && cur != nil {
				buf.Write(z.Text())
				buf.WriteByte(' ')
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			drop := dropped[tag]
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				switch string(k) {
				case "hidden":
					drop = true
				case "aria-hidden":
					drop = drop || strings.EqualFold(string(v), "true")
				}
			}
			// The tokenizer reads a raw-text element's body as text even
			// when written <script/>, so those always open (and get dropped).
			if (tt == html.SelfClosingTagToken && !rawText[tag]) || voids[tag] {
				if tag == "br" && cur != nil {
					buf.WriteByte(' ')
				}
				continue
			}
			// Optional end tags: <p>, <li>, <td>… close an open sibling, so
			// valid pages that omit them don't pile up toward the depth cap.
			for len(stack) > 0 && slices.Contains(closes[tag], stack[len(stack)-1].name) {
				pop()
			}
			if len(stack) >= maxDepth {
				// Real pages nest far less. Bailing out also keeps stray end
				// tags (each scans the stack) from making extraction quadratic.
				return nil, ErrUnreadable
			}
			t := openTag{name: tag, drop: drop, container: -1}
			if tag == "article" || tag == "main" {
				t.container = containers
				containers++
			}
			stack = append(stack, t)
			if drop {
				dropDepth++
			}
			if blocks[tag] && dropDepth == 0 {
				flush() // nested or unclosed blocks start a new passage
				cur = &found{Passage: Passage{Heading: tag[0] == 'h', Code: tag == "pre"}, containers: openContainers()}
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			i := len(stack) - 1
			for i >= 0 && stack[i].name != tag {
				i--
			}
			if i < 0 {
				continue // stray end tag
			}
			for _, t := range stack[i:] {
				if t.drop {
					dropDepth--
				}
			}
			stack = stack[:i]
			if blocks[tag] {
				flush()
			}
		}
	}
	flush()

	// Prefer the largest article or main: it skips comments, related links
	// and sidebars that aren't marked up as such.
	if containers > 0 {
		size := make([]int, containers)
		for _, p := range out {
			for _, c := range p.containers {
				size[c] += len(p.Text)
			}
		}
		best := 0
		for c := range size {
			if size[c] > size[best] {
				best = c
			}
		}
		if size[best] > 0 {
			kept := out[:0]
			for _, p := range out {
				for _, c := range p.containers {
					if c == best {
						kept = append(kept, p)
						break
					}
				}
			}
			out = kept
		}
	}
	passages := make([]Passage, len(out))
	total := 0
	for i, p := range out {
		passages[i] = p.Passage
		total += len([]rune(p.Text))
	}
	if total < minPage {
		return nil, ErrUnreadable
	}
	return passages, nil
}
