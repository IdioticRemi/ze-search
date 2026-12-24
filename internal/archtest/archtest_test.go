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
	// internal/ai talks to the owner-configured AI endpoint and internal/translate
	// to the owner-configured translation service; cmd/ze-search/healthcheck.go
	// only probes our own listen address (container health checks).
	allowed := []string{"internal/fetch/", "internal/providers/", "internal/ai/", "internal/translate/", "cmd/ze-search/healthcheck.go"}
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
					if s.Sel.Name == "SecretKey" || s.Sel.Name == "LegacySecretKey" || s.Sel.Name == "AccountKey" || s.Sel.Name == "OwnerClaimToken" || s.Sel.Name == "SessionToken" ||
						s.Sel.Name == "APIKey" || s.Sel.Name == "Secrets" || s.Sel.Name == "ManagementKey" || s.Sel.Name == "Prompt" || s.Sel.Name == "Answer" || s.Sel.Name == "Messages" {
						t.Errorf("%s: logs %s; never log credentials, keys, tokens, or AI prompts/answers",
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

// Invariant: Go tests synchronize with channels, never time.Sleep.
func TestNoTimeSleepInTests(t *testing.T) {
	root := repoRoot(t)
	for _, top := range []string{"cmd", "internal", "tools"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				t.Fatalf("parse %s: %v", path, perr)
			}
			timeName := importName(f, "time")
			if timeName == "" {
				return nil
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == timeName && sel.Sel.Name == "Sleep" {
					t.Errorf("%s: calls time.Sleep in a test; synchronize with channels instead", fset.Position(sel.Pos()))
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Invariant: internal/api holds pure JSON wire types with no behaviour, and
// response structs never return plaintext secrets (write-only inputs only).
func TestAPITypesPureAndNoSecretFields(t *testing.T) {
	root := repoRoot(t)
	forbidden := map[string]bool{
		"Secrets": true, "APIKey": true, "SecretKey": true,
		"Password": true, "ManagementKey": true, "Token": true,
	}
	err := filepath.WalkDir(filepath.Join(root, "internal", "api"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			t.Fatalf("parse %s: %v", path, perr)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				t.Errorf("%s: function/method %s in internal/api; keep wire types free of behaviour", fset.Position(fn.Pos()), fn.Name.Name)
			}
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				name := ts.Name.Name
				if strings.HasSuffix(name, "Input") || strings.HasSuffix(name, "Request") || name == "IssuedKeyResponse" {
					continue
				}
				for _, field := range st.Fields.List {
					for _, id := range field.Names {
						if forbidden[id.Name] {
							t.Errorf("%s: response struct %s exposes secret field %s; use HasSecrets/HasAPIKey instead",
								fset.Position(id.Pos()), name, id.Name)
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Invariant: every non-SPA route prefix registered on the Go server has a dev
// proxy entry in web/vite.config.ts so `vp run dev` matches production routing.
func TestViteDevProxyCoversServerPrefixes(t *testing.T) {
	root := repoRoot(t)
	viteCfg := readFile(t, filepath.Join(root, "web", "vite.config.ts"))
	proxyBlockIdx := strings.Index(viteCfg, "proxy:")
	if proxyBlockIdx < 0 {
		t.Fatal("web/vite.config.ts missing server.proxy block")
	}
	proxyBlock := viteCfg[proxyBlockIdx:]
	proxyKeyRe := regexp.MustCompile(`"(/[^"]+)":`)
	proxied := map[string]bool{}
	for _, m := range proxyKeyRe.FindAllStringSubmatch(proxyBlock, -1) {
		proxied[m[1]] = true
	}

	// SPA shells served directly by Vite in dev do not need backend proxies.
	spaShells := map[string]bool{
		"/": true, "/access": true, "/invite": true, "/claim": true,
		"/recover": true, "/manage": true, "/setup": true,
	}
	routeRe := regexp.MustCompile(`HandleFunc\("([^"]+)"\s*,`)
	for _, rel := range []string{"internal/server/server.go", "internal/server/setup.go"} {
		src := readFile(t, filepath.Join(root, filepath.FromSlash(rel)))
		for _, m := range routeRe.FindAllStringSubmatch(src, -1) {
			pat := m[1]
			if _, after, ok := strings.Cut(pat, " "); ok {
				pat = after
			}
			if pat == "" || spaShells[pat] {
				continue
			}
			covered := false
			for prefix := range proxied {
				if pat == prefix || strings.HasPrefix(pat, prefix+"/") || strings.HasPrefix(pat, prefix+"{") {
					covered = true
					break
				}
			}
			if !covered {
				t.Errorf("%s registers %q with no matching server.proxy prefix in web/vite.config.ts", rel, pat)
			}
		}
	}
	if !proxied["/img"] {
		t.Errorf("web/vite.config.ts missing server.proxy entry for /img")
	}
}

var (
	tailwindPaletteColorRe = regexp.MustCompile(`\b(?:bg|text|border|ring|fill|stroke|from|via|to|outline|decoration|accent|caret|divide|placeholder)-(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-[0-9]{2,3}\b`)
	rawColorLiteralRe      = regexp.MustCompile(`(?i)(?:["'\x60][^"'\x60]*#[0-9a-f]{3,8}\b[^"'\x60]*["'\x60]|\brgba?\s*\(|\bhsla?\s*\()`)
)

func findUntokenizedColor(src string) string {
	if m := tailwindPaletteColorRe.FindString(src); m != "" {
		return m
	}
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
			continue
		}
		if m := rawColorLiteralRe.FindString(line); m != "" {
			// Ignore URL hash fragments like "/access#k=" or "#0" inside links/selectors.
			if strings.Contains(m, "://") || strings.Contains(m, "/#") || strings.Contains(m, "#k=") || strings.Contains(m, "#t=") {
				continue
			}
			return m
		}
	}
	return ""
}

// Invariant: UI components use design tokens from web/src/index.css, not
// Tailwind default palette classes or raw color literals.
func TestNoUntokenizedColorsInWeb(t *testing.T) {
	root := repoRoot(t)
	// device.ts writes <meta name="theme-color"> hex values matching index.css.
	allowRaw := map[string]bool{"web/src/lib/device.ts": true}
	err := filepath.WalkDir(filepath.Join(root, "web", "src"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := relSlash(root, path)
		if strings.HasPrefix(rel, "web/src/gen/") || strings.HasSuffix(rel, ".test.ts") || strings.HasSuffix(rel, ".test.tsx") {
			return nil
		}
		if !strings.HasSuffix(rel, ".ts") && !strings.HasSuffix(rel, ".tsx") {
			return nil
		}
		if allowRaw[rel] {
			return nil
		}
		if bad := findUntokenizedColor(readFile(t, path)); bad != "" {
			t.Errorf("%s uses untokenized color %q; use a semantic token from web/src/index.css", rel, bad)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUntokenizedColorDetection(t *testing.T) {
	tests := []struct {
		src     string
		wantBad bool
	}{
		{`<div className="bg-surface text-fg border-line text-accent" />`, false},
		{`<div className="bg-red-500 text-fg" />`, true},
		{`<span className="text-gray-400" />`, true},
		{`<div style={{ color: "#ff0000" }} />`, true},
		{`<div style={{ background: "rgba(0,0,0,0.5)" }} />`, true},
		{`// comment mentioning #123456`, false},
	}
	for _, tt := range tests {
		got := findUntokenizedColor(tt.src) != ""
		if got != tt.wantBad {
			t.Errorf("findUntokenizedColor(%q) = %v, want %v", tt.src, got, tt.wantBad)
		}
	}
}

// Invariant: SQLite migrations are strictly sequential 00001..0000N goose files.
func TestMigrationsSequentialAndWellFormed(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "internal", "store", "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`^(\d{5})_[a-z0-9_]+\.sql$`)
	var nums []int
	for _, e := range entries {
		if e.IsDir() {
			t.Errorf("unexpected subdirectory in migrations: %s", e.Name())
			continue
		}
		m := re.FindStringSubmatch(e.Name())
		if m == nil {
			t.Errorf("migration %q does not match NNNNN_name.sql", e.Name())
			continue
		}
		n, _ := strconv.Atoi(m[1])
		nums = append(nums, n)
		content := readFile(t, filepath.Join(dir, e.Name()))
		if !strings.Contains(content, "-- +goose Up") {
			t.Errorf("migration %q missing -- +goose Up directive", e.Name())
		}
	}
	for i, n := range nums {
		if n != i+1 {
			t.Errorf("migration sequence broken at index %d: got %05d, want %05d", i, n, i+1)
		}
	}
}

var mdLinkRe = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

// Invariant: no tracked plan/archive/scratch folders, no orphaned docs or
// unreferenced committed screenshots, no broken local markdown links, and no
// duplicated skill trees across .agents/ and .claude/.
func TestNoTrackedPlansArchivesOrOrphanDocs(t *testing.T) {
	root := repoRoot(t)
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "bin": true, "test-results": true,
		".design": true, ".t3": true, ".vite-hooks": true,
	}
	bannedDirs := map[string]bool{
		"plan": true, "plans": true, "archive": true, "archives": true,
		"scratch": true, "notes": true, "pr-screenshots": true,
	}
	bannedFileRe := regexp.MustCompile(`(?i)^(?:plan|todo|notes)\.md$|(?:^|[-_])plan\.md$|^plan[-_].*\.md$`)
	imgExts := map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true}

	var docFiles []string
	var docImages []string
	mdFiles := map[string]string{}
	agentSkills := map[string]bool{}
	claudeSkills := map[string]bool{}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		rel := relSlash(root, path)
		if d.IsDir() {
			if skipDirs[d.Name()] || rel == "internal/webui/dist" {
				return filepath.SkipDir
			}
			if bannedDirs[strings.ToLower(d.Name())] {
				t.Errorf("tracked plan/archive directory %q is forbidden (keep plans out of git; git history is the archive)", rel)
				return filepath.SkipDir
			}
			return nil
		}
		if bannedFileRe.MatchString(d.Name()) {
			t.Errorf("tracked plan/scratch file %q is forbidden", rel)
		}
		if strings.HasPrefix(rel, ".agents/") {
			agentSkills[strings.TrimPrefix(rel, ".agents/")] = true
		}
		if strings.HasPrefix(rel, ".claude/") {
			claudeSkills[strings.TrimPrefix(rel, ".claude/")] = true
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if ext == ".md" {
			mdFiles[rel] = readFile(t, path)
			if strings.HasPrefix(rel, "docs/") {
				docFiles = append(docFiles, rel)
			}
		}
		if imgExts[ext] && (strings.HasPrefix(rel, "docs/") || !strings.Contains(rel, "/")) {
			docImages = append(docImages, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for sub := range agentSkills {
		if claudeSkills[sub] {
			t.Errorf("duplicate agent skill file in both .agents/%s and .claude/%s", sub, sub)
		}
	}

	// Verify all relative markdown links resolve and record referenced files.
	referenced := map[string]bool{}
	linkedFromEntry := map[string]bool{}
	for mdRel, content := range mdFiles {
		baseDir := filepath.Dir(filepath.FromSlash(mdRel))
		for _, m := range mdLinkRe.FindAllStringSubmatch(content, -1) {
			rawTarget := m[1]
			if strings.HasPrefix(rawTarget, "http://") || strings.HasPrefix(rawTarget, "https://") ||
				strings.HasPrefix(rawTarget, "mailto:") || strings.HasPrefix(rawTarget, "#") {
				continue
			}
			targetPath, _, _ := strings.Cut(rawTarget, "#")
			if targetPath == "" {
				continue
			}
			resolved := filepath.Clean(filepath.Join(root, baseDir, filepath.FromSlash(targetPath)))
			if _, statErr := os.Stat(resolved); statErr != nil {
				t.Errorf("%s links to missing path %q", mdRel, rawTarget)
				continue
			}
			resRel := relSlash(root, resolved)
			referenced[resRel] = true
			if mdRel == "AGENTS.md" || mdRel == "README.md" {
				linkedFromEntry[resRel] = true
			}
		}
	}

	for _, doc := range docFiles {
		if !linkedFromEntry[doc] {
			t.Errorf("unlinked doc %q: link it from AGENTS.md or README.md, or delete it", doc)
		}
	}
	for _, img := range docImages {
		if !referenced[img] {
			t.Errorf("unreferenced image %q: never commit PR-only or orphaned screenshots", img)
		}
	}
}

// Invariant: running `vp fmt` from the repository root must never reformat
// generated TS bindings, Go testdata fixtures, or markdown docs.
func TestRootViteFmtProtectsNonWebFiles(t *testing.T) {
	root := repoRoot(t)
	cfg := readFile(t, filepath.Join(root, "vite.config.ts"))
	for _, pat := range []string{`"web/src/gen/**"`, `"internal/**"`, `".github/**"`, `"docs/**"`, `"*.md"`} {
		if !strings.Contains(cfg, pat) {
			t.Errorf("root vite.config.ts fmt.ignorePatterns must include %s", pat)
		}
	}
}
