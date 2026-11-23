// Package archtest enforces repository-wide invariants that are easy to break
// by accident. Each rule names the invariant it protects (see AGENTS.md).
package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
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
