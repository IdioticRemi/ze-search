// Package server wires HTTP routes, security headers, and the SPA shell.
package server

import (
	"bytes"
	"context"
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
	"sync"
	"sync/atomic"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/bangs"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/japanese"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
	"github.com/IdioticRemi/ze-search/internal/tiles"
	"github.com/IdioticRemi/ze-search/internal/translate"
	"github.com/IdioticRemi/ze-search/internal/weather"
)

type Server struct {
	cfg         *config.Config
	store       *store.Store
	box         *secrets.Box
	search      *search.Service
	favicon     *favicon.Service
	assets      fs.FS
	bangs       *bangs.Index
	ai          *ai.Service
	images      *imgproxy.Service
	tiles       *tiles.Service
	rates       *rates.Service
	weather     *weather.Service
	pages       *pages.Reader
	peek        *pages.Peeker
	paywalls    *paywall.Service
	authLimiter *authRateLimiter
	shell       []byte // index.html, nil when the frontend is not built
	csp         string
	setup       *setupState                    // nil unless started in first-run setup mode
	tabsOff     atomic.Pointer[[]api.Vertical] // installation-wide disabled tabs
	tabsMu      sync.Mutex
	alerts      alertsRuntime
	japanese    *japanese.Service  // nil in tests that don't need it
	translate   *translate.Service // likewise
}

func New(cfg *config.Config, st *store.Store, box *secrets.Box, sr *search.Service, fav *favicon.Service, aiSvc *ai.Service, images *imgproxy.Service, rs *rates.Service, pg *pages.Reader, pw *paywall.Service, assets fs.FS) (*Server, error) {
	bx, err := bangs.Builtin()
	if err != nil {
		return nil, fmt.Errorf("load bangs: %w", err)
	}
	s := &Server{cfg: cfg, store: st, box: box, search: sr, favicon: fav, assets: assets, bangs: bx, ai: aiSvc, images: images, tiles: tiles.NewService(), weather: weather.NewService(), rates: rs, pages: pg, peek: pages.NewDefaultPeeker(), paywalls: pw, authLimiter: newAuthRateLimiter()}
	shell, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		slog.Warn("frontend not built: index.html missing; run `vp run build:web` or use `vp run dev`")
	} else {
		s.shell = shell
	}
	s.csp = buildCSP(shell)
	off, err := st.DisabledVerticals(context.Background())
	if err != nil {
		return nil, fmt.Errorf("load tab settings: %w", err)
	}
	s.tabsOff.Store(&off)
	return s, nil
}

type routeMux interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

func (s *Server) Handler() http.Handler {
	if s.store == nil {
		return s.setupOnlyHandler()
	}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	return recoverer(logRequests(s.securityHeaders(s.sameOriginMiddleware(s.setupGate(mux)))))
}

func (s *Server) registerRoutes(mux routeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /search", s.handleSearchPage)
	mux.HandleFunc("GET /suggest", s.handleSuggest)
	mux.HandleFunc("GET /opensearch.xml", s.handleOpenSearch)
	mux.HandleFunc("GET /fav/{host}", s.requireProfile(s.handleFavicon))
	mux.HandleFunc("GET "+imgproxy.Path, s.requireProfile(s.handleImage))

	// Bootstrap / onboarding / management SPA shells: served directly with 200
	// and no-store (never redirected, so fragments on /access are never carried
	// across redirects).
	for _, p := range []string{"/access", "/invite", "/claim", "/recover", "/manage"} {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, _ *http.Request) {
			s.serveShellNoStore(w)
		})
	}

	// Profile auth & claim endpoints.
	mux.HandleFunc("GET /api/auth/session", s.handleAuthSession)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/access", s.handleAuthAccess)
	mux.HandleFunc("POST /api/auth/claim/preview", s.handleClaimPreview)
	mux.HandleFunc("POST /api/auth/claim/redeem", s.handleClaimRedeem)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("POST /api/auth/rotate-key", s.requireProfile(s.handleAuthRotateKey))
	mux.HandleFunc("DELETE /api/auth/profile", s.requireProfile(s.handleAuthDeleteProfile))

	// Profile-scoped search & personal settings API.
	mux.HandleFunc("GET /api/search", s.requireProfile(s.handleSearchAPI))
	mux.HandleFunc("GET /api/compare/sources", s.requireProfile(s.handleCompareSources))
	mux.HandleFunc("POST /api/compare", s.requireProfile(s.handleCompare))
	mux.HandleFunc("POST /api/paywall-checks", s.requireProfile(s.handlePaywallChecks))
	mux.HandleFunc("POST /api/peek", s.requireProfile(s.handlePeek))
	mux.HandleFunc("GET /api/verticals", s.requireProfile(s.handleVerticals))
	mux.HandleFunc("GET /api/rates", s.requireProfile(s.handleRates))
	mux.HandleFunc("GET /api/weather", s.requireProfile(s.handleWeather))
	mux.HandleFunc("POST /api/define", s.requireProfile(s.handleDefine))
	mux.HandleFunc("GET /api/tiles/{z}/{x}/{y}", s.requireProfile(s.handleTile))
	mux.HandleFunc("GET /api/prefs", s.requireProfile(s.handleGetPrefs))
	mux.HandleFunc("PUT /api/prefs", s.requireProfile(s.handlePutPrefs))
	mux.HandleFunc("GET /api/domain-rules", s.requireProfile(s.handleListDomainRules))
	mux.HandleFunc("POST /api/domain-rules", s.requireProfile(s.handleCreateDomainRule))
	mux.HandleFunc("DELETE /api/domain-rules/{id}", s.requireProfile(s.handleDeleteDomainRule))
	mux.HandleFunc("GET /api/lenses", s.requireProfile(s.handleListLenses))
	mux.HandleFunc("POST /api/lenses", s.requireProfile(s.handleSaveLens))
	mux.HandleFunc("PUT /api/lenses/{id}", s.requireProfile(s.handleSaveLens))
	mux.HandleFunc("DELETE /api/lenses/{id}", s.requireProfile(s.handleDeleteLens))
	mux.HandleFunc("GET /api/saved", s.requireProfile(s.handleListSaved))
	mux.HandleFunc("POST /api/saved", s.requireProfile(s.handleCreateSaved))
	mux.HandleFunc("POST /api/saved/lookup", s.requireProfile(s.handleLookupSaved))
	mux.HandleFunc("PATCH /api/saved/{id}", s.requireProfile(s.handleUpdateSaved))
	mux.HandleFunc("DELETE /api/saved/{id}", s.requireProfile(s.handleDeleteSaved))
	mux.HandleFunc("POST /api/saved/collections", s.requireProfile(s.handleCreateSavedCollection))
	mux.HandleFunc("PUT /api/saved/collections/{id}", s.requireProfile(s.handleRenameSavedCollection))
	mux.HandleFunc("DELETE /api/saved/collections/{id}", s.requireProfile(s.handleDeleteSavedCollection))
	mux.HandleFunc("GET /api/domain-tags", s.requireProfile(s.handleListDomainTags))
	mux.HandleFunc("PUT /api/domain-tags", s.requireProfile(s.handlePutDomainTags))
	mux.HandleFunc("GET /api/tag-lists", s.requireProfile(s.handleListTagLists))
	mux.HandleFunc("GET /api/ai/status", s.requireProfile(s.handleGetAIStatus))
	mux.HandleFunc("GET /api/ai/answer", s.requireProfile(s.handleAIAnswer))
	mux.HandleFunc("POST /api/ai/followup", s.requireProfile(s.handleAIFollowUp))
	mux.HandleFunc("POST /api/ai/translation", s.requireProfile(s.handleAITranslation))
	mux.HandleFunc("GET /api/bangs", s.requireProfile(s.handleSearchBangs))
	mux.HandleFunc("GET /api/bangs/lookup", s.requireProfile(s.handleLookupBang))
	mux.HandleFunc("GET /api/bangs/custom", s.requireProfile(s.handleListCustomBangs))
	mux.HandleFunc("PUT /api/bangs/custom", s.requireProfile(s.handlePutCustomBang))
	mux.HandleFunc("DELETE /api/bangs/custom/{trigger}", s.requireProfile(s.handleDeleteCustomBang))
	s.registerAlertRoutes(mux)
	s.registerJapaneseRoutes(mux)
	s.registerTranslateRoutes(mux)

	// Installation management API (scoped under /manage so the management
	// cookie with Path=/manage is only ever sent here).
	mux.HandleFunc("GET /manage/api/session", s.handleManageSession)
	mux.HandleFunc("POST /manage/api/login", s.handleManageLogin)
	mux.HandleFunc("POST /manage/api/logout", s.handleManageLogout)
	mux.HandleFunc("GET /manage/api/providers", s.requireManagement(s.handleListProviders))
	mux.HandleFunc("POST /manage/api/providers", s.requireManagement(s.handleCreateProvider))
	mux.HandleFunc("PUT /manage/api/providers/order", s.requireManagement(s.handleReorderProviders))
	mux.HandleFunc("PUT /manage/api/providers/{id}", s.requireManagement(s.handleUpdateProvider))
	mux.HandleFunc("DELETE /manage/api/providers/{id}", s.requireManagement(s.handleDeleteProvider))
	mux.HandleFunc("POST /manage/api/providers/test", s.requireManagement(s.handleTestProvider))
	mux.HandleFunc("GET /manage/api/ai/config", s.requireManagement(s.handleGetAIConfig))
	mux.HandleFunc("PUT /manage/api/ai/config", s.requireManagement(s.handlePutAIConfig))
	mux.HandleFunc("POST /manage/api/ai/models", s.requireManagement(s.handleAIModels))
	mux.HandleFunc("GET /manage/api/tabs", s.requireManagement(s.handleGetTabs))
	mux.HandleFunc("PUT /manage/api/tabs", s.requireManagement(s.handlePutTabs))
	mux.HandleFunc("/manage/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown endpoint")
	})

	// Legacy single-owner installation config endpoints remain active only in
	// unconverted ZE_AUTH=none mode. In key mode they return 404.
	if !s.keyMode() {
		mux.HandleFunc("GET /api/ai/config", s.handleGetAIConfig)
		mux.HandleFunc("PUT /api/ai/config", s.handlePutAIConfig)
		mux.HandleFunc("POST /api/ai/models", s.handleAIModels)
		mux.HandleFunc("GET /api/providers", s.handleListProviders)
		mux.HandleFunc("POST /api/providers", s.handleCreateProvider)
		mux.HandleFunc("PUT /api/providers/order", s.handleReorderProviders)
		mux.HandleFunc("PUT /api/providers/{id}", s.handleUpdateProvider)
		mux.HandleFunc("DELETE /api/providers/{id}", s.handleDeleteProvider)
		mux.HandleFunc("POST /api/providers/test", s.handleTestProvider)
		mux.HandleFunc("GET /api/tabs", s.handleGetTabs)
		mux.HandleFunc("PUT /api/tabs", s.handlePutTabs)
	}

	s.registerSetupRoutes(mux)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown endpoint")
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && isSearchPath(r.URL.Path) {
			s.handleSearchPage(w, r)
			return
		}
		s.handleStatic(w, r)
	})
}

// isSearchPath reports whether the app shows its search page for path. Its
// router ignores letter case and trailing slashes, but the mux doesn't, so
// "/search/" and "/Search" need handleSearchPage's checks too.
func isSearchPath(path string) bool {
	return strings.EqualFold(strings.TrimRight(path, "/"), "/search")
}

// ---- SPA shell & static assets ----

func (s *Server) serveShell(w http.ResponseWriter) {
	if s.shell == nil {
		http.Error(w, "frontend not built: run `vp run build:web`, or use `vp run dev` during development", http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	if s.keyMode() {
		h.Set("Cache-Control", "no-store")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	w.Write(s.shell)
}

func (s *Server) serveShellNoStore(w http.ResponseWriter) {
	if s.shell == nil {
		http.Error(w, "frontend not built: run `vp run build:web`, or use `vp run dev` during development", http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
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

// sameOriginMiddleware rejects cross-site state-changing requests (CSRF protection).
// In ZE_AUTH=key mode it requires an exact match against the configured canonical
// public origin (and rejects missing Origin or non-same-origin Sec-Fetch-Site).
func (s *Server) sameOriginMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
			writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
			return
		}
		if s.keyMode() {
			want := s.expectedOrigin()
			origin := r.Header.Get("Origin")
			if want == "" || origin == "" || !strings.EqualFold(origin, want) {
				writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site == "" {
			if origin := r.Header.Get("Origin"); origin != "" && !strings.HasSuffix(origin, "://"+r.Host) {
				writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
				return
			}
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

func safeLogPath(path string) string {
	if strings.HasPrefix(path, "/api/bangs/custom/") {
		return "/api/bangs/custom/{trigger}"
	}
	if strings.HasPrefix(path, "/api/tiles/") {
		return "/api/tiles/{z}/{x}/{y}"
	}
	return path
}

// logRequests logs method, redacted path, status and duration. Query strings
// and personal path parameters (such as custom bang triggers) are never logged.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/assets/") || strings.HasPrefix(r.URL.Path, "/fav/") || r.URL.Path == imgproxy.Path || strings.HasPrefix(r.URL.Path, "/api/tiles/") {
			return
		}
		slog.Info("http", "method", r.Method, "path", safeLogPath(r.URL.Path), "status", sw.status, "ms", time.Since(start).Milliseconds())
	})
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				slog.Error("panic", "path", safeLogPath(r.URL.Path), "err", fmt.Sprint(v))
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
