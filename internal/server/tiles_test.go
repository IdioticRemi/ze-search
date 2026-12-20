package server

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/tiles"
)

func testTilePNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

type fakeTileGetter struct{}

func (fakeTileGetter) Get(context.Context, string) ([]byte, http.Header, error) {
	return testTilePNG(), http.Header{"Content-Type": {"image/png"}, "Cache-Control": {"public, max-age=3600"}}, nil
}

type funcTileGetter func(context.Context, string) ([]byte, http.Header, error)

func (f funcTileGetter) Get(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	return f(ctx, rawURL)
}

func TestTileEndpointNoneMode(t *testing.T) {
	srv, h := newNoneModeMatrixServer(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	pngData := testTilePNG()
	var calls atomic.Int32
	srv.tiles = tiles.New(funcTileGetter(func(_ context.Context, rawURL string) ([]byte, http.Header, error) {
		n := calls.Add(1)
		switch rawURL {
		case "https://tile.openstreetmap.org/0/0/0.png":
			return pngData, http.Header{"Content-Type": {"image/png"}, "Cache-Control": {"public, max-age=3600"}}, nil
		case "https://tile.openstreetmap.org/1/0/0.png":
			return pngData, http.Header{"Content-Type": {"image/png"}, "Cache-Control": {"no-store"}}, nil
		case "https://tile.openstreetmap.org/2/1/1.png":
			if n == 3 {
				return nil, nil, &fetch.StatusError{StatusCode: http.StatusTooManyRequests}
			}
			return pngData, http.Header{"Content-Type": {"image/png"}}, nil
		default:
			return nil, nil, &fetch.StatusError{StatusCode: http.StatusNotFound}
		}
	}), func() time.Time { return now })

	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec
	}

	cross := httptest.NewRequest("GET", "/api/tiles/0/0/0", nil)
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	blocked := httptest.NewRecorder()
	h.ServeHTTP(blocked, cross)
	if blocked.Code != http.StatusForbidden || calls.Load() != 0 {
		t.Fatalf("cross-site request: code=%d calls=%d", blocked.Code, calls.Load())
	}

	// Valid tile: cached in shared cache and private browser cache.
	rec := get("/api/tiles/0/0/0")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tiles/0/0/0 = %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=3600" {
		t.Errorf("Cache-Control = %q, want private, max-age=3600", cc)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp != "default-src 'none'; sandbox" {
		t.Errorf("CSP = %q", csp)
	}
	if !bytes.Equal(rec.Body.Bytes(), pngData) {
		t.Error("body did not match PNG bytes")
	}

	// Second request hits shared cache.
	if rec2 := get("/api/tiles/0/0/0"); rec2.Code != http.StatusOK || calls.Load() != 1 {
		t.Fatalf("cache hit: code=%d calls=%d", rec2.Code, calls.Load())
	}

	// Upstream no-store stays private, no-store.
	if rec := get("/api/tiles/1/0/0"); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("no-store tile: code=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	// Invalid coordinates rejected without hitting upstream.
	before := calls.Load()
	for _, bad := range []string{
		"/api/tiles/20/0/0",
		"/api/tiles/0/0/0.png",
		"/api/tiles/01/0/0",
		"/api/tiles/1/2/0",
	} {
		rec := get(bad)
		if rec.Code != http.StatusBadRequest || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("GET %s = %d cc=%q, want 400 no-store", bad, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	if calls.Load() != before {
		t.Fatalf("invalid coords triggered upstream call")
	}

	// Failure is not cached; next request retries and succeeds.
	failRec := get("/api/tiles/2/1/1")
	if failRec.Code != http.StatusServiceUnavailable || failRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("first 2/1/1 = %d cc=%q, want 503 no-store", failRec.Code, failRec.Header().Get("Cache-Control"))
	}
	okRec := get("/api/tiles/2/1/1")
	if okRec.Code != http.StatusOK || !bytes.Equal(okRec.Body.Bytes(), pngData) {
		t.Fatalf("retry 2/1/1 = %d", okRec.Code)
	}
	if cc := okRec.Header().Get("Cache-Control"); cc != "private, max-age=604800" {
		t.Errorf("default 7d tile Cache-Control = %q, want private, max-age=604800", cc)
	}

	// Disabled Maps tab returns 404 without hitting upstream.
	off := []api.Vertical{api.VerticalMaps}
	srv.tabsOff.Store(&off)
	before = calls.Load()
	rec = get("/api/tiles/0/0/0")
	if rec.Code != http.StatusNotFound || responseErrorCode(rec) != "vertical_disabled" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("disabled maps = %d %s cc=%q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	if calls.Load() != before {
		t.Fatalf("disabled maps triggered upstream call")
	}

	// Log path redaction.
	if got := safeLogPath("/api/tiles/12/2048/1024"); got != "/api/tiles/{z}/{x}/{y}" {
		t.Errorf("safeLogPath = %q", got)
	}
}

func TestTileEndpointKeyMode(t *testing.T) {
	env := newKeyModeEnv(t, "https://search.example")
	pngData := testTilePNG()
	var calls atomic.Int32
	env.srv.tiles = tiles.New(funcTileGetter(func(context.Context, string) ([]byte, http.Header, error) {
		calls.Add(1)
		return pngData, http.Header{"Content-Type": {"image/png"}, "Cache-Control": {"public, max-age=3600"}}, nil
	}), time.Now)

	recOwner := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindOwner,
		Token: env.boot.OwnerClaimToken,
	}, nil, nil)
	if recOwner.Code != http.StatusOK {
		t.Fatalf("redeem owner = %d", recOwner.Code)
	}
	profileCookie := findCookie(recOwner.Result().Cookies(), profileCookieHTTPS)

	if rec := env.do("GET", "/api/tiles/0/0/0?_p=stale", nil, []*http.Cookie{profileCookie}, nil); rec.Code != http.StatusNotFound || calls.Load() != 0 {
		t.Fatalf("stale profile: code=%d calls=%d", rec.Code, calls.Load())
	}

	rec := env.do("GET", "/api/tiles/0/0/0", nil, []*http.Cookie{profileCookie}, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("profile = %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("key mode Cache-Control = %q, want private, no-store", cc)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	// A second profile cannot probe the first profile's cache.
	inv, _, err := env.st.CreateInvite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	recInv := env.do("POST", "/api/auth/claim/redeem", api.ClaimRedeemRequest{
		Kind:  secrets.ClaimKindInvite,
		Token: inv,
	}, nil, nil)
	cookieB := findCookie(recInv.Result().Cookies(), profileCookieHTTPS)
	if recB := env.do("GET", "/api/tiles/0/0/0", nil, []*http.Cookie{cookieB}, nil); recB.Code != http.StatusOK || calls.Load() != 2 {
		t.Fatalf("second profile: code=%d calls=%d", recB.Code, calls.Load())
	}
}
