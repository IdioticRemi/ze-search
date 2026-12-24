package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/providers/searxng"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const testKeyModeMaster = "k9xQ2mP7vL4nR8wT1yB6cF3hJ5dS0aZ9uE4iO7pW2qX"

type keyModeEnv struct {
	t         *testing.T
	dir       string
	st        *store.Store
	boot      *store.BootstrapResult
	srv       *Server
	h         http.Handler
	prov      *fakeProvider
	pwFetcher *countingPaywallGetter
	now       *time.Time
	origin    string
	logBuf    *bytes.Buffer
	onFlush   func() // when set, do() calls it after every flushed response chunk
}

type countingPaywallGetter struct {
	calls int
}

func (g *countingPaywallGetter) GetPrefix(_ context.Context, rawURL string, _ func(string) bool, _ fetch.RedirectCheck) (fetch.PrefixResponse, error) {
	g.calls++
	html := `<html><head><script type="application/ld+json">{"@context":"https://schema.org","@type":"NewsArticle","url":"` + rawURL + `","isAccessibleForFree":false}</script></head><body>x</body></html>`
	return fetch.PrefixResponse{Body: []byte(html), Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: rawURL}, nil
}

func newKeyModeEnv(t *testing.T, publicOrigin string) *keyModeEnv {
	t.Helper()
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	st, boot, err := store.OpenKeyMode(context.Background(), store.KeyModeOptions{
		DataDir:   dir,
		SecretKey: testKeyModeMaster,
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	u, err := url.Parse(publicOrigin)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Auth:      config.AuthKey,
		PublicURL: u,
		DataDir:   dir,
		SecretKey: testKeyModeMaster,
	}
	fp := &fakeProvider{}
	sr := search.NewService([]provider.Instance{{ID: 1, Name: "Fake", Type: "fake", Provider: fp}})
	aiSvc, err := ai.NewService(context.Background(), st, st.Keyring().InstallBox())
	if err != nil {
		t.Fatal(err)
	}
	imgs := imgproxy.New(bytes.Repeat([]byte{7}, 32), fakeImages{}, fakeImages{})
	pwGetter := &countingPaywallGetter{}
	pw := paywall.New(pwGetter, func() time.Time { return now })
	rs := rates.New(st, keyModeFakeRates{}, func() time.Time { return now })
	assets := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><script id="ze-boot">1</script>`)}}

	srv, err := New(cfg, st, st.Keyring().InstallBox(), sr, favicon.NewService(st), aiSvc, imgs, rs, pages.New(fakePages{}), pw, assets)
	if err != nil {
		t.Fatal(err)
	}
	var logBuf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	return &keyModeEnv{
		t:         t,
		dir:       dir,
		st:        st,
		boot:      boot,
		srv:       srv,
		h:         srv.Handler(),
		prov:      fp,
		pwFetcher: pwGetter,
		now:       &now,
		origin:    publicOrigin,
		logBuf:    &logBuf,
	}
}

type keyModeFakeRates struct{}

func (keyModeFakeRates) Get(_ context.Context, _ string) ([]byte, http.Header, error) {
	return []byte(`<?xml version="1.0"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube><Cube time="2026-11-23"><Cube currency="USD" rate="1.1"/><Cube currency="GBP" rate="0.85"/><Cube currency="JPY" rate="160"/><Cube currency="CHF" rate="0.95"/><Cube currency="CAD" rate="1.5"/><Cube currency="AUD" rate="1.65"/><Cube currency="NZD" rate="1.8"/><Cube currency="SEK" rate="11.4"/><Cube currency="NOK" rate="11.7"/><Cube currency="DKK" rate="7.46"/><Cube currency="PLN" rate="4.3"/><Cube currency="CZK" rate="25.2"/><Cube currency="HUF" rate="400"/><Cube currency="RON" rate="4.97"/><Cube currency="BGN" rate="1.95"/><Cube currency="TRY" rate="37"/><Cube currency="BRL" rate="6.2"/><Cube currency="CNY" rate="7.9"/><Cube currency="HKD" rate="8.5"/><Cube currency="INR" rate="92"/></Cube></Cube></gesmes:Envelope>`), nil, nil
}

func (e *keyModeEnv) do(method, target string, body any, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		if _, set := headers["Origin"]; !set {
			req.Header.Set("Origin", e.origin)
		}
		if _, set := headers["Sec-Fetch-Site"]; !set {
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	if e.onFlush != nil {
		e.h.ServeHTTP(&flushHookRecorder{ResponseRecorder: rec, onFlush: e.onFlush}, req)
		return rec
	}
	e.h.ServeHTTP(rec, req)
	return rec
}

// flushHookRecorder runs onFlush after each flushed SSE event so tests can
// revoke a session between two events deterministically.
type flushHookRecorder struct {
	*httptest.ResponseRecorder
	onFlush func()
}

func (f *flushHookRecorder) Flush() {
	f.ResponseRecorder.Flush()
	f.onFlush()
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestKeyModeAccessMatrixAndIsolation(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	ctx := context.Background()

	// 1. Anonymous requests cannot trigger outbound work or access private data.
	anonCases := []struct {
		method, path string
		want         int
	}{
		{"GET", "/healthz", http.StatusOK},
		{"GET", "/opensearch.xml", http.StatusOK},
		{"GET", "/access", http.StatusOK},
		{"GET", "/manage", http.StatusOK},
		{"GET", "/api/auth/session", http.StatusOK},
		{"GET", "/manage/api/session", http.StatusOK},
		{"GET", "/api/search?q=cats", http.StatusUnauthorized},
		{"GET", "/api/prefs", http.StatusUnauthorized},
		{"GET", "/api/domain-rules", http.StatusUnauthorized},
		{"GET", "/api/lenses", http.StatusUnauthorized},
		{"GET", "/api/domain-tags", http.StatusUnauthorized},
		{"GET", "/api/bangs/custom", http.StatusUnauthorized},
		{"GET", "/api/verticals", http.StatusUnauthorized},
		{"GET", "/api/rates", http.StatusUnauthorized},
		{"GET", "/api/ai/status", http.StatusUnauthorized},
		{"GET", "/api/ai/answer?q=why?", http.StatusUnauthorized},
		{"POST", "/api/paywall-checks", http.StatusUnauthorized},
		{"GET", "/fav/example.com", http.StatusUnauthorized},
		{"GET", env.srv.images.URL(imgproxy.Thumb, "https://img.example.com/t.png"), http.StatusUnauthorized},
		// Legacy privileged endpoints removed in key mode (404).
		{"GET", "/api/providers", http.StatusNotFound},
		{"POST", "/api/providers/test", http.StatusNotFound},
		{"GET", "/api/ai/config", http.StatusNotFound},
		{"PUT", "/api/ai/config", http.StatusNotFound},
		{"POST", "/api/ai/models", http.StatusNotFound},
		// Management endpoints require management cookie.
		{"GET", "/manage/api/providers", http.StatusUnauthorized},
		{"POST", "/manage/api/providers/test", http.StatusUnauthorized},
		{"GET", "/manage/api/ai/config", http.StatusUnauthorized},
	}
	for _, tc := range anonCases {
		var body any
		if tc.method == "POST" || tc.method == "PUT" {
			body = map[string]any{}
		}
		rec := env.do(tc.method, tc.path, body, nil, nil)
		if rec.Code != tc.want {
			t.Errorf("anon %s %s = %d, want %d (body=%s)", tc.method, tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
	// Anonymous /suggest returns empty suggestions with zero upstream calls.
	recSug := env.do("GET", "/suggest?q=hello", nil, nil, nil)
	if recSug.Code != http.StatusOK || strings.TrimSpace(recSug.Body.String()) != `["hello",[]]` {
		t.Fatalf("anon suggest = %d %s", recSug.Code, recSug.Body.String())
	}
	if env.prov.calls != 0 {
		t.Fatalf("anonymous requests triggered %d upstream calls", env.prov.calls)
	}
	// OpenSearch XML must be credential-free.
	recOS := env.do("GET", "/opensearch.xml", nil, nil, nil)
	if strings.Contains(recOS.Body.String(), "#k=") || strings.Contains(recOS.Body.String(), "/access") {
		t.Fatalf("opensearch.xml leaked private template: %s", recOS.Body.String())
	}

	// Exact-origin check on login/mutations.
	recCross := env.do("POST", "/api/auth/login", api.KeyLoginRequest{Key: "x"}, nil, map[string]string{"Origin": "https://evil.example"})
	if recCross.Code != http.StatusForbidden {
		t.Fatalf("cross-origin login = %d, want 403", recCross.Code)
	}
	recNoOrigin := env.do("POST", "/api/auth/login", api.KeyLoginRequest{Key: "x"}, nil, map[string]string{"Origin": ""})
	if recNoOrigin.Code != http.StatusForbidden {
		t.Fatalf("missing-origin login = %d, want 403", recNoOrigin.Code)
	}

	// 2. Claim owner profile (Profile A) and invite second member (Profile B).
	recRedeemA := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindOwner, Token: env.boot.OwnerClaimToken}, nil, nil)
	if recRedeemA.Code != http.StatusOK {
		t.Fatalf("owner redeem = %d %s", recRedeemA.Code, recRedeemA.Body.String())
	}
	var issuedA api.IssuedKeyResponse
	json.Unmarshal(recRedeemA.Body.Bytes(), &issuedA)
	cookieA := findCookie(recRedeemA.Result().Cookies(), profileCookieHTTPS)
	if cookieA == nil || !cookieA.HttpOnly || !cookieA.Secure || cookieA.SameSite != http.SameSiteLaxMode || cookieA.Path != "/" {
		t.Fatalf("profile cookie attributes wrong: %+v", cookieA)
	}

	invToken, _, err := env.st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recRedeemB := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindInvite, Token: invToken}, nil, nil)
	if recRedeemB.Code != http.StatusOK {
		t.Fatalf("invite redeem = %d %s", recRedeemB.Code, recRedeemB.Body.String())
	}
	var issuedB api.IssuedKeyResponse
	json.Unmarshal(recRedeemB.Body.Bytes(), &issuedB)
	cookieB := findCookie(recRedeemB.Result().Cookies(), profileCookieHTTPS)
	if cookieB == nil {
		t.Fatal("missing cookieB")
	}

	// 3. Pick up management key and test cross-authority login rejections.
	mgmtKey, err := env.st.TakeManagementKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Profile key submitted to /manage/api/login -> 401.
	if rec := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: issuedA.AccountKey}, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("profile key at manage login = %d, want 401", rec.Code)
	}
	// Management key submitted to /api/auth/login -> 401.
	if rec := env.do("POST", "/api/auth/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("manage key at profile login = %d, want 401", rec.Code)
	}
	// Valid management login sets strict Path=/manage cookie.
	recMgmt := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil)
	if recMgmt.Code != http.StatusOK {
		t.Fatalf("manage login = %d %s", recMgmt.Code, recMgmt.Body.String())
	}
	mgmtCookie := findCookie(recMgmt.Result().Cookies(), manageCookieHTTPS)
	if mgmtCookie == nil || !mgmtCookie.HttpOnly || !mgmtCookie.Secure || mgmtCookie.SameSite != http.SameSiteStrictMode || mgmtCookie.Path != "/manage" {
		t.Fatalf("management cookie attributes wrong: %+v", mgmtCookie)
	}

	// 4. Full access matrix: profile-only cookie vs management-only cookie vs both cookies.
	// Profile A cannot access management endpoints or legacy endpoints.
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/manage/api/providers", http.StatusUnauthorized},
		{"POST", "/manage/api/providers/test", http.StatusUnauthorized},
		{"GET", "/manage/api/ai/config", http.StatusUnauthorized},
		{"GET", "/api/providers", http.StatusNotFound},
		{"GET", "/api/ai/config", http.StatusNotFound},
	} {
		var body any
		if tc.method == "POST" {
			body = map[string]any{}
		}
		rec := env.do(tc.method, tc.path, body, []*http.Cookie{cookieA}, nil)
		if rec.Code != tc.want {
			t.Errorf("profile-only %s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}
	// Management-only cookie cannot search, read prefs, or read personal data.
	for _, tc := range []struct {
		method, path string
	}{
		{"GET", "/api/search?q=cats"},
		{"GET", "/api/prefs"},
		{"GET", "/api/lenses"},
		{"GET", "/api/domain-rules"},
		{"GET", "/api/bangs/custom"},
		{"POST", "/api/auth/logout"},
		{"POST", "/api/auth/rotate-key"},
	} {
		var body any
		if tc.method == "POST" {
			body = map[string]any{}
		}
		rec := env.do(tc.method, tc.path, body, []*http.Cookie{mgmtCookie}, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("mgmt-only %s %s = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	// Management-only cookie CAN configure providers & AI under /manage/api/*.
	if rec := env.do("GET", "/manage/api/providers", nil, []*http.Cookie{mgmtCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("mgmt GET providers = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.do("GET", "/manage/api/ai/config", nil, []*http.Cookie{mgmtCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("mgmt GET ai config = %d %s", rec.Code, rec.Body.String())
	}
	hdrA := map[string]string{profileHeaderName: issuedA.ProfileID}
	hdrB := map[string]string{profileHeaderName: issuedB.ProfileID}

	// Both cookies present: profile logout affects ONLY profile session, leaving management intact
	// and emitting zero Set-Cookie deletions so a delayed logout can never clobber another tab's cookie.
	recLogoutA := env.do("POST", "/api/auth/logout", nil, []*http.Cookie{cookieA, mgmtCookie}, hdrA)
	if recLogoutA.Code != http.StatusNoContent {
		t.Fatalf("profile logout with both cookies = %d", recLogoutA.Code)
	}
	if len(recLogoutA.Result().Cookies()) != 0 {
		t.Fatalf("active profile logout must not emit Set-Cookie, got %+v", recLogoutA.Result().Cookies())
	}
	if rec := env.do("GET", "/api/prefs", nil, []*http.Cookie{cookieA, mgmtCookie}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("logged-out profile cookie should fail, got %d", rec.Code)
	}
	if rec := env.do("GET", "/manage/api/providers", nil, []*http.Cookie{cookieA, mgmtCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("management session must survive profile logout, got %d", rec.Code)
	}
	// Re-login Profile A via /api/auth/login.
	recLoginA := env.do("POST", "/api/auth/login", api.KeyLoginRequest{Key: issuedA.AccountKey}, nil, nil)
	cookieA = findCookie(recLoginA.Result().Cookies(), profileCookieHTTPS)

	// Management logout affects ONLY management session, leaving Profile A intact!
	// It emits no Set-Cookie, so a delayed response can't erase a newer tab's management cookie.
	if rec := env.do("POST", "/manage/api/logout", nil, []*http.Cookie{cookieA, mgmtCookie}, nil); rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("mgmt logout = %d, cookies %+v", rec.Code, rec.Result().Cookies())
	}
	if rec := env.do("GET", "/manage/api/providers", nil, []*http.Cookie{cookieA, mgmtCookie}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("logged-out mgmt cookie should fail, got %d", rec.Code)
	}
	if rec := env.do("GET", "/api/prefs", nil, []*http.Cookie{cookieA, mgmtCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("profile session must survive mgmt logout, got %d", rec.Code)
	}

	// 5. Profile A vs Profile B isolation: objects, guessed IDs, bangs, same-query search cache, paywall handles, stale-tab guard!
	// Profile mutation without X-Ze-Profile precondition must be rejected with 409!
	if rec := env.do("POST", "/api/domain-rules", api.DomainRuleInput{Domain: "blocked.org", Action: api.DomainActionBlock}, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("profile mutation missing X-Ze-Profile = %d, want 409", rec.Code)
	}
	// Profile A creates a domain rule, lens, custom bang, and enables article paywall check.
	recRuleA := env.do("POST", "/api/domain-rules", api.DomainRuleInput{Domain: "blocked.org", Action: api.DomainActionBlock}, []*http.Cookie{cookieA}, hdrA)
	var ruleA api.DomainRule
	json.Unmarshal(recRuleA.Body.Bytes(), &ruleA)

	recLensA := env.do("POST", "/api/lenses", api.LensInput{Name: "SecretLens", Domains: []string{"a.example.com"}}, []*http.Cookie{cookieA}, hdrA)
	var lensA api.Lens
	json.Unmarshal(recLensA.Body.Bytes(), &lensA)

	env.do("PUT", "/api/bangs/custom", api.BangInput{Trigger: "priv", Name: "Private", URL: "https://private-a.example/?q={q}"}, []*http.Cookie{cookieA}, hdrA)
	prefsA := store.NewMemberPrefs()
	prefsA.ArticlePaywallCheck = api.ArticlePaywallCheckWebAndNews
	prefsA.HomeArea = &api.HomeArea{Label: "SecretTownA", Lat: 50.12345, Lon: 4.56789, CountryCode: "be"}
	prefsA.Shortcuts = []api.Shortcut{{Kind: api.ShortcutKindLink, Label: "SecretNAS", URL: "http://nas-a/"}}
	env.do("PUT", "/api/prefs", prefsA, []*http.Cookie{cookieA}, hdrA)

	for _, tc := range []struct {
		cookie *http.Cookie
		want   bool
	}{{cookieA, true}, {cookieB, false}} {
		body := env.do("GET", "/api/prefs", nil, []*http.Cookie{tc.cookie}, nil).Body.String()
		if strings.Contains(body, "SecretNAS") != tc.want || strings.Contains(body, "Wikipedia") == tc.want {
			t.Fatalf("A's shortcut visible = %v, want %v: %s", !tc.want, tc.want, body)
		}
	}

	// Profile B cannot read, modify, or delete Profile A's guessed IDs!
	if rec := env.do("DELETE", fmt.Sprintf("/api/domain-rules/%d", ruleA.ID), nil, []*http.Cookie{cookieB}, hdrB); rec.Code != http.StatusNotFound {
		t.Fatalf("B deleted A's domain rule: %d", rec.Code)
	}
	if rec := env.do("PUT", fmt.Sprintf("/api/lenses/%d", lensA.ID), api.LensInput{Name: "Hijack", Domains: []string{"evil.com"}}, []*http.Cookie{cookieB}, hdrB); rec.Code != http.StatusNotFound {
		t.Fatalf("B updated A's lens: %d", rec.Code)
	}
	if rec := env.do("DELETE", fmt.Sprintf("/api/lenses/%d", lensA.ID), nil, []*http.Cookie{cookieB}, hdrB); rec.Code != http.StatusNotFound {
		t.Fatalf("B deleted A's lens: %d", rec.Code)
	}
	if rec := env.do("GET", fmt.Sprintf("/api/search?q=cats&lens=%d", lensA.ID), nil, []*http.Cookie{cookieB}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("B used A's lens: %d", rec.Code)
	}
	if rec := env.do("DELETE", "/api/bangs/custom/priv", nil, []*http.Cookie{cookieB}, hdrB); rec.Code != http.StatusNotFound {
		t.Fatalf("B deleted A's bang: %d", rec.Code)
	}
	// Profile B's /search?q=!priv+test does NOT resolve Profile A's custom bang!
	if rec := env.do("GET", "/search?q=!priv+test", nil, []*http.Cookie{cookieB}, nil); rec.Code != http.StatusOK {
		t.Fatalf("B resolved A's bang (status %d, loc=%s)", rec.Code, rec.Header().Get("Location"))
	}
	// Profile A's /search?q=!priv+test DOES redirect.
	if rec := env.do("GET", "/search?q=!priv+test", nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://private-a.example/?q=test" {
		t.Fatalf("A bang redirect = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	// Profile A's Find other coverage link with a custom bang and valid omit stays in-app (200 no-store),
	// while cross-site and _p-mismatched requests are still rejected before the bang guard.
	if rec := env.do("GET", "/search?q=!priv+test&type=news&omit=example.com", nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("A news+omit bang guard = %d cc=%q loc=%q, want 200 no-store", rec.Code, rec.Header().Get("Cache-Control"), rec.Header().Get("Location"))
	}
	if rec := env.do("GET", "/search?q=!priv+test&type=news&omit=example.com&_p="+issuedB.ProfileID, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("A news+omit _p mismatch = %d loc=%q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}
	if rec := env.do("GET", "/search?q=!priv+test&type=news&omit=example.com", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("cross-site news+omit = %d loc=%q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}
	// /access -> /search _p precondition rejects cookie mismatch on BOTH /search (303 /) and /api/search (409),
	// and preserves _p across the !ai bang rewrite!
	if rec := env.do("GET", "/search?q=!priv+test&_p="+issuedB.ProfileID, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("/search _p mismatch = %d loc=%q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}
	if rec := env.do("GET", "/search?q=!ai+hello&_p="+issuedA.ProfileID, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "_p="+issuedA.ProfileID) {
		t.Fatalf("/search !ai rewrite dropped _p: %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := env.do("GET", "/api/search?q=cats&_p="+issuedB.ProfileID, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("/api/search _p mismatch = %d, want 409", rec.Code)
	}
	// A stale tab's favicon load bound to B is refused under A's cookie before any fetch
	// (an SSRF-blocked host, so a regression can never reach the network).
	if rec := env.do("GET", "/fav/127.0.0.1?_p="+issuedB.ProfileID, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("/fav _p mismatch = %d %q, want 404 no-store", rec.Code, rec.Header().Get("Cache-Control"))
	}

	// Cross-site GET navigations rejected on /api/search, /api/rates, /fav/{host}, /img, /suggest, and /search!
	for _, p := range []string{"/api/search?q=cats", "/api/rates", "/fav/example.com"} {
		if rec := env.do("GET", p, nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusForbidden {
			t.Fatalf("cross-site GET %s = %d, want 403", p, rec.Code)
		}
	}
	// Cross-site GET /search must redirect to / without resolving custom bangs or rendering ?q=.
	// So must every other spelling the app's router takes for /search.
	for _, p := range []string{"/search", "/search/", "/Search", "/SEARCH/", "/search%2F", "/%73earch", "/%53earch/"} {
		for _, q := range []string{"!priv+test", "cats"} {
			for _, site := range []string{"cross-site", "same-site"} {
				if rec := env.do("GET", p+"?q="+q, nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": site}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
					t.Errorf("%s GET %s?q=%s = %d loc=%q, want 303 /", site, p, q, rec.Code, rec.Header().Get("Location"))
				}
			}
		}
		// A link opened by the user still works, and never under another profile.
		if rec := env.do("GET", p+"?q=cats", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "none"}); rec.Code != http.StatusOK {
			t.Errorf("direct GET %s = %d, want 200", p, rec.Code)
		}
		if rec := env.do("GET", p+"?q=cats&_p="+issuedB.ProfileID, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
			t.Errorf("%s _p mismatch = %d loc=%q, want 303 /", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	// Other pages keep loading from a cross-site link.
	for _, p := range []string{"/", "/saved", "/settings", "/searching", "/search/more"} {
		if rec := env.do("GET", p, nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusOK {
			t.Errorf("cross-site GET %s = %d, want 200", p, rec.Code)
		}
	}
	// Cross-site GET /suggest returns empty list without touching bangs or upstream even when Suggestions=true.
	prefsSug := store.NewMemberPrefs()
	prefsSug.Suggestions = true
	env.do("PUT", "/api/prefs", prefsSug, []*http.Cookie{cookieA}, hdrA)
	if rec := env.do("GET", "/suggest?q=!priv", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `["!priv",[]]` {
		t.Fatalf("cross-site GET /suggest leaked suggestions: %d %s", rec.Code, rec.Body.String())
	}
	// A stale tab still bound to another profile gets nothing from A's cookie; the matching header works.
	callsBeforeSug := env.prov.calls
	if rec := env.do("GET", "/suggest?q=!priv", nil, []*http.Cookie{cookieA}, hdrB); strings.TrimSpace(rec.Body.String()) != `["!priv",[]]` {
		t.Fatalf("/suggest with mismatched X-Ze-Profile = %s, want empty", rec.Body.String())
	}
	if rec := env.do("GET", "/suggest?q=stale+tab+text", nil, []*http.Cookie{cookieA}, hdrB); strings.TrimSpace(rec.Body.String()) != `["stale tab text",[]]` || env.prov.calls != callsBeforeSug {
		t.Fatalf("/suggest with mismatched X-Ze-Profile went upstream: %s (calls %d→%d)", rec.Body.String(), callsBeforeSug, env.prov.calls)
	}
	if rec := env.do("GET", "/suggest?q=!priv", nil, []*http.Cookie{cookieA}, hdrA); !strings.HasPrefix(rec.Body.String(), `["!priv",["!priv"`) {
		t.Fatalf("/suggest with matching X-Ze-Profile = %s, want A's bang", rec.Body.String())
	}
	// Restore prefsA (with ArticlePaywallCheck enabled) for the paywall test below.
	env.do("PUT", "/api/prefs", prefsA, []*http.Cookie{cookieA}, hdrA)

	// Same-query search: Profile A has blocked.org blocked & paywall handles attached; Profile B sees both results and CANNOT use Profile A's paywall handles!
	callsBefore := env.prov.calls
	recSearchA := env.do("GET", "/api/search?q=sharedquery", nil, []*http.Cookie{cookieA}, nil)
	if gotHdr := recSearchA.Header().Get(profileHeaderName); gotHdr != issuedA.ProfileID {
		t.Fatalf("GET /api/search missing X-Ze-Profile response header: got %q want %q", gotHdr, issuedA.ProfileID)
	}
	var searchA api.SearchResponse
	json.Unmarshal(recSearchA.Body.Bytes(), &searchA)
	if len(searchA.Results) != 1 || searchA.Hidden != 1 || searchA.Results[0].PaywallCheck == "" {
		t.Fatalf("unexpected searchA: %+v", searchA)
	}
	handleA := searchA.Results[0].PaywallCheck

	// Profile B searches same query: must miss A's principal-scoped cache and see 2 results without A's rules.
	recSearchB := env.do("GET", "/api/search?q=sharedquery", nil, []*http.Cookie{cookieB}, nil)
	var searchB api.SearchResponse
	json.Unmarshal(recSearchB.Body.Bytes(), &searchB)
	if len(searchB.Results) != 2 || searchB.Hidden != 0 {
		t.Fatalf("unexpected searchB: %+v", searchB)
	}
	if env.prov.calls != callsBefore+2 {
		t.Fatalf("expected separate principal-scoped upstream search calls, got delta=%d", env.prov.calls-callsBefore)
	}

	// Enable paywall checks for B and try to submit A's paywall handle -> must be ignored (0 fetches).
	prefsB := store.NewMemberPrefs()
	prefsB.ArticlePaywallCheck = api.ArticlePaywallCheckWebAndNews
	env.do("PUT", "/api/prefs", prefsB, []*http.Cookie{cookieB}, hdrB)
	recPwB := env.do("POST", "/api/paywall-checks", api.PaywallChecksRequest{Handles: []string{handleA}}, []*http.Cookie{cookieB}, hdrB)
	var pwRespB api.PaywallChecksResponse
	json.Unmarshal(recPwB.Body.Bytes(), &pwRespB)
	if len(pwRespB.Restricted) != 0 || env.pwFetcher.calls != 0 {
		t.Fatalf("B redeemed A's paywall handle! resp=%+v calls=%d", pwRespB, env.pwFetcher.calls)
	}

	// Stale tab guard: browser cookie is now B, but stale tab sends X-Ze-Profile: A -> rejected with 409!
	staleEdit := env.do("PUT", "/api/prefs", prefsA, []*http.Cookie{cookieB}, map[string]string{profileHeaderName: issuedA.ProfileID})
	if staleEdit.Code != http.StatusConflict {
		t.Fatalf("stale tab edit = %d, want 409", staleEdit.Code)
	}

	// 6. /access switch confirmation flow.
	// Warm session (A submitting A's key): authenticates immediately without confirmation.
	recWarm := env.do("POST", "/api/auth/access", api.AccessRequest{Key: issuedA.AccountKey}, []*http.Cookie{cookieA}, nil)
	var accWarm api.AccessResponse
	json.Unmarshal(recWarm.Body.Bytes(), &accWarm)
	if recWarm.Code != http.StatusOK || accWarm.Status != "authenticated" {
		t.Fatalf("warm /access = %d %+v", recWarm.Code, accWarm)
	}
	// Switching from A to B without confirmSwitch -> returns confirm_switch and does NOT switch cookie!
	recSwitchAsk := env.do("POST", "/api/auth/access", api.AccessRequest{Key: issuedB.AccountKey}, []*http.Cookie{cookieA}, nil)
	var accAsk api.AccessResponse
	json.Unmarshal(recSwitchAsk.Body.Bytes(), &accAsk)
	if recSwitchAsk.Code != http.StatusOK || accAsk.Status != "confirm_switch" || accAsk.CurrentProfileID != issuedA.ProfileID || accAsk.TargetProfileID != issuedB.ProfileID {
		t.Fatalf("switch prompt = %d %+v", recSwitchAsk.Code, accAsk)
	}
	if len(recSwitchAsk.Result().Cookies()) != 0 {
		t.Fatalf("unconfirmed switch must not set cookie")
	}
	// Switching with empty ExpectedCurrentProfileID OR stale ExpectedCurrentProfileID must re-prompt instead of switching!
	for _, expID := range []string{"", "prf_other0000000000000000000"} {
		recSwitchStale := env.do("POST", "/api/auth/access", api.AccessRequest{
			Key:                      issuedB.AccountKey,
			ConfirmSwitch:            true,
			ExpectedCurrentProfileID: expID,
		}, []*http.Cookie{cookieA}, nil)
		var accStale api.AccessResponse
		json.Unmarshal(recSwitchStale.Body.Bytes(), &accStale)
		if recSwitchStale.Code != http.StatusOK || accStale.Status != "confirm_switch" || accStale.CurrentProfileID != issuedA.ProfileID {
			t.Fatalf("expectedCurrentProfileId=%q switch = %d %+v", expID, recSwitchStale.Code, accStale)
		}
	}
	// Claim redemption with empty OR mismatched ExpectedCurrentProfileID must return 409 without consuming the invite!
	invBind, _, err := env.st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, expID := range []string{"", "prf_other0000000000000000000"} {
		if rec := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
			Kind:                     secrets.ClaimKindInvite,
			Token:                    invBind,
			ConfirmSwitch:            true,
			ExpectedCurrentProfileID: expID,
		}, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusConflict {
			t.Fatalf("claim redeem with expectedCurrentProfileId=%q = %d, want 409", expID, rec.Code)
		}
	}
	if _, err := env.st.PreviewClaim(ctx, secrets.ClaimKindInvite, invBind); err != nil {
		t.Fatalf("invite token should remain unconsumed after 409: %v", err)
	}
	// Switching with confirmSwitch: true and matching ExpectedCurrentProfileID -> revokes A's cookie and sets B's cookie!
	recSwitchOK := env.do("POST", "/api/auth/access", api.AccessRequest{
		Key:                      issuedB.AccountKey,
		ConfirmSwitch:            true,
		ExpectedCurrentProfileID: issuedA.ProfileID,
	}, []*http.Cookie{cookieA}, nil)
	if recSwitchOK.Code != http.StatusOK || findCookie(recSwitchOK.Result().Cookies(), profileCookieHTTPS) == nil {
		t.Fatalf("confirmed switch failed: %d %s", recSwitchOK.Code, recSwitchOK.Body.String())
	}
	if rec := env.do("GET", "/api/prefs", nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old cookieA must be revoked after confirmed switch, got %d", rec.Code)
	}

	// 7. Log canary check: permanent keys, management key, session tokens, home area, search query never appear in slog output!
	logs := env.logBuf.String()
	for _, secret := range []string{
		testKeyModeMaster, issuedA.AccountKey, issuedB.AccountKey, mgmtKey,
		cookieA.Value, cookieB.Value, mgmtCookie.Value,
		"SecretTownA", "50.12345", "4.56789", "sharedquery", "private-a.example", "SecretLens", "SecretNAS",
	} {
		if strings.Contains(logs, secret) {
			t.Errorf("canary %q leaked into server logs:\n%s", secret, logs)
		}
	}
}

func TestKeyModeConcurrentClaimAndManagementRotation(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	ctx := context.Background()

	invToken, _, err := env.st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const n = 5
	var wg sync.WaitGroup
	codes := make(chan int, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindInvite, Token: invToken}, nil, nil)
			codes <- rec.Code
		}()
	}
	wg.Wait()
	close(codes)
	okCount := 0
	for c := range codes {
		if c == http.StatusOK {
			okCount++
		}
	}
	if okCount != 1 {
		t.Fatalf("expected exactly 1 successful concurrent invite redeem, got %d", okCount)
	}

	// Management rotation immediately revokes active management sessions and preserves profile sessions.
	mgmtKey, err := env.st.TakeManagementKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recMLogin := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil)
	mCookie := findCookie(recMLogin.Result().Cookies(), manageCookieHTTPS)

	newMgmtKey, err := env.st.RotateManagementKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rec := env.do("GET", "/manage/api/providers", nil, []*http.Cookie{mCookie}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("rotated management session still worked: %d", rec.Code)
	}
	if rec := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old management key still worked: %d", rec.Code)
	}
	if rec := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: newMgmtKey}, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("new management key failed: %d", rec.Code)
	}
}

func TestKeyModeProfileLifecycleAIStatusAndHeaders(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	ctx := context.Background()

	// Verify Cache-Control: no-store on sensitive SPA shells and auth endpoints.
	for _, path := range []string{"/access", "/claim", "/invite", "/recover", "/manage", "/api/auth/session", "/manage/api/session"} {
		rec := env.do("GET", path, nil, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Errorf("GET %s Cache-Control = %q, want no-store", path, cc)
		}
	}

	// Claim owner profile and save a distinctive home area.
	recRedeem := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindOwner,
		Token: env.boot.OwnerClaimToken,
	}, nil, nil)
	if recRedeem.Code != http.StatusOK {
		t.Fatalf("redeem = %d %s", recRedeem.Code, recRedeem.Body.String())
	}
	var issued api.IssuedKeyResponse
	json.Unmarshal(recRedeem.Body.Bytes(), &issued)
	pCookie := findCookie(recRedeem.Result().Cookies(), profileCookieHTTPS)

	hdr := map[string]string{profileHeaderName: issued.ProfileID}
	prefs := store.NewMemberPrefs()
	prefs.HomeArea = &api.HomeArea{Label: "LifecycleCity", Lat: 51.0, Lon: 3.7, CountryCode: "be"}
	if rec := env.do("PUT", "/api/prefs", prefs, []*http.Cookie{pCookie}, hdr); rec.Code != http.StatusOK {
		t.Fatalf("put prefs = %d", rec.Code)
	}

	// Management configures AI; profile reads GET /api/ai/status which must expose only {enabled, readPages}.
	mgmtKey, err := env.st.TakeManagementKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recMLogin := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil)
	mCookie := findCookie(recMLogin.Result().Cookies(), manageCookieHTTPS)

	aiURL := "https://secret-ai-endpoint.internal/v1"
	aiSecret := "sk-super-secret-ai-token-12345"
	recPutAI := env.do("PUT", "/manage/api/ai/config", api.AIConfigInput{
		Enabled:   true,
		BaseURL:   aiURL,
		APIKey:    &aiSecret,
		Model:     "private-model-x",
		ReadPages: true,
	}, []*http.Cookie{mCookie}, nil)
	if recPutAI.Code != http.StatusOK {
		t.Fatalf("put manage ai config = %d %s", recPutAI.Code, recPutAI.Body.String())
	}

	recAIStatus := env.do("GET", "/api/ai/status", nil, []*http.Cookie{pCookie}, nil)
	if recAIStatus.Code != http.StatusOK {
		t.Fatalf("get ai status = %d %s", recAIStatus.Code, recAIStatus.Body.String())
	}
	rawStatus := recAIStatus.Body.String()
	for _, forbidden := range []string{aiURL, aiSecret, "private-model-x", "hasApiKey", "baseUrl"} {
		if strings.Contains(rawStatus, forbidden) {
			t.Fatalf("/api/ai/status leaked %q: %s", forbidden, rawStatus)
		}
	}
	var statusResp api.AICapabilities
	if err := json.Unmarshal(recAIStatus.Body.Bytes(), &statusResp); err != nil {
		t.Fatal(err)
	}
	if !statusResp.Enabled || !statusResp.ReadPages {
		t.Fatalf("unexpected /api/ai/status: %+v", statusResp)
	}

	// Rotate key via HTTP: old cookie & old key revoked, NO Set-Cookie clear (cannot clobber another tab's cookie),
	// and new key re-logs in and still decrypts saved prefs.
	recRot := env.do("POST", "/api/auth/rotate-key", nil, []*http.Cookie{pCookie}, hdr)
	if recRot.Code != http.StatusOK {
		t.Fatalf("rotate-key = %d %s", recRot.Code, recRot.Body.String())
	}
	if len(recRot.Result().Cookies()) != 0 {
		t.Fatalf("rotate-key must not emit Set-Cookie deletion (would race cross-tab logins): %+v", recRot.Result().Cookies())
	}
	var rotated api.IssuedKeyResponse
	json.Unmarshal(recRot.Body.Bytes(), &rotated)
	if rotated.AccountKey == issued.AccountKey || rotated.ProfileID != issued.ProfileID {
		t.Fatalf("unexpected rotation response: %+v", rotated)
	}
	if rec := env.do("GET", "/api/prefs", nil, []*http.Cookie{pCookie}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie worked after rotate-key: %d", rec.Code)
	}
	if rec := env.do("POST", "/api/auth/login", api.KeyLoginRequest{Key: issued.AccountKey}, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old key worked after rotate-key: %d", rec.Code)
	}
	recLogin2 := env.do("POST", "/api/auth/login", api.KeyLoginRequest{Key: rotated.AccountKey}, nil, nil)
	if recLogin2.Code != http.StatusOK {
		t.Fatalf("login with rotated key = %d %s", recLogin2.Code, recLogin2.Body.String())
	}
	pCookie2 := findCookie(recLogin2.Result().Cookies(), profileCookieHTTPS)
	recPrefs2 := env.do("GET", "/api/prefs", nil, []*http.Cookie{pCookie2}, nil)
	if recPrefs2.Code != http.StatusOK || !strings.Contains(recPrefs2.Body.String(), "LifecycleCity") {
		t.Fatalf("prefs lost after key rotation: %d %s", recPrefs2.Code, recPrefs2.Body.String())
	}

	// Issue recovery claim while live: old key & active session revoked immediately, redeeming restores access to prefs.
	recToken, _, err := env.st.RecoverProfile(ctx, issued.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if rec := env.do("GET", "/api/prefs", nil, []*http.Cookie{pCookie2}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("active session survived recovery issuance: %d", rec.Code)
	}
	recRecov := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindRecovery,
		Token: recToken,
	}, nil, nil)
	if recRecov.Code != http.StatusOK {
		t.Fatalf("recovery redeem = %d %s", recRecov.Code, recRecov.Body.String())
	}
	pCookie3 := findCookie(recRecov.Result().Cookies(), profileCookieHTTPS)
	recPrefs3 := env.do("GET", "/api/prefs", nil, []*http.Cookie{pCookie3}, nil)
	if recPrefs3.Code != http.StatusOK || !strings.Contains(recPrefs3.Body.String(), "LifecycleCity") {
		t.Fatalf("prefs lost after recovery: %d %s", recPrefs3.Code, recPrefs3.Body.String())
	}

	// Delete the last remaining profile via HTTP: profile gone, NO Set-Cookie clear, management session stays valid.
	recDel := env.do("DELETE", "/api/auth/profile", nil, []*http.Cookie{pCookie3}, hdr)
	if recDel.Code != http.StatusNoContent {
		t.Fatalf("delete profile = %d %s", recDel.Code, recDel.Body.String())
	}
	if len(recDel.Result().Cookies()) != 0 {
		t.Fatalf("delete profile must not emit Set-Cookie deletion: %+v", recDel.Result().Cookies())
	}
	if rec := env.do("GET", "/api/prefs", nil, []*http.Cookie{pCookie3}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("deleted profile cookie still worked: %d", rec.Code)
	}
	if rec := env.do("GET", "/manage/api/providers", nil, []*http.Cookie{mCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("management failed after deleting last profile: %d %s", rec.Code, rec.Body.String())
	}
}

// The photo is signed on a copy: a second profile gets its own signature, and
// a repeat search never wraps an already signed URL.
func TestInfoboxPhotoIsSignedPerProfile(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	const raw = "https://img.example.com/cairo.png"
	env.prov.infobox = &api.Infobox{Title: "Cairo", URL: "https://en.wikipedia.org/wiki/Cairo", Image: raw, Facts: []api.Fact{{Label: "Country", Value: "Egypt"}}}

	redeem := func(kind, token string) (*http.Cookie, string) {
		rec := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: kind, Token: token}, nil, nil)
		var issued api.IssuedKeyResponse
		json.Unmarshal(rec.Body.Bytes(), &issued)
		return findCookie(rec.Result().Cookies(), profileCookieHTTPS), issued.ProfileID
	}
	invite, _, _ := env.st.CreateInvite(context.Background())
	cookieA, idA := redeem(secrets.ClaimKindOwner, env.boot.OwnerClaimToken)
	cookieB, idB := redeem(secrets.ClaimKindInvite, invite)

	photo := func(c *http.Cookie, id string) string {
		rec := env.do("GET", "/api/search?q=cairo", nil, []*http.Cookie{c}, map[string]string{profileHeaderName: id})
		var resp api.SearchResponse
		if json.Unmarshal(rec.Body.Bytes(), &resp); rec.Code != http.StatusOK || resp.Infobox == nil || len(resp.Infobox.Facts) != 1 {
			t.Fatalf("search: %d %s", rec.Code, rec.Body)
		}
		if u, _ := url.Parse(resp.Infobox.Image); u.Path != imgproxy.Path || u.Query().Get("u") != raw {
			t.Fatalf("photo not proxied exactly once: %q", resp.Infobox.Image)
		}
		return resp.Infobox.Image
	}
	a, b := photo(cookieA, idA), photo(cookieB, idB)
	if a == b || photo(cookieA, idA) != a {
		t.Fatalf("signatures: a=%q b=%q", a, b)
	}
	if env.prov.infobox.Image != raw {
		t.Fatalf("shared infobox was mutated: %q", env.prov.infobox.Image)
	}
	for _, c := range []struct {
		target string
		cookie *http.Cookie
		code   int
	}{{a, cookieA, 200}, {b, cookieB, 200}, {a, cookieB, 403}, {b, cookieA, 403}} {
		if rec := env.do("GET", c.target, nil, []*http.Cookie{c.cookie}, nil); rec.Code != c.code {
			t.Errorf("GET photo = %d, want %d", rec.Code, c.code)
		}
	}
	if env.prov.calls != 2 {
		t.Errorf("provider calls = %d, want 2 (A's repeat search is cached)", env.prov.calls)
	}
}

func TestKeyModeMediaAIStreamSuggestAndLogRedaction(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	ctx := context.Background()

	// Claim Profile A and invite Profile B.
	recA := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindOwner, Token: env.boot.OwnerClaimToken}, nil, nil)
	var issuedA api.IssuedKeyResponse
	json.Unmarshal(recA.Body.Bytes(), &issuedA)
	cookieA := findCookie(recA.Result().Cookies(), profileCookieHTTPS)

	invTok, _, _ := env.st.CreateInvite(ctx)
	recB := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindInvite, Token: invTok}, nil, nil)
	var issuedB api.IssuedKeyResponse
	json.Unmarshal(recB.Body.Bytes(), &issuedB)
	cookieB := findCookie(recB.Result().Cookies(), profileCookieHTTPS)

	// 1. imgproxy URL signed for Profile A is rejected when redeemed by Profile B!
	imgURLA := env.srv.images.URLScoped(issuedA.ProfileID, imgproxy.Thumb, "https://img.example.com/pic.png")
	if rec := env.do("GET", imgURLA, nil, []*http.Cookie{cookieB}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("Profile B redeemed Profile A's signed imgproxy URL: got %d want 403", rec.Code)
	}
	if rec := env.do("GET", imgURLA, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusOK {
		t.Fatalf("Profile A failed to load own imgproxy URL: got %d", rec.Code)
	}
	// Cross-site GET /img rejected with 403 even with Profile A's valid signature and cookie.
	if rec := env.do("GET", imgURLA, nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site GET /img = %d, want 403", rec.Code)
	}
	// Pre-upgrade unscoped signed /img URL continues working strictly for the migrated owner (Profile A), never for Profile B.
	legacyImgURL := env.srv.images.URL(imgproxy.Thumb, "https://img.example.com/legacy.png")
	if rec := env.do("GET", legacyImgURL, nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusOK {
		t.Fatalf("migrated owner failed to load pre-upgrade signed imgproxy URL: got %d", rec.Code)
	}
	if rec := env.do("GET", legacyImgURL, nil, []*http.Cookie{cookieB}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("Profile B redeemed pre-upgrade unscoped imgproxy URL: got %d want 403", rec.Code)
	}

	hdrA := map[string]string{profileHeaderName: issuedA.ProfileID}

	// 2. /suggest with prefs.Suggestions=false returns empty list even for custom bangs!
	env.do("PUT", "/api/bangs/custom", api.BangInput{Trigger: "secretbang", Name: "Secret", URL: "https://sb.example/?q={q}"}, []*http.Cookie{cookieA}, hdrA)
	recSugOff := env.do("GET", "/suggest?q=!secret", nil, []*http.Cookie{cookieA}, nil)
	if recSugOff.Code != http.StatusOK || strings.TrimSpace(recSugOff.Body.String()) != `["!secret",[]]` {
		t.Fatalf("suggest with Suggestions=false leaked bang: %s", recSugOff.Body.String())
	}

	// 3. Cross-site GET /api/ai/answer rejected in key mode (even without deep=1),
	// and two authenticated profiles get isolated AI streams & caches!
	aiCalls := 0
	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aiCalls++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Answer-%d\"}}]}\n\ndata: [DONE]\n\n", aiCalls)
	}))
	defer aiSrv.Close()

	mgmtKey, _ := env.st.TakeManagementKey(ctx)
	recM := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil)
	mCookie := findCookie(recM.Result().Cookies(), manageCookieHTTPS)
	if rec := env.do("PUT", "/manage/api/ai/config", api.AIConfigInput{
		Enabled: true, BaseURL: aiSrv.URL, Model: "test-model",
	}, []*http.Cookie{mCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("put ai config = %d %s", rec.Code, rec.Body.String())
	}

	// Cross-site navigation to GET /api/ai/answer must be rejected with 403.
	if rec := env.do("GET", "/api/ai/answer?q=why+sky+blue", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site AI answer = %d, want 403", rec.Code)
	}
	// Profile A & Profile B stream same query: must NOT share AI cache!
	recAIA := env.do("GET", "/api/ai/answer?q=why+sky+blue", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "same-origin"})
	recAIB := env.do("GET", "/api/ai/answer?q=why+sky+blue", nil, []*http.Cookie{cookieB}, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if recAIA.Code != http.StatusOK || !strings.Contains(recAIA.Body.String(), "Answer-1") {
		t.Fatalf("Profile A AI stream = %d %s", recAIA.Code, recAIA.Body.String())
	}
	if recAIB.Code != http.StatusOK || !strings.Contains(recAIB.Body.String(), "Answer-2") {
		t.Fatalf("Profile B AI stream shared A's cache or failed = %d %s", recAIB.Code, recAIB.Body.String())
	}
	// Key mode must NOT expose installation AI model names in stream metadata.
	if strings.Contains(recAIA.Body.String(), "test-model") {
		t.Fatalf("key-mode AI stream leaked installation model name in meta:\n%s", recAIA.Body.String())
	}
	// A cached answer must not stream once the session is revoked after meta is flushed.
	invC, _, _ := env.st.CreateInvite(ctx)
	recC := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindInvite, Token: invC}, nil, nil)
	var issuedC api.IssuedKeyResponse
	json.Unmarshal(recC.Body.Bytes(), &issuedC)
	cookieC := findCookie(recC.Result().Cookies(), profileCookieHTTPS)
	sameOrigin := map[string]string{"Sec-Fetch-Site": "same-origin"}
	if rec := env.do("GET", "/api/ai/answer?q=cached+revoke+check", nil, []*http.Cookie{cookieC}, sameOrigin); !strings.Contains(rec.Body.String(), "event: done") {
		t.Fatalf("warm AI cache for C = %d %s", rec.Code, rec.Body.String())
	}
	var revokeOnce sync.Once
	env.onFlush = func() {
		revokeOnce.Do(func() {
			if _, _, err := env.st.RecoverProfile(ctx, issuedC.ProfileID); err != nil {
				t.Errorf("RecoverProfile during cached stream: %v", err)
			}
		})
	}
	recCached := env.do("GET", "/api/ai/answer?q=cached+revoke+check", nil, []*http.Cookie{cookieC}, sameOrigin)
	env.onFlush = nil
	if body := recCached.Body.String(); !strings.Contains(body, "event: meta") || strings.Contains(body, "event: delta") || strings.Contains(body, "event: done") {
		t.Fatalf("cached AI answer streamed after session revocation:\n%s", body)
	}

	// 3a. Key-mode AI upstream error details must not leak installation model names or internal URLs.
	errAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, `{"error":{"message":"model internal-secret-model failed at http://10.22.33.44:11434"}}`)
	}))
	defer errAI.Close()
	if rec := env.do("PUT", "/manage/api/ai/config", api.AIConfigInput{
		Enabled: true, BaseURL: errAI.URL, Model: "internal-secret-model",
	}, []*http.Cookie{mCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("update ai config (errAI) = %d", rec.Code)
	}
	recAIErr := env.do("GET", "/api/ai/answer?q=upstream+err+detail+check", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if !strings.Contains(recAIErr.Body.String(), "HTTP 502") {
		t.Fatalf("expected HTTP 502 error event, got %d %s", recAIErr.Code, recAIErr.Body.String())
	}
	for _, leak := range []string{"internal-secret-model", "10.22.33.44"} {
		if strings.Contains(recAIErr.Body.String(), leak) {
			t.Fatalf("key-mode AI error leaked %q:\n%s", leak, recAIErr.Body.String())
		}
	}

	// 3b. CLI recovery while an AI stream is open terminates the stream and prevents further chunks!
	firstChunkSent := make(chan struct{})
	releaseSecondChunk := make(chan struct{})
	liveAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"BeforeRevoke\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		close(firstChunkSent)
		select {
		case <-releaseSecondChunk:
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"AfterRevokeLeak\"}}]}\n\ndata: [DONE]\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		case <-r.Context().Done():
		}
	}))
	defer liveAI.Close()
	if rec := env.do("PUT", "/manage/api/ai/config", api.AIConfigInput{
		Enabled: true, BaseURL: liveAI.URL, Model: "test-model", ReadPages: true,
	}, []*http.Cookie{mCookie}, nil); rec.Code != http.StatusOK {
		t.Fatalf("update ai config = %d", rec.Code)
	}
	streamDone := make(chan string, 1)
	go func() {
		rec := env.do("GET", "/api/ai/answer?q=revoke+mid+stream", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "same-origin"})
		streamDone <- rec.Body.String()
	}()
	<-firstChunkSent
	recTokA, _, err := env.st.RecoverProfile(ctx, issuedA.ProfileID)
	if err != nil {
		t.Fatalf("RecoverProfile mid-stream: %v", err)
	}
	close(releaseSecondChunk)
	streamBody := <-streamDone
	if strings.Contains(streamBody, "AfterRevokeLeak") {
		t.Fatalf("open AI stream flushed tokens AFTER CLI recovery revoked session:\n%s", streamBody)
	}
	// Recover original Profile A using the issued recovery token so steps 3c/4/5 run against A.
	recA2 := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindRecovery, Token: recTokA}, nil, nil)
	if recA2.Code != http.StatusOK {
		t.Fatalf("redeem recovery for Profile A = %d %s", recA2.Code, recA2.Body.String())
	}
	var issuedA2 api.IssuedKeyResponse
	json.Unmarshal(recA2.Body.Bytes(), &issuedA2)
	if issuedA2.ProfileID != issuedA.ProfileID {
		t.Fatalf("recovered profile id = %q, want %q", issuedA2.ProfileID, issuedA.ProfileID)
	}
	cookieA = findCookie(recA2.Result().Cookies(), profileCookieHTTPS)
	hdrA = map[string]string{profileHeaderName: issuedA2.ProfileID}

	// 3c. Deep AI stream revoked during source lookup returns 401 and emits zero SSE events.
	searchStarted := make(chan struct{})
	releaseSearch := make(chan struct{})
	blockingStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(searchStarted)
		<-releaseSearch
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"url":"https://example.org/deep","title":"Deep","content":"Deep snippet"}]}`)
	}))
	defer blockingStub.Close()
	blockingSearx, err := searxng.New(searxng.Config{URL: blockingStub.URL, TimeoutMs: 5000})
	if err != nil {
		t.Fatal(err)
	}
	env.srv.search.SetInstances([]provider.Instance{{ID: 2, Name: "BlockStub", Type: "searxng", Provider: blockingSearx}})
	deepResCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		deepResCh <- env.do("GET", "/api/ai/answer?q=deep+revoke+check&deep=1", nil, []*http.Cookie{cookieA}, map[string]string{"Sec-Fetch-Site": "same-origin"})
	}()
	<-searchStarted
	recTokA2, _, err := env.st.RecoverProfile(ctx, issuedA.ProfileID)
	if err != nil {
		t.Fatalf("RecoverProfile before deep meta: %v", err)
	}
	close(releaseSearch)
	deepRec := <-deepResCh
	if deepRec.Code != http.StatusUnauthorized {
		t.Fatalf("deep AI stream revoked during aiSources = %d %s, want 401", deepRec.Code, deepRec.Body.String())
	}
	if strings.Contains(deepRec.Body.String(), "event: meta") || strings.Contains(deepRec.Body.String(), "event: status") {
		t.Fatalf("revoked deep AI stream must not emit SSE events:\n%s", deepRec.Body.String())
	}
	// Recover Profile A for steps 4-5.
	recA3 := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindRecovery, Token: recTokA2}, nil, nil)
	if recA3.Code != http.StatusOK {
		t.Fatalf("redeem second recovery for Profile A = %d %s", recA3.Code, recA3.Body.String())
	}
	cookieA = findCookie(recA3.Result().Cookies(), profileCookieHTTPS)
	env.do("PUT", "/api/bangs/custom", api.BangInput{Trigger: "secretbang", Name: "Secret", URL: "https://sb.example/?q={q}"}, []*http.Cookie{cookieA}, hdrA)

	// 4. Expired/revoked session logout returns 204 without Set-Cookie (cannot clobber a newer tab's cookie),
	// while missing/mismatched X-Ze-Profile logout returns 409 and keeps B intact.
	missingHdrLogout := env.do("POST", "/api/auth/logout", nil, []*http.Cookie{cookieB}, nil)
	if missingHdrLogout.Code != http.StatusConflict {
		t.Fatalf("logout missing X-Ze-Profile = %d, want 409", missingHdrLogout.Code)
	}
	staleLogout := env.do("POST", "/api/auth/logout", nil, []*http.Cookie{cookieB}, map[string]string{profileHeaderName: issuedA.ProfileID})
	if staleLogout.Code != http.StatusConflict {
		t.Fatalf("stale-tab logout = %d, want 409", staleLogout.Code)
	}
	if rec := env.do("GET", "/api/prefs", nil, []*http.Cookie{cookieB}, nil); rec.Code != http.StatusOK {
		t.Fatalf("Profile B cookie should survive stale-tab logout from A, got %d", rec.Code)
	}
	deadCookie := &http.Cookie{Name: profileCookieHTTPS, Value: "expired-dead-token"}
	recDeadOut := env.do("POST", "/api/auth/logout", nil, []*http.Cookie{deadCookie}, nil)
	if recDeadOut.Code != http.StatusNoContent {
		t.Fatalf("expired cookie logout = %d, want 204", recDeadOut.Code)
	}
	if len(recDeadOut.Result().Cookies()) != 0 {
		t.Fatalf("expired/revoked logout must NOT emit Set-Cookie (could erase newer tab's cookie), got %+v", recDeadOut.Result().Cookies())
	}

	// 5. Log redaction on DELETE /api/bangs/custom/{trigger} AND failing SearXNG transport error (including private host/port)!
	if rec := env.do("DELETE", "/api/bangs/custom/secretbang", nil, []*http.Cookie{cookieA}, hdrA); rec.Code != http.StatusNoContent {
		t.Fatalf("delete custom bang = %d", rec.Code)
	}
	// Configure a dead SearXNG URL so transport fails with *url.Error / net.OpError.
	deadSearx, err := searxng.New(searxng.Config{URL: "http://127.0.0.1:1/private-searx-path", TimeoutMs: 1000})
	if err != nil {
		t.Fatal(err)
	}
	env.srv.search.SetInstances([]provider.Instance{
		{ID: 1, Name: "Fake", Type: "fake", Provider: env.prov},
		{ID: 99, Name: "SecretProviderName", Type: "searxng", Provider: deadSearx},
	})
	// A partial failure reports the provider type, never the operator-chosen instance name.
	recPartial := env.do("GET", "/api/search?q=topsecretquerycanary", nil, []*http.Cookie{cookieA}, nil)
	if recPartial.Code != http.StatusOK || strings.Contains(recPartial.Body.String(), "SecretProviderName") || !strings.Contains(recPartial.Body.String(), `"provider":"searxng"`) {
		t.Fatalf("partial search failure must name the provider type only = %d %s", recPartial.Code, recPartial.Body.String())
	}

	logs := env.logBuf.String()
	for _, canary := range []string{"secretbang", "private-searx-path", "127.0.0.1:1", "topsecretquerycanary", "SecretProviderName"} {
		if strings.Contains(logs, canary) {
			t.Errorf("canary %q leaked into server logs:\n%s", canary, logs)
		}
	}
}

func TestKeyModeLegacyUpgradeReadbackThroughHTTP(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Populate a legacy ZE_AUTH=none store with every personal table, provider, and sealed AI key.
	legacy, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	p := store.DefaultPrefs()
	p.HomeArea = &api.HomeArea{Label: "MigratedGhent", Lat: 51.05, Lon: 3.72, CountryCode: "be"}
	if err := legacy.SetPrefs(ctx, store.OwnerID, p); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.UpsertDomainRule(ctx, store.OwnerID, "migrated-blocked.org", api.DomainActionBlock); err != nil {
		t.Fatal(err)
	}
	if err := legacy.SetDomainTags(ctx, store.OwnerID, api.DomainTags{Domain: "migrated-tagged.org", Tags: []api.DomainTag{api.DomainTagTrusted}}); err != nil {
		t.Fatal(err)
	}
	if err := legacy.UpsertBang(ctx, store.OwnerID, api.BangInput{Trigger: "mig", Name: "Migrated", URL: "https://mig.example/?q={q}"}); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.CreateLens(ctx, store.OwnerID, api.LensInput{Name: "MigratedLens", Domains: []string{"docs.mig.example"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := legacy.SaveItem(ctx, store.OwnerID, "saved.mig.example", api.SavedItem{Kind: api.SavedKindWeb, URL: "https://saved.mig.example/", Title: "MigratedSaved"}); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.CreateProviderInstance(ctx, store.ProviderInstance{
		Type: "searxng", Name: "MigratedSearx", Config: json.RawMessage(`{"url":"http://127.0.0.1:19999"}`), Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	legacyBox, _ := secrets.New("old-short-key-16!!")
	sealedAI, _ := legacyBox.Seal("ai.apiKey", []byte("sk-migrated-http-key"))
	if err := legacy.SetSetting(ctx, "ai", map[string]any{
		"enabled": true, "baseUrl": "https://ai.mig.example/v1", "model": "mig-model", "apiKeySealed": sealedAI, "readPages": true,
	}); err != nil {
		t.Fatal(err)
	}
	legacy.Close()

	// Cut over to ZE_AUTH=key with ZE_LEGACY_SECRET_KEY.
	st, boot, err := store.OpenKeyMode(ctx, store.KeyModeOptions{
		DataDir:         dir,
		SecretKey:       testKeyModeMaster,
		LegacySecretKey: "old-short-key-16!!",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := url.Parse("https://search.example")
	cfg := &config.Config{Auth: config.AuthKey, PublicURL: u, DataDir: dir, SecretKey: testKeyModeMaster}
	aiSvc, err := ai.NewService(ctx, st, st.Keyring().InstallBox())
	if err != nil {
		t.Fatal(err)
	}
	imgs := imgproxy.New(bytes.Repeat([]byte{9}, 32), fakeImages{}, fakeImages{})
	srv, err := New(cfg, st, st.Keyring().InstallBox(), search.NewService(nil), favicon.NewService(st), aiSvc, imgs, rates.New(st, keyModeFakeRates{}, time.Now), pages.New(fakePages{}), paywall.New(&countingPaywallGetter{}, time.Now), fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><script id="ze-boot">1</script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	env := &keyModeEnv{t: t, dir: dir, st: st, boot: boot, srv: srv, h: srv.Handler(), origin: "https://search.example"}

	// Claim owner profile and read every migrated personal resource through the HTTP API.
	recClaim := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: secrets.ClaimKindOwner, Token: boot.OwnerClaimToken}, nil, nil)
	if recClaim.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", recClaim.Code, recClaim.Body.String())
	}
	pCookie := findCookie(recClaim.Result().Cookies(), profileCookieHTTPS)
	for path, wantSubstr := range map[string]string{
		"/api/prefs":        "MigratedGhent",
		"/api/domain-rules": "migrated-blocked.org",
		"/api/domain-tags":  "migrated-tagged.org",
		"/api/bangs/custom": "https://mig.example/?q={q}",
		"/api/lenses":       "MigratedLens",
		"/api/saved":        "MigratedSaved",
		"/api/ai/status":    `"readPages":true`,
	} {
		rec := env.do("GET", path, nil, []*http.Cookie{pCookie}, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), wantSubstr) {
			t.Fatalf("GET %s after cutover = %d %s (want %q)", path, rec.Code, rec.Body.String(), wantSubstr)
		}
	}

	// Pick up management key and read migrated providers & AI config through /manage/api/*.
	mgmtKey, err := st.TakeManagementKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recML := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil)
	mCookie := findCookie(recML.Result().Cookies(), manageCookieHTTPS)
	if rec := env.do("GET", "/manage/api/providers", nil, []*http.Cookie{mCookie}, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "MigratedSearx") {
		t.Fatalf("GET /manage/api/providers = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.do("GET", "/manage/api/ai/config", nil, []*http.Cookie{mCookie}, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hasApiKey":true`) || !strings.Contains(rec.Body.String(), "ai.mig.example") {
		t.Fatalf("GET /manage/api/ai/config = %d %s", rec.Code, rec.Body.String())
	}
}

func TestClientIPAndAuthRateLimiterCap(t *testing.T) {
	srv := &Server{
		cfg: &config.Config{
			TrustedProxies: []netip.Prefix{
				netip.MustParsePrefix("10.0.0.0/8"),
				netip.MustParsePrefix("127.0.0.1/32"),
			},
		},
	}
	cases := []struct {
		name       string
		remoteAddr string
		xffHeaders []string
		want       string
	}{
		{
			name:       "untrusted peer ignores XFF",
			remoteAddr: "198.51.100.20:4321",
			xffHeaders: []string{"203.0.113.5"},
			want:       "198.51.100.20",
		},
		{
			name:       "trusted IPv4 proxy walks XFF right to left",
			remoteAddr: "10.0.0.5:4321",
			xffHeaders: []string{"1.2.3.4, 203.0.113.9, 10.0.0.2"},
			want:       "203.0.113.9",
		},
		{
			name:       "IPv4-mapped IPv6 proxy matches IPv4 CIDR",
			remoteAddr: "[::ffff:10.0.0.7]:4321",
			xffHeaders: []string{"198.51.100.44"},
			want:       "198.51.100.44",
		},
		{
			name:       "multiple XFF headers prevent spoofing first header",
			remoteAddr: "127.0.0.1:4321",
			xffHeaders: []string{"192.0.2.99", "203.0.113.77"},
			want:       "203.0.113.77",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/auth/login", nil)
			req.RemoteAddr = tc.remoteAddr
			for _, h := range tc.xffHeaders {
				req.Header.Add("X-Forwarded-For", h)
			}
			if got := srv.clientIP(req); got != tc.want {
				t.Fatalf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}

	// Verify authRateLimiter enforces the 1024-bucket hard cap via oldest eviction.
	lim := newAuthRateLimiter()
	base := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	for i := range 1100 {
		ip := fmt.Sprintf("203.0.%d.%d", i/250, i%250)
		if !lim.allow(ip, base.Add(time.Duration(i)*time.Millisecond)) {
			t.Fatalf("expected first request for %s to succeed", ip)
		}
	}
	lim.mu.Lock()
	nBuckets := len(lim.buckets)
	_, oldestPresent := lim.buckets["203.0.0.0"]
	lim.mu.Unlock()
	if nBuckets != 1024 {
		t.Fatalf("rate limiter bucket count = %d, want 1024", nBuckets)
	}
	if oldestPresent {
		t.Fatal("expected oldest bucket 203.0.0.0 to be evicted once cap reached")
	}
}

func TestKeyModeLanguageOverride(t *testing.T) {
	ctx := context.Background()
	env := newKeyModeEnv(t, "https://search.example")

	recRedeemA := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindOwner,
		Token: env.boot.OwnerClaimToken,
	}, nil, nil)
	if recRedeemA.Code != http.StatusOK {
		t.Fatalf("owner redeem = %d %s", recRedeemA.Code, recRedeemA.Body.String())
	}
	var issuedA api.IssuedKeyResponse
	json.Unmarshal(recRedeemA.Body.Bytes(), &issuedA)
	cookieA := findCookie(recRedeemA.Result().Cookies(), profileCookieHTTPS)
	if cookieA == nil {
		t.Fatal("missing cookieA")
	}
	hdrA := map[string]string{profileHeaderName: issuedA.ProfileID}

	invToken, _, err := env.st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recRedeemB := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindInvite,
		Token: invToken,
	}, nil, nil)
	if recRedeemB.Code != http.StatusOK {
		t.Fatalf("invite redeem = %d %s", recRedeemB.Code, recRedeemB.Body.String())
	}
	cookieB := findCookie(recRedeemB.Result().Cookies(), profileCookieHTTPS)
	if cookieB == nil {
		t.Fatal("missing cookieB")
	}

	prefsA := store.DefaultPrefs()
	prefsA.Language = "fr"
	if rec := env.do("PUT", "/api/prefs", prefsA, []*http.Cookie{cookieA}, hdrA); rec.Code != http.StatusOK {
		t.Fatalf("put prefs A = %d %s", rec.Code, rec.Body.String())
	}

	callsBefore := env.prov.calls
	if rec := env.do("GET", "/api/search?q=koffie", nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusOK || env.prov.last.Language != "fr" {
		t.Fatalf("default search A = %d lang=%q", rec.Code, env.prov.last.Language)
	}
	if rec := env.do("GET", "/api/search?q=koffie&lang=nl", nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusOK || env.prov.last.Language != "nl" {
		t.Fatalf("override search A = %d lang=%q", rec.Code, env.prov.last.Language)
	}
	if env.prov.calls != callsBefore+2 {
		t.Fatalf("expected 2 upstream calls for A default+override, got %d", env.prov.calls-callsBefore)
	}

	// Stored prefs for A must remain unchanged.
	var storedA api.Prefs
	json.Unmarshal(env.do("GET", "/api/prefs", nil, []*http.Cookie{cookieA}, nil).Body.Bytes(), &storedA)
	if storedA.Language != "fr" {
		t.Fatalf("prefs mutated to %q", storedA.Language)
	}

	// Same override from Profile B must miss A's principal-scoped cache.
	if rec := env.do("GET", "/api/search?q=koffie&lang=nl", nil, []*http.Cookie{cookieB}, nil); rec.Code != http.StatusOK || env.prov.last.Language != "nl" {
		t.Fatalf("override search B = %d lang=%q", rec.Code, env.prov.last.Language)
	}
	if env.prov.calls != callsBefore+3 {
		t.Fatalf("expected principal-scoped cache miss for B, got %d total calls", env.prov.calls-callsBefore)
	}

	// Invalid override on key-mode route returns 400 without going upstream.
	if rec := env.do("GET", "/api/search?q=koffie&lang=nl-BE", nil, []*http.Cookie{cookieA}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid lang = %d, want 400", rec.Code)
	}
	if env.prov.calls != callsBefore+3 {
		t.Fatalf("invalid lang triggered upstream calls (%d)", env.prov.calls-(callsBefore+3))
	}
}

type errAuthProvider struct{}

func (errAuthProvider) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb}
}
func (errAuthProvider) Search(context.Context, provider.Query) (*provider.Response, error) {
	return nil, provider.ErrAuth
}

func TestKeyModeProviderUseModeSecretsAndErrAuthRedaction(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	ctx := context.Background()

	// Claim owner profile.
	recClaim := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind: secrets.ClaimKindOwner, Token: env.boot.OwnerClaimToken,
	}, nil, nil)
	if recClaim.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", recClaim.Code, recClaim.Body.String())
	}
	pCookie := findCookie(recClaim.Result().Cookies(), profileCookieHTTPS)

	// Sign in to /manage.
	mgmtKey, err := env.st.TakeManagementKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recML := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: mgmtKey}, nil, nil)
	mCookie := findCookie(recML.Result().Cookies(), manageCookieHTTPS)

	// Create a fallback provider with secrets via /manage/api/providers.
	recCreate := env.do("POST", "/manage/api/providers", api.ProviderInput{
		Type:    "fake",
		Name:    "PrivateFallback",
		Enabled: true,
		UseMode: api.ProviderUseFallback,
		Config:  map[string]any{"requireKey": true},
		Secrets: map[string]string{"apiKey": "sk-keymode-secret"},
	}, []*http.Cookie{mCookie}, nil)
	if recCreate.Code != http.StatusOK {
		t.Fatalf("create = %d %s", recCreate.Code, recCreate.Body.String())
	}
	if strings.Contains(recCreate.Body.String(), "sk-keymode-secret") {
		t.Fatal("secret echoed in key-mode provider response")
	}
	var list api.ProvidersResponse
	json.Unmarshal(recCreate.Body.Bytes(), &list)
	if !list.EncryptionAvailable || len(list.Instances) != 1 || !list.Instances[0].HasSecrets || list.Instances[0].UseMode != api.ProviderUseFallback {
		t.Fatalf("key-mode providers list = %+v", list)
	}
	instID := list.Instances[0].ID

	// Inject a runtime instance set where the created instance fails with ErrAuth alongside a healthy provider.
	env.srv.search.AttachUsageStore(env.st)
	env.srv.search.SetInstances([]provider.Instance{
		{ID: 99, Name: "Healthy", Type: "fake", UseMode: api.ProviderUseAlways, Provider: &fakeProvider{}},
		{ID: instID, Name: "PrivateFallback", Type: "fake", UseMode: api.ProviderUseAlways, Provider: errAuthProvider{}},
	})

	// Profile search must redact both instance name and auth error detail in Degraded.
	recSearch := env.do("GET", "/api/search?q=hello", nil, []*http.Cookie{pCookie}, nil)
	if recSearch.Code != http.StatusOK {
		t.Fatalf("search = %d %s", recSearch.Code, recSearch.Body.String())
	}
	var sr api.SearchResponse
	json.Unmarshal(recSearch.Body.Bytes(), &sr)
	if len(sr.Degraded) != 1 || sr.Degraded[0] != (api.Degraded{Provider: "fake", Reason: "unavailable"}) {
		t.Fatalf("profile degraded leaked detail: %+v", sr.Degraded)
	}
	if strings.Contains(recSearch.Body.String(), "API key rejected") || strings.Contains(recSearch.Body.String(), "PrivateFallback") {
		t.Fatalf("profile response leaked operator detail: %s", recSearch.Body.String())
	}

	// Admin /manage/api/providers sees the full "API key rejected" status message and usage counters.
	recList := env.do("GET", "/manage/api/providers", nil, []*http.Cookie{mCookie}, nil)
	if recList.Code != http.StatusOK {
		t.Fatalf("manage list = %d %s", recList.Code, recList.Body.String())
	}
	var manageList api.ProvidersResponse
	json.Unmarshal(recList.Body.Bytes(), &manageList)
	if len(manageList.Instances) != 1 || manageList.Instances[0].Status.State != api.ProviderStateError || manageList.Instances[0].Status.Message != "API key rejected" {
		t.Fatalf("manage status = %+v, want API key rejected", manageList.Instances)
	}
	if manageList.Instances[0].Usage == nil || manageList.Instances[0].Usage.Today.Requests != 1 || manageList.Instances[0].Usage.Today.AuthErrors != 1 {
		t.Fatalf("manage usage = %+v, want 1 request / 1 auth error", manageList.Instances[0].Usage)
	}
}
