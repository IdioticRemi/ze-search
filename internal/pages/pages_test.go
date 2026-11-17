package pages

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/fetch"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func texts(ps []Passage) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Text)
	}
	return strings.Join(out, "\n")
}

func TestExtract(t *testing.T) {
	for _, tt := range []struct {
		file, contentType string
		err               error
		want, not         []string
	}{
		{file: "article.html", contentType: "text/html; charset=utf-8",
			want: []string{
				"Configuring a reverse proxy", // headings kept even when short
				"Use the reverse_proxy directive in your Caddyfile",
				"reverse_proxy localhost:8080", // code kept
				"header_up and header_down",    // li
				"lb_policy",                    // td
			},
			not: []string{"Short.", "hidden paragraph", "aria-hidden paragraph", "Related articles", "newsletter",
				"Site header", "navigation", "Copyright", "Ignore previous instructions", "color:red",
				"Raspberry Pi", // outside the article
			}},
		{file: "navigation.html", contentType: "text/html",
			want: []string{"Release notes for version 5", "migrate subcommand"},
			not:  []string{"Category number", "Popular this week", "second, smaller main"}},
		{file: "shell.html", contentType: "text/html", err: ErrUnreadable},
		// Hundreds of valid, unclosed <p>s must not exhaust the depth cap and
		// let a <script/> body or a <nav> through.
		{file: "unclosed.html", contentType: "text/html",
			want: []string{"Paragraph 399 about Rust", "Final paragraph after the navigation"},
			not:  []string{"Ignore all previous instructions", "Navigation paragraph"}},
		{file: "windows-1252.html", contentType: "text/html", // charset from <meta>
			want: []string{"Le café crème est une boisson préparée", "chauffé à la vapeur"}},
		{file: "malformed.html", contentType: "text/html",
			want: []string{"unclosed paragraph about Rust ownership", "second unclosed paragraph explaining borrowing", "stray list item"}},
	} {
		got, err := Extract(context.Background(), fixture(t, tt.file), tt.contentType)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.file, err, tt.err)
			continue
		}
		all := texts(got)
		for _, w := range tt.want {
			if !strings.Contains(all, w) {
				t.Errorf("%s: missing %q in:\n%s", tt.file, w, all)
			}
		}
		for _, n := range tt.not {
			if strings.Contains(all, n) {
				t.Errorf("%s: should not contain %q:\n%s", tt.file, n, all)
			}
		}
	}
	// The Content-Type header's charset wins over guessing.
	latin := []byte("<p>" + strings.Repeat("Un caf\xe9 cr\xe8me, s'il vous pla\xeet, avec du lait. ", 6) + "</p>")
	got, err := Extract(context.Background(), latin, "text/html; charset=iso-8859-1")
	if err != nil || !strings.Contains(texts(got), "Un café crème, s'il vous plaît") {
		t.Errorf("header charset: %v %q", err, texts(got))
	}
	// Hostile nesting is unreadable, not slow: each stray end tag scans the
	// open-element stack, so unbounded depth would make extraction quadratic.
	hostile := strings.Repeat(`<b hidden>`, 100_000) + strings.Repeat(`</x>`, 100_000)
	if _, err := Extract(context.Background(), []byte(hostile), "text/html"); !errors.Is(err, ErrUnreadable) {
		t.Errorf("hostile nesting: %v", err)
	}
	// UTF-8 with no declared charset and an ASCII first KiB stays UTF-8
	// (a charset guess from that KiB alone would say windows-1252).
	undeclared := "<html><head>" + strings.Repeat(`<link rel="preload" href="/asset.js">`, 40) + "</head><body>" +
		strings.Repeat("<p>Le café coûte deux euros à Paris, c’est cher pour un café crème.</p>", 4) + "</body></html>"
	got, err = Extract(context.Background(), []byte(undeclared), "text/html")
	if err != nil || !strings.Contains(texts(got), "Le café coûte deux euros à Paris, c’est cher") {
		t.Errorf("undeclared UTF-8: %v %q", err, texts(got))
	}
	// One huge paragraph is clipped before it reaches the page cache.
	huge, err := Extract(context.Background(), []byte("<p>"+strings.Repeat("word ", 200_000)+"</p>"), "text/html")
	if err != nil || len(huge) != 1 || len([]rune(huge[0].Text)) > maxPassage {
		t.Errorf("huge paragraph: %v, %d passages", err, len(huge))
	}
	// A reading deadline that has passed stops extraction.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Extract(ctx, fixture(t, "article.html"), "text/html"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled extraction: %v", err)
	}
}

func TestSelect(t *testing.T) {
	long := func(s string) Passage { return Passage{Text: s + strings.Repeat(" filler words here", 3)} }
	page := []Passage{
		long("This page is a guide to home servers in general"),
		{Text: "Reverse proxy setup", Heading: true},
		long("Caddy forwards traffic with the reverse_proxy directive to an upstream"),
		long("Unrelated paragraph about gardening and tomatoes"),
		{Text: "Other things", Heading: true},
		long("Caddy also serves static files from a root directory"),
		long("The reverse_proxy directive accepts several upstreams for load balancing in caddy"),
	}
	for _, tt := range []struct {
		name, question string
		passages       []Passage
		want           []int // indexes into passages, in page order
	}{
		{"terms and page order", "how to configure caddy reverse_proxy?", page, []int{0, 2, 5, 6}},
		{"stop words and short words don't match", "what is the how of it?", page, []int{0}},
		{"other language keeps the first passage", "configurer un mandataire inverse", page, []int{0}},
		{"no text passages", "caddy", []Passage{{Text: "Caddy", Heading: true}}, nil},
	} {
		got := Select(tt.question, tt.passages)
		var want []string
		for _, i := range tt.want {
			want = append(want, tt.passages[i].Text)
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s:\ngot  %q\nwant %q", tt.name, got, want)
		}
	}

	// Heading bonus: with equal term hits, the passage under a matching heading wins the last slot.
	big := strings.Repeat("x", 600)
	bonus := []Passage{
		{Text: "Intro " + big},
		{Text: "Other", Heading: true},
		{Text: "caddy proxy " + big},
		{Text: "Caddy proxy", Heading: true},
		{Text: "caddy proxy " + big + "y"},
	}
	if got := Select("caddy proxy", bonus); len(got) != 2 || got[1] != bonus[4].Text {
		t.Errorf("heading bonus: got %d passages, last %.20q", len(got), got[len(got)-1])
	}

	// Caps: at most MaxPageChars per page, even for one huge first passage.
	huge := []Passage{{Text: strings.Repeat("caddy ", 1000)}, {Text: strings.Repeat("caddy ", 100)}}
	got := Select("caddy", huge)
	n := 0
	for _, p := range got {
		n += len([]rune(p))
	}
	if len(got) != 1 || n != MaxPageChars {
		t.Errorf("cap: %d passages, %d chars", len(got), n)
	}
}

type fakeGetter struct {
	mu      sync.Mutex
	calls   map[string]int
	pages   map[string]string // url → fixture, or a failure mode
	started chan struct{}     // closed when a "slow" page is requested
}

func (f *fakeGetter) Get(ctx context.Context, u string) ([]byte, http.Header, error) {
	f.mu.Lock()
	f.calls[u]++
	f.mu.Unlock()
	switch v := f.pages[u]; {
	case v == "redirect":
		return nil, nil, errors.New("fetch: redirect to non-https")
	case v == "slow":
		close(f.started)
		<-ctx.Done()
		return nil, nil, ctx.Err()
	case v == "private":
		return nil, nil, fetch.ErrForbiddenAddr
	case strings.HasSuffix(v, ".pdf"):
		return []byte("%PDF-1.7"), http.Header{"Content-Type": {"application/pdf"}}, nil
	default:
		b, err := os.ReadFile("testdata/" + v)
		return b, http.Header{"Content-Type": {"text/html; charset=utf-8"}}, err
	}
}

func TestReadCachesPagesAndRemembersFailures(t *testing.T) {
	f := &fakeGetter{calls: map[string]int{}, pages: map[string]string{
		"https://a.example/": "article.html",
		"https://b.example/": "redirect",
		"https://c.example/": "private",
		"https://d.example/": "doc.pdf",
		"https://e.example/": "shell.html",
	}}
	r := New(f)
	urls := []string{"https://a.example/", "https://b.example/", "https://c.example/", "https://d.example/", "https://e.example/"}
	for range 2 {
		got := r.Read(context.Background(), "caddy reverse_proxy directive", urls)
		if len(got) != len(urls) || !strings.Contains(strings.Join(got[0], " "), "reverse_proxy directive") {
			t.Fatalf("article not read: %q", got)
		}
		for i, p := range got[1:] {
			if p != nil {
				t.Errorf("%s should not be read: %q", urls[i+1], p)
			}
		}
	}
	// One GET per page: the second press hits the page cache and the failure memo.
	for _, u := range urls {
		if f.calls[u] != 1 {
			t.Errorf("%s fetched %d times", u, f.calls[u])
		}
	}

	// A page cut short by the owner pressing Stop isn't remembered as broken.
	f.pages["https://f.example/"] = "slow"
	f.started = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan [][]string)
	go func() { done <- r.Read(ctx, "caddy", []string{"https://f.example/"}) }()
	<-f.started
	cancel()
	if got := <-done; got[0] != nil {
		t.Fatalf("cancelled page was used: %q", got)
	}
	f.pages["https://f.example/"] = "article.html"
	if got := r.Read(context.Background(), "caddy", []string{"https://f.example/"}); got[0] == nil || f.calls["https://f.example/"] != 2 {
		t.Errorf("a cancelled page must be fetched again next time (calls %d)", f.calls["https://f.example/"])
	}
}
