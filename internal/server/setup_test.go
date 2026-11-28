package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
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
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/setup"
	"github.com/IdioticRemi/ze-search/internal/store"
)

var setupAssets = fstest.MapFS{
	"index.html":        {Data: []byte(`<html><head><script id="ze-boot">1</script></head></html>`)},
	"assets/app-abc.js": {Data: []byte("x")},
}

// setupEnv is a server in first-run setup mode with a freshly printed link.
type setupEnv struct {
	t       *testing.T
	dir     string
	st      *store.Store
	srv     *Server
	h       http.Handler
	origin  string
	now     time.Time
	link    string
	session *http.Cookie
}

func newSetupEnv(t *testing.T, mode config.AuthMode) *setupEnv {
	t.Helper()
	ctx := context.Background()
	e := &setupEnv{t: t, dir: t.TempDir(), now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	cfg := &config.Config{Auth: mode, DataDir: e.dir, SearXNGURL: "http://searxng:8080"}
	var box *secrets.Box
	switch mode {
	case config.AuthKey:
		e.origin = "https://search.example"
		st, _, err := store.OpenKeyMode(ctx, store.KeyModeOptions{DataDir: e.dir, SecretKey: testKeyModeMaster, SuppressBootstrapClaim: true})
		if err != nil {
			t.Fatal(err)
		}
		e.st, box = st, st.Keyring().InstallBox()
	default:
		e.origin = "http://example.com"
		st, err := store.Open(ctx, e.dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.RecordAuthModeNone(ctx); err != nil {
			t.Fatal(err)
		}
		e.st = st
	}
	t.Cleanup(func() { e.st.Close() })
	cfg.PublicURL, _ = url.Parse(e.origin)
	aiSvc, err := ai.NewService(ctx, e.st, box)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, e.st, box, search.NewService(nil), favicon.NewService(e.st), aiSvc,
		imgproxy.New(bytes.Repeat([]byte{7}, 32), fakeImages{}, fakeImages{}), rates.New(e.st, &fakeRates{}, time.Now),
		pages.New(fakePages{}), paywall.New(&fakePaywallFetcher{}, time.Now), setupAssets)
	if err != nil {
		t.Fatal(err)
	}
	srv.EnableSetup(SetupOptions{DataDir: e.dir, AuthFromEnv: true, Now: func() time.Time { return e.now }})
	e.srv, e.h = srv, srv.Handler()
	if e.link, _, err = setup.IssueLink(e.dir, e.origin, e.now); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *setupEnv) do(method, target string, body any, hdr map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, e.origin+target, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", e.origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if e.session != nil {
		req.AddCookie(e.session)
	}
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *setupEnv) signIn() {
	e.t.Helper()
	rec := e.do("POST", "/setup/api/session", api.SetupSessionRequest{Token: e.link}, nil)
	if rec.Code != http.StatusNoContent {
		e.t.Fatalf("session = %d %s", rec.Code, rec.Body)
	}
	e.session = findCookie(rec.Result().Cookies(), setupCookieHTTP)
	if e.session == nil {
		e.session = findCookie(rec.Result().Cookies(), setupCookieHTTPS)
	}
	if e.session == nil {
		e.t.Fatal("no setup cookie")
	}
}

func (e *setupEnv) state() api.SetupState {
	e.t.Helper()
	rec := e.do("GET", "/setup/api/state", nil, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("state = %d %s", rec.Code, rec.Body)
	}
	var st api.SetupState
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		e.t.Fatal(err)
	}
	return st
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body api.ErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Code
}

func TestSetupGateWhilePending(t *testing.T) {
	e := newSetupEnv(t, config.AuthNone)
	cases := []struct {
		method, path string
		status       int
		code         string
		location     string
	}{
		{"GET", "/healthz", 200, "", ""},
		{"GET", "/setup", 200, "", ""},
		{"GET", "/assets/app-abc.js", 200, "", ""},
		{"GET", "/api/search?q=x", 503, "setup_in_progress", ""},
		{"GET", "/api/auth/session", 503, "setup_in_progress", ""},
		{"GET", "/manage/api/providers", 503, "setup_in_progress", ""},
		{"GET", "/suggest?q=x", 503, "setup_in_progress", ""},
		{"GET", "/opensearch.xml", 503, "setup_in_progress", ""},
		{"POST", "/api/providers", 503, "setup_in_progress", ""},
		{"GET", "/", 303, "", "/setup"},
		{"GET", "/search?q=x", 303, "", "/setup"},
		{"GET", "/settings", 303, "", "/setup"},
		{"GET", "/manage", 303, "", "/setup"},
	}
	for _, c := range cases {
		rec := e.do(c.method, c.path, nil, nil)
		if rec.Code != c.status || errCode(t, rec) != c.code || rec.Header().Get("Location") != c.location {
			t.Errorf("%s %s = %d %q %q, want %d %q %q", c.method, c.path, rec.Code, errCode(t, rec), rec.Header().Get("Location"), c.status, c.code, c.location)
		}
	}
	if cc := e.do("GET", "/setup", nil, nil).Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("/setup Cache-Control = %q", cc)
	}
}

func TestSetupSessionSecurity(t *testing.T) {
	e := newSetupEnv(t, config.AuthNone)

	if rec := e.do("GET", "/setup/api/state", nil, nil); rec.Code != 401 || errCode(t, rec) != "setup_unauthenticated" {
		t.Fatalf("state without session = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("POST", "/setup/api/session", api.SetupSessionRequest{Token: strings.Repeat("A", 43)}, nil); rec.Code != 401 || errCode(t, rec) != "setup_link_invalid" {
		t.Fatalf("wrong token = %d %s", rec.Code, rec.Body)
	}
	// CSRF: a cross-site page or a request without Origin can't open the link.
	for name, hdr := range map[string]map[string]string{
		"cross-site":     {"Sec-Fetch-Site": "cross-site"},
		"foreign origin": {"Origin": "http://evil.example", "Sec-Fetch-Site": ""},
		"no origin":      {"Origin": "", "Sec-Fetch-Site": ""},
	} {
		if rec := e.do("POST", "/setup/api/session", api.SetupSessionRequest{Token: e.link}, hdr); rec.Code != 403 {
			t.Errorf("%s session = %d %s", name, rec.Code, rec.Body)
		}
	}

	rec := e.do("POST", "/setup/api/session", api.SetupSessionRequest{Token: e.link}, nil)
	if rec.Code != 204 {
		t.Fatalf("session = %d %s", rec.Code, rec.Body)
	}
	c := findCookie(rec.Result().Cookies(), setupCookieHTTP)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/setup" || c.Value == e.link {
		t.Fatalf("setup cookie = %+v", c)
	}
	e.session = c

	// The link works once, even for the browser that opened it.
	if rec := e.do("POST", "/setup/api/session", api.SetupSessionRequest{Token: e.link}, nil); rec.Code != 401 {
		t.Fatalf("reused link = %d", rec.Code)
	}
	if st := e.state(); st.Step != api.SetupStepProviders || st.AuthMode != "none" || st.SearxngURL != "http://searxng:8080" {
		t.Fatalf("state = %+v", st)
	}
	// Mutations need Origin too, even with the cookie.
	host := strings.TrimPrefix(strings.TrimPrefix(e.origin, "https://"), "http://")
	for name, c := range map[string]struct {
		hdr  map[string]string
		want int
	}{
		"no origin": {map[string]string{"Origin": "", "Sec-Fetch-Site": ""}, 403},
		// A reverse proxy that rewrites Host: the browser's verdict decides.
		"proxied same-origin":      {map[string]string{"Origin": "https://public.example", "Sec-Fetch-Site": "same-origin"}, 200},
		"foreign origin, no fetch": {map[string]string{"Origin": "https://public.example", "Sec-Fetch-Site": ""}, 403},
		"non-http origin":          {map[string]string{"Origin": "ftp://" + host, "Sec-Fetch-Site": ""}, 403},
	} {
		if rec := e.do("PUT", "/setup/api/progress", api.SetupProgressInput{Step: api.SetupStepProviders}, c.hdr); rec.Code != c.want {
			t.Errorf("progress %s = %d, want %d", name, rec.Code, c.want)
		}
	}

	e.now = e.now.Add(setup.SessionTTL)
	if rec := e.do("GET", "/setup/api/state", nil, nil); rec.Code != 401 {
		t.Fatalf("expired session = %d", rec.Code)
	}
}

func TestSetupRateLimited(t *testing.T) {
	e := newSetupEnv(t, config.AuthNone)
	limited := false
	for i := 0; i < 200 && !limited; i++ {
		limited = e.do("POST", "/setup/api/session", api.SetupSessionRequest{Token: strings.Repeat("B", 43)}, nil).Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("setup session guesses were never rate limited")
	}
}

func TestSetupFlowNoneResumesAndCloses(t *testing.T) {
	e := newSetupEnv(t, config.AuthNone)
	e.signIn()

	if rec := e.do("PUT", "/setup/api/progress", api.SetupProgressInput{Step: api.SetupStepProfile}, nil); rec.Code != 400 {
		t.Fatalf("profile step in none mode = %d", rec.Code)
	}
	rec := e.do("POST", "/setup/api/providers", api.ProviderInput{Type: "fake", Name: "Fake", Enabled: true}, nil)
	if rec.Code != 200 {
		t.Fatalf("add provider = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("PUT", "/setup/api/tabs", api.TabSettingsInput{Disabled: []api.Vertical{api.VerticalNews}}, nil); rec.Code != 200 {
		t.Fatalf("tabs = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("PUT", "/setup/api/progress", api.SetupProgressInput{Step: api.SetupStepAI}, nil); rec.Code != 200 {
		t.Fatalf("progress = %d %s", rec.Code, rec.Body)
	}
	// A refresh (or restart) resumes at the stored step.
	if st := e.state(); st.Step != api.SetupStepAI {
		t.Fatalf("resumed step = %q", st.Step)
	}

	if rec := e.do("POST", "/setup/api/complete", nil, nil); rec.Code != 204 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body)
	}
	if ok, _ := setup.Pending(e.dir); ok {
		t.Fatal("setup file kept after completion")
	}
	if state, _ := store.ReadDirState(context.Background(), e.dir); !state.SetupCompleted || state.AuthMode != "none" {
		t.Fatalf("dir state = %+v", state)
	}
	// Setup endpoints are gone for good; the app is open.
	for _, c := range []struct{ method, path string }{
		{"GET", "/setup/api/state"}, {"POST", "/setup/api/session"}, {"GET", "/setup/api/providers"},
		{"POST", "/setup/api/complete"}, {"PUT", "/setup/api/tabs"},
	} {
		if rec := e.do(c.method, c.path, map[string]string{}, nil); rec.Code != 404 || errCode(t, rec) != "setup_complete" {
			t.Errorf("%s %s after completion = %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if rec := e.do("GET", "/setup", nil, nil); rec.Code != 303 || rec.Header().Get("Location") != "/" {
		t.Fatalf("/setup after completion = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := e.do("GET", "/api/tabs", nil, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"disabled":["news"]`) {
		t.Fatalf("tabs after setup = %d %s", rec.Code, rec.Body)
	}
}

func TestSetupFlowKeyIssuesOwnerKey(t *testing.T) {
	e := newSetupEnv(t, config.AuthKey)
	e.signIn()
	st := e.state()
	if st.Step != api.SetupStepProfile || st.ProfileClaimed || st.OwnerProfileID == "" {
		t.Fatalf("initial key state = %+v", st)
	}
	if rec := e.do("PUT", "/setup/api/progress", api.SetupProgressInput{Step: api.SetupStepProviders}, nil); rec.Code != 409 {
		t.Fatalf("skipping the profile = %d", rec.Code)
	}
	if rec := e.do("POST", "/setup/api/complete", nil, nil); rec.Code != 409 {
		t.Fatalf("completing without a profile = %d", rec.Code)
	}

	rec := e.do("POST", "/setup/api/profile", api.SetupProfileRequest{}, nil)
	if rec.Code != 200 {
		t.Fatalf("profile = %d %s", rec.Code, rec.Body)
	}
	var issued api.IssuedKeyResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &issued)
	if issued.ProfileID != st.OwnerProfileID || !secrets.ValidBearerKey(issued.AccountKey) {
		t.Fatalf("issued = %+v", issued)
	}
	profileCookie := findCookie(rec.Result().Cookies(), profileCookieHTTPS)
	if profileCookie == nil {
		t.Fatal("no profile session after issuing the key")
	}
	// A double submit can't silently revoke the key just shown.
	if rec := e.do("POST", "/setup/api/profile", api.SetupProfileRequest{}, nil); rec.Code != 409 || errCode(t, rec) != "key_already_issued" {
		t.Fatalf("second issue = %d %s", rec.Code, rec.Body)
	}
	saved := true
	if rec := e.do("PUT", "/setup/api/progress", api.SetupProgressInput{Step: api.SetupStepProviders, KeySaved: &saved}, nil); rec.Code != 200 {
		t.Fatalf("progress = %d %s", rec.Code, rec.Body)
	}
	if st := e.state(); !st.ProfileClaimed || !st.KeySaved || st.Step != api.SetupStepProviders {
		t.Fatalf("after save = %+v", st)
	}
	if rec := e.do("POST", "/setup/api/complete", nil, nil); rec.Code != 204 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body)
	}
	// The browser that ran setup is signed in to the owner profile, and the key works.
	req := httptest.NewRequest("GET", e.origin+"/api/auth/session", nil)
	req.AddCookie(profileCookie)
	got := httptest.NewRecorder()
	e.h.ServeHTTP(got, req)
	if !strings.Contains(got.Body.String(), `"authenticated":true`) {
		t.Fatalf("session after setup = %s", got.Body)
	}
	if _, err := e.st.LoginProfileWithKey(context.Background(), issued.AccountKey); err != nil {
		t.Fatalf("issued key can't sign in: %v", err)
	}
}

func TestSetupClosedOnExistingInstall(t *testing.T) {
	h, _, _ := newTestServer(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/setup/api/state"}, {"POST", "/setup/api/session"}, {"POST", "/setup/api/auth-mode"},
	} {
		rec := do(h, c.method, c.path, `{"token":"x"}`, map[string]string{"Origin": "https://search.test", "Sec-Fetch-Site": "same-origin"})
		if rec.Code != 404 {
			t.Errorf("%s %s on an existing install = %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if rec := do(h, "GET", "/setup", "", nil); rec.Code != 303 || rec.Header().Get("Location") != "/" {
		t.Fatalf("/setup = %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/search?q=x", "", nil); rec.Code != 200 {
		t.Fatalf("search on an existing install = %d", rec.Code)
	}
}

func TestSetupOnlyServerChoosesAuthMode(t *testing.T) {
	for _, k := range []string{"ZE_PUBLIC_URL", "ZE_SECRET_KEY", "ZE_LISTEN", "ZE_ALLOW_INSECURE_HTTP"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	pub, _ := url.Parse("http://example.com")
	var chosen []config.AuthMode
	restarts := 0
	srv := NewSetupOnly(&config.Config{PublicURL: pub, DataDir: dir}, setupAssets, SetupOptions{
		DataDir:    dir,
		ChooseAuth: func(_ context.Context, m config.AuthMode) error { chosen = append(chosen, m); return nil },
		Restart:    func() { restarts++ },
	})
	link, _, err := setup.IssueLink(dir, "http://example.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e := &setupEnv{t: t, dir: dir, srv: srv, h: srv.Handler(), origin: "http://example.com", link: link}
	if rec := e.do("GET", "/api/search?q=x", nil, nil); rec.Code != 503 {
		t.Fatalf("api before auth choice = %d", rec.Code)
	}
	e.signIn()
	st := e.state()
	if st.Step != api.SetupStepAuth || st.AuthMode != "" {
		t.Fatalf("state = %+v", st)
	}
	var vars []string
	for _, is := range st.KeyModeIssues {
		vars = append(vars, is.Var)
	}
	if !slices.Equal(vars, []string{"ZE_PUBLIC_URL", "ZE_SECRET_KEY"}) {
		t.Fatalf("key issues = %v", vars)
	}
	if rec := e.do("GET", "/setup/api/providers", nil, nil); rec.Code != 404 {
		t.Fatalf("providers before auth choice = %d", rec.Code)
	}
	// Key mode never generates the secret: it waits for the environment.
	if rec := e.do("POST", "/setup/api/auth-mode", api.SetupAuthModeRequest{Mode: "key"}, nil); rec.Code != 409 || errCode(t, rec) != "key_mode_requirements" {
		t.Fatalf("key without env = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("POST", "/setup/api/auth-mode", api.SetupAuthModeRequest{Mode: "password"}, nil); rec.Code != 400 {
		t.Fatalf("unknown mode = %d", rec.Code)
	}
	if rec := e.do("POST", "/setup/api/auth-mode", api.SetupAuthModeRequest{Mode: "none"}, nil); rec.Code != 204 {
		t.Fatalf("none = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("POST", "/setup/api/auth-mode", api.SetupAuthModeRequest{Mode: "key"}, nil); rec.Code != 409 {
		t.Fatalf("second choice = %d", rec.Code)
	}
	if !slices.Equal(chosen, []config.AuthMode{config.AuthNone}) || restarts != 1 {
		t.Fatalf("chosen = %v restarts = %d", chosen, restarts)
	}
}

func TestInstallationTabs(t *testing.T) {
	h, _, st := newTestServer(t)
	same := map[string]string{"Origin": "https://search.test", "Sec-Fetch-Site": "same-origin"}
	verticals := func() []api.Vertical {
		var v api.VerticalsResponse
		_ = json.Unmarshal(do(h, "GET", "/api/verticals", "", nil).Body.Bytes(), &v)
		return v.Verticals
	}
	var tabs api.TabSettings
	_ = json.Unmarshal(do(h, "GET", "/api/tabs", "", nil).Body.Bytes(), &tabs)
	if len(tabs.Disabled) != 0 || !slices.Contains(tabs.Served, api.VerticalNews) {
		t.Fatalf("default tabs = %+v", tabs)
	}

	if rec := do(h, "PUT", "/api/tabs", `{"disabled":["web"]}`, same); rec.Code != 400 {
		t.Fatalf("disabling web = %d", rec.Code)
	}
	if rec := do(h, "PUT", "/api/tabs", `{"disabled":["news","videos"]}`, same); rec.Code != 200 {
		t.Fatalf("put tabs = %d %s", rec.Code, rec.Body)
	}
	if v := verticals(); slices.Contains(v, api.VerticalNews) || slices.Contains(v, api.VerticalVideos) || !slices.Contains(v, api.VerticalImages) {
		t.Fatalf("verticals with tabs off = %v", v)
	}
	if rec := do(h, "GET", "/api/search?q=x&type=news", "", nil); rec.Code != 404 || errCode(t, rec) != "vertical_disabled" {
		t.Fatalf("disabled tab search = %d %s", rec.Code, rec.Body)
	}
	if got, _ := st.DisabledVerticals(context.Background()); !slices.Equal(got, []api.Vertical{api.VerticalNews, api.VerticalVideos}) {
		t.Fatalf("stored = %v", got)
	}

	// Turning a tab back on works.
	if rec := do(h, "PUT", "/api/tabs", `{"disabled":["videos"]}`, same); rec.Code != 200 {
		t.Fatalf("re-enable = %d", rec.Code)
	}
	if !slices.Contains(verticals(), api.VerticalNews) {
		t.Fatal("news still off after turning it back on")
	}
	if rec := do(h, "GET", "/api/search?q=x&type=news", "", nil); rec.Code != 200 {
		t.Fatalf("re-enabled tab search = %d", rec.Code)
	}
}

func TestInstallationTabsKeyModeRoutes(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	if rec := env.do("GET", "/api/tabs", nil, nil, nil); rec.Code != 404 {
		t.Fatalf("/api/tabs in key mode = %d", rec.Code)
	}
	if rec := env.do("GET", "/manage/api/tabs", nil, nil, nil); rec.Code != 401 {
		t.Fatalf("/manage/api/tabs without a session = %d", rec.Code)
	}
	key, err := env.st.TakeManagementKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	login := env.do("POST", "/manage/api/login", api.KeyLoginRequest{Key: key}, nil, nil)
	mc := findCookie(login.Result().Cookies(), manageCookieHTTPS)
	if mc == nil {
		t.Fatalf("manage login = %d", login.Code)
	}
	if rec := env.do("PUT", "/manage/api/tabs", api.TabSettingsInput{Disabled: []api.Vertical{api.VerticalImages}}, []*http.Cookie{mc}, nil); rec.Code != 200 {
		t.Fatalf("manage put tabs = %d %s", rec.Code, rec.Body)
	}
	if got, _ := env.st.DisabledVerticals(context.Background()); !slices.Equal(got, []api.Vertical{api.VerticalImages}) {
		t.Fatalf("stored = %v", got)
	}
}
