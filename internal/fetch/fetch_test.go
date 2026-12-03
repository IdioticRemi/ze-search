package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestIsPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"1.1.1.1":           true,
		"2606:4700::1111":   true,
		"127.0.0.1":         false,
		"10.0.0.1":          false,
		"192.168.1.10":      false,
		"172.16.0.1":        false,
		"169.254.169.254":   false,
		"100.100.100.100":   false, // CGNAT / Tailscale
		"192.0.0.1":         false, // IETF protocol
		"192.0.2.1":         false, // TEST-NET-1
		"198.18.0.1":        false, // benchmarking
		"198.19.255.254":    false, // benchmarking
		"198.51.100.1":      false, // TEST-NET-2
		"203.0.113.1":       false, // TEST-NET-3
		"240.0.0.1":         false, // reserved
		"255.255.255.255":   false, // broadcast
		"0.1.2.3":           false, // this network
		"::1":               false,
		"fd00::1":           false,
		"fe80::1":           false,
		"64:ff9b::1.1.1.1":  false, // NAT64
		"64:ff9b:1::1":      false, // NAT64 local
		"100::1":            false, // discard
		"2001:2::1":         false, // benchmarking IPv6
		"2001:db8::1":       false, // documentation
		"2002:c000:0201::1": false, // 6to4
		"fec0::1":           false, // deprecated site-local
		"::ffff:0:1.1.1.1":  false, // IPv4-translated
		"::ffff:10.0.0.1":   false,
		"::ffff:198.18.0.1": false,
		"0.0.0.0":           false,
		"224.0.0.1":         false,
	} {
		if got := IsPublic(netip.MustParseAddr(addr)); got != want {
			t.Errorf("IsPublic(%s) = %v, want %v", addr, got, want)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRedirectStripsRefererAndEnforcesPolicy(t *testing.T) {
	var seenReferer string
	var calls int
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.String() {
		case "https://example.com/start":
			return &http.Response{
				StatusCode: http.StatusMovedPermanently,
				Header:     http.Header{"Location": {"https://www.example.com/final"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    r,
			}, nil
		case "https://www.example.com/final":
			seenReferer = r.Header.Get("Referer")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader("<html>ok</html>")),
				Request:    r,
			}, nil
		case "https://example.com/cross":
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": {"https://other.example/dest"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    r,
			}, nil
		default:
			t.Fatalf("unexpected request to %s", r.URL)
			return nil, nil
		}
	})

	c := newWithTransport(Options{Timeout: time.Second, MaxSize: 1024, MaxRedirects: 1, Accept: "text/html"}, tr)
	res, err := c.GetPrefix(context.Background(), "https://example.com/start", nil, func(target *url.URL) error {
		if target.Hostname() != "www.example.com" {
			return ErrRedirectBlocked
		}
		return nil
	})
	if err != nil {
		t.Fatalf("GetPrefix redirect: %v", err)
	}
	if seenReferer != "" {
		t.Fatalf("Referer leaked on redirect: %q", seenReferer)
	}
	if res.FinalURL != "https://www.example.com/final" {
		t.Fatalf("FinalURL = %q, want final URL", res.FinalURL)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}

	calls = 0
	_, err = c.GetPrefix(context.Background(), "https://example.com/cross", nil, func(target *url.URL) error {
		return ErrRedirectBlocked
	})
	if !errors.Is(err, ErrRedirectBlocked) {
		t.Fatalf("cross-host redirect err = %v, want ErrRedirectBlocked", err)
	}
	if calls != 1 {
		t.Fatalf("blocked redirect should not contact destination, calls = %d", calls)
	}
}

func TestGetPrefixTruncationMediaAndStatus(t *testing.T) {
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/big":
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: 20,
				Header:        http.Header{"Content-Type": {"text/html"}},
				Body:          io.NopCloser(strings.NewReader("0123456789abcdefghij")),
				Request:       r,
			}, nil
		case "/small":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/html"}},
				Body:       io.NopCloser(strings.NewReader("0123456789")),
				Request:    r,
			}, nil
		case "/pdf":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/pdf"}},
				Body:       io.NopCloser(strings.NewReader("%PDF-1.7")),
				Request:    r,
			}, nil
		case "/limited":
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": {"120"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    r,
			}, nil
		default:
			return nil, errors.New("unexpected")
		}
	})

	c := newWithTransport(Options{Timeout: time.Second, MaxSize: 10, MaxRedirects: 0, Accept: "text/html"}, tr)
	htmlOnly := func(ct string) bool { return strings.HasPrefix(ct, "text/html") }

	got, err := c.GetPrefix(context.Background(), "https://example.com/big", htmlOnly, nil)
	if err != nil {
		t.Fatalf("big: %v", err)
	}
	if !got.Truncated || string(got.Body) != "0123456789" {
		t.Fatalf("big = (%q, truncated=%v), want 10-byte truncated prefix", got.Body, got.Truncated)
	}

	got, err = c.GetPrefix(context.Background(), "https://example.com/small", htmlOnly, nil)
	if err != nil {
		t.Fatalf("small: %v", err)
	}
	if got.Truncated || string(got.Body) != "0123456789" {
		t.Fatalf("small = (%q, truncated=%v), want exact non-truncated body", got.Body, got.Truncated)
	}

	_, err = c.GetPrefix(context.Background(), "https://example.com/pdf", htmlOnly, nil)
	if !errors.Is(err, ErrMediaType) {
		t.Fatalf("pdf err = %v, want ErrMediaType", err)
	}

	_, err = c.GetPrefix(context.Background(), "https://example.com/limited", htmlOnly, nil)
	var se *StatusError
	if !errors.As(err, &se) || se.StatusCode != 429 || se.RetryAfter != "120" {
		t.Fatalf("429 err = %v, want StatusError{429, 120}", err)
	}

	if _, err := c.GetPrefix(context.Background(), "https://user:pass@example.com/small", htmlOnly, nil); err == nil {
		t.Fatal("expected credentials rejection")
	}
	if _, err := c.GetPrefix(context.Background(), "https://example.com:8443/small", htmlOnly, nil); !errors.Is(err, ErrForbiddenAddr) {
		t.Fatalf("non-443 port err = %v, want ErrForbiddenAddr", err)
	}
}

func TestRouteToStubKeepsPolicyAndNeverLeavesLoopback(t *testing.T) {
	var gotPath, gotQuery string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.EscapedPath(), r.URL.RawQuery
		w.Write([]byte("ok"))
	}))
	defer stub.Close()
	u, _ := url.Parse(stub.URL)
	if err := RouteToStub(u); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stubBase.Store(nil) })

	c := New(Options{Timeout: time.Second, MaxSize: 10})
	b, _, err := c.Get(context.Background(), "https://img.example.com/a%20b.png?w=1")
	if err != nil || string(b) != "ok" {
		t.Fatalf("Get = %q, %v", b, err)
	}
	if gotPath != "/fetch/img.example.com/a%20b.png" || gotQuery != "w=1" {
		t.Fatalf("stub saw %q ? %q", gotPath, gotQuery)
	}
	for _, bad := range []string{"http://img.example.com/x", "https://img.example.com:8443/x", "https://u:p@img.example.com/x"} {
		if _, _, err := c.Get(context.Background(), bad); err == nil {
			t.Errorf("%s: want the usual policy error while stubbed", bad)
		}
	}
	for _, bad := range []string{"http://10.0.0.1:9000", "https://127.0.0.1:9000", "http://localhost:9000", "http://127.0.0.1"} {
		u, _ := url.Parse(bad)
		if RouteToStub(u) == nil {
			t.Errorf("RouteToStub(%s) accepted a non-loopback or non-http stub", bad)
		}
	}
}
