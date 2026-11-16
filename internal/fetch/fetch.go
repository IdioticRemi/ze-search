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
	"syscall"
	"time"
)

var (
	ErrForbiddenAddr = errors.New("fetch: destination address not allowed")
	ErrTooLarge      = errors.New("fetch: response too large")
)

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
					return errors.New("fetch: too many redirects")
				}
				if req.URL.Scheme != "https" {
					return errors.New("fetch: redirect to non-https")
				}
				return nil
			},
		},
	}
}

// Get fetches an https URL and returns at most MaxSize bytes of body.
func (c *Client) Get(ctx context.Context, url string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	if req.URL.Scheme != "https" {
		return nil, nil, errors.New("fetch: https only")
	}
	// An identifying UA with a project URL: Wikimedia (a large share of image
	// results) throttles generic "Mozilla/5.0 (compatible; …)" clients with
	// 429s; no other image host we checked minded either way.
	req.Header.Set("User-Agent", "ze-search/0.1 (+https://github.com/IdioticRemi/ze-search)")
	req.Header.Set("Accept", c.accept)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("fetch: status %d", res.StatusCode)
	}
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

var cgnat = netip.MustParsePrefix("100.64.0.0/10") // also Tailscale's range

// IsPublic reports whether addr is a globally routable unicast address.
func IsPublic(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsValid() &&
		addr.IsGlobalUnicast() &&
		!addr.IsPrivate() &&
		!addr.IsLoopback() &&
		!addr.IsLinkLocalUnicast() &&
		!cgnat.Contains(addr) &&
		!(addr.Is6() && addr.As16()[0] == 0x20 && addr.As16()[1] == 0x01 && addr.As16()[2] == 0x0d && addr.As16()[3] == 0xb8) // 2001:db8::/32 docs
}
