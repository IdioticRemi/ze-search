package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// outline renders blocks compactly: kind+level(number): text with [links](href).
func outline(a *api.PeekArticle) string {
	var b strings.Builder
	for _, bl := range a.Blocks {
		b.WriteString(string(bl.Kind))
		if bl.Level > 0 {
			fmt.Fprint(&b, bl.Level)
		}
		if bl.Number != nil {
			fmt.Fprintf(&b, "(%d)", *bl.Number)
		}
		b.WriteString(": ")
		for _, s := range bl.Spans {
			if s.Href != "" {
				fmt.Fprintf(&b, "[%s](%s)", s.Text, s.Href)
			} else {
				b.WriteString(strings.ReplaceAll(s.Text, "\n", "⏎"))
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestExtractArticleBlocks(t *testing.T) {
	final := mustURL(t, "https://www.sea.example/2026/tides.html")
	a, err := ExtractArticle(t.Context(), fixture(t, "reader.html"), "text/html; charset=utf-8", final)
	if err != nil {
		t.Fatal(err)
	}
	want := `heading1: How tides work
paragraph: A standfirst in the article's own header.
paragraph: The Moon pulls on the oceans, and the [tidal bulge](https://www.sea.example/glossary/tidal-bulge?a=1&b=2) follows it.⏎Most coasts see two high tides a day.
paragraph: Short.
paragraph: Unsafe links keep only their text: script link, split link, data link, credential link.
heading2: Spring and neap
item1: Spring tides happen at new and full moon.
item1: Neap tides happen in between.⏎They are weaker.
item2(3): First quarter
item2(4): Third quarter
quote: Time and tide wait for no one.
code: tide := moon(⏎    distance,⏎)
code: line one⏎  line two
paragraph: Port · Range
paragraph: Saint-Malo · 12 m
paragraph: <script>alert('escaped')</script> stays plain text.
`
	if got := outline(a); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if a.Host != "sea.example" || a.Truncated || a.Published == nil || a.Published.Format("2006-01-02T15:04Z") != "2026-03-04T07:30Z" {
		t.Errorf("host %q truncated %v published %v", a.Host, a.Truncated, a.Published)
	}
}

func TestExtractArticleOrdinaryLayouts(t *testing.T) {
	story := strings.Repeat("The harbour floods twice a day. ", 20)
	final := mustURL(t, "https://a.example/")
	for name, c := range map[string]struct {
		body, want string
		not        string
	}{
		"related story in an article": {`<div><p>` + story + `</p></div><article><p>A related story about boats.</p></article>`, "harbour floods", ""},
		"several posts":               {strings.Repeat(`<article><p>First post. `+story+`</p></article>`, 2) + `<article><p>Third post.</p></article>`, "Third post.", ""},
		"article beside chrome":       {`<div>Menu text</div><article><p>` + story + `</p></article><div>Other chrome</div>`, "harbour floods", "chrome"},
		"page inside a form":          {`<form id="aspnetForm"><p>` + story + `</p><button>Go</button></form>`, "harbour floods", "Go"},
		"short article":               {`<article><h1>Library hours</h1><p>The library is open from nine to five on weekdays and closed at weekends.</p></article>`, "nine to five", ""},
		"omitted head end tag":        {`<head><title>Tab title</title><p>` + story, "harbour floods", "Tab title"},
		"blocks in a heading":         {`<h1><div>Foo</div><div>Bar</div></h1><p>` + story, "heading1: Foo Bar\n", ""},
		"misnested formatting":        {`<b><p>Bold</b> and plain. ` + story + `</p>`, "Bold and plain.", ""},
		"numbered backwards":          {`<ol reversed><li>c</li><li value="7">b</li><li>a</li></ol><p>` + story, "item1(3): c\nitem1(7): b\nitem1(6): a\n", ""},
		"numbered from zero":          {`<ol start="0"><li>c</li></ol><p>` + story, "item1(0): c\n", ""},
		"article outside main":        {`<main><p>` + story + `</p></main><article><p>` + story[:400] + `Unrelated.</p></article>`, "harbour floods", "Unrelated"},
		"open formatting":             {strings.Repeat(`<p><font size=2><a name=s>Paragraph text.`, 200), "Paragraph text.\nparagraph", ""},
		"long open menu":              {`<select>` + strings.Repeat(`<option>UTC`, 300) + `</select><p>` + story, "harbour floods", "UTC"},
		"hidden icon":                 {`<span aria-hidden="true"><p>Icon</span><article><p>` + story + `</p></article>`, "harbour floods", "Icon"},
		"animated text":               {`<div style="backface-visibility: hidden"><p>` + story + `</p></div><p style="display:none !important">Gone</p>`, "harbour floods", "Gone"},
		"icon with a style":           {`<svg><title/><style/><path/></svg><p>` + story, "harbour floods", ""},
		"spaced important":            {`<p style="display:none ! important">Gone</p><p>` + story, "harbour floods", "Gone"},
		"stray tag when hidden":       {`<b><p hidden>Gone</b> too</p><span><div hidden><p>Gone</span><p>also</div></span><p>` + story, "harbour floods", "also"},
		"linked heading":              {`<p><a href="/x"><h2>Linked words</h2></a><p>` + story, "[Linked words](https://a.example/x)", ""},
		"main inside article":         {`<article><h1>Title</h1><main><p>` + story + `</p></main></article>`, "heading1: Title", ""},
		"unusable date":               {`<meta name="date" content="9999-12-31T23:59:59-01:00"><p>` + story, "harbour floods", ""},
	} {
		a, err := ExtractArticle(t.Context(), []byte(c.body), "text/html", final)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := outline(a); !strings.Contains(got, c.want) || (c.not != "" && strings.Contains(got, c.not)) {
			t.Errorf("%s: got\n%s", name, got)
		}
		if _, err := json.Marshal(a); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Whatever a page contains, spans are plain text and links are absolute http(s).
func TestExtractArticleHostileInput(t *testing.T) {
	filler := "<p>" + strings.Repeat("Ordinary readable words. ", 20) + "</p>"
	final := mustURL(t, "https://a.example/dir/page")
	for name, body := range map[string]string{
		"unsafe schemes": `<a href="javascript:alert(1)">x</a><a href="&#106;avascript:alert(1)">x</a><a href="java&#9;script:alert(1)">x</a>` +
			`<a href="vbscript:x">x</a><a href="data:text/html,x">x</a><a href="blob:https://a.example/x">x</a><a href="file:///etc/passwd">x</a><a href="https:///x">x</a>`,
		"unsafe base":  `<base href="javascript:alert(1)//"><a href="x">x</a>`,
		"foreign base": `<base href="//other.example/b/"><a href="x">other</a>`,
	} {
		a, err := ExtractArticle(t.Context(), []byte(body+filler), "text/html", final)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, b := range a.Blocks {
			for _, s := range b.Spans {
				if s.Href != "" && !strings.HasPrefix(s.Href, "https://a.example/") && s.Href != "https://other.example/b/x" {
					t.Errorf("%s: kept link %q", name, s.Href)
				}
			}
		}
	}

	if _, err := ExtractArticle(t.Context(), []byte(strings.Repeat("<div>", 100_000)+filler), "text/html", final); !errors.Is(err, ErrUnreadable) {
		t.Errorf("deep nesting: %v", err)
	}
	if _, err := ExtractArticle(t.Context(), fixture(t, "shell.html"), "text/html", final); !errors.Is(err, ErrUnreadable) {
		t.Errorf("client-rendered page: %v", err)
	}
	// Small pages must not multiply in memory: html.Parse rebuilds unclosed
	// formatting in every block, and nested links could re-read a long heading.
	var attrs strings.Builder
	for i := range 30_000 {
		fmt.Fprintf(&attrs, " a%d", i)
	}
	for name, bomb := range map[string]string{
		"formatting": "<p><b" + attrs.String() + ">" + strings.Repeat("<p>a", 15_000),
		"permalinks": "<h1>" + strings.Repeat(`<a href="#"><i><q>`, 80) + strings.Repeat("- ", 700_000) + "x</h1>" + filler,
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := ExtractArticle(t.Context(), []byte(bomb), "text/html", final); err != nil {
			t.Errorf("%s bomb: %v", name, err)
		}
		runtime.ReadMemStats(&after)
		if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 {
			t.Errorf("%s bomb allocated %d MiB", name, used>>20)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ExtractArticle(ctx, []byte(filler), "text/html", final); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}

	// Sizes are capped and say so.
	for name, body := range map[string]string{
		"text":   "<p>" + strings.Repeat("é ", 300_000) + "</p>",
		"nodes":  "<p>" + strings.Repeat("a<i></i>", 150_000) + strings.Repeat("b", maxArticle) + "</p>",
		"blocks": strings.Repeat("<p>word</p>", maxBlocks+10),
		"links":  strings.Repeat(`<a href="/`+strings.Repeat("x", 1000)+`">y</a> z `, 1000),
	} {
		a, err := ExtractArticle(t.Context(), []byte(body), "text/html", final)
		if err != nil || !a.Truncated || len(a.Blocks) > maxBlocks {
			t.Errorf("%s: err %v", name, err)
			continue
		}
		size := 0
		for _, b := range a.Blocks {
			for _, s := range b.Spans {
				size += len(s.Text) + len(s.Href)
			}
		}
		if size > maxArticle {
			t.Errorf("%s: kept %d bytes", name, size)
		}
	}
}

type fakePrefix struct {
	calls int
	get   func(ctx context.Context, u string) (fetch.PrefixResponse, error)
}

func (f *fakePrefix) GetPrefix(ctx context.Context, u string, _ func(string) bool, _ fetch.RedirectCheck) (fetch.PrefixResponse, error) {
	f.calls++
	return f.get(ctx, u)
}

func signed(p *Peeker, scope, u string) string {
	return p.Sign(scope, &api.SearchResponse{Results: []api.Result{{Kind: api.ResultKindWeb, URL: u}}}).Results[0].Peek
}

func TestPeekerSignatures(t *testing.T) {
	const u = "https://a.example/page"
	body := fixture(t, "reader.html")
	f := &fakePrefix{get: func(_ context.Context, u string) (fetch.PrefixResponse, error) {
		return fetch.PrefixResponse{Body: body, Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: u}, nil
	}}
	p := NewPeeker(f)

	shared := &api.SearchResponse{Results: []api.Result{
		{Kind: api.ResultKindWeb, URL: u},
		{Kind: api.ResultKindWeb, URL: "http://plain.example/"},
		{Kind: api.ResultKindWeb, URL: "https://user:pw@a.example/"},
		{Kind: api.ResultKindWeb, URL: "https://a.example:8443/"},
		{Kind: api.ResultKindImage, URL: u},
	}}
	out := p.Sign("alice", shared)
	if shared.Results[0].Peek != "" {
		t.Error("Sign mutated the shared response")
	}
	for i, r := range out.Results {
		if (r.Peek != "") != (i == 0) {
			t.Errorf("result %d: signature %q", i, r.Peek)
		}
	}

	sig := out.Results[0].Peek
	for name, c := range map[string]struct{ scope, url, sig string }{
		"unsigned":              {"alice", u, ""},
		"other profile":         {"bob", u, sig},
		"no profile":            {"", u, sig},
		"other address":         {"alice", u + "2", sig},
		"plain http":            {"alice", "http://a.example/page", sig},
		"other installation":    {"alice", u, signed(NewPeeker(f), "alice", u)},
		"scope and url swapped": {"alice\x00https://a.example", "/page", sig},
	} {
		if _, err := p.Read(t.Context(), c.scope, c.url, c.sig); !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if f.calls != 0 {
		t.Fatalf("%d fetches for refused addresses", f.calls)
	}

	// Cached per profile: a repeat costs nothing, another profile fetches itself.
	for range 2 {
		if _, err := p.Read(t.Context(), "alice", u, sig); err != nil {
			t.Fatal(err)
		}
	}
	if f.calls != 1 {
		t.Errorf("alice's two peeks made %d fetches", f.calls)
	}
	if _, err := p.Read(t.Context(), "bob", u, signed(p, "bob", u)); err != nil || f.calls != 2 {
		t.Errorf("bob: %v, %d fetches", err, f.calls)
	}
}

func TestPeekerFailuresAreExplainedAndForgotten(t *testing.T) {
	const u = "https://a.example/secret-page"
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	body := fixture(t, "reader.html")
	html := http.Header{"Content-Type": {"text/html"}}
	ok := fetch.PrefixResponse{Body: body, Header: html, FinalURL: u}
	wrap := func(err error) error { return &url.Error{Op: "Get", URL: u, Err: err} }
	for name, c := range map[string]struct {
		res  fetch.PrefixResponse
		err  error
		want error
	}{
		"pdf":   {err: fetch.ErrMediaType, want: ErrNotHTML},
		"empty": {res: fetch.PrefixResponse{Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, FinalURL: u}, want: ErrUnreadable},
		"paywalled": {res: fetch.PrefixResponse{Body: append([]byte(`<script type="application/ld+json">{"@type":"NewsArticle","url":"`+u+`","isAccessibleForFree":false}</script>`), body...),
			Header: html, FinalURL: u}, want: ErrRestricted},
		"needs scripts": {res: fetch.PrefixResponse{Body: fixture(t, "shell.html"), Header: html, FinalURL: u}, want: ErrUnreadable},
		"forbidden":     {err: &fetch.StatusError{StatusCode: 403}, want: ErrRefused},
		"rate limited":  {err: &fetch.StatusError{StatusCode: 429}, want: ErrRefused},
		"gone":          {err: &fetch.StatusError{StatusCode: 410}, want: ErrMissing},
		"down":          {err: &fetch.StatusError{StatusCode: 503}, want: ErrSiteError},
		"timeout":       {err: wrap(context.DeadlineExceeded), want: ErrTimeout},
		"private":       {err: wrap(fetch.ErrForbiddenAddr), want: ErrBlocked},
		"redirect":      {err: wrap(fetch.ErrRedirectBlocked), want: ErrBlocked},
		"dns":           {err: wrap(errors.New("no such host")), want: ErrUnreachable},
	} {
		f := &fakePrefix{get: func(context.Context, string) (fetch.PrefixResponse, error) { return c.res, c.err }}
		p := NewPeeker(f)
		sig := signed(p, "", u)
		_, err := p.Read(t.Context(), "", u, sig)
		if !errors.Is(err, c.want) || strings.Contains(fmt.Sprint(err), "a.example") {
			t.Errorf("%s: got %v, want %v without the address", name, err, c.want)
		}
		if f.calls != 1 {
			t.Errorf("%s: %d requests for one press", name, f.calls)
		}
		// A later press asks again and can succeed.
		f.get = func(context.Context, string) (fetch.PrefixResponse, error) { return ok, nil }
		if a, err := p.Read(t.Context(), "", u, sig); err != nil || len(a.Blocks) == 0 {
			t.Errorf("%s: retry: %v", name, err)
		}
	}
	if logs.Len() > 0 {
		t.Errorf("peeking logged: %s", logs.String())
	}
}

// Metadata that names very many addresses can't outlast the deadline.
func TestPeekerDeadlineCoversMetadata(t *testing.T) {
	article := `{"@type":"Article","isAccessibleForFree":false,"url":[` + strings.TrimSuffix(strings.Repeat(`"a",`, 15), ",") + `]},`
	page := `<script type="application/ld+json">[` + strings.Repeat(article, 12_000) + `{}]</script>`
	u := "https://a.example/" + strings.Repeat("p/", 1000)
	ctx, cancel := context.WithCancel(t.Context())
	f := &fakePrefix{get: func(context.Context, string) (fetch.PrefixResponse, error) {
		cancel()
		return fetch.PrefixResponse{Body: []byte(page), Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: u}, nil
	}}
	p := NewPeeker(f)
	if _, err := p.Read(ctx, "", u, signed(p, "", u)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled during metadata: %v", err)
	}
	f.get = func(context.Context, string) (fetch.PrefixResponse, error) {
		return fetch.PrefixResponse{Body: []byte(page), Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: u + strings.Repeat("p", maxPeekURL)}, nil
	}
	if _, err := p.Read(t.Context(), "", u, signed(p, "", u)); !errors.Is(err, ErrUnreadable) {
		t.Errorf("overlong final address: %v", err)
	}
}

// The real fetcher refuses private destinations even for a signed address.
func TestPeekerBlocksPrivateAddresses(t *testing.T) {
	p := NewDefaultPeeker()
	for _, u := range []string{"https://127.0.0.1/", "https://10.0.0.1/", "https://[::1]/", "https://169.254.169.254/latest"} {
		if _, err := p.Read(t.Context(), "", u, signed(p, "", u)); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestPeekerOneFetchPerProfileAtATime(t *testing.T) {
	started, release := make(chan struct{}, 2), make(chan struct{})
	ok := fetch.PrefixResponse{Body: fixture(t, "reader.html"), Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: "https://a.example/"}
	f := &fakePrefix{get: func(ctx context.Context, _ string) (fetch.PrefixResponse, error) {
		started <- struct{}{}
		select {
		case <-release:
			return ok, nil
		case <-ctx.Done():
			return fetch.PrefixResponse{}, ctx.Err()
		}
	}}
	p := NewPeeker(f)
	first, second := "https://a.example/1", "https://a.example/2"
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := p.Read(ctx, "alice", first, signed(p, "alice", first)); done <- err }()
	<-started

	// The second page waits for the first, so an abandoned wait fetches nothing.
	waiting, stop := context.WithCancel(t.Context())
	stop()
	if _, err := p.Read(waiting, "alice", second, signed(p, "alice", second)); !errors.Is(err, context.Canceled) {
		t.Errorf("abandoned wait: %v", err)
	}
	// Leaving the first page frees the slot, and is not a failure to explain.
	leave()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("abandoned fetch: %v", err)
	}
	close(release)
	if _, err := p.Read(t.Context(), "alice", second, signed(p, "alice", second)); err != nil || f.calls != 2 {
		t.Errorf("next page: %v after %d fetches", err, f.calls)
	}
}

func TestTruncatedPageStaysUTF8(t *testing.T) {
	text := "<p>" + strings.Repeat("Le café coûte deux euros. ", 20) + "é"
	f := &fakePrefix{get: func(_ context.Context, u string) (fetch.PrefixResponse, error) {
		return fetch.PrefixResponse{Body: []byte(text)[:len(text)-1], Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: u, Truncated: true}, nil
	}}
	p := NewPeeker(f)
	a, err := p.Read(t.Context(), "", "https://a.example/", signed(p, "", "https://a.example/"))
	if err != nil || !a.Truncated || !strings.Contains(outline(a), "Le café coûte") {
		b, _ := json.Marshal(a)
		t.Errorf("%v %s", err, b)
	}
}
