// Package tiles proxies standard OpenStreetMap raster tiles through ze-search
// so the browser never contacts tile servers directly.
//
// Only canonical z/x/y coordinates for https://tile.openstreetmap.org/z/x/y.png
// (z 0..19) are accepted. Fetches go through internal/fetch (https, public IPs
// only, identifying User-Agent, ZE_FETCH_STUB support) with redirects disabled.
// Successful PNG responses are kept in a bounded in-memory shared cache that
// honors upstream Cache-Control / Expires headers (defaulting to 7 days per the
// OSM tile usage policy). Failures are never cached.
package tiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/fetch"
)

const (
	MaxZoom            = 19
	DefaultCacheTTL    = 7 * 24 * time.Hour
	MaxCacheTTL        = 30 * 24 * time.Hour
	MaxBrowserCacheTTL = DefaultCacheTTL
	maxTileBytes       = 256 << 10
)

var (
	ErrInvalidTile = errors.New("tiles: invalid PNG tile")
	ErrBusy        = errors.New("tiles: too busy")
	errLeftQueue   = errors.New("tiles: caller left queue")
)

// Getter fetches a public tile URL; *fetch.Client in production.
type Getter interface {
	Get(ctx context.Context, rawURL string) ([]byte, http.Header, error)
}

// Tile is a validated PNG tile and its shared-cache expiry time.
// ExpiresAt is zero when upstream forbade caching.
type Tile struct {
	Data      []byte
	ExpiresAt time.Time
}

type Service struct {
	get     Getter
	now     func() time.Time
	sem     chan struct{}
	cache   *cache.LRU[Tile]
	flights singleflight.Group
}

func NewService() *Service {
	return New(fetch.New(fetch.Options{
		Timeout: 5 * time.Second, MaxSize: maxTileBytes, MaxRedirects: 0, Accept: "image/png",
	}), time.Now)
}

func New(get Getter, now func() time.Time) *Service {
	// 256 entries at 256 KiB each bound the cache to 64 MiB worst case.
	return &Service{get: get, now: now, sem: make(chan struct{}, 4), cache: cache.NewLRUWithClock[Tile](256, now)}
}

func (s *Service) Now() time.Time { return s.now() }

func ParseCoords(zs, xs, ys string) (z, x, y int, ok bool) {
	z, ez := strconv.Atoi(zs)
	x, ex := strconv.Atoi(xs)
	y, ey := strconv.Atoi(ys)
	ok = ez == nil && ex == nil && ey == nil && strconv.Itoa(z) == zs && strconv.Itoa(x) == xs && strconv.Itoa(y) == ys && valid(z, x, y)
	return
}

func valid(z, x, y int) bool {
	return z >= 0 && z <= MaxZoom && x >= 0 && y >= 0 && x < 1<<z && y < 1<<z
}

func (s *Service) Get(ctx context.Context, scope string, z, x, y int) (Tile, error) {
	if !valid(z, x, y) {
		return Tile{}, ErrInvalidTile
	}
	url := fmt.Sprintf("https://tile.openstreetmap.org/%d/%d/%d.png", z, x, y)
	key := scope + "\x00" + url
	if t, ok := s.cache.Get(key); ok {
		return t, nil
	}
	// The first caller owns the queue position. If it leaves before a slot
	// opens, any remaining callers rejoin under a live context. Once started,
	// the shared fetch has its own timeout and can still fill the cache.
	wait, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for wait.Err() == nil {
		done := s.flights.DoChan(key, func() (any, error) {
			if t, ok := s.cache.Get(key); ok {
				return t, nil
			}
			select {
			case s.sem <- struct{}{}:
				defer func() { <-s.sem }()
			case <-wait.Done():
				return nil, errLeftQueue
			}
			if wait.Err() != nil {
				return nil, errLeftQueue
			}
			data, hdr, err := s.get.Get(context.Background(), url)
			if err != nil {
				return nil, err
			}
			if err := validatePNG(data, hdr); err != nil {
				return nil, err
			}
			tile := Tile{Data: data}
			now := s.now()
			if ttl, ok := parseCacheTTL(hdr, now); ok {
				tile.ExpiresAt = now.Add(ttl)
				s.cache.Set(key, tile, ttl)
			}
			return tile, nil
		})
		select {
		case <-ctx.Done():
			return Tile{}, ctx.Err()
		case result := <-done:
			if result.Err == errLeftQueue {
				continue
			}
			if result.Err != nil {
				return Tile{}, result.Err
			}
			return result.Val.(Tile), nil
		}
	}
	if ctx.Err() != nil {
		return Tile{}, ctx.Err()
	}
	return Tile{}, ErrBusy
}

func validatePNG(data []byte, hdr http.Header) error {
	if ct := hdr.Get("Content-Type"); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || mt != "image/png" {
			return ErrInvalidTile
		}
	}
	if len(data) > maxTileBytes {
		return ErrInvalidTile
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 256 || cfg.Height > 256 {
		return ErrInvalidTile
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return ErrInvalidTile
	}
	return nil
}

// parseCacheTTL computes the shared-cache TTL from HTTP response headers.
// When neither Cache-Control freshness nor Expires is present, it defaults to
// 7 days per the OpenStreetMap tile usage policy.
func parseCacheTTL(hdr http.Header, now time.Time) (time.Duration, bool) {
	age := parseNonNegSeconds(hdr.Get("Age"))

	var hasMaxAge, hasSMaxAge bool
	var maxAge, sMaxAge time.Duration
	for _, raw := range hdr.Values("Cache-Control") {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, val, hasVal := strings.Cut(part, "=")
			name = strings.ToLower(strings.TrimSpace(name))
			switch name {
			case "no-store", "no-cache", "private":
				return 0, false
			case "s-maxage":
				if hasVal {
					if d, ok := parseDirectiveSeconds(val); ok {
						sMaxAge, hasSMaxAge = d, true
					}
				}
			case "max-age":
				if hasVal {
					if d, ok := parseDirectiveSeconds(val); ok {
						maxAge, hasMaxAge = d, true
					}
				}
			}
		}
	}

	if hasSMaxAge {
		return clampTTL(sMaxAge - age)
	}
	if hasMaxAge {
		return clampTTL(maxAge - age)
	}
	if rawExp := strings.TrimSpace(hdr.Get("Expires")); rawExp != "" {
		exp, err := http.ParseTime(rawExp)
		if err != nil {
			// RFC 9111: invalid Expires represents a time in the past.
			return 0, false
		}
		ref := now
		if rawDate := strings.TrimSpace(hdr.Get("Date")); rawDate != "" {
			if d, err := http.ParseTime(rawDate); err == nil {
				ref = d
			}
		}
		return clampTTL(exp.Sub(ref) - age)
	}
	return DefaultCacheTTL, true
}

func parseDirectiveSeconds(val string) (time.Duration, bool) {
	seconds, err := strconv.ParseUint(strings.Trim(strings.TrimSpace(val), "\""), 10, 32)
	return time.Duration(seconds) * time.Second, err == nil
}

func parseNonNegSeconds(raw string) time.Duration {
	d, _ := parseDirectiveSeconds(raw)
	return d
}

func clampTTL(d time.Duration) (time.Duration, bool) {
	return max(0, min(d, MaxCacheTTL)), d > 0
}
