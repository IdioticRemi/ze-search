package fetch

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"sync/atomic"
)

var stubBase atomic.Pointer[url.URL]

// RouteToStub sends every request of Clients created afterwards to a loopback
// test stub instead of the internet, so dev stacks and e2e runs stay offline.
// GET https://host/p?q becomes GET {base}/fetch/host/p?q. The https,
// credential and port checks still apply to the original URL.
func RouteToStub(base *url.URL) error {
	if err := ValidateStubURL(base); err != nil {
		return err
	}
	stubBase.Store(base)
	return nil
}

// ValidateStubURL accepts only http://<loopback IP>:<port>.
func ValidateStubURL(u *url.URL) error {
	if u == nil || u.Scheme != "http" || u.User != nil || u.Port() == "" {
		return errors.New("fetch stub must be http://<loopback IP>:<port>")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() {
		return errors.New("fetch stub must be http://<loopback IP>:<port>")
	}
	return nil
}

type stubTransport struct {
	base  *url.URL
	inner http.RoundTripper
}

func (t stubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	u := *t.base
	u.Path = "/fetch/" + req.URL.Host + req.URL.Path
	u.RawPath = "/fetch/" + req.URL.Host + req.URL.EscapedPath()
	u.RawQuery = req.URL.RawQuery
	r.URL = &u
	r.Host = u.Host
	res, err := t.inner.RoundTrip(r)
	if res != nil {
		res.Request = req // the final URL is the original one, not the stub's
	}
	return res, err
}

// StubTransport returns the stub's transport while RouteToStub is active.
// Provider adapters with a fixed public API (Brave, Mojeek, Marginalia) use
// it too, so dev and e2e stacks never reach a paid upstream.
func StubTransport() (http.RoundTripper, bool) {
	base := stubBase.Load()
	if base == nil {
		return nil, false
	}
	return stubTransport{base: base, inner: &http.Transport{Proxy: nil}}, true
}
