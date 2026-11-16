// Package rates provides the ECB's daily euro foreign exchange reference
// rates for currency conversion.
//
// Rates are fetched lazily, only when something asks for them: at most once
// per freshness window, never in a background loop, never retried within a
// request, and not again for a while after a failure. The last good snapshot
// is persisted so a restart doesn't need the network and an outage serves
// stale (but honestly dated) rates.
package rates

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// URL is public, fixed, and carries no user data: the ECB only sees that the
// server fetched a file.
const URL = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml"

const (
	settingsKey  = "rates"
	freshFor     = 6 * time.Hour
	backoff      = 30 * time.Minute
	fetchTimeout = 5 * time.Second
	maxBytes     = 64 << 10
	minRates     = 20
)

// ErrUnavailable means there is no snapshot to serve: the first fetch failed
// or is backing off.
var ErrUnavailable = errors.New("rates: unavailable")

// ErrInvalid means the downloaded file failed validation.
var ErrInvalid = errors.New("rates: invalid reference rate file")

// Getter fetches a public URL; *fetch.Client in production.
type Getter interface {
	Get(ctx context.Context, url string) ([]byte, http.Header, error)
}

type snapshot struct {
	Rates api.Rates `json:"rates"`
	// FetchedAt is our clock, not the ECB's date: staleness is never derived
	// from the reference date, which lags over weekends and holidays.
	FetchedAt time.Time `json:"fetchedAt"`
}

type Service struct {
	store *store.Store
	get   Getter
	now   func() time.Time

	mu       sync.Mutex
	loaded   bool
	snap     *snapshot
	failedAt time.Time
	sf       singleflight.Group
}

// NewService fetches through the hardened public-URL client.
func NewService(st *store.Store) *Service {
	return New(st, fetch.New(fetch.Options{
		Timeout:      fetchTimeout,
		MaxSize:      maxBytes,
		MaxRedirects: 2,
		Accept:       "application/xml, text/xml",
	}), time.Now)
}

// New builds a service with an explicit fetcher and clock (tests).
func New(st *store.Store, get Getter, now func() time.Time) *Service {
	return &Service{store: st, get: get, now: now}
}

// Get returns the current snapshot, refreshing it first if it is older than
// the freshness window and no recent attempt failed.
func (s *Service) Get(ctx context.Context) (api.Rates, error) {
	if err := ctx.Err(); err != nil {
		return api.Rates{}, err
	}
	s.mu.Lock()
	s.load(ctx)
	snap, failedAt := s.snap, s.failedAt
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return api.Rates{}, err
	}

	now := s.now()
	// A negative age means the clock went backwards: treat it as stale rather
	// than fresh until the clock catches up.
	within := func(t time.Time, d time.Duration) bool {
		age := now.Sub(t)
		return age >= 0 && age < d
	}
	if snap != nil && within(snap.FetchedAt, freshFor) {
		return snap.Rates, nil
	}
	if !failedAt.IsZero() && within(failedAt, backoff) {
		return orUnavailable(snap)
	}
	// One attempt, shared by concurrent callers and detached from any one
	// caller's cancellation.
	v, _, _ := s.sf.Do("refresh", func() (any, error) {
		// A caller may have read stale state before the previous flight ended.
		// Recheck inside the flight so it cannot start a second fetch.
		s.mu.Lock()
		snap, failedAt := s.snap, s.failedAt
		s.mu.Unlock()
		now := s.now()
		if snap != nil && now.Sub(snap.FetchedAt) >= 0 && now.Sub(snap.FetchedAt) < freshFor {
			return snap, nil
		}
		if !failedAt.IsZero() && now.Sub(failedAt) >= 0 && now.Sub(failedAt) < backoff {
			return snap, nil
		}
		return s.refresh(context.WithoutCancel(ctx)), nil
	})
	return orUnavailable(v.(*snapshot))
}

func orUnavailable(snap *snapshot) (api.Rates, error) {
	if snap == nil {
		return api.Rates{}, ErrUnavailable
	}
	return snap.Rates, nil
}

// load reads the persisted snapshot once. Called with mu held.
func (s *Service) load(ctx context.Context) {
	if s.loaded {
		return
	}
	var stored snapshot
	if err := s.store.Setting(ctx, settingsKey, &stored); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slog.Warn("rates: load stored snapshot failed", "err", err)
		} else {
			s.loaded = true
		}
		return
	}
	s.loaded = true
	if validate(stored.Rates) == nil {
		s.snap = &stored
	}
}

// refresh makes one fetch attempt and returns the snapshot to serve.
func (s *Service) refresh(ctx context.Context) *snapshot {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	body, _, err := s.get.Get(ctx, URL)
	var r api.Rates
	if err == nil {
		r, err = Parse(body)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		// The URL is fixed and public, so the error carries no user data.
		classification := "fetch"
		if errors.Is(err, ErrInvalid) {
			classification = "invalid_snapshot"
		}
		slog.Warn("rates refresh failed", "reason", classification)
		s.failedAt = s.now()
		return s.snap
	}
	s.snap = &snapshot{Rates: r, FetchedAt: s.now()}
	s.failedAt = time.Time{}
	if err := s.store.SetSetting(ctx, settingsKey, s.snap); err != nil {
		slog.Warn("rates: persist snapshot failed", "err", err)
	}
	return s.snap
}

type envelope struct {
	Days []struct {
		Time  string `xml:"time,attr"`
		Rates []struct {
			Currency string `xml:"currency,attr"`
			Rate     string `xml:"rate,attr"`
		} `xml:"Cube"`
	} `xml:"Cube>Cube"`
}

var codeRe = regexp.MustCompile(`^[A-Z]{3}$`)

// Parse reads the ECB's eurofxref-daily.xml and validates it.
func Parse(body []byte) (api.Rates, error) {
	var env envelope
	if err := xml.Unmarshal(body, &env); err != nil {
		return api.Rates{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(env.Days) == 0 {
		return api.Rates{}, fmt.Errorf("%w: no reference day", ErrInvalid)
	}
	day := env.Days[0]
	r := api.Rates{Base: "EUR", Date: day.Time, Rates: make(map[string]float64, len(day.Rates))}
	for _, c := range day.Rates {
		v, err := strconv.ParseFloat(c.Rate, 64)
		if err != nil || !(v > 0) || math.IsInf(v, 0) || !codeRe.MatchString(c.Currency) {
			return api.Rates{}, fmt.Errorf("%w: rate for %q", ErrInvalid, c.Currency)
		}
		if _, exists := r.Rates[c.Currency]; exists {
			return api.Rates{}, fmt.Errorf("%w: duplicate currency", ErrInvalid)
		}
		r.Rates[c.Currency] = v
	}
	if err := validate(r); err != nil {
		return api.Rates{}, err
	}
	return r, nil
}

func validate(r api.Rates) error {
	if r.Base != "EUR" {
		return fmt.Errorf("%w: base %q", ErrInvalid, r.Base)
	}
	if _, err := time.Parse(time.DateOnly, r.Date); err != nil {
		return fmt.Errorf("%w: date %q", ErrInvalid, r.Date)
	}
	if len(r.Rates) < minRates {
		return fmt.Errorf("%w: only %d rates", ErrInvalid, len(r.Rates))
	}
	for code, v := range r.Rates {
		if !codeRe.MatchString(code) || code == "EUR" {
			return fmt.Errorf("%w: currency code %q", ErrInvalid, code)
		}
		if !(v > 0) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: rate for %s", ErrInvalid, code)
		}
	}
	return nil
}
