package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	profileCookieHTTPS = "__Host-ze_profile"
	profileCookieHTTP  = "ze_profile"
	manageCookieName   = "ze_manage"
	profileHeaderName  = "X-Ze-Profile"
)

type principalCtxKey struct{}

type principal struct {
	userID    int64
	profileID string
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

func (s *Server) setManageCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     manageCookieName,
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
		Name:     manageCookieName,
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
	c, err := r.Cookie(manageCookieName)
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

// requireProfile enforces a valid profile session in key mode (and checks the
// stale-tab precondition header X-Ze-Profile). Never accepts a management cookie.
func (s *Server) requireProfile(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.keyMode() {
			ctx := context.WithValue(r.Context(), principalCtxKey{}, principal{userID: store.OwnerID})
			next(w, r.WithContext(ctx))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		sess, _, ok := s.readProfileSession(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in with your account key")
			return
		}
		if want := strings.TrimSpace(r.Header.Get(profileHeaderName)); want != "" && want != sess.ProfileID {
			writeError(w, http.StatusConflict, "profile_mismatch", "your session switched to another profile; reload to continue")
			return
		}
		ctx := context.WithValue(r.Context(), principalCtxKey{}, principal{userID: sess.UserID, profileID: sess.ProfileID})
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
	var in api.KeyLoginRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "enter your account key")
		return
	}
	key := strings.TrimSpace(in.Key)
	uid, pid, err := s.store.AuthenticateProfileKey(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_key", "invalid account key")
		return
	}
	// Revoke any prior profile cookie in this browser before issuing the new one.
	if _, oldTok, ok := s.readProfileSession(r); ok {
		_ = s.store.RevokeProfileSession(r.Context(), oldTok)
	}
	tok, exp, err := s.store.CreateProfileSession(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create session")
		return
	}
	s.setProfileCookie(w, tok, exp)
	writeJSON(w, http.StatusOK, api.AuthSession{
		AuthMode:      string(config.AuthKey),
		Authenticated: true,
		ProfileID:     pid,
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
	var in api.AccessRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid access request")
		return
	}
	key := strings.TrimSpace(in.Key)
	uid, pid, err := s.store.AuthenticateProfileKey(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_key", "invalid account key")
		return
	}
	if cur, oldTok, ok := s.readProfileSession(r); ok {
		if cur.UserID == uid {
			// Already signed in as this profile: warm session, no switch needed.
			writeJSON(w, http.StatusOK, api.AccessResponse{
				Status:    "authenticated",
				ProfileID: pid,
			})
			return
		}
		if !in.ConfirmSwitch {
			writeJSON(w, http.StatusOK, api.AccessResponse{
				Status:           "confirm_switch",
				CurrentProfileID: cur.ProfileID,
				TargetProfileID:  pid,
			})
			return
		}
		_ = s.store.RevokeProfileSession(r.Context(), oldTok)
	}
	tok, exp, err := s.store.CreateProfileSession(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create session")
		return
	}
	s.setProfileCookie(w, tok, exp)
	writeJSON(w, http.StatusOK, api.AccessResponse{
		Status:    "authenticated",
		ProfileID: pid,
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
	if cur, _, ok := s.readProfileSession(r); ok {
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
	if signedIn && !in.ConfirmSwitch {
		// Validate first so an invalid token returns 404 rather than asking to switch.
		if _, err := s.store.PreviewClaim(r.Context(), in.Kind, strings.TrimSpace(in.Token)); err != nil {
			writeError(w, http.StatusNotFound, "invalid_claim", "this link is invalid, expired or already used")
			return
		}
		writeError(w, http.StatusConflict, "confirm_switch_required", "confirm switching away from profile "+cur.ProfileID)
		return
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
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "logout is not enabled in none mode")
		return
	}
	if _, tok, ok := s.readProfileSession(r); ok {
		_ = s.store.RevokeProfileSession(r.Context(), tok)
	}
	s.clearProfileCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/auth/rotate-key — atomically replaces the signed-in profile's
// account key, revokes all sessions and pending claims, clears the cookie, and
// returns the new permanent key once.
func (s *Server) handleAuthRotateKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "key rotation is not enabled")
		return
	}
	p := s.principal(r)
	newKey, pid, err := s.store.RotateProfileKey(r.Context(), p.userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not replace account key")
		return
	}
	s.clearProfileCookie(w)
	writeJSON(w, http.StatusOK, api.IssuedKeyResponse{
		ProfileID:  pid,
		AccountKey: newKey,
	})
}

// DELETE /api/auth/profile — permanently deletes the signed-in profile and all
// of its encrypted settings, verifiers, claims and sessions.
func (s *Server) handleAuthDeleteProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.keyMode() {
		writeError(w, http.StatusNotFound, "not_found", "profile deletion is not enabled")
		return
	}
	p := s.principal(r)
	if err := s.store.DeleteProfile(r.Context(), p.userID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not delete profile")
		return
	}
	s.clearProfileCookie(w)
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
	var in api.KeyLoginRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "enter the management key")
		return
	}
	if err := s.store.AuthenticateManagementKey(r.Context(), strings.TrimSpace(in.Key)); err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_key", "invalid management key")
		return
	}
	if _, oldTok, ok := s.readManageSession(r); ok {
		_ = s.store.RevokeManagementSession(r.Context(), oldTok)
	}
	tok, exp, err := s.store.CreateManagementSession(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create management session")
		return
	}
	s.setManageCookie(w, tok, exp)
	writeJSON(w, http.StatusOK, api.ManagementSession{
		AuthMode:      string(config.AuthKey),
		Authenticated: true,
		ExpiresAt:     &exp,
	})
}

// POST /manage/api/logout — revokes only the current management session.
func (s *Server) handleManageLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, tok, ok := s.readManageSession(r); ok {
		_ = s.store.RevokeManagementSession(r.Context(), tok)
	}
	s.clearManageCookie(w)
	w.WriteHeader(http.StatusNoContent)
}
