package weather

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
)

// recorded is when the fixtures were downloaded: 2026-12-23 22:22 UTC.
var recorded = time.Unix(1798064553, 0)

// home is far more precise than anything that may leave the server.
var home = api.HomeArea{Label: "Paris", Lat: 48.856613, Lon: 2.352222, CountryCode: "fr"}

type fakeGetter struct {
	mu   sync.Mutex
	body []byte
	err  error
	urls []string
	wait chan struct{} // if set, Get blocks until it closes
}

func (f *fakeGetter) Get(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	f.mu.Lock()
	f.urls = append(f.urls, rawURL)
	body, err := f.body, f.err
	f.mu.Unlock()
	if f.wait != nil {
		<-f.wait
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, nil, err
	}
	return body, nil, nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestForecast(t *testing.T) {
	g := &fakeGetter{body: fixture(t, "paris.json")}
	w, err := New(g, (&clock{recorded}).now).Get(context.Background(), "a", home)
	if err != nil {
		t.Fatal(err)
	}
	if w.Area != "Paris" || w.TimeZone != "Europe/Paris" || w.Imperial || w.Now != recorded.Unix() ||
		w.Current != (api.WeatherCurrent{Time: 1798064100, Temperature: 8.8, Code: 2}) {
		t.Errorf("forecast = %+v", w)
	}
	if len(w.Hours) != 72 || w.Hours[12].Code != 3 || *w.Hours[12].RainChance != 3 || !w.Hours[12].IsDay {
		t.Errorf("%d hours, 12th = %+v", len(w.Hours), w.Hours[12])
	}
	if d := w.Days[1]; len(w.Days) != 3 || d.High != 10.8 || d.Low != 7.1 || *d.RainChance != 13 || d.Sunrise != 1798098157 || d.Sunset != 1798127845 {
		t.Errorf("tomorrow = %+v", d)
	}
}

// Only rounded coordinates and fixed parameters may be in the request.
func TestRequestHoldsOnlyRoundedCoordinates(t *testing.T) {
	for _, tt := range []struct {
		home     api.HomeArea
		lat, lon string
	}{
		{home, "48.9", "2.4"},
		{api.HomeArea{Label: "Secret", Lat: 40.712776, Lon: -74.005974, CountryCode: "us"}, "40.7", "-74.0"},
		{api.HomeArea{Label: "Secret", Lat: -0.049, Lon: 179.96, Country: "Secret"}, "0.0", "180.0"},
		{api.HomeArea{Label: "Secret", Lat: -89.95123, Lon: -179.94, Country: "Secret"}, "-90.0", "-179.9"},
	} {
		g := &fakeGetter{err: errors.New("offline")}
		New(g, time.Now).Get(context.Background(), "prf_4242", tt.home)
		if len(g.urls) != 1 {
			t.Fatalf("%d requests", len(g.urls))
		}
		u, err := url.Parse(g.urls[0])
		if err != nil {
			t.Fatal(err)
		}
		if u.Scheme+"://"+u.Host+u.Path != "https://api.open-meteo.com/v1/forecast" {
			t.Errorf("requested %s", u)
		}
		q := u.Query()
		if q.Get("latitude") != tt.lat || q.Get("longitude") != tt.lon {
			t.Errorf("sent %s, want %s, %s", u.RawQuery, tt.lat, tt.lon)
		}
		for name := range q {
			switch name {
			case "latitude", "longitude", "current", "hourly", "daily", "timeformat", "timezone", "forecast_days":
			default:
				t.Errorf("unexpected parameter %s", name)
			}
		}
		for _, secret := range []string{"Secret", "4242", "48.85", "2.35", "40.71", "74.005"} {
			if strings.Contains(u.String(), secret) {
				t.Errorf("%s leaks %s", u, secret)
			}
		}
	}
}

func TestCachesPerProfileAndPlace(t *testing.T) {
	c := &clock{recorded}
	g := &fakeGetter{body: fixture(t, "paris.json")}
	s := New(g, c.now)
	get := func(scope string, h api.HomeArea, requests int) api.Weather {
		t.Helper()
		w, err := s.Get(context.Background(), scope, h)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.urls) != requests {
			t.Fatalf("%d requests, want %d", len(g.urls), requests)
		}
		return w
	}
	get("a", home, 1)
	c.t = c.t.Add(freshFor - time.Second)
	renamed := home
	renamed.Label = "Home"
	if w := get("a", renamed, 1); w.Area != "Home" || w.Now != c.t.Unix() {
		t.Errorf("cached forecast for %q at %d", w.Area, w.Now)
	}
	get("b", home, 2) // another profile never sees that this one asked
	moved := home
	moved.Lat = 45.76
	get("a", moved, 3)
	c.t = c.t.Add(time.Second)
	get("a", home, 4)
	if len(s.attempts) != 3 {
		t.Errorf("%d places kept, want the 3 fresh ones", len(s.attempts))
	}
}

func TestFailureThenSuccess(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	const address = "https://api.open-meteo.com/v1/forecast?latitude=48.9&longitude=2.4"
	for _, tt := range []struct {
		name, reason string
		body         []byte
		err          error
	}{
		{"timeout", "timeout", nil, &url.Error{Op: "Get", URL: address, Err: context.DeadlineExceeded}},
		{"refused", "fetch", nil, &url.Error{Op: "Get", URL: address, Err: errors.New("dial 48.9")}},
		{"status", "status_429", nil, fmt.Errorf("%s: %w", address, &fetch.StatusError{StatusCode: 429})},
		{"invalid", "invalid_forecast", []byte(`{"latitude":48.9,"longitude":2.4,"timezone":48.9}`), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logs.Reset()
			c := &clock{recorded}
			g := &fakeGetter{body: tt.body, err: tt.err}
			s := New(g, c.now)
			for range 2 {
				if _, err := s.Get(context.Background(), "a", home); err != ErrUnavailable {
					t.Fatalf("err = %v, want exactly ErrUnavailable", err)
				}
			}
			if len(g.urls) != 1 {
				t.Errorf("%d requests while backing off, want 1", len(g.urls))
			}
			if out := logs.String(); !strings.Contains(out, "reason="+tt.reason+"\n") || strings.Contains(out, "48.9") || strings.Contains(out, "2.4") || strings.Contains(out, "open-meteo") {
				t.Errorf("logs: %s", out)
			}

			g.body, g.err = fixture(t, "paris.json"), nil
			c.t = c.t.Add(backoff)
			if w, err := s.Get(context.Background(), "a", home); err != nil || len(w.Hours) != 72 {
				t.Fatalf("after the pause: %v", err)
			}

			// An outdated forecast isn't served once it can't be renewed.
			g.err = errors.New("offline")
			c.t = c.t.Add(freshFor)
			if _, err := s.Get(context.Background(), "a", home); err != ErrUnavailable {
				t.Errorf("stale forecast: err = %v", err)
			}
		})
	}
}

func TestConcurrentCallersShareOneRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &fakeGetter{body: fixture(t, "paris.json"), wait: make(chan struct{})}
		s := New(g, (&clock{recorded}).now)
		first, cancel := context.WithCancel(context.Background())
		call := func(ctx context.Context) {
			go func() {
				if _, err := s.Get(ctx, "a", home); err != nil {
					t.Error(err)
				}
			}()
			synctest.Wait() // until it waits for the request
		}
		call(first)
		for range 7 {
			call(context.Background())
		}
		cancel() // the caller that started the request leaving doesn't end it
		close(g.wait)
		synctest.Wait()
		if len(g.urls) != 1 {
			t.Errorf("%d requests, want 1", len(g.urls))
		}
	})
}

func TestRejectsInvalidForecasts(t *testing.T) {
	edit := func(change func(doc map[string]any)) []byte {
		var doc map[string]any
		if err := json.Unmarshal(fixture(t, "paris.json"), &doc); err != nil {
			t.Fatal(err)
		}
		change(doc)
		b, _ := json.Marshal(doc)
		return b
	}
	set := func(section, field string, i int, v any) []byte {
		return edit(func(doc map[string]any) { doc[section].(map[string]any)[field].([]any)[i] = v })
	}
	for name, body := range map[string][]byte{
		"empty":            nil,
		"HTML":             []byte("<html>"),
		"error":            []byte(`{"error":true,"reason":"Daily API request limit exceeded."}`),
		"no zone":          edit(func(d map[string]any) { delete(d, "timezone") }),
		"zone path":        edit(func(d map[string]any) { d["timezone"] = "../etc" }),
		"wrong unit":       edit(func(d map[string]any) { d["daily_units"].(map[string]any)["temperature_2m_max"] = "°F" }),
		"no current":       edit(func(d map[string]any) { delete(d, "current") }),
		"short column":     edit(func(d map[string]any) { h := d["hourly"].(map[string]any); h["is_day"] = h["is_day"].([]any)[1:] }),
		"null hour":        set("hourly", "temperature_2m", 5, nil),
		"no current time":  edit(func(d map[string]any) { delete(d["current"].(map[string]any), "time") }),
		"milliseconds":     edit(func(d map[string]any) { d["current"].(map[string]any)["time"] = 1798064100000 }),
		"far last hour":    set("hourly", "time", 71, 1e15),
		"far last day":     set("daily", "time", 2, 1e15),
		"hot hour":         set("hourly", "temperature_2m", 5, 1000),
		"times go back":    set("hourly", "time", 5, 0),
		"chance over 100":  set("hourly", "precipitation_probability", 5, 101),
		"unknown code":     set("daily", "weather_code", 1, 100),
		"low above high":   set("daily", "temperature_2m_min", 1, 60),
		"negative amount":  set("daily", "precipitation_sum", 1, -1),
		"no daily amounts": edit(func(d map[string]any) { delete(d["daily"].(map[string]any), "precipitation_sum") }),
	} {
		if _, err := parse(body, recorded); err != errInvalid {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := parse(fixture(t, "paris.json"), recorded.AddDate(0, 0, 3)); err != errInvalid {
		t.Errorf("forecast for other days: err = %v", err)
	}
	// Not every weather model has a rain chance.
	w, err := parse(set("hourly", "precipitation_probability", 5, nil), recorded)
	if err != nil || w.Hours[5].RainChance != nil {
		t.Errorf("missing chance: %v", err)
	}
}

// Open-Meteo isn't asked for other units: that would tell it the country.
func TestImperialIsConvertedHere(t *testing.T) {
	g := &fakeGetter{body: fixture(t, "paris.json")}
	s := New(g, (&clock{recorded}).now)
	for _, tt := range []struct {
		home     api.HomeArea
		imperial bool
		high     float64
	}{
		{api.HomeArea{CountryCode: "us"}, true, 51.44},
		{api.HomeArea{Country: "États-Unis"}, true, 51.44},
		{api.HomeArea{CountryCode: "ca", Country: "Canada"}, false, 10.8},
	} {
		w, err := s.Get(context.Background(), "a", tt.home)
		if err != nil || w.Imperial != tt.imperial || math.Abs(w.Days[1].High-tt.high) > 0.001 {
			t.Errorf("%+v: %v %v, %v", tt.home, w.Imperial, w.Days, err)
		}
	}
	if len(g.urls) != 1 {
		t.Errorf("%d different requests, want 1", len(g.urls))
	}
}

func TestPolarNight(t *testing.T) {
	w, err := parse(fixture(t, "longyearbyen.json"), recorded)
	if err != nil || w.Days[0].Sunrise != 0 || w.Days[0].Sunset != 0 {
		t.Errorf("Longyearbyen = %+v, %v", w, err)
	}
}
