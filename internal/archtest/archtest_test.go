// Package archtest enforces repository-wide invariants that are easy to break
// by accident. Each rule names the invariant it protects (see AGENTS.md).
package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// repoRoot walks up from this package to the directory holding go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

type goFile struct {
	rel  string // slash-separated path relative to repo root
	file *ast.File
	fset *token.FileSet
}

func parseNonTestGo(t *testing.T) []goFile {
	t.Helper()
	root := repoRoot(t)
	var out []goFile
	for _, top := range []string{"cmd", "internal"} {
		filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				t.Fatalf("parse %s: %v", path, perr)
			}
			rel, _ := filepath.Rel(root, path)
			out = append(out, goFile{rel: filepath.ToSlash(rel), file: f, fset: fset})
			return nil
		})
	}
	return out
}

// Invariant: outbound HTTP to untrusted URLs must go through internal/fetch
// (SSRF protection). Only fetch itself and provider adapters, which talk to
// intentionally configured services, may build HTTP clients or use
// http.Get/Post/DefaultClient.
func TestOutboundHTTPOnlyFromApprovedPackages(t *testing.T) {
	// internal/ai talks to the owner-configured AI endpoint; cmd/ze-search/healthcheck.go
	// only probes our own listen address (container health checks).
	allowed := []string{"internal/fetch/", "internal/providers/", "internal/ai/", "cmd/ze-search/healthcheck.go"}
	banned := map[string]bool{"Get": true, "Post": true, "PostForm": true, "Head": true, "DefaultClient": true, "Client": true, "Transport": true}

	for _, gf := range parseNonTestGo(t) {
		if hasAnyPrefix(gf.rel, allowed) {
			continue
		}
		httpName := importName(gf.file, "net/http")
		if httpName == "" {
			continue
		}
		ast.Inspect(gf.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == httpName && banned[sel.Sel.Name] {
				t.Errorf("%s: uses http.%s; outbound requests must go through internal/fetch or a provider adapter",
					gf.fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
}

// Invariant: search terms never reach logs. Logging the full URL, RawQuery or
// the "q" parameter is forbidden in server code.
func TestNoQueryStringsInLogs(t *testing.T) {
	for _, gf := range parseNonTestGo(t) {
		slogName := importName(gf.file, "log/slog")
		logName := importName(gf.file, "log")
		ast.Inspect(gf.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || (pkg.Name != slogName && pkg.Name != logName) || pkg.Name == "" {
				return true
			}
			for _, arg := range call.Args {
				ast.Inspect(arg, func(m ast.Node) bool {
					s, ok := m.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if s.Sel.Name == "Path" {
						return false // r.URL.Path carries no search terms
					}
					if s.Sel.Name == "RawQuery" || s.Sel.Name == "URL" || s.Sel.Name == "RequestURI" || s.Sel.Name == "Query" {
						t.Errorf("%s: logs %s; never log URLs or query strings (they contain search terms)",
							gf.fset.Position(s.Pos()), s.Sel.Name)
					}
					if s.Sel.Name == "SecretKey" || s.Sel.Name == "LegacySecretKey" || s.Sel.Name == "AccountKey" || s.Sel.Name == "OwnerClaimToken" || s.Sel.Name == "SessionToken" {
						t.Errorf("%s: logs %s; never log credentials, keys or tokens",
							gf.fset.Position(s.Pos()), s.Sel.Name)
					}
					return true
				})
			}
			return true
		})
	}
}

// Invariant: the CSP allows 'self' plus the hash of the single
// `<script id="ze-boot">`, which internal/server finds with a literal regex,
// and the browser never loads anything from a third party. Anything else in
// index.html or the stylesheets is blocked at runtime or leaks the user's IP.
// (Only web/src/lib/api.ts may call fetch: an oxlint rule in web/vite.config.ts.)
func TestShellHasNoInlineOrRemoteAssets(t *testing.T) {
	root := repoRoot(t)
	isRemote := func(attr, val string) bool {
		if attr == "srcset" || attr == "imagesrcset" {
			for _, part := range strings.Split(val, ",") {
				if remoteURL.MatchString(part) {
					return true
				}
			}
			return false
		}
		return remoteURL.MatchString(val)
	}

	src := readFile(t, filepath.Join(root, "web", "index.html"))
	// The server hashes the first literal match, so a second copy anywhere
	// (even in a comment) would hash the wrong script.
	if n := strings.Count(src, `<script id="ze-boot">`); n != 1 {
		t.Errorf(`web/index.html contains <script id="ze-boot"> %d times, want exactly once`, n)
	}
	z := html.NewTokenizer(strings.NewReader(src))
	offset, boots, inBoot := 0, 0, false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if z.Err() != io.EOF {
				t.Fatal(z.Err())
			}
			break
		}
		raw := string(z.Raw())
		at := lineAt(src, offset)
		offset += len(raw)
		if tt == html.EndTagToken && inBoot {
			// The server's regex ends the script at a literal lowercase
			// </script>; the browser also accepts other casings.
			if raw != "</script>" {
				t.Errorf("web/index.html:%d: #ze-boot ends with %s, want exactly </script> (the CSP hash would cover the wrong text)", at, raw)
			}
			inBoot = false
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		tok := z.Token()
		external := false
		for _, a := range tok.Attr {
			switch {
			case a.Key == "style":
				t.Errorf("web/index.html:%d: inline style attribute; the CSP blocks it, use web/src/index.css", at)
			case strings.HasPrefix(a.Key, "on"):
				t.Errorf("web/index.html:%d: inline %s handler; the CSP blocks it", at, a.Key)
			case a.Key == "src" || a.Key == "href" || a.Key == "srcset" || a.Key == "imagesrcset" || a.Key == "poster":
				external = external || a.Key == "src"
				if isRemote(a.Key, a.Val) {
					t.Errorf("web/index.html:%d: loads %q from a third party; serve it from the binary or proxy it", at, a.Val)
				}
			}
		}
		switch {
		case tok.Data == "style":
			t.Errorf("web/index.html:%d: inline <style>; the CSP blocks it, use web/src/index.css", at)
		case tok.Data == "script" && !external:
			if raw != `<script id="ze-boot">` {
				t.Errorf("web/index.html:%d: inline %s; the CSP only allows the hash of <script id=\"ze-boot\">", at, raw)
			}
			boots++
			inBoot = true
		}
	}
	if boots != 1 {
		t.Errorf("web/index.html has %d inline scripts, want exactly one <script id=\"ze-boot\">", boots)
	}

	err := filepath.WalkDir(filepath.Join(root, "web", "src"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		css := readFile(t, path)
		for _, at := range remoteCSSRefs(css) {
			t.Errorf("%s:%d: loads a remote asset; bundle it (e.g. @fontsource) instead", relSlash(root, path), lineAt(css, at))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// cssToken matches, leftmost first, a quoted string, a comment or an unquoted
// url(...), so "/*" inside a string never starts a comment and a URL inside
// a comment is never reported.
var cssToken = regexp.MustCompile(`(?si)"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|/\*.*?\*/|url\(\s*[^"'\s)][^)]*\)`)

// remoteURL matches an absolute or protocol-relative URL to another host.
var remoteURL = regexp.MustCompile(`(?i)^\s*(https?:)?//`)

// remoteCSSRefs returns the offsets of strings and url()s that start with a
// remote URL. Any CSS string that does is a fetch (@import, url("…"),
// image-set("…")), so the function around it doesn't matter.
func remoteCSSRefs(css string) []int {
	var out []int
	for _, m := range cssToken.FindAllStringIndex(css, -1) {
		tok := css[m[0]:m[1]]
		switch {
		case strings.HasPrefix(tok, "/*"):
			continue
		case tok[0] == '"' || tok[0] == '\'':
			tok = tok[1 : len(tok)-1]
		default: // url(...)
			tok = tok[len("url(") : len(tok)-1]
		}
		if remoteURL.MatchString(tok) {
			out = append(out, m[0])
		}
	}
	return out
}

// Self-test for the scanner, including the forms that blinded earlier
// versions of this check.
func TestRemoteCSSRefs(t *testing.T) {
	tests := []struct {
		css  string
		want int
	}{
		{`@import "tailwindcss"; .a { background: url(/local.png) }`, 0},
		{`@import"https://x.example/a.css";`, 1},
		{`@import url(https://x.example/a.css);`, 1},
		{`.a { background: URL( "//x.example/a.png" ) }`, 1},
		{`.a { background: image-set(url("/a.png") 1x, "https://x.example/b.png" 2x) }`, 1},
		{`.a { background: image-set("a.avif" type("image/avif"), "https://x.example/a.jpg" 2x) }`, 1},
		{`@source "../components/*.tsx"; @import url(https://x.example/a.css); /* note */`, 1},
		{`.x { content: "/*" } .y { background: url(https://x.example/a.png) } /* note */`, 1},
		{`/* url("https://x.example/in-comment.png") */ .a {}`, 0},
		{`/* a */@import/*b*/"https://x.example/a.css";`, 1},
	}
	for _, tt := range tests {
		if got := len(remoteCSSRefs(tt.css)); got != tt.want {
			t.Errorf("remoteCSSRefs(%q) found %d, want %d", tt.css, got, tt.want)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func lineAt(src string, offset int) int { return strings.Count(src[:offset], "\n") + 1 }

func relSlash(root, path string) string {
	rel, _ := filepath.Rel(root, path)
	return filepath.ToSlash(rel)
}

func importName(f *ast.File, path string) string {
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if p != path {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return path[strings.LastIndex(path, "/")+1:]
	}
	return ""
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
