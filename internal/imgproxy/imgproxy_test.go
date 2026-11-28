package imgproxy

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func pngBytes(w, h int) []byte {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)))
	return buf.Bytes()
}

// pngHeader declares a size without the pixel data (decompression bomb shape).
func pngHeader(w, h uint32) []byte {
	b := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), make([]byte, 13+4)...)
	binary.BigEndian.PutUint32(b[16:], w)
	binary.BigEndian.PutUint32(b[20:], h)
	b[24], b[25] = 8, 0
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

func webpVP8X(w, h int) []byte {
	b := make([]byte, 30)
	copy(b, "RIFF")
	copy(b[8:], "WEBPVP8X")
	w, h = w-1, h-1
	b[24], b[25], b[26] = byte(w), byte(w>>8), byte(w>>16)
	b[27], b[28], b[29] = byte(h), byte(h>>8), byte(h>>16)
	return b
}

type fakeGetter struct {
	calls atomic.Int32
	get   func(ctx context.Context, url string) ([]byte, error)
}

func (f *fakeGetter) Get(ctx context.Context, u string) ([]byte, http.Header, error) {
	f.calls.Add(1)
	b, err := f.get(ctx, u)
	return b, nil, err
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		b    []byte
		ct   string
	}{
		{"png", pngBytes(40, 30), "image/png"},
		{"webp extended", webpVP8X(800, 600), "image/webp"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ""},
		{"html", []byte("<!doctype html><html><body>hi</body></html>"), ""},
		{"declared png header", pngHeader(4000, 3000), "image/png"},
		{"huge declared png", pngHeader(20000, 20000), ""},
		{"too many pixels", pngHeader(16000, 16000), ""},
		{"huge webp", webpVP8X(1<<20, 10), ""},
		{"truncated", []byte("\x89PNG"), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ct, ok := Validate(c.b)
			if ok != (c.ct != "") || ct != c.ct {
				t.Errorf("Validate = %q, %v; want %q", ct, ok, c.ct)
			}
		})
	}
}

func TestSignedURLs(t *testing.T) {
	s := New([]byte(strings.Repeat("k", 32)), nil, nil)
	raw := "https://img.example.com/a.jpg?x=1&y=2"
	u, err := url.Parse(s.URL(Thumb, raw))
	if err != nil || u.Path != Path {
		t.Fatalf("URL = %v %v", u, err)
	}
	q := u.Query()
	if q.Get("u") != raw {
		t.Fatalf("upstream URL not preserved exactly: %q", q.Get("u"))
	}
	if err := s.Verify(Mode(q.Get("m")), q.Get("u"), q.Get("s")); err != nil {
		t.Fatalf("own URL rejected: %v", err)
	}
	for name, tc := range map[string][3]string{
		"other url":    {"t", raw + "&z=3", q.Get("s")},
		"mode swapped": {"f", raw, q.Get("s")},
		"bad mode":     {"x", raw, q.Get("s")},
		"no sig":       {"t", raw, ""},
	} {
		if err := s.Verify(Mode(tc[0]), tc[1], tc[2]); !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	other := New([]byte(strings.Repeat("o", 32)), nil, nil)
	if other.Verify(Thumb, raw, q.Get("s")) == nil {
		t.Error("signature from another key accepted")
	}
	for _, bad := range []string{"http://img.example.com/a.jpg", "https://user:pw@img.example.com/a.jpg", "https://x.example.com/" + strings.Repeat("a", 2100), "data:image/png;base64,AAAA"} {
		if s.URL(Thumb, bad) != "" {
			t.Errorf("URL(%q) should not be proxyable", bad[:min(len(bad), 40)])
		}
	}
}

func TestGetCachesThumbnailsAndFailures(t *testing.T) {
	good := pngBytes(10, 10)
	g := &fakeGetter{get: func(_ context.Context, u string) ([]byte, error) {
		switch {
		case strings.Contains(u, "good"):
			return good, nil
		case strings.Contains(u, "html"):
			return []byte("<html><body>not an image</body></html>"), nil
		}
		return nil, errors.New("upstream 500")
	}}
	s := New([]byte(strings.Repeat("k", 32)), g, g)
	ctx := context.Background()

	for range 2 {
		img, err := s.Get(ctx, Thumb, "https://a.example.com/good.png")
		if err != nil || img.ContentType != "image/png" {
			t.Fatalf("Get = %v %v", img.ContentType, err)
		}
	}
	if n := g.calls.Load(); n != 1 {
		t.Errorf("thumbnail fetched %d times, want 1 (cached)", n)
	}
	for _, u := range []string{"https://a.example.com/html", "https://a.example.com/down"} {
		for range 2 {
			if _, err := s.Get(ctx, Thumb, u); err == nil {
				t.Errorf("%s: expected error", u)
			}
		}
	}
	if n := g.calls.Load(); n != 3 {
		t.Errorf("fetches = %d, want 3 (failures remembered briefly, never retried)", n)
	}
	// Originals aren't cached in memory (the browser caches them).
	s.Get(ctx, Full, "https://a.example.com/good.png")
	s.Get(ctx, Full, "https://a.example.com/good.png")
	if n := g.calls.Load(); n != 5 {
		t.Errorf("fetches = %d, want 5", n)
	}
	// Brave-served thumbnails are Brave Search Results and must not be cached.
	s.Get(ctx, Thumb, "https://imgs.search.brave.com/good.png")
	s.Get(ctx, Thumb, "https://imgs.search.brave.com/good.png")
	if n := g.calls.Load(); n != 7 {
		t.Errorf("fetches = %d, want 7 (Brave thumbnails uncached)", n)
	}
}

func TestPerHostConcurrencyCap(t *testing.T) {
	var mu sync.Mutex
	inFlight, peak := 0, 0
	release := make(chan struct{})
	started := make(chan struct{}, 16)
	g := &fakeGetter{get: func(context.Context, string) ([]byte, error) {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		started <- struct{}{}
		<-release
		mu.Lock()
		inFlight--
		mu.Unlock()
		return pngBytes(4, 4), nil
	}}
	s := New([]byte(strings.Repeat("k", 32)), g, g)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			s.Get(context.Background(), Thumb, "https://one.example.com/"+string(rune('a'+i))+".png")
		})
	}
	for range perHostLimit {
		<-started
	}
	select {
	case <-started:
		t.Fatal("more than perHostLimit concurrent fetches to one host")
	default:
	}
	close(release)
	wg.Wait()
	if peak != perHostLimit {
		t.Errorf("peak = %d, want %d", peak, perHostLimit)
	}
}

func TestAbandonedFetchesAreCancelled(t *testing.T) {
	started := make(chan string, 8)
	aborted := make(chan string, 8)
	// Every fetch blocks until its context is cancelled.
	g := &fakeGetter{get: func(ctx context.Context, u string) ([]byte, error) {
		started <- u
		<-ctx.Done()
		aborted <- u
		return nil, ctx.Err()
	}}
	s := New([]byte(strings.Repeat("k", 32)), g, g)

	// Fill both full-size slots, then queue a third original.
	ctxs := make([]context.CancelFunc, 3)
	errs := make(chan error, 3)
	get := func(i int) {
		ctx, cancel := context.WithCancel(context.Background())
		ctxs[i] = cancel
		go func() {
			_, err := s.Get(ctx, Full, "https://h"+string(rune('a'+i))+".example.com/big.jpg")
			errs <- err
		}()
	}
	get(0)
	get(1)
	<-started
	<-started
	get(2)

	// The queued request leaves: its fetch never starts.
	ctxs[2]()
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatalf("queued: %v", err)
	}
	// An active request leaves: the upstream fetch is cancelled, freeing a slot.
	ctxs[0]()
	<-aborted
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatalf("active: %v", err)
	}
	ctxs[1]()
	<-aborted
	<-errs
	if n := g.calls.Load(); n != 2 {
		t.Errorf("fetches = %d, want 2 (the queued one never ran)", n)
	}
	// A cancelled fetch isn't remembered as the image's failure.
	if _, failed := s.failures.Get(string(Full) + string(rune(0)) + "https://ha.example.com/big.jpg"); failed {
		t.Error("cancellation recorded as a failure")
	}
}
