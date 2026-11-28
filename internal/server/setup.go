package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/setup"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	setupCookieHTTPS   = "__Secure-ze_setup"
	setupCookieHTTP    = "ze_setup"
	setupProgressKey   = "setup"
	setupNotPendingMsg = "setup is already complete"
)

// SetupOptions turns on first-run setup mode (see internal/setup).
type SetupOptions struct {
	DataDir string
	// AuthFromEnv is set when ZE_AUTH chose the auth mode.
	AuthFromEnv bool
	// ChooseAuth records the auth mode while it is still undecided (no store
	// yet); Restart then restarts the server with it. Restart must not block.
	ChooseAuth func(context.Context, config.AuthMode) error
	Restart    func()
	Now        func() time.Time
}

type setupState struct {
	SetupOptions
	pending atomic.Bool
	mu      sync.Mutex // serializes auth choice, key issuance, progress and completion
	chosen  bool
}

type setupProgress struct {
	Step     api.SetupStep `json:"step"`
	KeySaved bool          `json:"keySaved"`
}

// EnableSetup puts a fully wired server into setup mode until completion.
func (s *Server) EnableSetup(o SetupOptions) {
	if o.Now == nil {
		o.Now = time.Now
	}
	st := &setupState{SetupOptions: o}
	st.pending.Store(true)
	s.setup = st
}

// NewSetupOnly builds the minimal server used while the auth mode is still
// undecided and no database exists: it serves only the setup page and the
// auth-mode choice.
func NewSetupOnly(cfg *config.Config, assets fs.FS, o SetupOptions) *Server {
	s := &Server{cfg: cfg, assets: assets, authLimiter: newAuthRateLimiter()}
	if shell, err := fs.ReadFile(assets, "index.html"); err == nil {
		s.shell = shell
	}
	s.csp = buildCSP(s.shell)
	s.EnableSetup(o)
	return s
}

func (s *Server) setupPending() bool { return s.setup != nil && s.setup.pending.Load() }

func (s *Server) registerSetupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /setup", s.handleSetupPage)
	mux.HandleFunc("POST /setup/api/session", s.handleSetupSession)
	mux.HandleFunc("GET /setup/api/state", s.requireSetup(s.handleSetupState))
	mux.HandleFunc("POST /setup/api/auth-mode", s.requireSetup(s.handleSetupAuthMode))
	if s.store != nil {
		mux.HandleFunc("POST /setup/api/profile", s.requireSetup(s.handleSetupProfile))
		mux.HandleFunc("PUT /setup/api/progress", s.requireSetup(s.handleSetupProgress))
		mux.HandleFunc("POST /setup/api/complete", s.requireSetup(s.handleSetupComplete))
		mux.HandleFunc("GET /setup/api/providers", s.requireSetup(s.handleListProviders))
		mux.HandleFunc("POST /setup/api/providers", s.requireSetup(s.handleCreateProvider))
		mux.HandleFunc("PUT /setup/api/providers/order", s.requireSetup(s.handleReorderProviders))
		mux.HandleFunc("PUT /setup/api/providers/{id}", s.requireSetup(s.handleUpdateProvider))
		mux.HandleFunc("DELETE /setup/api/providers/{id}", s.requireSetup(s.handleDeleteProvider))
		mux.HandleFunc("POST /setup/api/providers/test", s.requireSetup(s.handleTestProvider))
		mux.HandleFunc("GET /setup/api/tabs", s.requireSetup(s.handleGetTabs))
		mux.HandleFunc("PUT /setup/api/tabs", s.requireSetup(s.handlePutTabs))
		mux.HandleFunc("GET /setup/api/ai/config", s.requireSetup(s.handleGetAIConfig))
		mux.HandleFunc("PUT /setup/api/ai/config", s.requireSetup(s.handlePutAIConfig))
		mux.HandleFunc("POST /setup/api/ai/models", s.requireSetup(s.handleAIModels))
	}
	mux.HandleFunc("/setup/api/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.setupPending() {
			writeError(w, http.StatusNotFound, "setup_complete", setupNotPendingMsg)
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "unknown endpoint")
	})
}

// setupOnlyHandler serves the auth-mode step before any database exists.
func (s *Server) setupOnlyHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte("ok"))
	})
	s.registerSetupRoutes(mux)
	mux.HandleFunc("/", s.handleStatic)
	return recoverer(logRequests(s.securityHeaders(s.sameOriginMiddleware(s.setupGate(mux)))))
}

// setupGate keeps everything but health checks, static assets and setup itself
// closed while setup is pending: APIs answer 503, pages redirect to /setup.
func (s *Server) setupGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.setupPending() {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		switch {
		case p == "/healthz", p == "/setup", strings.HasPrefix(p, "/setup/"):
			next.ServeHTTP(w, r)
		case strings.HasPrefix(p, "/api/"), strings.HasPrefix(p, "/manage/api/"), strings.HasPrefix(p, "/fav/"),
			p == "/suggest", p == imgproxy.Path, p == "/opensearch.xml":
			writeError(w, http.StatusServiceUnavailable, "setup_in_progress", "ze-search is being set up: open the setup link printed in the server logs")
		case strings.Contains(p[strings.LastIndex(p, "/")+1:], "."):
			// Static files (hashed assets, icons, fonts).
			next.ServeHTTP(w, r)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
		default:
			writeError(w, http.StatusServiceUnavailable, "setup_in_progress", "ze-search is being set up: open the setup link printed in the server logs")
		}
	})
}

func (s *Server) setupCookieName() string {
	if s.isHTTPS() {
		return setupCookieHTTPS
	}
	return setupCookieHTTP
}

// setupOriginOK requires an Origin on setup mutations: the canonical origin
// in key mode. Otherwise the browser's own same-origin verdict is enough (a
// proxy may rewrite Host), as in sameOriginMiddleware, with the Host as the
// fallback for browsers without Fetch Metadata.
func (s *Server) setupOriginOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if s.keyMode() {
		return strings.EqualFold(origin, s.expectedOrigin())
	}
	if r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// setupPreamble applies the checks every setup endpoint shares. It reports
// false after writing an error.
func (s *Server) setupPreamble(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !s.setupPending() {
		writeError(w, http.StatusNotFound, "setup_complete", setupNotPendingMsg)
		return false
	}
	if !isAllowedFetchSite(r) {
		writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.setupOriginOK(r) {
		writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
		return false
	}
	return s.allowAuthAttempt(w, r)
}

// requireSetup admits only the browser holding the current setup session.
func (s *Server) requireSetup(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.setupPreamble(w, r) {
			return
		}
		c, err := r.Cookie(s.setupCookieName())
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, "setup_unauthenticated", "open the setup link printed in the server logs")
			return
		}
		switch err := setup.VerifySession(s.setup.DataDir, c.Value, s.setup.Now()); {
		case errors.Is(err, setup.ErrNotPending):
			writeError(w, http.StatusNotFound, "setup_complete", setupNotPendingMsg)
			return
		case errors.Is(err, setup.ErrExpiredToken), errors.Is(err, setup.ErrInvalidToken):
			writeError(w, http.StatusUnauthorized, "setup_unauthenticated", "this setup session ended; open the newest setup link in the server logs")
			return
		case err != nil:
			slog.Error("read setup file", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "could not read setup state")
			return
		}
		next(w, r)
	}
}

// GET /setup — the wizard while setup is pending, otherwise home.
func (s *Server) handleSetupPage(w http.ResponseWriter, r *http.Request) {
	if !s.setupPending() {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.serveShellNoStore(w)
}

// POST /setup/api/session — swaps the one-time link token for a session cookie.
func (s *Server) handleSetupSession(w http.ResponseWriter, r *http.Request) {
	if !s.setupPreamble(w, r) {
		return
	}
	var in api.SetupSessionRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	s.setup.mu.Lock()
	tok, exp, err := "", time.Time{}, setup.ErrNotPending
	if s.setup.pending.Load() {
		tok, exp, err = setup.OpenLink(s.setup.DataDir, strings.TrimSpace(in.Token), s.setup.Now())
	}
	s.setup.mu.Unlock()
	switch {
	case errors.Is(err, setup.ErrNotPending):
		writeError(w, http.StatusNotFound, "setup_complete", setupNotPendingMsg)
		return
	case errors.Is(err, setup.ErrExpiredToken):
		writeError(w, http.StatusUnauthorized, "setup_link_expired", "this setup link expired")
		return
	case errors.Is(err, setup.ErrInvalidToken):
		writeError(w, http.StatusUnauthorized, "setup_link_invalid", "this setup link was already used or replaced")
		return
	case err != nil:
		slog.Error("open setup link", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not start setup")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     s.setupCookieName(),
		Value:    tok,
		Path:     "/setup",
		HttpOnly: true,
		Secure:   s.isHTTPS(),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(exp.Sub(s.setup.Now()) / time.Second),
		Expires:  exp,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) loadSetupProgress(ctx context.Context) (setupProgress, error) {
	var p setupProgress
	if err := s.store.Setting(ctx, setupProgressKey, &p); err != nil && !errors.Is(err, store.ErrNotFound) {
		return p, err
	}
	if !s.validSetupStep(p.Step) {
		p.Step = api.SetupStepProviders
		if s.keyMode() {
			p.Step = api.SetupStepProfile
		}
	}
	return p, nil
}

func (s *Server) validSetupStep(step api.SetupStep) bool {
	switch step {
	case api.SetupStepProviders, api.SetupStepTabs, api.SetupStepAI, api.SetupStepDone:
		return true
	case api.SetupStepProfile:
		return s.keyMode()
	default:
		return false
	}
}

func (s *Server) setupState(ctx context.Context) (api.SetupState, error) {
	out := api.SetupState{AuthFromEnv: s.setup.AuthFromEnv, KeyModeIssues: []api.SetupEnvIssue{}}
	if st, err := setup.Current(s.setup.DataDir, s.setup.Now()); err == nil {
		out.SessionExpiresAt = st.SessionExpiresAt
	}
	if s.cfg != nil {
		out.SearxngURL = s.cfg.SearXNGURL
	}
	if s.store == nil {
		out.Step = api.SetupStepAuth
		for _, is := range config.KeyModeIssues() {
			out.KeyModeIssues = append(out.KeyModeIssues, api.SetupEnvIssue{Var: is.Var, Problem: is.Problem})
		}
		return out, nil
	}
	out.AuthMode = string(s.cfg.Auth)
	p, err := s.loadSetupProgress(ctx)
	if err != nil {
		return out, err
	}
	out.Step, out.KeySaved = p.Step, p.KeySaved
	if s.keyMode() {
		pid, err := s.store.OwnerProfileID(ctx)
		if err != nil {
			return out, err
		}
		unclaimed, err := s.store.HasUnclaimedOwner(ctx)
		if err != nil {
			return out, err
		}
		out.OwnerProfileID, out.ProfileClaimed = pid, !unclaimed
		out.KeySaved = p.KeySaved && !unclaimed
	}
	return out, nil
}

func (s *Server) writeSetupState(w http.ResponseWriter, r *http.Request) {
	st, err := s.setupState(r.Context())
	if err != nil {
		slog.Error("setup state", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not load setup state")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// GET /setup/api/state
func (s *Server) handleSetupState(w http.ResponseWriter, r *http.Request) {
	s.writeSetupState(w, r)
}

// POST /setup/api/auth-mode — records the auth mode while ZE_AUTH is unset,
// then restarts the server with it. The master secret is never generated here.
func (s *Server) handleSetupAuthMode(w http.ResponseWriter, r *http.Request) {
	if s.store != nil || s.setup.ChooseAuth == nil {
		writeError(w, http.StatusConflict, "auth_mode_set", "the auth mode is already set")
		return
	}
	var in api.SetupAuthModeRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	mode := config.AuthMode(in.Mode)
	if mode != config.AuthNone && mode != config.AuthKey {
		writeError(w, http.StatusBadRequest, "invalid_auth_mode", "choose none or key")
		return
	}
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if s.setup.chosen {
		writeError(w, http.StatusConflict, "restarting", "ze-search is restarting with the chosen mode")
		return
	}
	if mode == config.AuthKey {
		if issues := config.KeyModeIssues(); len(issues) > 0 {
			writeError(w, http.StatusConflict, "key_mode_requirements", "set "+issues[0].Var+" and restart ze-search first")
			return
		}
	}
	if err := s.setup.ChooseAuth(r.Context(), mode); err != nil {
		slog.Error("record auth mode", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not prepare the data directory; check the server logs")
		return
	}
	s.setup.chosen = true
	w.WriteHeader(http.StatusNoContent)
	if s.setup.Restart != nil {
		s.setup.Restart()
	}
}

// POST /setup/api/profile — issues the owner's account key through the
// existing recovery-claim path and signs this browser in.
func (s *Server) handleSetupProfile(w http.ResponseWriter, r *http.Request) {
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "profiles exist only in ZE_AUTH=key mode")
		return
	}
	var in api.SetupProfileRequest
	if err := decodeJSONMax(r, &in, 1<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	ctx := r.Context()
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if !s.setup.pending.Load() {
		writeError(w, http.StatusNotFound, "setup_complete", setupNotPendingMsg)
		return
	}
	unclaimed, err := s.store.HasUnclaimedOwner(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load the owner profile")
		return
	}
	if !unclaimed && !in.Replace {
		writeError(w, http.StatusConflict, "key_already_issued", "your account key was already issued; replace it to get a new one")
		return
	}
	pid, err := s.store.OwnerProfileID(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load the owner profile")
		return
	}
	token, _, err := s.store.RecoverProfile(ctx, pid)
	var res store.RedeemResult
	if err == nil {
		res, err = s.store.RedeemClaim(ctx, secrets.ClaimKindRecovery, token)
	}
	if err != nil {
		slog.Error("issue owner key", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not create the profile key")
		return
	}
	p, err := s.loadSetupProgress(ctx)
	if err == nil {
		p.KeySaved = false
		err = s.store.SetSetting(ctx, setupProgressKey, p)
	}
	if err != nil {
		slog.Warn("save setup progress", "err", err)
	}
	s.setProfileCookie(w, res.SessionToken, res.SessionExpiresAt)
	writeJSON(w, http.StatusOK, api.IssuedKeyResponse{ProfileID: res.ProfileID, AccountKey: res.AccountKey})
}

// keyStepDone reports whether key mode's owner key was issued and confirmed.
func (s *Server) keyStepDone(ctx context.Context, p setupProgress) (bool, error) {
	if !s.keyMode() {
		return true, nil
	}
	unclaimed, err := s.store.HasUnclaimedOwner(ctx)
	return err == nil && !unclaimed && p.KeySaved, err
}

// PUT /setup/api/progress
func (s *Server) handleSetupProgress(w http.ResponseWriter, r *http.Request) {
	var in api.SetupProgressInput
	if err := decodeJSONMax(r, &in, 1<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	if !s.validSetupStep(in.Step) {
		writeError(w, http.StatusBadRequest, "invalid_step", "unknown setup step")
		return
	}
	ctx := r.Context()
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if !s.setup.pending.Load() {
		writeError(w, http.StatusNotFound, "setup_complete", setupNotPendingMsg)
		return
	}
	p, err := s.loadSetupProgress(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load setup state")
		return
	}
	if in.KeySaved != nil {
		p.KeySaved = *in.KeySaved
	}
	done, err := s.keyStepDone(ctx, p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load the owner profile")
		return
	}
	if !done && in.Step != api.SetupStepProfile {
		writeError(w, http.StatusConflict, "profile_required", "create your profile and save its account key first")
		return
	}
	p.Step = in.Step
	if err := s.store.SetSetting(ctx, setupProgressKey, p); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save setup progress")
		return
	}
	s.writeSetupState(w, r)
}

// POST /setup/api/complete — ends setup for good.
func (s *Server) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if !s.setup.pending.Load() {
		writeError(w, http.StatusNotFound, "setup_complete", setupNotPendingMsg)
		return
	}
	p, err := s.loadSetupProgress(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load setup state")
		return
	}
	done, err := s.keyStepDone(ctx, p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load the owner profile")
		return
	}
	if !done {
		writeError(w, http.StatusConflict, "profile_required", "create your profile and save its account key first")
		return
	}
	// The database marker is the commit point: setup closes now, and a setup
	// file that can't be removed is cleaned up by the next start.
	if err := s.store.MarkSetupCompleted(ctx); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not finish setup")
		return
	}
	s.setup.pending.Store(false)
	if err := s.store.DeleteSetting(ctx, setupProgressKey); err != nil {
		slog.Warn("clear setup progress", "err", err)
	}
	if err := setup.Finish(s.setup.DataDir); err != nil {
		slog.Warn("remove setup file; it is removed on the next start", "err", err)
	}
	slog.Info("first-run setup completed")
	w.WriteHeader(http.StatusNoContent)
}
