// Package pages reads the text of result pages for deeper AI answers. Pages
// are untrusted public URLs, so they are only ever fetched through
// internal/fetch (https, public addresses, bounded size, time and redirects).
package pages

import (
	"context"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/fetch"
)

const (
	// MaxPages is how many result pages one deeper answer reads.
	MaxPages     = 3
	maxPageBytes = 3 << 19 // 1.5 MiB
	pageTimeout  = 4 * time.Second
	totalTimeout = 5 * time.Second
	readTTL      = 30 * time.Minute
	failTTL      = 10 * time.Minute
	// maxConcurrent page-reading requests across the server, on top of the
	// AI concurrency cap: each one fetches up to MaxPages pages.
	maxConcurrent = 2
)

// ErrNotHTML: the page isn't HTML (a PDF, a video…).
var ErrNotHTML = errors.New("pages: not an HTML page")

// Getter fetches an untrusted URL; *fetch.Client in production.
type Getter interface {
	Get(ctx context.Context, url string) ([]byte, http.Header, error)
}

// Reader fetches, extracts and caches page text.
type Reader struct {
	get      Getter
	pages    *cache.LRU[[]Passage]
	failures *cache.LRU[struct{}]
	sem      chan struct{}
	scopeMu  sync.Mutex
	scopes   map[string]*pageScopeSlot
}

type pageScopeSlot struct {
	sem  chan struct{}
	refs int
}

const perScopePagesLimit = 1

func New(get Getter) *Reader {
	return &Reader{
		get:      get,
		pages:    cache.NewLRU[[]Passage](100),
		failures: cache.NewLRU[struct{}](200),
		sem:      make(chan struct{}, maxConcurrent),
		scopes:   map[string]*pageScopeSlot{},
	}
}

// NewDefault reads pages through the hardened fetcher. It sends the
// server's usual honest user agent; robots.txt is not consulted because this
// is a single user-initiated fetch of pages the user is about to open, not a crawl.
func NewDefault() *Reader {
	return New(fetch.New(fetch.Options{
		Timeout:      pageTimeout,
		MaxSize:      maxPageBytes,
		MaxRedirects: 2,
		Accept:       "text/html,application/xhtml+xml;q=0.9",
	}))
}

func (r *Reader) acquire(ctx context.Context, scope string) (func(), error) {
	var held []chan struct{}
	var releaseRef func()
	if scope != "" {
		r.scopeMu.Lock()
		slot := r.scopes[scope]
		if slot == nil {
			slot = &pageScopeSlot{sem: make(chan struct{}, perScopePagesLimit)}
			r.scopes[scope] = slot
		}
		slot.refs++
		r.scopeMu.Unlock()
		releaseRef = func() {
			r.scopeMu.Lock()
			if sl := r.scopes[scope]; sl != nil {
				if sl.refs--; sl.refs == 0 {
					delete(r.scopes, scope)
				}
			}
			r.scopeMu.Unlock()
		}
		select {
		case slot.sem <- struct{}{}:
			held = append(held, slot.sem)
		case <-ctx.Done():
			releaseRef()
			return nil, ctx.Err()
		}
	}
	select {
	case r.sem <- struct{}{}:
		held = append(held, r.sem)
	case <-ctx.Done():
		for _, c := range held {
			<-c
		}
		if releaseRef != nil {
			releaseRef()
		}
		return nil, ctx.Err()
	}
	return func() {
		for _, c := range held {
			<-c
		}
		if releaseRef != nil {
			releaseRef()
		}
	}, nil
}

// Read returns the passages of each URL most relevant to question (nil for
// a page that couldn't be read). Pages are fetched in parallel, once each and
// never retried; after the total deadline, whatever arrived is used. Failures
// are remembered for a while so a broken page isn't fetched on every press.
func (r *Reader) Read(ctx context.Context, question string, urls []string) [][]string {
	return r.ReadScoped(ctx, "", question, urls)
}

// ReadScoped isolates cached page text and per-profile concurrency by scope.
func (r *Reader) ReadScoped(ctx context.Context, scope, question string, urls []string) [][]string {
	out := make([][]string, len(urls))
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	release, err := r.acquire(ctx, scope)
	if err != nil {
		return out
	}
	defer release()

	var (
		wg               sync.WaitGroup
		mu               sync.Mutex
		cached, failures int
	)
	for i, u := range urls {
		cacheKey := scope + "\x00" + u
		if p, ok := r.pages.Get(cacheKey); ok {
			out[i] = Select(question, p)
			cached++
			continue
		}
		if _, failed := r.failures.Get(cacheKey); failed {
			mu.Lock()
			failures++
			mu.Unlock()
			continue
		}
		wg.Go(func() {
			p, err := r.fetch(ctx, u)
			if err != nil {
				// A page that failed on its own is remembered; one cut short
				// by the total deadline or by the client leaving is not.
				if ctx.Err() == nil {
					r.failures.Set(cacheKey, struct{}{}, failTTL)
				}
				mu.Lock()
				failures++
				mu.Unlock()
				return
			}
			r.pages.Set(cacheKey, p, readTTL)
			sel := Select(question, p)
			mu.Lock()
			out[i] = sel
			mu.Unlock()
		})
	}
	wg.Wait()
	// Counts only: page URLs and text never reach the logs.
	slog.Info("pages read", "requested", len(urls), "cached", cached, "failed", failures)
	return out
}

func (r *Reader) fetch(ctx context.Context, u string) ([]Passage, error) {
	ctx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	body, hdr, err := r.get.Get(ctx, u)
	if err != nil {
		return nil, err
	}
	ct := hdr.Get("Content-Type")
	mt, _, _ := mime.ParseMediaType(ct)
	if mt != "text/html" && mt != "application/xhtml+xml" {
		return nil, ErrNotHTML
	}
	return Extract(ctx, body, ct)
}
