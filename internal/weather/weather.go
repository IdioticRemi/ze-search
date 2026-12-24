// Package weather provides the forecast for a profile's home area from
// Open-Meteo.
//
// A home area is personal, so only its coordinates, rounded to 0.1 degrees
// (about 11 km north to south), are sent. They and Open-Meteo's answer stay in
// memory: nothing here is written to SQLite, and logs and errors only carry a
// failure class, because a raw fetch error contains the request URL.
//
// Forecasts are fetched lazily, only when a profile asks: at most once per
// freshness window, never in a background loop, never retried within a
// request, and not again for a while after a failure.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
)

const (
	endpoint     = "https://api.open-meteo.com/v1/forecast"
	freshFor     = 30 * time.Minute
	backoff      = 2 * time.Minute
	fetchTimeout = 5 * time.Second
	maxBytes     = 64 << 10
	// Three days, so that a forecast cached before midnight still has a tomorrow.
	forecastDays = 3

	hour = 60 * 60 // in Unix time
)

// ErrUnavailable means there is no current forecast: the fetch failed or is
// backing off. It never says more, because it may end up in a log.
var ErrUnavailable = errors.New("weather: unavailable")

var errInvalid = errors.New("weather: invalid forecast")

// Getter fetches a public URL; *fetch.Client in production.
type Getter interface {
	Get(ctx context.Context, url string) ([]byte, http.Header, error)
}

// place is all that Open-Meteo is told, plus the scope (profile) that asked,
// which keeps profiles from learning about each other through the cache.
type place struct {
	scope, lat, lon string
}

// attempt is the outcome of the last fetch for a place; nil forecast if it failed.
type attempt struct {
	forecast *api.Weather
	at       time.Time
}

type Service struct {
	get Getter
	now func() time.Time

	mu       sync.Mutex
	attempts map[place]attempt
	flights  singleflight.Group
}

// NewService fetches through the hardened public-URL client. A redirect would
// pass the coordinates on, so none is followed.
func NewService() *Service {
	return New(fetch.New(fetch.Options{
		Timeout:      fetchTimeout,
		MaxSize:      maxBytes,
		MaxRedirects: 0,
		Accept:       "application/json",
	}), time.Now)
}

// New builds a service with an explicit fetcher and clock (tests).
func New(get Getter, now func() time.Time) *Service {
	return &Service{get: get, now: now, attempts: make(map[place]attempt)}
}

// Get returns the forecast for the home area of scope, a profile. Callers must have
// checked that the profile turned the weather on.
func (s *Service) Get(ctx context.Context, scope string, home api.HomeArea) (api.Weather, error) {
	if err := ctx.Err(); err != nil {
		return api.Weather{}, err
	}
	p := place{scope: scope, lat: coarse(home.Lat), lon: coarse(home.Lon)}
	last, ok := s.recent(p)
	if !ok {
		// One attempt, shared by concurrent callers and detached from any one
		// caller's cancellation.
		v, _, _ := s.flights.Do(strings.Join([]string{scope, p.lat, p.lon}, "|"), func() (any, error) {
			// The previous flight may have ended after this caller looked.
			if last, ok := s.recent(p); ok {
				return last, nil
			}
			return s.fetch(context.WithoutCancel(ctx), p), nil
		})
		last = v.(attempt)
	}
	if last.forecast == nil {
		return api.Weather{}, ErrUnavailable
	}
	w := *last.forecast
	w.Area = home.Label
	w.Now = s.now().Unix()
	if usesImperial(home) {
		toImperial(&w)
	}
	return w, nil
}

// toImperial converts here, because asking Open-Meteo for other units would
// tell it more than the rounded coordinates: which side of a border home is on.
func toImperial(w *api.Weather) {
	fahrenheit := func(c float64) float64 { return c*9/5 + 32 }
	w.Imperial = true
	w.Current.Temperature = fahrenheit(w.Current.Temperature)
	w.Hours, w.Days = slices.Clone(w.Hours), slices.Clone(w.Days) // the cache keeps its own
	for i := range w.Hours {
		w.Hours[i].Temperature = fahrenheit(w.Hours[i].Temperature)
	}
	for i := range w.Days {
		d := &w.Days[i]
		d.High, d.Low, d.Precipitation = fahrenheit(d.High), fahrenheit(d.Low), d.Precipitation/25.4
	}
}

// recent returns the last attempt if it still stands: a forecast while it is
// fresh, a failure while backing off.
func (s *Service) recent(p place) (attempt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, ok := s.attempts[p]
	return last, ok && last.stands(s.now())
}

func (a attempt) stands(now time.Time) bool {
	limit := freshFor
	if a.forecast == nil {
		limit = backoff
	}
	// A negative age means the clock went backwards: treat it as stale.
	age := now.Sub(a.at)
	return age >= 0 && age < limit
}

func (s *Service) fetch(ctx context.Context, p place) attempt {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	body, _, err := s.get.Get(ctx, p.url())
	a := attempt{at: s.now()}
	if err == nil {
		a.forecast, err = parse(body, a.at)
	}
	if err != nil {
		slog.Warn("weather fetch failed", "reason", failureClass(err))
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Also forgets the places of profiles that moved, were deleted or opted out.
	for old, last := range s.attempts {
		if !last.stands(a.at) {
			delete(s.attempts, old)
		}
	}
	s.attempts[p] = a
	return a
}

// failureClass describes err without quoting it: err may contain the request
// URL, and so the coordinates.
func failureClass(err error) string {
	var status *fetch.StatusError
	var timeout net.Error
	switch {
	case errors.Is(err, errInvalid):
		return "invalid_forecast"
	case errors.As(err, &status):
		return "status_" + strconv.Itoa(status.StatusCode)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	default:
		return "fetch"
	}
}

// coarse rounds a coordinate to 0.1 degrees.
func coarse(deg float64) string {
	return strconv.FormatFloat(math.Round(deg*10)/10+0, 'f', 1, 64) // +0 turns -0 into 0
}

// usNames are for home areas without a country code, whose country is named in
// the language of the place search.
var usNames = []string{
	"United States", "United States of America", "USA",
	"États-Unis", "États-Unis d'Amérique",
	"Verenigde Staten", "Verenigde Staten van Amerika",
	"Vereinigte Staaten", "Vereinigte Staaten von Amerika",
}

func usesImperial(home api.HomeArea) bool {
	if home.CountryCode != "" {
		return strings.EqualFold(home.CountryCode, "us")
	}
	for _, name := range usNames {
		if strings.EqualFold(home.Country, name) {
			return true
		}
	}
	return false
}

func (p place) url() string {
	q := url.Values{
		"latitude":      {p.lat},
		"longitude":     {p.lon},
		"current":       {"temperature_2m,weather_code,is_day"},
		"hourly":        {"temperature_2m,precipitation_probability,weather_code,is_day"},
		"daily":         {"weather_code,temperature_2m_max,temperature_2m_min,precipitation_sum,precipitation_probability_max,sunrise,sunset"},
		"timeformat":    {"unixtime"},
		"timezone":      {"auto"},
		"forecast_days": {strconv.Itoa(forecastDays)},
	}
	return endpoint + "?" + q.Encode()
}

// response is the part of Open-Meteo's answer that the card uses. Pointers
// tell a missing value from zero.
type response struct {
	TimeZone string `json:"timezone"`
	Units    struct {
		Temperature   string `json:"temperature_2m_max"`
		Precipitation string `json:"precipitation_sum"`
	} `json:"daily_units"`
	Current struct {
		Time        int64    `json:"time"`
		Temperature *float64 `json:"temperature_2m"`
		Code        *int     `json:"weather_code"`
		IsDay       int      `json:"is_day"`
	} `json:"current"`
	Hourly struct {
		Time        []int64    `json:"time"`
		Temperature []*float64 `json:"temperature_2m"`
		RainChance  []*float64 `json:"precipitation_probability"`
		Code        []*int     `json:"weather_code"`
		IsDay       []int      `json:"is_day"`
	} `json:"hourly"`
	Daily struct {
		Time          []int64    `json:"time"`
		Code          []*int     `json:"weather_code"`
		High          []*float64 `json:"temperature_2m_max"`
		Low           []*float64 `json:"temperature_2m_min"`
		Precipitation []*float64 `json:"precipitation_sum"`
		RainChance    []*float64 `json:"precipitation_probability_max"`
		Sunrise       []int64    `json:"sunrise"`
		Sunset        []int64    `json:"sunset"`
	} `json:"daily"`
}

var zoneRe = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)

// parse validates a forecast before it is used. Its errors never quote body,
// which repeats the coordinates.
func parse(body []byte, now time.Time) (*api.Weather, error) {
	var r response
	if json.Unmarshal(body, &r) != nil {
		return nil, errInvalid
	}
	c, h, d := r.Current, r.Hourly, r.Daily
	hours, days := len(h.Time), len(d.Time)
	if len(r.TimeZone) > 64 || !zoneRe.MatchString(r.TimeZone) ||
		r.Units.Temperature != "°C" || r.Units.Precipitation != "mm" ||
		!temperature(c.Temperature) || !code(c.Code) ||
		hours < 48 || hours > 24*forecastDays+2 || !steps(h.Time, 2*hour) ||
		len(h.Temperature) != hours || len(h.RainChance) != hours || len(h.Code) != hours || len(h.IsDay) != hours ||
		days < 2 || days > forecastDays || !steps(d.Time, 26*hour) ||
		len(d.Code) != days || len(d.High) != days || len(d.Low) != days || len(d.Precipitation) != days ||
		len(d.RainChance) != days || len(d.Sunrise) != days || len(d.Sunset) != days ||
		now.Unix() < h.Time[0] || now.Unix() >= h.Time[hours-1] ||
		c.Time < h.Time[0] || c.Time > h.Time[hours-1] ||
		d.Time[0] < h.Time[0]-2*hour || d.Time[0] > h.Time[0]+2*hour {
		return nil, errInvalid
	}
	w := &api.Weather{
		TimeZone: r.TimeZone,
		Current:  api.WeatherCurrent{Time: c.Time, Temperature: *c.Temperature, Code: *c.Code, IsDay: c.IsDay == 1},
	}
	for i, t := range h.Time {
		if !temperature(h.Temperature[i]) || !code(h.Code[i]) || !chance(h.RainChance[i]) {
			return nil, errInvalid
		}
		w.Hours = append(w.Hours, api.WeatherHour{
			Time: t, Temperature: *h.Temperature[i], Code: *h.Code[i], IsDay: h.IsDay[i] == 1, RainChance: percent(h.RainChance[i]),
		})
	}
	for i, t := range d.Time {
		if !temperature(d.High[i]) || !temperature(d.Low[i]) || *d.High[i] < *d.Low[i] || !code(d.Code[i]) || !chance(d.RainChance[i]) ||
			d.Precipitation[i] == nil || *d.Precipitation[i] < 0 || *d.Precipitation[i] > 5000 {
			return nil, errInvalid
		}
		day := api.WeatherDay{
			Time: t, High: *d.High[i], Low: *d.Low[i], Code: *d.Code[i], RainChance: percent(d.RainChance[i]), Precipitation: *d.Precipitation[i],
		}
		// Near the poles the sun can stay up or down all day. Open-Meteo then
		// gives two equal times, or times a whole day apart.
		if up := d.Sunset[i] - d.Sunrise[i]; up > 0 && up < 24*hour && d.Sunrise[i] > t-24*hour && d.Sunset[i] < t+48*hour {
			day.Sunrise, day.Sunset = d.Sunrise[i], d.Sunset[i]
		}
		w.Days = append(w.Days, day)
	}
	return w, nil
}

// temperature accepts anything measured on Earth.
func temperature(v *float64) bool { return v != nil && *v > -100 && *v < 70 }

// code accepts WMO weather interpretation codes.
func code(v *int) bool { return v != nil && *v >= 0 && *v <= 99 }

// chance accepts a missing value: not every weather model has one.
func chance(v *float64) bool { return v == nil || (*v >= 0 && *v <= 100) }

func percent(v *float64) *int {
	if v == nil {
		return nil
	}
	n := int(math.Round(*v))
	return &n
}

// steps reports whether times ascend by at most limit, so that none is absurd
// when one of them is known to be right.
func steps(ts []int64, limit int64) bool {
	for i := 1; i < len(ts); i++ {
		if d := ts[i] - ts[i-1]; d <= 0 || d > limit {
			return false
		}
	}
	return true
}
