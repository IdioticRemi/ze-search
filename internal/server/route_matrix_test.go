package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
	"github.com/IdioticRemi/ze-search/internal/tiles"
)

type routeClass int

const (
	routePublic routeClass = iota
	routeAuthEntry
	routeProfile
	routeProfileKeyOnly
	routeManage
	routeLegacyInstall
	routeSetupClosed
	routeCatchAll
)

type routeSpec struct {
	pattern        string
	path           string // concrete request target; defaults to pattern path
	class          routeClass
	mutatesSession bool // allocate a throwaway session before calling with valid creds
}

type patternRecorder struct {
	patterns []string
}

func (r *patternRecorder) HandleFunc(pattern string, _ func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
}

func newNoneModeMatrixServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pub, _ := url.Parse("https://search.example")
	cfg := &config.Config{PublicURL: pub, Auth: config.AuthNone}
	assets := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><script id="ze-boot">1</script>`)}}
	aiSvc, err := ai.NewService(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	imgs := imgproxy.New(bytes.Repeat([]byte{7}, 32), fakeImages{}, fakeImages{})
	pw := paywall.New(&countingPaywallGetter{}, time.Now)
	rs := rates.New(st, keyModeFakeRates{}, time.Now)
	sr := search.NewService([]provider.Instance{{ID: 1, Name: "Fake", Type: "fake", Provider: &fakeProvider{}}})
	srv, err := New(cfg, st, nil, sr, favicon.NewService(st), aiSvc, imgs, rs, pages.New(fakePages{}), pw, assets)
	if err != nil {
		t.Fatal(err)
	}
	return srv, srv.Handler()
}

func responseErrorCode(rec *httptest.ResponseRecorder) string {
	var out struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		return ""
	}
	return out.Code
}

func isUnknownEndpoint(rec *httptest.ResponseRecorder) bool {
	if rec.Code != http.StatusNotFound {
		return false
	}
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		return false
	}
	return out.Error == "unknown endpoint"
}

func isAdmitted(rec *httptest.ResponseRecorder) bool {
	return rec.Code != http.StatusUnauthorized &&
		rec.Code != http.StatusForbidden &&
		responseErrorCode(rec) != "profile_mismatch" &&
		!isUnknownEndpoint(rec) &&
		rec.Code != http.StatusInternalServerError
}

func splitPattern(pattern string) (method, path string) {
	if m, p, ok := strings.Cut(pattern, " "); ok {
		return m, p
	}
	return http.MethodGet, pattern
}

// TestRouteAccessMatrixExhaustive walks every route registered by
// Server.registerRoutes in both ZE_AUTH=none and ZE_AUTH=key modes and verifies
// its access policy for anonymous, profile-only, and management-only callers.
// Adding a route in server.go or setup.go without classifying it here fails CI.
func TestRouteAccessMatrixExhaustive(t *testing.T) {
	keyEnv := newKeyModeEnv(t, "https://search.example")
	noneSrv, noneHandler := newNoneModeMatrixServer(t)
	keyEnv.srv.tiles = tiles.New(fakeTileGetter{}, time.Now)
	noneSrv.tiles = tiles.New(fakeTileGetter{}, time.Now)

	signedImg := keyEnv.srv.images.URL(imgproxy.Thumb, "https://img.example.com/t.png")

	specs := []routeSpec{
		// Public endpoints and SPA shells.
		{pattern: "GET /healthz", class: routePublic},
		{pattern: "GET /search", path: "/search?q=cats", class: routePublic},
		{pattern: "GET /suggest", path: "/suggest?q=hello", class: routePublic},
		{pattern: "GET /opensearch.xml", class: routePublic},
		{pattern: "GET /access", class: routePublic},
		{pattern: "GET /invite", class: routePublic},
		{pattern: "GET /claim", class: routePublic},
		{pattern: "GET /recover", class: routePublic},
		{pattern: "GET /manage", class: routePublic},
		{pattern: "GET /setup", class: routePublic},
		{pattern: "GET /api/auth/session", class: routePublic},
		{pattern: "GET /manage/api/session", class: routePublic},

		// Public auth/claim entrypoints (404 in none mode, same-origin gated in key mode).
		{pattern: "POST /api/auth/login", class: routeAuthEntry},
		{pattern: "POST /api/auth/access", class: routeAuthEntry},
		{pattern: "POST /api/auth/claim/preview", class: routeAuthEntry},
		{pattern: "POST /api/auth/claim/redeem", class: routeAuthEntry},
		{pattern: "POST /manage/api/login", class: routeAuthEntry},

		// Key-mode-only profile session lifecycle mutations.
		{pattern: "POST /api/auth/logout", class: routeProfileKeyOnly, mutatesSession: true},
		{pattern: "POST /api/auth/rotate-key", class: routeProfileKeyOnly, mutatesSession: true},
		{pattern: "DELETE /api/auth/profile", class: routeProfileKeyOnly, mutatesSession: true},

		// Profile-scoped search & personal settings routes (requireProfile).
		{pattern: "GET /fav/{host}", path: "/fav/example.com", class: routeProfile},
		{pattern: "GET " + imgproxy.Path, path: signedImg, class: routeProfile},
		{pattern: "GET /api/search", path: "/api/search?q=cats", class: routeProfile},
		{pattern: "GET /api/compare/sources", class: routeProfile},
		{pattern: "POST /api/compare", class: routeProfile},
		{pattern: "POST /api/paywall-checks", class: routeProfile},
		{pattern: "POST /api/peek", class: routeProfile},
		{pattern: "GET /api/verticals", class: routeProfile},
		{pattern: "GET /api/rates", class: routeProfile},
		{pattern: "GET /api/weather", class: routeProfile},
		{pattern: "POST /api/define", class: routeProfile},
		{pattern: "POST /api/japanese", class: routeProfile},
		{pattern: "POST /api/japanese/readings", class: routeProfile},
		{pattern: "POST /api/translate", class: routeProfile},
		{pattern: "GET /api/tiles/{z}/{x}/{y}", path: "/api/tiles/0/0/0", class: routeProfile},
		{pattern: "GET /api/prefs", class: routeProfile},
		{pattern: "PUT /api/prefs", class: routeProfile},
		{pattern: "GET /api/domain-rules", class: routeProfile},
		{pattern: "POST /api/domain-rules", class: routeProfile},
		{pattern: "DELETE /api/domain-rules/{id}", path: "/api/domain-rules/999999", class: routeProfile},
		{pattern: "GET /api/lenses", class: routeProfile},
		{pattern: "POST /api/lenses", class: routeProfile},
		{pattern: "PUT /api/lenses/{id}", path: "/api/lenses/999999", class: routeProfile},
		{pattern: "DELETE /api/lenses/{id}", path: "/api/lenses/999999", class: routeProfile},
		{pattern: "GET /api/saved", class: routeProfile},
		{pattern: "POST /api/saved", class: routeProfile},
		{pattern: "POST /api/saved/lookup", class: routeProfile},
		{pattern: "PATCH /api/saved/{id}", path: "/api/saved/999999", class: routeProfile},
		{pattern: "DELETE /api/saved/{id}", path: "/api/saved/999999", class: routeProfile},
		{pattern: "POST /api/saved/collections", class: routeProfile},
		{pattern: "PUT /api/saved/collections/{id}", path: "/api/saved/collections/999999", class: routeProfile},
		{pattern: "DELETE /api/saved/collections/{id}", path: "/api/saved/collections/999999", class: routeProfile},
		{pattern: "GET /api/domain-tags", class: routeProfile},
		{pattern: "PUT /api/domain-tags", class: routeProfile},
		{pattern: "GET /api/tag-lists", class: routeProfile},
		{pattern: "GET /api/ai/status", class: routeProfile},
		{pattern: "GET /api/ai/answer", path: "/api/ai/answer?q=why", class: routeProfile},
		{pattern: "POST /api/ai/followup", class: routeProfile},
		{pattern: "POST /api/ai/translation", class: routeProfile},
		{pattern: "GET /api/bangs", path: "/api/bangs?q=w", class: routeProfile},
		{pattern: "GET /api/bangs/lookup", path: "/api/bangs/lookup?t=w", class: routeProfile},
		{pattern: "GET /api/bangs/custom", class: routeProfile},
		{pattern: "PUT /api/bangs/custom", class: routeProfile},
		{pattern: "DELETE /api/bangs/custom/{trigger}", path: "/api/bangs/custom/nonexistent", class: routeProfile},
		{pattern: "GET /api/alerts/status", class: routeProfile},
		{pattern: "GET /api/alerts/summary", class: routeProfile},
		{pattern: "GET /api/alerts/watches", class: routeProfile},
		{pattern: "POST /api/alerts/watches", class: routeProfile},
		{pattern: "PUT /api/alerts/watches/{id}", path: "/api/alerts/watches/999999", class: routeProfile},
		{pattern: "DELETE /api/alerts/watches/{id}", path: "/api/alerts/watches/999999", class: routeProfile},
		{pattern: "POST /api/alerts/watches/{id}/check", path: "/api/alerts/watches/999999/check", class: routeProfile},
		{pattern: "GET /api/alerts/items", class: routeProfile},
		{pattern: "POST /api/alerts/items/read", class: routeProfile},

		// Installation management routes (404 in none mode, requireManagement in key mode).
		{pattern: "POST /manage/api/logout", class: routeManage, mutatesSession: true},
		{pattern: "GET /manage/api/providers", class: routeManage},
		{pattern: "POST /manage/api/providers", class: routeManage},
		{pattern: "PUT /manage/api/providers/order", class: routeManage},
		{pattern: "PUT /manage/api/providers/{id}", path: "/manage/api/providers/999999", class: routeManage},
		{pattern: "DELETE /manage/api/providers/{id}", path: "/manage/api/providers/999999", class: routeManage},
		{pattern: "POST /manage/api/providers/test", class: routeManage},
		{pattern: "GET /manage/api/ai/config", class: routeManage},
		{pattern: "PUT /manage/api/ai/config", class: routeManage},
		{pattern: "POST /manage/api/ai/models", class: routeManage},
		{pattern: "GET /manage/api/tabs", class: routeManage},
		{pattern: "PUT /manage/api/tabs", class: routeManage},
		{pattern: "GET /manage/api/japanese", class: routeManage},
		{pattern: "PUT /manage/api/japanese", class: routeManage},
		{pattern: "GET /manage/api/translate", class: routeManage},
		{pattern: "PUT /manage/api/translate", class: routeManage},
		{pattern: "POST /manage/api/translate/test", class: routeManage},

		// Legacy single-owner installation routes (registered only in none mode; 404 in key mode).
		{pattern: "GET /api/ai/config", class: routeLegacyInstall},
		{pattern: "PUT /api/ai/config", class: routeLegacyInstall},
		{pattern: "POST /api/ai/models", class: routeLegacyInstall},
		{pattern: "GET /api/providers", class: routeLegacyInstall},
		{pattern: "POST /api/providers", class: routeLegacyInstall},
		{pattern: "PUT /api/providers/order", class: routeLegacyInstall},
		{pattern: "PUT /api/providers/{id}", path: "/api/providers/999999", class: routeLegacyInstall},
		{pattern: "DELETE /api/providers/{id}", path: "/api/providers/999999", class: routeLegacyInstall},
		{pattern: "POST /api/providers/test", class: routeLegacyInstall},
		{pattern: "GET /api/tabs", class: routeLegacyInstall},
		{pattern: "PUT /api/tabs", class: routeLegacyInstall},
		{pattern: "GET /api/japanese/settings", class: routeLegacyInstall},
		{pattern: "PUT /api/japanese/settings", class: routeLegacyInstall},
		{pattern: "GET /api/translate/settings", class: routeLegacyInstall},
		{pattern: "PUT /api/translate/settings", class: routeLegacyInstall},
		{pattern: "POST /api/translate/settings/test", class: routeLegacyInstall},

		// First-run setup routes (404 once setup is complete in both auth modes).
		{pattern: "POST /setup/api/session", class: routeSetupClosed},
		{pattern: "GET /setup/api/state", class: routeSetupClosed},
		{pattern: "POST /setup/api/auth-mode", class: routeSetupClosed},
		{pattern: "POST /setup/api/profile", class: routeSetupClosed},
		{pattern: "PUT /setup/api/progress", class: routeSetupClosed},
		{pattern: "POST /setup/api/complete", class: routeSetupClosed},
		{pattern: "GET /setup/api/providers", class: routeSetupClosed},
		{pattern: "POST /setup/api/providers", class: routeSetupClosed},
		{pattern: "PUT /setup/api/providers/order", class: routeSetupClosed},
		{pattern: "PUT /setup/api/providers/{id}", path: "/setup/api/providers/999999", class: routeSetupClosed},
		{pattern: "DELETE /setup/api/providers/{id}", path: "/setup/api/providers/999999", class: routeSetupClosed},
		{pattern: "POST /setup/api/providers/test", class: routeSetupClosed},
		{pattern: "GET /setup/api/tabs", class: routeSetupClosed},
		{pattern: "PUT /setup/api/tabs", class: routeSetupClosed},
		{pattern: "GET /setup/api/ai/config", class: routeSetupClosed},
		{pattern: "PUT /setup/api/ai/config", class: routeSetupClosed},
		{pattern: "POST /setup/api/ai/models", class: routeSetupClosed},

		// Catch-all fallback handlers.
		{pattern: "/manage/api/", path: "/manage/api/nonexistent", class: routeCatchAll},
		{pattern: "/setup/api/", path: "/setup/api/nonexistent", class: routeCatchAll},
		{pattern: "/api/", path: "/api/nonexistent", class: routeCatchAll},
		{pattern: "/", path: "/", class: routeCatchAll},
	}

	// 1. Exhaustiveness: every pattern registered in either mode must be listed.
	var noneRec, keyRec patternRecorder
	noneSrv.registerRoutes(&noneRec)
	keyEnv.srv.registerRoutes(&keyRec)

	specByPattern := make(map[string]routeSpec, len(specs))
	for _, sp := range specs {
		if _, dup := specByPattern[sp.pattern]; dup {
			t.Fatalf("duplicate routeSpec for %q", sp.pattern)
		}
		specByPattern[sp.pattern] = sp
	}

	inNone := make(map[string]bool, len(noneRec.patterns))
	for _, p := range noneRec.patterns {
		inNone[p] = true
		if _, ok := specByPattern[p]; !ok {
			t.Errorf("route %q registered in ZE_AUTH=none is missing from TestRouteAccessMatrixExhaustive", p)
		}
	}
	inKey := make(map[string]bool, len(keyRec.patterns))
	for _, p := range keyRec.patterns {
		inKey[p] = true
		sp, ok := specByPattern[p]
		if !ok {
			t.Errorf("route %q registered in ZE_AUTH=key is missing from TestRouteAccessMatrixExhaustive", p)
			continue
		}
		if sp.class == routeLegacyInstall {
			t.Errorf("legacy install route %q must not be registered in ZE_AUTH=key mode", p)
		}
	}
	for _, sp := range specs {
		if !inNone[sp.pattern] && !inKey[sp.pattern] {
			t.Errorf("stale routeSpec %q is not registered in either auth mode", sp.pattern)
		}
		if sp.class != routeLegacyInstall && (!inNone[sp.pattern] || !inKey[sp.pattern]) {
			t.Errorf("route %q expected in both auth modes (none=%v, key=%v)", sp.pattern, inNone[sp.pattern], inKey[sp.pattern])
		}
	}

	// 2. Establish valid profile and management sessions in key mode.
	ctx := context.Background()
	recOwner := keyEnv.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindOwner,
		Token: keyEnv.boot.OwnerClaimToken,
	}, nil, nil)
	if recOwner.Code != http.StatusOK {
		t.Fatalf("redeem owner = %d %s", recOwner.Code, recOwner.Body.String())
	}
	var ownerIssued api.IssuedKeyResponse
	if err := json.Unmarshal(recOwner.Body.Bytes(), &ownerIssued); err != nil {
		t.Fatal(err)
	}
	profileCookie := findCookie(recOwner.Result().Cookies(), profileCookieHTTPS)
	if profileCookie == nil {
		t.Fatal("missing profile cookie")
	}

	mgmtKey, err := keyEnv.st.TakeManagementKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	newManageCookie := func(t *testing.T) *http.Cookie {
		t.Helper()
		rec := keyEnv.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("manage login = %d %s", rec.Code, rec.Body.String())
		}
		c := findCookie(rec.Result().Cookies(), manageCookieHTTPS)
		if c == nil {
			t.Fatal("missing manage cookie")
		}
		return c
	}
	manageCookie := newManageCookie(t)

	newThrowawayProfile := func(t *testing.T) (*http.Cookie, string) {
		t.Helper()
		inv, _, err := keyEnv.st.CreateInvite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rec := keyEnv.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
			Kind:  secrets.ClaimKindInvite,
			Token: inv,
		}, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("invite redeem = %d %s", rec.Code, rec.Body.String())
		}
		var out api.IssuedKeyResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		c := findCookie(rec.Result().Cookies(), profileCookieHTTPS)
		if c == nil {
			t.Fatal("missing throwaway profile cookie")
		}
		return c, out.ProfileID
	}

	doNone := func(method, target string, body any) *httptest.ResponseRecorder {
		var r *bytes.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			r = bytes.NewReader(b)
		} else {
			r = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, target, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet && method != http.MethodHead {
			req.Header.Set("Origin", "https://search.example")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		rec := httptest.NewRecorder()
		noneHandler.ServeHTTP(rec, req)
		return rec
	}

	// 3. Exercise every route under both auth modes and all caller identities.
	for _, sp := range specs {
		method, defPath := splitPattern(sp.pattern)
		target := sp.path
		if target == "" {
			target = defPath
		}
		isMut := method != http.MethodGet && method != http.MethodHead
		var body any
		if method == http.MethodPost || method == http.MethodPut {
			body = map[string]any{}
		}
		profHdr := map[string]string{profileHeaderName: ownerIssued.ProfileID}
		evilHdr := map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}

		// Reset the auth rate limiter per route so the exhaustive sweep never
		// trips the per-IP burst cap.
		keyEnv.srv.authLimiter = newAuthRateLimiter()

		switch sp.class {
		case routePublic:
			for _, tc := range []struct {
				name    string
				cookies []*http.Cookie
			}{
				{"key/anon", nil},
				{"key/profile", []*http.Cookie{profileCookie}},
				{"key/manage", []*http.Cookie{manageCookie}},
			} {
				rec := keyEnv.do(method, target, body, tc.cookies, nil)
				if rec.Code >= 400 {
					t.Errorf("%s %s (%s) = %d, want <400", method, target, tc.name, rec.Code)
				}
			}
			if rec := doNone(method, target, body); rec.Code >= 400 {
				t.Errorf("%s %s (none/anon) = %d, want <400", method, target, rec.Code)
			}

		case routeAuthEntry:
			if rec := keyEnv.do(method, target, body, nil, evilHdr); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s (key/cross-origin) = %d, want 403", method, target, rec.Code)
			}
			if rec := keyEnv.do(method, target, body, nil, nil); rec.Code == http.StatusNotFound || rec.Code >= 500 {
				t.Errorf("%s %s (key/anon) = %d, want handled non-404/5xx", method, target, rec.Code)
			}
			if rec := doNone(method, target, body); rec.Code != http.StatusNotFound {
				t.Errorf("%s %s (none/anon) = %d, want 404", method, target, rec.Code)
			}

		case routeProfile, routeProfileKeyOnly:
			if rec := keyEnv.do(method, target, body, nil, nil); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s (key/anon) = %d, want 401", method, target, rec.Code)
			}
			if rec := keyEnv.do(method, target, body, []*http.Cookie{manageCookie}, nil); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s (key/manage-only) = %d, want 401", method, target, rec.Code)
			}
			if rec := keyEnv.do(method, target, body, []*http.Cookie{profileCookie}, evilHdr); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s (key/cross-site) = %d, want 403", method, target, rec.Code)
			}
			if isMut {
				rec := keyEnv.do(method, target, body, []*http.Cookie{profileCookie}, nil)
				if rec.Code != http.StatusConflict || responseErrorCode(rec) != "profile_mismatch" {
					t.Errorf("%s %s (key/profile missing %s) = %d %s, want 409 profile_mismatch", method, target, profileHeaderName, rec.Code, rec.Body.String())
				}
			}
			pc, hdr := profileCookie, profHdr
			if sp.mutatesSession {
				var pid string
				pc, pid = newThrowawayProfile(t)
				hdr = map[string]string{profileHeaderName: pid}
			}
			if recProf := keyEnv.do(method, target, body, []*http.Cookie{pc}, hdr); !isAdmitted(recProf) {
				t.Errorf("%s %s (key/profile) = %d %s, want admitted", method, target, recProf.Code, recProf.Body.String())
			}

			recNone := doNone(method, target, body)
			if sp.class == routeProfileKeyOnly {
				if recNone.Code != http.StatusNotFound {
					t.Errorf("%s %s (none/anon) = %d, want 404", method, target, recNone.Code)
				}
			} else if !isAdmitted(recNone) {
				t.Errorf("%s %s (none/anon) = %d %s, want admitted", method, target, recNone.Code, recNone.Body.String())
			}

		case routeManage:
			if rec := keyEnv.do(method, target, body, nil, nil); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s (key/anon) = %d, want 401", method, target, rec.Code)
			}
			if rec := keyEnv.do(method, target, body, []*http.Cookie{profileCookie}, profHdr); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s (key/profile-only) = %d, want 401", method, target, rec.Code)
			}
			if isMut {
				if rec := keyEnv.do(method, target, body, []*http.Cookie{manageCookie}, evilHdr); rec.Code != http.StatusForbidden {
					t.Errorf("%s %s (key/cross-origin) = %d, want 403", method, target, rec.Code)
				}
			}
			mc := manageCookie
			if sp.mutatesSession {
				mc = newManageCookie(t)
			}
			if recMgmt := keyEnv.do(method, target, body, []*http.Cookie{mc}, nil); !isAdmitted(recMgmt) {
				t.Errorf("%s %s (key/manage) = %d %s, want admitted", method, target, recMgmt.Code, recMgmt.Body.String())
			}
			if recNone := doNone(method, target, body); recNone.Code != http.StatusNotFound {
				t.Errorf("%s %s (none/anon) = %d, want 404", method, target, recNone.Code)
			}

		case routeLegacyInstall:
			for _, tc := range []struct {
				name    string
				cookies []*http.Cookie
				headers map[string]string
			}{
				{"key/anon", nil, nil},
				{"key/profile", []*http.Cookie{profileCookie}, profHdr},
				{"key/manage", []*http.Cookie{manageCookie}, nil},
			} {
				if rec := keyEnv.do(method, target, body, tc.cookies, tc.headers); rec.Code != http.StatusNotFound {
					t.Errorf("%s %s (%s) = %d, want 404", method, target, tc.name, rec.Code)
				}
			}
			if recNone := doNone(method, target, body); !isAdmitted(recNone) {
				t.Errorf("%s %s (none/anon) = %d %s, want admitted", method, target, recNone.Code, recNone.Body.String())
			}

		case routeSetupClosed:
			for _, tc := range []struct {
				name    string
				cookies []*http.Cookie
			}{
				{"key/anon", nil},
				{"key/profile", []*http.Cookie{profileCookie}},
				{"key/manage", []*http.Cookie{manageCookie}},
			} {
				if rec := keyEnv.do(method, target, body, tc.cookies, nil); rec.Code != http.StatusNotFound {
					t.Errorf("%s %s (%s) = %d, want 404", method, target, tc.name, rec.Code)
				}
			}
			if rec := doNone(method, target, body); rec.Code != http.StatusNotFound {
				t.Errorf("%s %s (none/anon) = %d, want 404", method, target, rec.Code)
			}

		case routeCatchAll:
			want := http.StatusNotFound
			if sp.pattern == "/" {
				want = http.StatusOK
			}
			if rec := keyEnv.do(method, target, body, nil, nil); rec.Code != want {
				t.Errorf("%s %s (key/anon) = %d, want %d", method, target, rec.Code, want)
			}
			if rec := doNone(method, target, body); rec.Code != want {
				t.Errorf("%s %s (none/anon) = %d, want %d", method, target, rec.Code, want)
			}
		}
	}
}
