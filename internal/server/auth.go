package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	profileCookieHTTPS = "__Host-ze_profile"
	profileCookieHTTP  = "ze_profile"
	manageCookieHTTPS  = "__Secure-ze_manage"
	manageCookieHTTP   = "ze_manage"
	profileHeaderName  = "X-Ze-Profile"
)

type authRateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*ipBucket
}

type ipBucket struct {
	tokens float64
	last   time.Time
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{buckets: make(map[string]*ipBucket)}
}

func (l *authRateLimiter) allow(ip string, now time.Time) bool {
	if l == nil {
		return true
	}
	const (
		burst      = 120.0
		refillRate = 5.0 // tokens per second per client IP
		maxBuckets = 1024
	)
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buckets[ip]
	if b == nil {
		if len(l.buckets) >= maxBuckets {
			for k, v := range l.buckets {
				if now.Sub(v.last) > 5*time.Minute {
					delete(l.buckets, k)
				}
			}
			// Hard cap: evict oldest bucket if still at capacity.
			if len(l.buckets) >= maxBuckets {
				var oldestKey string
				var oldestTime time.Time
				for k, v := range l.buckets {
					if oldestKey == "" || v.last.Before(oldestTime) {
						oldestKey, oldestTime = k, v.last
					}
				}
				if oldestKey != "" {
					delete(l.buckets, oldestKey)
				}
			}
		}
		b = &ipBucket{tokens: burst, last: now}
		l.buckets[ip] = b
	} else {
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens = min(burst, b.tokens+elapsed*refillRate)
			b.last = now
		}
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remoteAddr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return host
	}
	remoteAddr = remoteAddr.Unmap()
	isTrusted := func(a netip.Addr) bool {
		if s.cfg == nil {
			return false
		}
		u := a.Unmap()
		for _, pfx := range s.cfg.TrustedProxies {
			if pfx.Contains(u) || pfx.Contains(a) {
				return true
			}
		}
		return false
	}
	if !isTrusted(remoteAddr) {
		return remoteAddr.String()
	}
	// Join all X-Forwarded-For header occurrences so proxies that append a new
	// header field cannot be spoofed by an attacker-supplied earlier header.
	xff := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		cand := strings.TrimSpace(parts[i])
		if cand == "" {
			continue
		}
		addr, err := netip.ParseAddr(cand)
		if err != nil {
			break
		}
		addr = addr.Unmap()
		if !isTrusted(addr) {
			return addr.String()
		}
	}
	return remoteAddr.String()
}

func (s *Server) allowAuthAttempt(w http.ResponseWriter, r *http.Request) bool {
	if s.authLimiter != nil && !s.authLimiter.allow(s.clientIP(r), time.Now()) {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many authentication attempts; try again shortly")
		return false
	}
	return true
}

type principalCtxKey struct{}

type principal struct {
	userID       int64
	profileID    string
	sessionToken string
}

func (s *Server) keyMode() bool {
	return s.cfg != nil && s.cfg.Auth == config.AuthKey
}

func (s *Server) isHTTPS() bool {
	return s.cfg != nil && s.cfg.PublicURL != nil && s.cfg.PublicURL.Scheme == "https"
}

func (s *Server) profileCookieName() string {
	if s.isHTTPS() {
		return profileCookieHTTPS
	}
	return profileCookieHTTP
}

func (s *Server) expectedOrigin() string {
	if s.cfg == nil || s.cfg.PublicURL == nil {
		return ""
	}
	return s.cfg.PublicURL.Scheme + "://" + s.cfg.PublicURL.Host
}

func (s *Server) setProfileCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.profileCookieName(),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(store.ProfileSessionTTL / time.Second),
		Expires:  expires,
	})
}

func (s *Server) clearProfileCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.profileCookieName(),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
	})
}

func (s *Server) manageCookieName() string {
	if s.isHTTPS() {
		return manageCookieHTTPS
	}
	return manageCookieHTTP
}

func (s *Server) setManageCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.manageCookieName(),
		Value:    token,
		Path:     "/manage",
		HttpOnly: true,
		Secure:   s.isHTTPS(),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(store.ManagementSessionTTL / time.Second),
		Expires:  expires,
	})
}

func (s *Server) clearManageCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.manageCookieName(),
		Value:    "",
		Path:     "/manage",
		HttpOnly: true,
		Secure:   s.isHTTPS(),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
	})
}

func (s *Server) readProfileSession(r *http.Request) (store.ProfileSession, string, bool) {
	c, err := r.Cookie(s.profileCookieName())
	if err != nil || c.Value == "" {
		return store.ProfileSession{}, "", false
	}
	sess, err := s.store.ValidateProfileSession(r.Context(), c.Value)
	if err != nil {
		return store.ProfileSession{}, c.Value, false
	}
	return sess, c.Value, true
}

func (s *Server) readManageSession(r *http.Request) (store.ManagementSession, string, bool) {
	c, err := r.Cookie(s.manageCookieName())
	if err != nil || c.Value == "" {
		return store.ManagementSession{}, "", false
	}
	sess, err := s.store.ValidateManagementSession(r.Context(), c.Value)
	if err != nil {
		return store.ManagementSession{}, c.Value, false
	}
	return sess, c.Value, true
}

func (s *Server) optionalProfile(r *http.Request) (principal, bool) {
	if !s.keyMode() {
		return principal{userID: store.OwnerID}, true
	}
	sess, _, ok := s.readProfileSession(r)
	if !ok {
		return principal{}, false
	}
	if want := strings.TrimSpace(r.Header.Get(profileHeaderName)); want != "" && want != sess.ProfileID {
		return principal{}, false
	}
	return principal{userID: sess.UserID, profileID: sess.ProfileID}, true
}

func isAllowedFetchSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}

// requireProfile enforces a valid profile session in key mode, blocks
// cross-site top-level GET navigations from triggering outbound work, and
// enforces the X-Ze-Profile stale-tab precondition (required on all mutations).
// Never accepts a management cookie.
func (s *Server) requireProfile(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.keyMode() {
			ctx := context.WithValue(r.Context(), principalCtxKey{}, principal{userID: store.OwnerID})
			next(w, r.WithContext(ctx))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !isAllowedFetchSite(r) {
			writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
			return
		}
		sess, tok, ok := s.readProfileSession(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in with your account key")
			return
		}
		want := strings.TrimSpace(r.Header.Get(profileHeaderName))
		isRead := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		if (!isRead && want != sess.ProfileID) || (isRead && want != "" && want != sess.ProfileID) {
			writeError(w, http.StatusConflict, "profile_mismatch", "your session switched to another profile; reload to continue")
			return
		}
		ctx := context.WithValue(r.Context(), principalCtxKey{}, principal{
			userID:       sess.UserID,
			profileID:    sess.ProfileID,
			sessionToken: tok,
		})
		next(w, r.WithContext(ctx))
	}
}

// requireManagement enforces a valid installation management session in key mode.
// Never accepts a profile cookie.
func (s *Server) requireManagement(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.keyMode() {
			writeError(w, http.StatusNotFound, "not_found", "management API is only enabled in ZE_AUTH=key mode")
			return
		}
		if _, _, ok := s.readManageSession(r); !ok {
			writeError(w, http.StatusUnauthorized, "management_unauthenticated", "sign in with the installation management key")
			return
		}
		next(w, r)
	}
}

func (s *Server) principal(r *http.Request) principal {
	if p, ok := r.Context().Value(principalCtxKey{}).(principal); ok {
		return p
	}
	if !s.keyMode() {
		return principal{userID: store.OwnerID}
	}
	return principal{}
}

// ---- profile auth endpoints ----

// GET /api/auth/session
func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeJSON(w, http.StatusOK, api.AuthSession{
			AuthMode:      string(config.AuthNone),
			Authenticated: true,
		})
		return
	}
	sess, _, ok := s.readProfileSession(r)
	if !ok {
		writeJSON(w, http.StatusOK, api.AuthSession{
			AuthMode:      string(config.AuthKey),
			Authenticated: false,
		})
		return
	}
	exp := sess.ExpiresAt
	writeJSON(w, http.StatusOK, api.AuthSession{
		AuthMode:      string(config.AuthKey),
		Authenticated: true,
		ProfileID:     sess.ProfileID,
		ExpiresAt:     &exp,
	})
}

// POST /api/auth/login — signs in with a permanent profile account key.
func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "key login is not enabled")
		return
	}
	if !s.allowAuthAttempt(w, r) {
		return
	}
	var in api.KeyLoginRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "enter your account key")
		return
	}
	res, err := s.store.LoginProfileWithKey(r.Context(), strings.TrimSpace(in.Key))
	if errors.Is(err, store.ErrInvalidCredential) {
		writeError(w, http.StatusUnauthorized, "invalid_key", "invalid account key")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create session")
		return
	}
	// Best-effort revoke any prior profile cookie in this browser.
	if c, err := r.Cookie(s.profileCookieName()); err == nil && c.Value != "" {
		_ = s.store.RevokeProfileSession(r.Context(), c.Value)
	}
	s.setProfileCookie(w, res.Token, res.ExpiresAt)
	exp := res.ExpiresAt
	writeJSON(w, http.StatusOK, api.AuthSession{
		AuthMode:      string(config.AuthKey),
		Authenticated: true,
		ProfileID:     res.ProfileID,
		ExpiresAt:     &exp,
	})
}

// POST /api/auth/access — exchanges a profile key read from /access#k=...
// Requires explicit confirmation before switching an already signed-in browser
// to a different profile.
func (s *Server) handleAuthAccess(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "key access is not enabled")
		return
	}
	if !s.allowAuthAttempt(w, r) {
		return
	}
	var in api.AccessRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid access request")
		return
	}
	var curTok string
	if c, err := r.Cookie(s.profileCookieName()); err == nil {
		curTok = c.Value
	}
	res, err := s.store.AccessExchangeWithKey(r.Context(), strings.TrimSpace(in.Key), curTok, in.ConfirmSwitch, strings.TrimSpace(in.ExpectedCurrentProfileID))
	if errors.Is(err, store.ErrInvalidCredential) {
		writeError(w, http.StatusUnauthorized, "invalid_key", "invalid account key")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not complete access exchange")
		return
	}
	if res.NeedsConfirmSwitch {
		writeJSON(w, http.StatusOK, api.AccessResponse{
			Status:           "confirm_switch",
			CurrentProfileID: res.CurrentProfileID,
			TargetProfileID:  res.TargetProfileID,
		})
		return
	}
	if res.NewSessionToken != "" {
		s.setProfileCookie(w, res.NewSessionToken, res.SessionExpiresAt)
	}
	writeJSON(w, http.StatusOK, api.AccessResponse{
		Status:    "authenticated",
		ProfileID: res.ProfileID,
	})
}

// POST /api/auth/claim/preview — validates a one-time claim/invite/recovery token
// without consuming it.
func (s *Server) handleClaimPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "claims are not enabled")
		return
	}
	if !s.allowAuthAttempt(w, r) {
		return
	}
	var in api.ClaimPreviewRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	if !validClaimKind(in.Kind) {
		writeError(w, http.StatusBadRequest, "invalid_claim", "unknown claim type")
		return
	}
	prev, err := s.store.PreviewClaim(r.Context(), in.Kind, strings.TrimSpace(in.Token))
	if err != nil {
		writeError(w, http.StatusNotFound, "invalid_claim", "this link is invalid, expired or already used")
		return
	}
	resp := api.ClaimPreviewResponse{
		Kind:      prev.Kind,
		ProfileID: prev.ProfileID,
		ExpiresAt: prev.ExpiresAt,
	}
	if cur, _, ok := s.readProfileSession(r); ok && cur.ProfileID != prev.ProfileID {
		resp.CurrentProfileID = cur.ProfileID
	}
	writeJSON(w, http.StatusOK, resp)
}

// POST /api/auth/claim/redeem — atomically consumes a claim/invite/recovery
// token, issues the permanent account key once, and signs the browser in.
func (s *Server) handleClaimRedeem(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "claims are not enabled")
		return
	}
	if !s.allowAuthAttempt(w, r) {
		return
	}
	var in api.ClaimRedeemRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	if !validClaimKind(in.Kind) {
		writeError(w, http.StatusBadRequest, "invalid_claim", "unknown claim type")
		return
	}
	cur, oldTok, signedIn := s.readProfileSession(r)
	expectedCur := strings.TrimSpace(in.ExpectedCurrentProfileID)
	confirmed := in.ConfirmSwitch && expectedCur != "" && expectedCur == cur.ProfileID
	if signedIn && !confirmed {
		// Validate first so an invalid token returns 404 rather than asking to switch.
		prev, err := s.store.PreviewClaim(r.Context(), in.Kind, strings.TrimSpace(in.Token))
		if err != nil {
			writeError(w, http.StatusNotFound, "invalid_claim", "this link is invalid, expired or already used")
			return
		}
		// Only require switch confirmation when switching to a different profile.
		if prev.ProfileID == "" || prev.ProfileID != cur.ProfileID {
			writeError(w, http.StatusConflict, "confirm_switch_required", "confirm switching away from profile "+cur.ProfileID)
			return
		}
	}
	res, err := s.store.RedeemClaim(r.Context(), in.Kind, strings.TrimSpace(in.Token))
	if errors.Is(err, store.ErrClaimInvalid) {
		writeError(w, http.StatusNotFound, "invalid_claim", "this link is invalid, expired or already used")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not complete claim")
		return
	}
	if signedIn && oldTok != "" {
		_ = s.store.RevokeProfileSession(r.Context(), oldTok)
	}
	s.setProfileCookie(w, res.SessionToken, res.SessionExpiresAt)
	writeJSON(w, http.StatusOK, api.IssuedKeyResponse{
		ProfileID:  res.ProfileID,
		AccountKey: res.AccountKey,
	})
}

func validClaimKind(kind string) bool {
	return kind == secrets.ClaimKindOwner || kind == secrets.ClaimKindInvite || kind == secrets.ClaimKindRecovery
}

// POST /api/auth/logout — revokes only the current profile session.
// Rejects requests with no profile cookie (401) or a mismatched X-Ze-Profile
// header (409). For active sessions, revocation happens server-side without
// emitting Set-Cookie Max-Age=-1 so a delayed response can never erase a
// different profile's cookie set by another tab; expired/dead cookies are still
// cleared with Set-Cookie Max-Age=-1.
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "logout is not enabled in none mode")
		return
	}
	c, err := r.Cookie(s.profileCookieName())
	if err != nil || c.Value == "" {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in with your account key")
		return
	}
	activeSession := false
	if sess, err := s.store.ValidateProfileSession(r.Context(), c.Value); err == nil {
		activeSession = true
		if want := strings.TrimSpace(r.Header.Get(profileHeaderName)); want != sess.ProfileID {
			writeError(w, http.StatusConflict, "profile_mismatch", "your session switched to another profile; reload to continue")
			return
		}
	}
	if err := s.store.RevokeProfileSession(r.Context(), c.Value); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not revoke session")
		return
	}
	if !activeSession {
		s.clearProfileCookie(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/auth/rotate-key — atomically re-validates the initiating session,
// replaces the signed-in profile's account key, revokes all sessions and
// pending claims in SQLite, and returns the new permanent key once. Intentionally
// omits Set-Cookie deletion so a delayed response can never erase a different
// profile's cookie if another tab signed in concurrently.
func (s *Server) handleAuthRotateKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "key rotation is not enabled")
		return
	}
	p := s.principal(r)
	newKey, pid, err := s.store.RotateProfileKeyForSession(r.Context(), p.sessionToken)
	if errors.Is(err, store.ErrInvalidCredential) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "session was revoked; sign in again")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not replace account key")
		return
	}
	writeJSON(w, http.StatusOK, api.IssuedKeyResponse{
		ProfileID:  pid,
		AccountKey: newKey,
	})
}

// DELETE /api/auth/profile — atomically re-validates the initiating session and
// permanently deletes the signed-in profile and all of its encrypted settings,
// verifiers, claims and sessions. Intentionally omits Set-Cookie deletion so a
// delayed response can never erase a different profile's cookie set in another tab.
func (s *Server) handleAuthDeleteProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "profile deletion is not enabled")
		return
	}
	p := s.principal(r)
	err := s.store.DeleteProfileForSession(r.Context(), p.sessionToken)
	if errors.Is(err, store.ErrInvalidCredential) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "session was revoked; sign in again")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not delete profile")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- installation management auth endpoints (/manage/api/*) ----

// GET /manage/api/session
func (s *Server) handleManageSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeJSON(w, http.StatusOK, api.ManagementSession{
			AuthMode:      string(config.AuthNone),
			Authenticated: false,
		})
		return
	}
	sess, _, ok := s.readManageSession(r)
	if !ok {
		writeJSON(w, http.StatusOK, api.ManagementSession{
			AuthMode:      string(config.AuthKey),
			Authenticated: false,
		})
		return
	}
	exp := sess.ExpiresAt
	writeJSON(w, http.StatusOK, api.ManagementSession{
		AuthMode:      string(config.AuthKey),
		Authenticated: true,
		ExpiresAt:     &exp,
	})
}

// POST /manage/api/login — signs in to installation management with the
// installation management key. Never creates, switches or elevates a profile.
func (s *Server) handleManageLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "management login is only enabled in ZE_AUTH=key mode")
		return
	}
	if !s.allowAuthAttempt(w, r) {
		return
	}
	var in api.KeyLoginRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "enter the management key")
		return
	}
	tok, exp, err := s.store.LoginManagementWithKey(r.Context(), strings.TrimSpace(in.Key))
	if errors.Is(err, store.ErrInvalidCredential) {
		writeError(w, http.StatusUnauthorized, "invalid_key", "invalid management key")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create management session")
		return
	}
	if c, err := r.Cookie(s.manageCookieName()); err == nil && c.Value != "" {
		_ = s.store.RevokeManagementSession(r.Context(), c.Value)
	}
	s.setManageCookie(w, tok, exp)
	writeJSON(w, http.StatusOK, api.ManagementSession{
		AuthMode:      string(config.AuthKey),
		Authenticated: true,
		ExpiresAt:     &exp,
	})
}

// POST /manage/api/logout — revokes only the current management session and
// clears the management cookie (including already-expired cookies).
func (s *Server) handleManageLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "management logout is only enabled in ZE_AUTH=key mode")
		return
	}
	c, err := r.Cookie(s.manageCookieName())
	if err != nil || c.Value == "" {
		writeError(w, http.StatusUnauthorized, "management_unauthenticated", "sign in with the installation management key")
		return
	}
	if err := s.store.RevokeManagementSession(r.Context(), c.Value); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not revoke management session")
		return
	}
	s.clearManageCookie(w)
	w.WriteHeader(http.StatusNoContent)
}
