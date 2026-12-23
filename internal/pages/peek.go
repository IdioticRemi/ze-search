package pages

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/paywall"
)

// Why a page can't be shown. Errors from internal/fetch carry the address in
// their text, so Peeker maps every one of them to these.
var (
	ErrBadSignature = errors.New("pages: address was not issued to this profile")
	ErrRefused      = errors.New("pages: the site refused")
	ErrMissing      = errors.New("pages: page not found")
	ErrSiteError    = errors.New("pages: the site failed")
	ErrTimeout      = errors.New("pages: timed out")
	ErrRestricted   = errors.New("pages: restricted by the publisher")
	ErrBlocked      = errors.New("pages: destination not allowed")
	ErrUnreachable  = errors.New("pages: could not connect")
	ErrBusy         = errors.New("pages: too many pages at once")
)

const maxPeekURL = 2048

// PrefixGetter fetches an untrusted URL; *fetch.Client in production.
type PrefixGetter interface {
	GetPrefix(ctx context.Context, rawURL string, acceptMedia func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error)
}

// Peeker reads one result page as an article when the user asks for it. It
// only accepts addresses signed for the same profile, so it can't be used as
// an open proxy. Articles are cached in memory, never stored. Failures aren't
// remembered: each press is one request, and a later press may succeed.
type Peeker struct {
	key      []byte
	get      PrefixGetter
	articles *cache.LRU[*api.PeekArticle]
	limit    *limiter
}

// NewPeeker signs with a key of its own that lives as long as the process:
// after a restart, open result pages must be reloaded before peeking.
func NewPeeker(get PrefixGetter) *Peeker {
	key := make([]byte, 32)
	rand.Read(key) // never fails
	return &Peeker{key: key, get: get, articles: cache.NewLRU[*api.PeekArticle](50), limit: newLimiter(maxConcurrent)}
}

// NewDefaultPeeker fetches with the same limits as NewDefault.
func NewDefaultPeeker() *Peeker {
	return NewPeeker(fetch.New(fetchOptions))
}

func (p *Peeker) sign(scope, raw string) string {
	mac := hmac.New(sha256.New, p.key)
	mac.Write([]byte(scope))
	mac.Write([]byte{0})
	mac.Write([]byte(raw))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func peekable(raw string) bool {
	if raw == "" || len(raw) > maxPeekURL {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && (u.Port() == "" || u.Port() == "443")
}

// Sign returns a copy of resp whose web results carry a signature for scope
// (the profile ID in key mode). resp may be shared with the search cache, so
// it is never mutated.
func (p *Peeker) Sign(scope string, resp *api.SearchResponse) *api.SearchResponse {
	cp := *resp
	cp.Results = slices.Clone(resp.Results)
	for i, r := range cp.Results {
		if (r.Kind == "" || r.Kind == api.ResultKindWeb) && peekable(r.URL) {
			cp.Results[i].Peek = p.sign(scope, r.URL)
		}
	}
	return &cp
}

// Read returns the article at raw, which must have been signed for scope.
func (p *Peeker) Read(ctx context.Context, scope, raw, signature string) (*api.PeekArticle, error) {
	if !peekable(raw) || !hmac.Equal([]byte(signature), []byte(p.sign(scope, raw))) {
		return nil, ErrBadSignature
	}
	key := scope + "\x00" + raw
	if a, ok := p.articles.Get(key); ok {
		return a, nil
	}
	wait, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	release, err := p.limit.acquire(wait, scope)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrBusy
	}
	defer release()
	if a, ok := p.articles.Get(key); ok {
		return a, nil // another tab just read it
	}
	a, err := p.fetch(ctx, raw)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err() // the user moved on
		}
		return nil, classify(err)
	}
	p.articles.Set(key, a, readTTL)
	return a, nil
}

func (p *Peeker) fetch(ctx context.Context, raw string) (*api.PeekArticle, error) {
	ctx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	res, err := p.get.GetPrefix(ctx, raw, isHTML, nil)
	if err != nil {
		return nil, err
	}
	final, err := url.Parse(res.FinalURL)
	if err != nil || len(res.FinalURL) > maxPeekURL {
		return nil, ErrUnreadable
	}
	body := res.Body
	if res.Truncated {
		body = trimPartialRune(body)
	}
	// Some publishers send the whole article and hide it in the browser. Peek
	// must not become a way around that.
	gated, err := paywall.Gated(ctx, body, res.Header.Get("Content-Type"), raw, res.FinalURL)
	if err != nil {
		return nil, err
	}
	if gated {
		return nil, ErrRestricted
	}
	a, err := ExtractArticle(ctx, body, res.Header.Get("Content-Type"), final)
	if err != nil {
		return nil, err
	}
	a.Truncated = a.Truncated || res.Truncated
	return a, nil
}

func classify(err error) error {
	var status *fetch.StatusError
	var netErr net.Error
	switch {
	case errors.Is(err, ErrUnreadable):
		return ErrUnreadable
	case errors.Is(err, ErrRestricted):
		return ErrRestricted
	case errors.Is(err, fetch.ErrMediaType):
		return ErrNotHTML
	case errors.Is(err, fetch.ErrForbiddenAddr), errors.Is(err, fetch.ErrRedirectBlocked):
		return ErrBlocked
	case errors.As(err, &status):
		switch {
		case status.StatusCode == http.StatusNotFound, status.StatusCode == http.StatusGone:
			return ErrMissing
		case status.StatusCode == http.StatusRequestTimeout:
			return ErrTimeout
		case status.StatusCode >= 500:
			return ErrSiteError
		}
		return ErrRefused
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return ErrTimeout
	}
	return ErrUnreachable
}
