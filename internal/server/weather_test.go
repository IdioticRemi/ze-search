package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/store"
	"github.com/IdioticRemi/ze-search/internal/weather"
)

type fakeWeather struct {
	ok    bool
	calls int
}

func (f *fakeWeather) Get(_ context.Context, rawURL string) ([]byte, http.Header, error) {
	f.calls++
	if !f.ok {
		return nil, nil, errors.New("GET " + rawURL)
	}
	b, err := os.ReadFile("../weather/testdata/paris.json")
	return b, nil, err
}

func TestWeatherAPI(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	home := &api.HomeArea{Label: "Paris", Lat: 48.856613, Lon: 2.352222, CountryCode: "fr"}
	for _, tt := range []struct {
		name    string
		on, ok  bool
		home    *api.HomeArea
		status  int
		code    string
		fetches int
	}{
		{"off", false, true, home, 404, "weather_disabled", 0},
		{"no home area", true, true, nil, 404, "home_area_required", 0},
		{"unavailable", true, false, home, 503, "weather_unavailable", 1},
		{"on", true, true, home, 200, "", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := &fakeWeather{ok: tt.ok}
			srv, h := newNoneModeMatrixServer(t)
			srv.weather = weather.New(g, func() time.Time { return time.Unix(1798064553, 0) })
			p := store.DefaultPrefs()
			if p.Weather {
				t.Error("the weather is on by default")
			}
			p.Weather, p.HomeArea = tt.on, tt.home
			if err := srv.store.SetPrefs(context.Background(), store.OwnerID, p); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				w := do(h, "GET", "/api/weather", "", nil)
				if w.Code != tt.status || responseErrorCode(w) != tt.code || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%d %s", w.Code, w.Body)
				}
				if strings.Contains(w.Body.String(), "48.8") || strings.Contains(w.Body.String(), "48.9") {
					t.Errorf("coordinates in the answer: %s", w.Body)
				}
				if tt.status != 200 {
					continue
				}
				var out api.Weather
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Area != "Paris" || len(out.Hours) != 72 {
					t.Errorf("%+v, %v", out, err)
				}
			}
			if w := do(h, "GET", "/api/weather", "", map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != 403 {
				t.Errorf("another site: %d", w.Code)
			}
			if g.calls != tt.fetches {
				t.Errorf("%d requests, want %d", g.calls, tt.fetches)
			}
		})
	}
	if s := logs.String(); strings.Contains(s, "48.") || strings.Contains(s, "2.35") || strings.Contains(s, "open-meteo") {
		t.Errorf("logs: %s", s)
	}
}

func TestPutPrefsKeepsWeatherWhenOmitted(t *testing.T) {
	h, _, st := newTestServer(t)
	for _, tt := range []struct {
		body string
		want bool
	}{
		{`{"safeSearch":0,"language":"auto"}`, false},
		{`{"safeSearch":0,"language":"auto","weather":true}`, true},
		{`{"safeSearch":1,"language":"auto"}`, true},
		{`{"safeSearch":1,"language":"auto","weather":false}`, false},
	} {
		if w := do(h, "PUT", "/api/prefs", tt.body, sameOriginHdr); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		p, err := st.Prefs(context.Background(), store.OwnerID)
		if err != nil || p.Weather != tt.want {
			t.Errorf("after %s: weather = %v, %v", tt.body, p.Weather, err)
		}
	}
}
