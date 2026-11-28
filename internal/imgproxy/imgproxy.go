// Package imgproxy serves result images through ze-search so the browser
// never contacts image hosts. It only fetches URLs the server itself handed
// out: every proxy URL carries an HMAC over (mode, URL) keyed by a per-install
// secret, so it can't be used as an open proxy.
//
// Fetches go through internal/fetch (https, public IPs only), are bounded
// globally and per host, never retried, and successful thumbnails are cached
// in memory so re-renders and back/forward don't hit image hosts again.
package imgproxy

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // register decoder for DecodeConfig
	_ "image/jpeg" // register decoder for DecodeConfig
	_ "image/png"  // register decoder for DecodeConfig
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// Mode selects size limits: grid thumbnails or the viewer's original.
type Mode string

const (
	Thumb Mode = "t"
	Full  Mode = "f"
)

const (
	// Path is the route the proxy is served on.
	Path = "/img"

	maxURLLen  = 2048
	maxSide    = 16384
	maxPixels  = 64 << 20
	thumbBytes = 1 << 20
	fullBytes  = 16 << 20
	// Only small thumbnails are cached (bounds memory to ~64 MiB worst case
	// without a byte-weighted cache); typical thumbnails are 10–40 KiB.
	cacheableBytes = 128 << 10
	cacheEntries   = 512
	cacheTTL       = 24 * time.Hour
	failureTTL     = 2 * time.Minute

	globalLimit   = 12
	perHostLimit  = 4
	perScopeLimit = 6
	fullLimit     = 2
)

var (
	ErrBadSignature = errors.New("imgproxy: bad signature")
	ErrNotImage     = errors.New("imgproxy: not an acceptable image")
	ErrBusy         = errors.New("imgproxy: too busy")
)

// Getter fetches an untrusted URL; *fetch.Client in production.
type Getter interface {
	Get(ctx context.Context, url string) ([]byte, http.Header, error)
}

type Image struct {
	Data        []byte
	ContentType string
}

type Service struct {
	key      []byte
	getters  map[Mode]Getter
	deadline map[Mode]time.Duration

	global  chan struct{}
	full    chan struct{}
	hostMu  sync.Mutex
	hosts   map[string]*hostSlot
	scopeMu sync.Mutex
	scopes  map[string]*hostSlot

	cache    *cache.LRU[Image]
	failures *cache.LRU[struct{}]

	flightMu sync.Mutex
	flights  map[string]*flight
}

// flight is one upstream fetch shared by every request for the same image.
// It is cancelled as soon as its last waiter goes away (a lazy thumbnail
// scrolled past, an original swiped away), so abandoned work never holds a
// slot that the image on screen is waiting for.
type flight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	img     Image
	err     error
}

type hostSlot struct {
	sem  chan struct{}
	refs int
}

const settingsKey = "imgproxy"

// NewService loads (or creates on first start) the signing key from
// app_settings, so proxy URLs survive restarts.
func NewService(ctx context.Context, st *store.Store) (*Service, error) {
	var stored struct {
		Key []byte `json:"key"`
	}
	err := st.Setting(ctx, settingsKey, &stored)
	if errors.Is(err, store.ErrNotFound) || (err == nil && len(stored.Key) < 32) {
		stored.Key = make([]byte, 32)
		if _, err := rand.Read(stored.Key); err != nil {
			return nil, err
		}
		if err := st.SetSetting(ctx, settingsKey, stored); err != nil {
			return nil, fmt.Errorf("imgproxy: store key: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("imgproxy: load key: %w", err)
	}
	return New(stored.Key,
		fetch.New(fetch.Options{Timeout: 5 * time.Second, MaxSize: thumbBytes, MaxRedirects: 2}),
		fetch.New(fetch.Options{Timeout: 15 * time.Second, MaxSize: fullBytes, MaxRedirects: 2}),
	), nil
}

// New builds a service with explicit getters (tests).
func New(key []byte, thumb, full Getter) *Service {
	return &Service{
		key:      key,
		getters:  map[Mode]Getter{Thumb: thumb, Full: full},
		deadline: map[Mode]time.Duration{Thumb: 8 * time.Second, Full: 20 * time.Second},
		global:   make(chan struct{}, globalLimit),
		full:     make(chan struct{}, fullLimit),
		hosts:    map[string]*hostSlot{},
		scopes:   map[string]*hostSlot{},
		cache:    cache.NewLRU[Image](cacheEntries),
		failures: cache.NewLRU[struct{}](2048),
		flights:  map[string]*flight{},
	}
}

func (s *Service) sign(scope string, m Mode, raw string) string {
	mac := hmac.New(sha256.New, s.key)
	if scope != "" {
		mac.Write([]byte("scope:"))
		mac.Write([]byte(scope))
		mac.Write([]byte{0})
	}
	mac.Write([]byte(m))
	mac.Write([]byte{0})
	mac.Write([]byte(raw))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

// URL returns the same-origin proxy URL for raw, or "" if raw can't be
// proxied (not https, credentials, too long).
func (s *Service) URL(m Mode, raw string) string {
	return s.URLScoped("", m, raw)
}

// URLScoped returns a proxy URL whose HMAC is bound to scope (profile ID in
// key mode) so one profile cannot redeem another profile's signed media URL.
func (s *Service) URLScoped(scope string, m Mode, raw string) string {
	if !proxyable(raw) {
		return ""
	}
	return Path + "?" + url.Values{"m": {string(m)}, "u": {raw}, "s": {s.sign(scope, m, raw)}}.Encode()
}

func proxyable(raw string) bool {
	if raw == "" || len(raw) > maxURLLen {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// Uncacheable reports images served by Brave's own image proxy: Brave's
// terms forbid caching Search Results beyond transient operation.
func Uncacheable(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.EqualFold(u.Hostname(), "imgs.search.brave.com")
}

// Verify checks a proxy request's parameters.
func (s *Service) Verify(m Mode, raw, sig string) error {
	return s.VerifyScoped("", m, raw, sig)
}

// VerifyScoped checks a proxy request's parameters against scope.
func (s *Service) VerifyScoped(scope string, m Mode, raw, sig string) error {
	if (m != Thumb && m != Full) || !proxyable(raw) {
		return ErrBadSignature
	}
	if !hmac.Equal([]byte(sig), []byte(s.sign(scope, m, raw))) {
		return ErrBadSignature
	}
	return nil
}

// Get returns a validated image. Callers must Verify first.
func (s *Service) Get(ctx context.Context, m Mode, raw string) (Image, error) {
	return s.GetScoped(ctx, "", m, raw)
}

// GetScoped returns a validated image isolated to scope's in-memory cache,
// flights and per-profile concurrency cap. Callers must Verify first.
func (s *Service) GetScoped(ctx context.Context, scope string, m Mode, raw string) (Image, error) {
	key := scope + "\x00" + string(m) + "\x00" + raw
	if img, ok := s.cache.Get(key); ok {
		return img, nil
	}
	if _, failed := s.failures.Get(key); failed {
		return Image{}, ErrNotImage
	}

	s.flightMu.Lock()
	fl := s.flights[key]
	if fl == nil {
		// A flight may have finished since the checks above: run publishes
		// to the caches before leaving the map, so re-check under the lock.
		if img, ok := s.cache.Get(key); ok {
			s.flightMu.Unlock()
			return img, nil
		}
		if _, failed := s.failures.Get(key); failed {
			s.flightMu.Unlock()
			return Image{}, ErrNotImage
		}
		// The deadline covers waiting for a slot too.
		fctx, cancel := context.WithTimeout(context.Background(), s.deadline[m])
		fl = &flight{done: make(chan struct{}), cancel: cancel}
		s.flights[key] = fl
		go s.run(fctx, fl, key, scope, m, raw)
	}
	fl.waiters++
	s.flightMu.Unlock()

	select {
	case <-fl.done:
		return fl.img, fl.err
	case <-ctx.Done():
		s.flightMu.Lock()
		if fl.waiters--; fl.waiters == 0 {
			fl.cancel()
			// Later requests start afresh instead of joining a cancelled fetch.
			if s.flights[key] == fl {
				delete(s.flights, key)
			}
		}
		s.flightMu.Unlock()
		return Image{}, ctx.Err()
	}
}

func (s *Service) run(ctx context.Context, fl *flight, key, scope string, m Mode, raw string) {
	defer fl.cancel()
	img, err := s.fetch(ctx, scope, m, raw)
	switch {
	case err == nil:
		if m == Thumb && len(img.Data) <= cacheableBytes && !Uncacheable(raw) {
			s.cache.Set(key, img, cacheTTL)
		}
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, ErrBusy):
		// Nobody wanted it any more, or we never got a slot: not the image's fault.
	default:
		s.failures.Set(key, struct{}{}, failureTTL)
	}
	s.flightMu.Lock()
	if s.flights[key] == fl {
		delete(s.flights, key)
	}
	fl.img, fl.err = img, err
	s.flightMu.Unlock()
	close(fl.done)
}

func (s *Service) fetch(ctx context.Context, scope string, m Mode, raw string) (Image, error) {
	u, _ := url.Parse(raw)
	release, err := s.acquire(ctx, scope, m, u.Hostname())
	if err != nil {
		return Image{}, err
	}
	defer release()
	data, _, err := s.getters[m].Get(ctx, raw)
	if err != nil {
		return Image{}, err
	}
	ct, ok := Validate(data)
	if !ok {
		return Image{}, ErrNotImage
	}
	return Image{Data: data, ContentType: ct}, nil
}

// acquire takes a global slot, a per-host slot, optional per-scope slot and,
// for originals, one of the few full-size slots.
func (s *Service) acquire(ctx context.Context, scope string, m Mode, host string) (func(), error) {
	var held []chan struct{}
	var releaseScope func()
	release := func() {
		for _, c := range held {
			<-c
		}
		s.hostMu.Lock()
		if h := s.hosts[host]; h != nil {
			if h.refs--; h.refs == 0 {
				delete(s.hosts, host)
			}
		}
		s.hostMu.Unlock()
		if releaseScope != nil {
			releaseScope()
		}
	}
	s.hostMu.Lock()
	h := s.hosts[host]
	if h == nil {
		h = &hostSlot{sem: make(chan struct{}, perHostLimit)}
		s.hosts[host] = h
	}
	h.refs++
	s.hostMu.Unlock()

	sems := []chan struct{}{h.sem, s.global}
	if scope != "" {
		s.scopeMu.Lock()
		sc := s.scopes[scope]
		if sc == nil {
			sc = &hostSlot{sem: make(chan struct{}, perScopeLimit)}
			s.scopes[scope] = sc
		}
		sc.refs++
		s.scopeMu.Unlock()
		releaseScope = func() {
			s.scopeMu.Lock()
			if sl := s.scopes[scope]; sl != nil {
				if sl.refs--; sl.refs == 0 {
					delete(s.scopes, scope)
				}
			}
			s.scopeMu.Unlock()
		}
		sems = append([]chan struct{}{sc.sem}, sems...)
	}
	if m == Full {
		sems = append([]chan struct{}{s.full}, sems...)
	}
	for _, c := range sems {
		select {
		case c <- struct{}{}:
			held = append(held, c)
		case <-ctx.Done():
			release()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, ErrBusy
			}
			return nil, ctx.Err()
		}
	}
	// select picks randomly when a slot frees up just as the work is
	// abandoned; don't start a fetch nobody wants.
	if err := ctx.Err(); err != nil {
		release()
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return release, nil
}

// Validate sniffs the real format from the bytes (ignoring upstream headers)
// and bounds the declared dimensions. SVG, HTML and anything else is
// rejected; AVIF isn't accepted yet because it can't be validated cheaply.
func Validate(b []byte) (string, bool) {
	if len(b) < 16 {
		return "", false
	}
	var w, h int
	ct := http.DetectContentType(b)
	switch ct {
	case "image/png", "image/gif", "image/jpeg":
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			return "", false
		}
		w, h = cfg.Width, cfg.Height
	case "image/webp":
		var ok bool
		if w, h, ok = webpSize(b); !ok {
			return "", false
		}
	default:
		return "", false
	}
	if w <= 0 || h <= 0 || w > maxSide || h > maxSide || w*h > maxPixels {
		return "", false
	}
	return ct, true
}

// webpSize reads the canvas size from the first chunk of a RIFF/WEBP file.
func webpSize(b []byte) (int, int, bool) {
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, false
	}
	switch string(b[12:16]) {
	case "VP8 ": // lossy: 3-byte frame tag, start code, 14-bit sizes
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, false
		}
		return int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff), true
	case "VP8L": // lossless: signature 0x2f, then 14-bit (size-1) fields
		if b[20] != 0x2f {
			return 0, 0, false
		}
		v := binary.LittleEndian.Uint32(b[21:25])
		return int(v&0x3fff) + 1, int((v>>14)&0x3fff) + 1, true
	case "VP8X": // extended: 24-bit (size-1) fields
		w := int(b[24]) | int(b[25])<<8 | int(b[26])<<16
		h := int(b[27]) | int(b[28])<<8 | int(b[29])<<16
		return w + 1, h + 1, true
	}
	return 0, 0, false
}
