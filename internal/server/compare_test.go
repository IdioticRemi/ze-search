package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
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
)

type compareHTTPStub struct {
	results []api.Result
	err     error
	calls   int
}

func (c *compareHTTPStub) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb}
}

func (c *compareHTTPStub) Search(_ context.Context, _ provider.Query) (*provider.Response, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	return &provider.Response{Results: c.results}, nil
}

func TestCompareEndpointsNoSecretsNoQueryLogsAndKeyModeRedaction(t *testing.T) {
	var logs bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prevLogger)

	p1 := &compareHTTPStub{results: []api.Result{
		{ID: "a1", Kind: api.ResultKindWeb, Title: "Shared", URL: "https://shared.example/doc?utm_source=x", Host: "shared.example", Sources: []api.Source{{Provider: "searxng"}}},
		{ID: "a2", Kind: api.ResultKindWeb, Title: "Blocked", URL: "https://blocked.example/x", Host: "blocked.example", Sources: []api.Source{{Provider: "searxng"}}},
	}}
	p2 := &compareHTTPStub{err: errors.New("http://internal-secret:9999?apikey=SUPERSECRET")}

	keyEnv := newKeyModeEnv(t, "https://search.example")
	keyEnv.srv.search.SetInstances([]provider.Instance{
		{ID: 1, Name: "Private SearXNG Alpha", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: p1},
		{ID: 2, Name: "Private SearXNG Beta", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: p2},
	})

	ctx := context.Background()
	recOwner := keyEnv.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindOwner,
		Token: keyEnv.boot.OwnerClaimToken,
	}, nil, nil)
	if recOwner.Code != http.StatusOK {
		t.Fatalf("redeem owner = %d %s", recOwner.Code, recOwner.Body.String())
	}
	var issued api.IssuedKeyResponse
	if err := json.Unmarshal(recOwner.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	cookie := findCookie(recOwner.Result().Cookies(), profileCookieHTTPS)
	profHdr := map[string]string{profileHeaderName: issued.ProfileID}

	if _, err := keyEnv.st.UpsertDomainRule(ctx, store.OwnerID, "blocked.example", api.DomainActionBlock); err != nil {
		t.Fatal(err)
	}

	// List sources: must redact custom instance names and never leak private metadata.
	srcRec := keyEnv.do("GET", "/api/compare/sources", nil, []*http.Cookie{cookie}, profHdr)
	if srcRec.Code != http.StatusOK {
		t.Fatalf("GET /api/compare/sources = %d %s", srcRec.Code, srcRec.Body.String())
	}
	if strings.Contains(srcRec.Body.String(), "Private SearXNG") {
		t.Fatalf("key-mode sources leaked instance name: %s", srcRec.Body.String())
	}
	var srcs api.CompareSourcesResponse
	if err := json.Unmarshal(srcRec.Body.Bytes(), &srcs); err != nil {
		t.Fatal(err)
	}
	if len(srcs.Sources) != 2 || srcs.Sources[0].Label != "SearXNG 1" || srcs.Sources[1].Label != "SearXNG 2" {
		t.Fatalf("unexpected key-mode sources: %+v", srcs.Sources)
	}

	secretQuery := "ultra-secret-query-phrase-9482"
	cmpRec := keyEnv.do("POST", "/api/compare", api.CompareRequest{
		Q:         secretQuery,
		SourceIDs: []string{srcs.Sources[0].ID, srcs.Sources[1].ID},
	}, []*http.Cookie{cookie}, profHdr)
	if cmpRec.Code != http.StatusOK {
		t.Fatalf("POST /api/compare = %d %s", cmpRec.Code, cmpRec.Body.String())
	}
	body := cmpRec.Body.String()
	for _, forbidden := range []string{"internal-secret", "SUPERSECRET", "Private SearXNG", "paywallCheck"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("compare response leaked %q: %s", forbidden, body)
		}
	}
	if strings.Contains(logs.String(), secretQuery) || strings.Contains(logs.String(), "SUPERSECRET") {
		t.Fatalf("logs leaked query or secret: %s", logs.String())
	}
	if got := cmpRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	var resp api.CompareResponse
	if err := json.Unmarshal(cmpRec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Sources[0].Hidden != 1 || len(resp.Sources[0].Results) != 1 {
		t.Errorf("site rule block did not apply in compare handler: %+v", resp.Sources[0])
	}
	if resp.Sources[1].State != api.CompareSourceError || resp.Sources[1].Message != "unavailable" {
		t.Errorf("key-mode error not redacted: %+v", resp.Sources[1])
	}

	// Invalid source ID returns 400 invalid_source.
	badRec := keyEnv.do("POST", "/api/compare", api.CompareRequest{
		Q:         "hello",
		SourceIDs: []string{"does-not-exist"},
	}, []*http.Cookie{cookie}, profHdr)
	if badRec.Code != http.StatusBadRequest || responseErrorCode(badRec) != "invalid_source" {
		t.Fatalf("bad source = %d %s, want 400 invalid_source", badRec.Code, badRec.Body.String())
	}

	// Direct compare URL with !ai must serve the SPA shell (no redirect to ordinary search/AI).
	aiReq := httptest.NewRequest(http.MethodGet, "/search?q=%21ai+rust+axum&compare=1", nil)
	aiReq.AddCookie(cookie)
	aiRec := httptest.NewRecorder()
	keyEnv.h.ServeHTTP(aiRec, aiReq)
	if aiRec.Code != http.StatusOK {
		t.Fatalf("GET /search?q=%%21ai+rust+axum&compare=1 = %d (Location=%q), want 200", aiRec.Code, aiRec.Header().Get("Location"))
	}
}

func TestCompareNoneModeShowsInstanceNames(t *testing.T) {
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
	imgs := imgproxy.New(bytes.Repeat([]byte{3}, 32), fakeImages{}, fakeImages{})
	pw := paywall.New(&countingPaywallGetter{}, time.Now)
	rs := rates.New(st, keyModeFakeRates{}, time.Now)
	sr := search.NewService([]provider.Instance{
		{ID: 1, Name: "Main SearXNG", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: &compareHTTPStub{}},
		{ID: 2, Name: "Alt SearXNG", Type: "searxng", UseMode: api.ProviderUseFallback, Provider: &compareHTTPStub{}},
	})
	srv, err := New(cfg, st, nil, sr, favicon.NewService(st), aiSvc, imgs, rs, pages.New(fakePages{}), pw, assets)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/compare/sources", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/compare/sources = %d %s", rec.Code, rec.Body.String())
	}
	var srcs api.CompareSourcesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &srcs); err != nil {
		t.Fatal(err)
	}
	if srcs.Sources[0].Label != "Main SearXNG" || srcs.Sources[1].Label != "Alt SearXNG" {
		t.Fatalf("none-mode labels mismatch: %+v", srcs.Sources)
	}
	if !srcs.Sources[0].DefaultSelected || srcs.Sources[1].DefaultSelected {
		t.Fatalf("fallback defaultSelected mismatch: %+v", srcs.Sources)
	}
}
