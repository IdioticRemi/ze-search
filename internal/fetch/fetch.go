// Package fetch is a hardened HTTP client for fetching untrusted public
// resources (favicons, result images). It must never be used for
// intentionally configured internal services such as SearXNG or AI servers.
//
// Guarantees: https only; connections only to public unicast IPs (checked on
// the resolved address at dial time, so DNS rebinding cannot bypass it, and
// re-checked for every redirect hop); bounded redirects, time, and size.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

var (
	ErrForbiddenAddr   = errors.New("fetch: destination address not allowed")
	ErrTooLarge        = errors.New("fetch: response too large")
	ErrMediaType       = errors.New("fetch: unsupported media type")
	ErrRedirectBlocked = errors.New("fetch: redirect not allowed")
)

// StatusError is returned when an upstream responds with a status other than 200 OK.
type StatusError struct {
	StatusCode int
	RetryAfter string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("fetch: status %d", e.StatusCode)
}

// RedirectCheck inspects a redirect destination before it is followed.
type RedirectCheck func(target *url.URL) error

type redirectCheckKey struct{}

// PrefixResponse is returned by GetPrefix.
type PrefixResponse struct {
	Body      []byte
	Header    http.Header
	FinalURL  string
	Truncated bool
}

type Client struct {
	http    *http.Client
	maxSize int64
	accept  string
}

type Options struct {
	Timeout      time.Duration
	MaxSize      int64
	MaxRedirects int
	// Accept header; "image/*" when empty (favicons and image results).
	Accept string
}

func New(o Options) *Client {
	if tr, ok := StubTransport(); ok {
		return newWithTransport(o, tr)
	}
	dialer := &net.Dialer{
		Timeout: 3 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !IsPublic(ap.Addr()) || (ap.Port() != 443) {
				return ErrForbiddenAddr
			}
			return nil
		},
	}
	tr := &http.Transport{
		Proxy:                 nil, // never route through env proxies
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: o.Timeout,
	}
	return newWithTransport(o, tr)
}

func newWithTransport(o Options, tr http.RoundTripper) *Client {
	accept := o.Accept
	if accept == "" {
		accept = "image/*"
	}
	return &Client{
		maxSize: o.MaxSize,
		accept:  accept,
		http: &http.Client{
			Transport: tr,
			Timeout:   o.Timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > o.MaxRedirects {
					return ErrRedirectBlocked
				}
				if req.URL.Scheme != "https" || req.URL.User != nil {
					return ErrRedirectBlocked
				}
				if p := req.URL.Port(); p != "" && p != "443" {
					return ErrRedirectBlocked
				}
				// Go's http.Client adds Referer before CheckRedirect; strip it
				// so redirected hops never leak the previous URL.
				req.Header.Del("Referer")
				if check, ok := req.Context().Value(redirectCheckKey{}).(RedirectCheck); ok && check != nil {
					if err := check(req.URL); err != nil {
						return err
					}
				}
				return nil
			},
		},
	}
}

func (c *Client) doGet(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "https" {
		return nil, errors.New("fetch: https only")
	}
	if req.URL.User != nil {
		return nil, errors.New("fetch: credentials not allowed")
	}
	if p := req.URL.Port(); p != "" && p != "443" {
		return nil, ErrForbiddenAddr
	}
	// An identifying UA with a project URL: Wikimedia (a large share of image
	// results) throttles generic "Mozilla/5.0 (compatible; …)" clients with
	// 429s; no other image host we checked minded either way.
	req.Header.Set("User-Agent", "ze-search/0.1 (+https://github.com/IdioticRemi/ze-search)")
	req.Header.Set("Accept", c.accept)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, &StatusError{StatusCode: res.StatusCode, RetryAfter: res.Header.Get("Retry-After")}
	}
	return res, nil
}

// Get fetches an https URL and returns at most MaxSize bytes of body.
func (c *Client) Get(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	res, err := c.doGet(ctx, rawURL)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if res.ContentLength > c.maxSize {
		return nil, nil, ErrTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, c.maxSize+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(b)) > c.maxSize {
		return nil, nil, ErrTooLarge
	}
	return b, res.Header, nil
}

// GetPrefix fetches an https URL and returns up to MaxSize bytes of the decoded
// body, setting Truncated when more bytes remained. If acceptMedia returns
// false for the response Content-Type, the body is closed unread and
// ErrMediaType is returned.
func (c *Client) GetPrefix(ctx context.Context, rawURL string, acceptMedia func(string) bool, checkRedirect RedirectCheck) (PrefixResponse, error) {
	if checkRedirect != nil {
		ctx = context.WithValue(ctx, redirectCheckKey{}, checkRedirect)
	}
	res, err := c.doGet(ctx, rawURL)
	if err != nil {
		return PrefixResponse{}, err
	}
	defer res.Body.Close()
	if acceptMedia != nil && !acceptMedia(res.Header.Get("Content-Type")) {
		return PrefixResponse{}, ErrMediaType
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, c.maxSize+1))
	if err != nil {
		return PrefixResponse{}, err
	}
	truncated := false
	if int64(len(b)) > c.maxSize {
		b = b[:c.maxSize]
		truncated = true
	}
	return PrefixResponse{
		Body:      b,
		Header:    res.Header,
		FinalURL:  res.Request.URL.String(),
		Truncated: truncated,
	}, nil
}

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this" network (RFC 1122)
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT / Tailscale (RFC 6598)
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments (RFC 6890)
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1 (RFC 5737)
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking (RFC 2544)
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2 (RFC 5737)
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3 (RFC 5737)
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved for future use / broadcast (RFC 1112)
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known prefix (RFC 6052)
	netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 local-use prefix (RFC 8215)
	netip.MustParsePrefix("100::/64"),        // discard-only (RFC 6666)
	netip.MustParsePrefix("2001::/23"),       // IETF protocol assignments (RFC 2928)
	netip.MustParsePrefix("2001:db8::/32"),   // documentation (RFC 3849)
	netip.MustParsePrefix("2002::/16"),       // 6to4 (RFC 3056)
	netip.MustParsePrefix("fec0::/10"),       // deprecated site-local (RFC 3879)
	netip.MustParsePrefix("::ffff:0:0:0/96"), // IPv4-translated (RFC 2765)
}

// IsPublic reports whether addr is a globally routable public unicast address,
// excluding private, loopback, link-local, CGNAT and RFC 6890 special-use blocks.
func IsPublic(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() ||
		!addr.IsGlobalUnicast() ||
		addr.IsPrivate() ||
		addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}
