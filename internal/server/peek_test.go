package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

type peekGetter struct {
	calls int
	err   error
}

func (g *peekGetter) GetPrefix(_ context.Context, u string, _ func(string) bool, _ fetch.RedirectCheck) (fetch.PrefixResponse, error) {
	g.calls++
	if g.err != nil {
		return fetch.PrefixResponse{}, g.err
	}
	b, err := os.ReadFile("../pages/testdata/reader.html")
	return fetch.PrefixResponse{Body: b, Header: http.Header{"Content-Type": {"text/html"}}, FinalURL: u}, err
}

func peekResults(t *testing.T, rec *httptest.ResponseRecorder) []api.Result {
	t.Helper()
	var resp api.SearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("search: %d %v", rec.Code, err)
	}
	return resp.Results
}

func peekBody(u, sig string) string {
	b, _ := json.Marshal(api.PeekRequest{URL: u, Signature: sig})
	return string(b)
}

func TestPeekEndpoint(t *testing.T) {
	srv, h := newNoneModeMatrixServer(t)
	get := &peekGetter{}
	srv.peek = pages.NewPeeker(get)

	// Searching signs Web and News addresses, and fetches nothing.
	var web api.Result
	for _, q := range []string{"/api/search?q=cats", "/api/search?q=cats&type=news"} {
		results := peekResults(t, do(h, "GET", q, "", nil))
		if len(results) == 0 || results[0].Peek == "" {
			t.Fatalf("%s: results are not signed", q)
		}
		web = results[0]
	}
	for _, r := range peekResults(t, do(h, "GET", "/api/search?q=cats&type=images", "", nil)) {
		if r.Peek != "" {
			t.Error("image results must not be signed")
		}
	}
	if get.calls != 0 {
		t.Fatalf("searching fetched %d pages", get.calls)
	}

	// Refused before any fetch.
	for name, c := range map[string]struct {
		body string
		hdr  map[string]string
		want int
	}{
		"unsigned":      {peekBody(web.URL, ""), sameOriginHdr, http.StatusBadRequest},
		"forged":        {peekBody(web.URL, "forged"), sameOriginHdr, http.StatusForbidden},
		"other address": {peekBody("https://evil.example/", web.Peek), sameOriginHdr, http.StatusForbidden},
		"cross-site":    {peekBody(web.URL, web.Peek), map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		"unknown field": {`{"url":"x","signature":"y","follow":true}`, sameOriginHdr, http.StatusBadRequest},
	} {
		if rec := do(h, "POST", "/api/peek", c.body, c.hdr); rec.Code != c.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, c.want)
		}
	}
	if get.calls != 0 {
		t.Fatalf("refused requests fetched %d pages", get.calls)
	}

	// A timeout is explained; the next press succeeds.
	get.err = context.DeadlineExceeded
	if rec := do(h, "POST", "/api/peek", peekBody(web.URL, web.Peek), sameOriginHdr); rec.Code != http.StatusUnprocessableEntity || responseErrorCode(rec) != "timeout" {
		t.Errorf("timeout: %d %s", rec.Code, rec.Body)
	}
	get.err = nil
	rec := do(h, "POST", "/api/peek", peekBody(web.URL, web.Peek), sameOriginHdr)
	var article api.PeekArticle
	if err := json.Unmarshal(rec.Body.Bytes(), &article); err != nil || rec.Code != http.StatusOK || len(article.Blocks) == 0 {
		t.Fatalf("peek: %d %v", rec.Code, err)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	if strings.Contains(rec.Body.String(), "javascript:") {
		t.Error("an unsafe link reached the response")
	}

	// A tab opened before the setting existed can't undo an opt-out.
	calls := get.calls
	if rec := do(h, "PUT", "/api/prefs", `{"safeSearch":0,"language":"auto","peek":false}`, sameOriginHdr); rec.Code != http.StatusOK {
		t.Fatalf("opt out: %d", rec.Code)
	}
	do(h, "PUT", "/api/prefs", `{"safeSearch":1,"language":"auto"}`, sameOriginHdr)
	if rec := do(h, "POST", "/api/peek", peekBody(web.URL, web.Peek), sameOriginHdr); responseErrorCode(rec) != "peek_disabled" || get.calls != calls {
		t.Errorf("turned off: %d %s", rec.Code, rec.Body)
	}
}

func TestPeekKeyModeIsolationAndPrivacy(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	get := &peekGetter{}
	env.srv.peek = pages.NewPeeker(get)

	redeem := func(kind, token string) (api.IssuedKeyResponse, []*http.Cookie) {
		rec := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{Kind: kind, Token: token}, nil, nil)
		var out api.IssuedKeyResponse
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out, []*http.Cookie{findCookie(rec.Result().Cookies(), profileCookieHTTPS)}
	}
	a, cookieA := redeem(secrets.ClaimKindOwner, env.boot.OwnerClaimToken)
	invite, _, _ := env.st.CreateInvite(t.Context())
	b, cookieB := redeem(secrets.ClaimKindInvite, invite)
	hdrA := map[string]string{profileHeaderName: a.ProfileID}
	hdrB := map[string]string{profileHeaderName: b.ProfileID}

	result := peekResults(t, env.do("GET", "/api/search?q=cats", nil, cookieA, nil))[0]
	in := api.PeekRequest{URL: result.URL, Signature: result.Peek}

	// Off until each profile turns it on.
	if rec := env.do("POST", "/api/peek", in, cookieA, hdrA); responseErrorCode(rec) != "peek_disabled" {
		t.Fatalf("default: %d %s", rec.Code, rec.Body)
	}
	on := map[string]any{"safeSearch": 0, "language": "auto", "peek": true}
	for _, rec := range []*httptest.ResponseRecorder{
		env.do("PUT", "/api/prefs", on, cookieA, hdrA), env.do("PUT", "/api/prefs", on, cookieB, hdrB),
	} {
		if rec.Code != http.StatusOK {
			t.Fatalf("opt in: %d %s", rec.Code, rec.Body)
		}
	}

	if rec := env.do("POST", "/api/peek", in, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", rec.Code)
	}
	if rec := env.do("POST", "/api/peek", in, cookieB, hdrB); rec.Code != http.StatusForbidden || responseErrorCode(rec) != "invalid_signature" {
		t.Errorf("another profile's address: %d %s", rec.Code, rec.Body)
	}
	if get.calls != 0 {
		t.Fatalf("refused requests fetched %d pages", get.calls)
	}
	if rec := env.do("POST", "/api/peek", in, cookieA, hdrA); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "tidal bulge") {
		t.Fatalf("peek: %d %s", rec.Code, rec.Body)
	}

	// Neither the address nor the text reaches the logs or the data directory.
	host := strings.TrimPrefix(result.URL, "https://")
	if logs := env.logBuf.String(); strings.Contains(logs, host) || strings.Contains(logs, "tidal bulge") {
		t.Error("peeking logged the address or the page text")
	}
	files, _ := filepath.Glob(filepath.Join(env.dir, "*"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if strings.Contains(string(data), host) || strings.Contains(string(data), "tidal bulge") {
			t.Errorf("%s holds the address or the page text", filepath.Base(f))
		}
	}
}
