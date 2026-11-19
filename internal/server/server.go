// Package server wires HTTP routes, security headers, and the SPA shell.
package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/bangs"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/store"
)

type Server struct {
	cfg      *config.Config
	store    *store.Store
	search   *search.Service
	favicon  *favicon.Service
	assets   fs.FS
	bangs    *bangs.Index
	ai       *ai.Service
	images   *imgproxy.Service
	rates    *rates.Service
	pages    *pages.Reader
	paywalls *paywall.Service
	shell    []byte // index.html, nil when the frontend is not built
	csp      string
}

func New(cfg *config.Config, st *store.Store, sr *search.Service, fav *favicon.Service, aiSvc *ai.Service, images *imgproxy.Service, rs *rates.Service, pg *pages.Reader, pw *paywall.Service, assets fs.FS) (*Server, error) {
	bx, err := bangs.Builtin()
	if err != nil {
		return nil, fmt.Errorf("load bangs: %w", err)
	}
	s := &Server{cfg: cfg, store: st, search: sr, favicon: fav, assets: assets, bangs: bx, ai: aiSvc, images: images, rates: rs, pages: pg, paywalls: pw}
	shell, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		slog.Warn("frontend not built: index.html missing; run `vp run build:web` or use the Vite dev server")
	} else {
		s.shell = shell
	}
	s.csp = buildCSP(shell)
	return s, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /search", s.handleSearchPage)
	mux.HandleFunc("GET /suggest", s.handleSuggest)
	mux.HandleFunc("GET /opensearch.xml", s.handleOpenSearch)
	mux.HandleFunc("GET /fav/{host}", s.handleFavicon)
	mux.HandleFunc("GET "+imgproxy.Path, s.handleImage)

	mux.HandleFunc("GET /api/search", s.handleSearchAPI)
	mux.HandleFunc("POST /api/paywall-checks", s.handlePaywallChecks)
	mux.HandleFunc("GET /api/verticals", s.handleVerticals)
	mux.HandleFunc("GET /api/rates", s.handleRates)
	mux.HandleFunc("GET /api/prefs", s.handleGetPrefs)
	mux.HandleFunc("PUT /api/prefs", s.handlePutPrefs)
	mux.HandleFunc("GET /api/domain-rules", s.handleListDomainRules)
	mux.HandleFunc("GET /api/lenses", s.handleListLenses)
	mux.HandleFunc("POST /api/lenses", s.handleSaveLens)
	mux.HandleFunc("PUT /api/lenses/{id}", s.handleSaveLens)
	mux.HandleFunc("DELETE /api/lenses/{id}", s.handleDeleteLens)
	mux.HandleFunc("POST /api/domain-rules", s.handleCreateDomainRule)
	mux.HandleFunc("DELETE /api/domain-rules/{id}", s.handleDeleteDomainRule)
	mux.HandleFunc("GET /api/domain-tags", s.handleListDomainTags)
	mux.HandleFunc("PUT /api/domain-tags", s.handlePutDomainTags)
	mux.HandleFunc("GET /api/tag-lists", s.handleListTagLists)
	mux.HandleFunc("GET /api/ai/config", s.handleGetAIConfig)
	mux.HandleFunc("PUT /api/ai/config", s.handlePutAIConfig)
	mux.HandleFunc("POST /api/ai/models", s.handleAIModels)
	mux.HandleFunc("GET /api/ai/answer", s.handleAIAnswer)
	mux.HandleFunc("POST /api/ai/followup", s.handleAIFollowUp)
	mux.HandleFunc("GET /api/bangs", s.handleSearchBangs)
	mux.HandleFunc("GET /api/bangs/lookup", s.handleLookupBang)
	mux.HandleFunc("GET /api/bangs/custom", s.handleListCustomBangs)
	mux.HandleFunc("PUT /api/bangs/custom", s.handlePutCustomBang)
	mux.HandleFunc("DELETE /api/bangs/custom/{trigger}", s.handleDeleteCustomBang)
	mux.HandleFunc("GET /api/providers", s.handleListProviders)
	mux.HandleFunc("POST /api/providers", s.handleCreateProvider)
	mux.HandleFunc("PUT /api/providers/order", s.handleReorderProviders)
	mux.HandleFunc("PUT /api/providers/{id}", s.handleUpdateProvider)
	mux.HandleFunc("DELETE /api/providers/{id}", s.handleDeleteProvider)
	mux.HandleFunc("POST /api/providers/test", s.handleTestProvider)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown endpoint")
	})

	mux.HandleFunc("/", s.handleStatic)

	return recoverer(logRequests(s.securityHeaders(sameOrigin(mux))))
}

// ---- SPA shell & static assets ----

func (s *Server) serveShell(w http.ResponseWriter) {
	if s.shell == nil {
		http.Error(w, "frontend not built: run `vp run build:web`, or use the Vite dev server on :5173 during development", http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	w.Write(s.shell)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" || p == "index.html" {
		s.serveShell(w)
		return
	}
	if strings.Contains(p, "..") {
		http.NotFound(w, r)
		return
	}
	if fi, err := fs.Stat(s.assets, p); err == nil && !fi.IsDir() {
		if strings.HasPrefix(p, "assets/") {
			// Vite emits content-hashed filenames.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
		http.ServeFileFS(w, r, s.assets, p)
		return
	}
	// Client-side routes have no extension; anything else is a real 404.
	if !strings.Contains(p[strings.LastIndex(p, "/")+1:], ".") {
		s.serveShell(w)
		return
	}
	http.NotFound(w, r)
}

// ---- security ----

var bootScriptRe = regexp.MustCompile(`(?s)<script id="ze-boot">(.*?)</script>`)

// buildCSP allows exactly the inline boot script found in index.html by hash.
func buildCSP(shell []byte) string {
	script := "'self'"
	if m := bootScriptRe.FindSubmatch(shell); m != nil {
		sum := sha256.Sum256(m[1])
		script += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src " + script,
		"style-src 'self'",
		"img-src 'self' data:",
		"font-src 'self'",
		"connect-src 'self'",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", s.csp)
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects cross-site state-changing requests (CSRF protection).
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
			if site != "same-origin" {
				writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
				return
			}
		} else if origin := r.Header.Get("Origin"); origin != "" && !strings.HasSuffix(origin, "://"+r.Host) {
			writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---- plumbing ----

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests logs method, path, status and duration. Query strings are
// never logged: they contain search terms.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/assets/") || strings.HasPrefix(r.URL.Path, "/fav/") || r.URL.Path == imgproxy.Path {
			return
		}
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds())
	})
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				slog.Error("panic", "path", r.URL.Path, "err", fmt.Sprint(v))
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "encoding failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(api.ErrorResponse{Error: msg, Code: code})
}

func decodeJSON(r *http.Request, dst any) error { return decodeJSONMax(r, dst, 64<<10) }

func decodeJSONMax(r *http.Request, dst any, maxBytes int64) error {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return errors.New("expected application/json")
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}
