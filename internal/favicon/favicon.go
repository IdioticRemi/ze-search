// Package favicon fetches, validates, and caches site icons so the browser
// never contacts result sites directly.
package favicon

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	positiveTTL = 14 * 24 * time.Hour
	negativeTTL = 24 * time.Hour
	maxBytes    = 64 << 10
	maxDim      = 512
)

var ErrNoIcon = errors.New("favicon: no icon")

type Service struct {
	store   *store.Store
	fetcher *fetch.Client
	sem     chan struct{}
	sf      singleflight.Group
}

func NewService(s *store.Store) *Service {
	return &Service{
		store:   s,
		fetcher: fetch.New(fetch.Options{Timeout: 3 * time.Second, MaxSize: maxBytes, MaxRedirects: 2}),
		sem:     make(chan struct{}, 8),
	}
}

// hostRe accepts lowercase DNS names with at least one dot and no port.
var hostRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$`)

// NormalizeHost returns a canonical hostname or "" if it is not acceptable.
func NormalizeHost(h string) string {
	h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
	if len(h) > 253 || !hostRe.MatchString(h) {
		return ""
	}
	return h
}

// Get returns icon bytes and content type, or ErrNoIcon.
func (s *Service) Get(ctx context.Context, host string) ([]byte, string, error) {
	host = NormalizeHost(host)
	if host == "" {
		return nil, "", ErrNoIcon
	}
	if f, err := s.store.Favicon(ctx, host); err == nil {
		ttl := positiveTTL
		if f.Data == nil {
			ttl = negativeTTL
		}
		if time.Since(f.FetchedAt) < ttl {
			if f.Data == nil {
				return nil, "", ErrNoIcon
			}
			return f.Data, f.ContentType, nil
		}
	}

	v, err, _ := s.sf.Do(host, func() (any, error) {
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		ctx := context.WithoutCancel(ctx)
		data, ct, ferr := s.fetch(ctx, host)
		rec := store.Favicon{FetchedAt: time.Now()}
		if ferr == nil {
			rec.Data, rec.ContentType = data, ct
		}
		if err := s.store.PutFavicon(ctx, host, rec); err != nil {
			slog.Warn("favicon cache write failed", "err", err)
		}
		return rec, nil
	})
	if err != nil {
		return nil, "", err
	}
	rec := v.(store.Favicon)
	if rec.Data == nil {
		return nil, "", ErrNoIcon
	}
	return rec.Data, rec.ContentType, nil
}

func (s *Service) fetch(ctx context.Context, host string) ([]byte, string, error) {
	b, _, err := s.fetcher.Get(ctx, "https://"+host+"/favicon.ico")
	if err != nil {
		return nil, "", err
	}
	ct, ok := validate(b)
	if !ok {
		return nil, "", ErrNoIcon
	}
	return b, ct, nil
}

// validate sniffs the real format from the bytes (ignoring the upstream
// Content-Type) and bounds image dimensions. SVG is always rejected.
func validate(b []byte) (string, bool) {
	if len(b) < 16 {
		return "", false
	}
	if isICO(b) {
		return "image/x-icon", true
	}
	switch ct := http.DetectContentType(b); ct {
	case "image/png", "image/gif", "image/jpeg":
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxDim || cfg.Height > maxDim {
			return "", false
		}
		return ct, true
	case "image/webp":
		return ct, true
	default:
		return "", false
	}
}

// isICO checks the ICONDIR header: reserved=0, type=1, 1..64 images.
func isICO(b []byte) bool {
	if b[0] != 0 || b[1] != 0 || b[2] != 1 || b[3] != 0 {
		return false
	}
	n := int(b[4]) | int(b[5])<<8
	return n >= 1 && n <= 64 && len(b) >= 6+16*n
}

// Cached returns an icon only if it is already cached; it never fetches.
// Used where a lookup must not contact the site (e.g. while typing bangs).
func (s *Service) Cached(ctx context.Context, host string) ([]byte, string, error) {
	host = NormalizeHost(host)
	if host == "" {
		return nil, "", ErrNoIcon
	}
	f, err := s.store.Favicon(ctx, host)
	if err != nil || f.Data == nil {
		return nil, "", ErrNoIcon
	}
	return f.Data, f.ContentType, nil
}
