package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const weatherFixtures = "internal/weather/testdata"

// weatherStub answers as Open-Meteo with a recorded forecast, moved to today.
// It has no forecast for the South Pole, so journeys can reach the failure
// state, and it lists the queries it got at GET /stub/weather, so they can
// prove what was sent.
type weatherStub struct {
	root    string
	mu      sync.Mutex
	queries []string
}

func (s *weatherStub) serveQueries(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	queries := append([]string{}, s.queries...) // never null
	s.mu.Unlock()
	writeJSON(w, queries)
}

func (s *weatherStub) serveForecast(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.queries = append(s.queries, r.URL.RawQuery)
	s.mu.Unlock()
	q := r.URL.Query()
	if q.Get("latitude") == "-90.0" {
		http.Error(w, "stub: down", http.StatusServiceUnavailable)
		return
	}
	name := "paris.json"
	if q.Get("temperature_unit") == "fahrenheit" {
		name = "new-york.json"
	}
	body, err := os.ReadFile(filepath.Join(s.root, weatherFixtures, name))
	if err == nil {
		body, err = moveForecast(body, time.Now())
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// moveForecast shifts every time in a recorded forecast, so that its first day
// is now's date in the forecast's time zone.
func moveForecast(body []byte, now time.Time) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	zone, _ := doc["timezone"].(string)
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	hourly := doc["hourly"].(map[string]any)
	daily := doc["daily"].(map[string]any)
	current := doc["current"].(map[string]any)
	y, m, d := now.In(loc).Date()
	shift := float64(time.Date(y, m, d, 0, 0, 0, 0, loc).Unix()) - daily["time"].([]any)[0].(float64)
	for _, times := range []any{hourly["time"], daily["time"], daily["sunrise"], daily["sunset"]} {
		list := times.([]any)
		for i, t := range list {
			list[i] = t.(float64) + shift
		}
	}
	current["time"] = now.Truncate(15 * time.Minute).Unix()
	return json.Marshal(doc)
}
