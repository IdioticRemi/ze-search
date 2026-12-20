package tiles

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IdioticRemi/ze-search/internal/fetch"
)

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 120, G: 180, B: 240, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type funcGetter func(ctx context.Context, rawURL string) ([]byte, http.Header, error)

func (f funcGetter) Get(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	return f(ctx, rawURL)
}

func TestParseCoords(t *testing.T) {
	valid := []struct {
		zStr, xStr, yStr string
		z, x, y          int
	}{
		{"0", "0", "0", 0, 0, 0},
		{"1", "1", "0", 1, 1, 0},
		{"2", "3", "3", 2, 3, 3},
		{"19", "524287", "524287", 19, 524287, 524287},
	}
	for _, tc := range valid {
		z, x, y, ok := ParseCoords(tc.zStr, tc.xStr, tc.yStr)
		if !ok || z != tc.z || x != tc.x || y != tc.y {
			t.Errorf("ParseCoords(%q,%q,%q) = (%d,%d,%d,%v), want (%d,%d,%d,true)",
				tc.zStr, tc.xStr, tc.yStr, z, x, y, ok, tc.z, tc.x, tc.y)
		}
	}

	invalid := [][3]string{
		{"", "0", "0"},
		{"-1", "0", "0"},
		{"+0", "0", "0"},
		{"20", "0", "0"},
		{"0", "1", "0"},
		{"0", "0", "1"},
		{"1", "2", "0"},
		{"19", "524288", "0"},
		{"01", "0", "0"},
		{"1", "00", "0"},
		{"1", "0", "01"},
		{"0", "0", "0.png"},
		{"0", "0", " 0"},
		{"1", "a", "0"},
		{"99999999999999999999", "0", "0"},
	}
	for _, tc := range invalid {
		if z, x, y, ok := ParseCoords(tc[0], tc[1], tc[2]); ok {
			t.Errorf("ParseCoords(%q,%q,%q) = (%d,%d,%d,true), want false", tc[0], tc[1], tc[2], z, x, y)
		}
	}
}

func TestValidatePNG(t *testing.T) {
	validPNG := makePNG(t, 1, 1)
	bigPNG := makePNG(t, 257, 1)

	for _, hdr := range []http.Header{
		{},
		{"Content-Type": {"image/png"}},
		{"Content-Type": {"image/png; charset=binary"}},
	} {
		if err := validatePNG(validPNG, hdr); err != nil {
			t.Errorf("validatePNG(valid, %v) = %v, want nil", hdr, err)
		}
	}

	cases := []struct {
		name string
		data []byte
		hdr  http.Header
	}{
		{"wrong content-type", validPNG, http.Header{"Content-Type": {"text/html"}}},
		{"bad content-type", validPNG, http.Header{"Content-Type": {"image/svg+xml"}}},
		{"empty body", nil, http.Header{"Content-Type": {"image/png"}}},
		{"html body", []byte("<html>not a png</html>"), http.Header{"Content-Type": {"image/png"}}},
		{"svg body", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), http.Header{"Content-Type": {"image/png"}}},
		{"truncated png", validPNG[:16], http.Header{"Content-Type": {"image/png"}}},
		{"dim too large", bigPNG, http.Header{"Content-Type": {"image/png"}}},
		{"bytes too large", append(append([]byte{}, validPNG...), bytes.Repeat([]byte{0}, maxTileBytes)...), http.Header{"Content-Type": {"image/png"}}},
	}
	for _, tc := range cases {
		if err := validatePNG(tc.data, tc.hdr); !errors.Is(err, ErrInvalidTile) {
			t.Errorf("%s: validatePNG = %v, want ErrInvalidTile", tc.name, err)
		}
	}
}

func TestParseCacheTTL(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		hdr    http.Header
		want   time.Duration
		wantOK bool
	}{
		{"default 7d", http.Header{}, DefaultCacheTTL, true},
		{"public without max-age", http.Header{"Cache-Control": {"public"}}, DefaultCacheTTL, true},
		{"max-age", http.Header{"Cache-Control": {"public, max-age=3600"}}, time.Hour, true},
		{"quoted max-age", http.Header{"Cache-Control": {`max-age="120"`}}, 2 * time.Minute, true},
		{"max-age with age", http.Header{"Cache-Control": {"max-age=3600"}, "Age": {"600"}}, 50 * time.Minute, true},
		{"max-age exhausted by age", http.Header{"Cache-Control": {"max-age=60"}, "Age": {"60"}}, 0, false},
		{"s-maxage overrides max-age", http.Header{"Cache-Control": {"max-age=3600, s-maxage=120"}}, 2 * time.Minute, true},
		{"max-age clamped", http.Header{"Cache-Control": {"max-age=999999999"}}, MaxCacheTTL, true},
		{"max-age zero", http.Header{"Cache-Control": {"max-age=0"}}, 0, false},
		{"no-store", http.Header{"Cache-Control": {"no-store, max-age=3600"}}, 0, false},
		{"no-cache", http.Header{"Cache-Control": {"no-cache"}}, 0, false},
		{"private", http.Header{"Cache-Control": {"private, max-age=3600"}}, 0, false},
		{"expires future", http.Header{"Expires": {now.Add(2 * time.Hour).UTC().Format(http.TimeFormat)}}, 2 * time.Hour, true},
		{"expires with date", http.Header{
			"Date":    {now.Add(-time.Minute).UTC().Format(http.TimeFormat)},
			"Expires": {now.Add(time.Hour).UTC().Format(http.TimeFormat)},
		}, 61 * time.Minute, true},
		{"expires past", http.Header{"Expires": {now.Add(-time.Minute).UTC().Format(http.TimeFormat)}}, 0, false},
		{"expires invalid", http.Header{"Expires": {"0"}}, 0, false},
	}
	for _, tc := range tests {
		got, ok := parseCacheTTL(tc.hdr, now)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("%s: parseCacheTTL = (%v, %v), want (%v, %v)", tc.name, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestServiceFailureThenRetry(t *testing.T) {
	pngData := makePNG(t, 4, 4)
	var calls int
	svc := New(funcGetter(func(_ context.Context, rawURL string) ([]byte, http.Header, error) {
		calls++
		if calls == 1 {
			return []byte("not a png"), http.Header{"Content-Type": {"image/png"}}, nil
		}
		return pngData, http.Header{"Content-Type": {"image/png"}}, nil
	}), time.Now)

	if _, err := svc.Get(context.Background(), "", 2, 1, 1); !errors.Is(err, ErrInvalidTile) {
		t.Fatalf("first call: got %v, want ErrInvalidTile", err)
	}
	got, err := svc.Get(context.Background(), "", 2, 1, 1)
	if err != nil || !bytes.Equal(got.Data, pngData) {
		t.Fatalf("retry: err=%v, bytes match=%v", err, bytes.Equal(got.Data, pngData))
	}
	// Third call must serve the cached success.
	if _, err := svc.Get(context.Background(), "", 2, 1, 1); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (no failure caching, success cached)", calls)
	}
}

func TestServiceSingleflight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data := makePNG(t, 2, 2)
		release := make(chan struct{})
		var calls atomic.Int32
		svc := New(funcGetter(func(context.Context, string) ([]byte, http.Header, error) {
			calls.Add(1)
			<-release
			return data, nil, nil
		}), time.Now)
		get := func(ctx context.Context) <-chan error {
			done := make(chan error, 1)
			go func() { _, err := svc.Get(ctx, "", 3, 2, 1); done <- err }()
			return done
		}
		first := get(t.Context())
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		second := get(ctx)
		synctest.Wait()
		if len(svc.sem) != 1 {
			t.Errorf("duplicate took another fetch slot")
		}
		cancel()
		synctest.Wait()
		select {
		case err := <-second:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("canceled waiter: %v", err)
			}
		default:
			t.Error("canceled waiter still blocked")
		}
		close(release)
		if err := <-first; err != nil || calls.Load() != 1 {
			t.Fatalf("first waiter: err=%v calls=%d", err, calls.Load())
		}
	})
}

func TestAbandonedQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data := makePNG(t, 2, 2)
		var calls atomic.Int32
		svc := New(funcGetter(func(context.Context, string) ([]byte, http.Header, error) {
			calls.Add(1)
			return data, nil, nil
		}), time.Now)
		// Hold the only slot while the viewport changes.
		svc.sem = make(chan struct{}, 1)
		svc.sem <- struct{}{}
		ctx, cancel := context.WithCancel(t.Context())
		go func() { _, _ = svc.Get(ctx, "", 2, 0, 0) }()
		go func() { _, _ = svc.Get(ctx, "", 2, 0, 1) }()
		synctest.Wait()
		live := make(chan error, 1)
		go func() { _, err := svc.Get(t.Context(), "", 2, 0, 1); live <- err }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		<-svc.sem
		if err := <-live; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatalf("got %d fetches, want only the still-visible tile", calls.Load())
		}
	})
}

func TestServiceStubClientNoRedirectsAndUA(t *testing.T) {
	pngData := makePNG(t, 2, 2)
	var calls atomic.Int32

	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.URL.Path != "/fetch/tile.openstreetmap.org/1/0/1.png" {
			t.Errorf("stub path = %q", r.URL.Path)
		}
		if ua := r.Header.Get("User-Agent"); !strings.Contains(ua, "ze-search/") || !strings.Contains(ua, "https://") {
			t.Errorf("unexpected User-Agent: %q", ua)
		}
		if accept := r.Header.Get("Accept"); accept != "image/png" {
			t.Errorf("unexpected Accept: %q", accept)
		}
		if n == 1 {
			w.Header().Set("Location", "https://other.example/redirect.png")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(pngData)
	}))
	defer stub.Close()

	u, err := url.Parse(stub.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := fetch.RouteToStub(u); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if _, err := svc.Get(context.Background(), "", 1, 0, 1); !errors.Is(err, fetch.ErrRedirectBlocked) {
		t.Fatalf("first call err = %v, want ErrRedirectBlocked", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls after blocked redirect = %d, want 1", got)
	}
	// Redirect failure was not cached; retry succeeds.
	got, err := svc.Get(context.Background(), "", 1, 0, 1)
	if err != nil || !bytes.Equal(got.Data, pngData) {
		t.Fatalf("retry err=%v, bytes match=%v", err, bytes.Equal(got.Data, pngData))
	}
}
