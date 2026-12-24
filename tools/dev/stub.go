package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// stubCategories maps the SearXNG categories the adapter requests to fixture
// files, so every vertical renders real-looking results offline.
var stubCategories = map[string]string{
	"general": "search.json",
	"images":  "images.json",
	"map":     "maps.json",
	"news":    "news.json",
	"videos":  "videos.json",
}

// Queries containing one of these words switch the SearXNG stub into a
// failure mode, so e2e tests and manual runs can reach every UI state:
//
//	zz-empty     no results
//	zz-down      SearXNG answers 503
//	zz-hang      no answer until POST /stub/release; after that, it answers at once
//	zz-paywall   the first result moves to paywall.example, whose articles are restricted
//	zz-fresh     the first result becomes https://fresh.example/<n>, where n counts
//	             requests for that exact query, so each alert poll finds one new link
//	zz-infobox   the topic summary gains a photo and facts
//	zz-peek      results whose pages cover every Peek outcome (see peekPages)
const (
	scenarioEmpty   = "zz-empty"
	scenarioDown    = "zz-down"
	scenarioHang    = "zz-hang"
	scenarioPaywall = "zz-paywall"
	scenarioFresh   = "zz-fresh"
	scenarioInfobox = "zz-infobox"
	scenarioPeek    = "zz-peek"
)

// stubHandler serves everything a dev or e2e stack reaches out to: the
// SearXNG endpoints ze-search calls, an OpenAI-compatible AI endpoint under
// /v1, a translation service at /deeplx, and /fetch/{host}/{path} for the untrusted fetches internal/fetch
// routes here (ZE_FETCH_STUB). root is the repository root. Fixtures are read
// per request, so edits show up without a restart. It never logs queries.
func stubHandler(root string) http.Handler {
	searxng := filepath.Join(root, fixtures)
	var releaseOnce sync.Once
	release := make(chan struct{})
	var freshMu sync.Mutex
	fresh := map[string]int{}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		switch {
		case strings.Contains(q, scenarioDown):
			http.Error(w, "stub: down", http.StatusServiceUnavailable)
			return
		case strings.Contains(q, scenarioHang):
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		name, ok := stubCategories[r.URL.Query().Get("categories")]
		if !ok {
			http.Error(w, "no fixture for this category", http.StatusNotFound)
			return
		}
		body, err := os.ReadFile(filepath.Join(searxng, name))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if strings.Contains(q, scenarioEmpty) {
			body = []byte(`{"query":"","number_of_results":0,"results":[],"answers":[],"corrections":[],"infoboxes":[],"suggestions":[],"unresponsive_engines":[]}`)
		} else if page := r.URL.Query().Get("pageno"); page != "" && page != "1" {
			body = rewriteResults(body, func(_ int, u *url.URL) {
				v := u.Query()
				v.Set("zz-page", page)
				u.RawQuery = v.Encode()
			})
		}
		if strings.Contains(q, scenarioPeek) {
			body = peekResults()
		}
		if strings.Contains(q, scenarioFresh) {
			freshMu.Lock()
			fresh[q]++
			n := fresh[q]
			freshMu.Unlock()
			body = rewriteResults(body, func(i int, u *url.URL) {
				if i == 0 {
					u.Host, u.Path, u.RawQuery = "fresh.example", "/"+strconv.Itoa(n), ""
				}
			})
		}
		if strings.Contains(q, scenarioInfobox) {
			rich, err := os.ReadFile(filepath.Join(searxng, "infobox.json"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			body = replaceInfoboxes(body, rich)
		}
		if strings.Contains(q, scenarioPaywall) {
			body = rewriteResults(body, func(i int, u *url.URL) {
				if i == 0 {
					u.Host = "paywall.example"
				}
			})
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	})
	mux.HandleFunc("POST /stub/release", func(w http.ResponseWriter, r *http.Request) {
		releaseOnce.Do(func() { close(release) })
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /autocompleter", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		w.Header().Set("Content-Type", "application/json")
		if q == "" || strings.HasPrefix(q, "!") {
			w.Write([]byte("[]"))
			return
		}
		writeJSON(w, []string{q + " tutorial", q + " examples", q + " vs actix"})
	})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{}"))
	})
	mux.HandleFunc("GET /nominatim/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":0,"message":"OK"}`))
	})
	mux.HandleFunc("GET /nominatim/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		switch {
		case strings.Contains(q, scenarioDown):
			http.Error(w, "stub: down", http.StatusServiceUnavailable)
			return
		case strings.Contains(q, scenarioHang):
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		case strings.Contains(q, scenarioEmpty):
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte("[]"))
			return
		}
		if vb := r.URL.Query().Get("viewbox"); vb != "" {
			if r.URL.Query().Get("bounded") != "1" {
				http.Error(w, "stub: bounded=1 required with viewbox", http.StatusBadRequest)
				return
			}
			parts := strings.Split(vb, ",")
			if len(parts) != 4 {
				http.Error(w, "stub: bad viewbox", http.StatusBadRequest)
				return
			}
			west, err0 := strconv.ParseFloat(parts[0], 64)
			south, err1 := strconv.ParseFloat(parts[1], 64)
			east, err2 := strconv.ParseFloat(parts[2], 64)
			north, err3 := strconv.ParseFloat(parts[3], 64)
			if err0 != nil || err1 != nil || err2 != nil || err3 != nil {
				http.Error(w, "stub: bad viewbox numbers", http.StatusBadRequest)
				return
			}
			writeJSON(w, nominatimStubPlaces(west, south, east, north, true))
			return
		}
		writeJSON(w, nominatimStubPlaces(0, 0, 0, 0, false))
	})
	translations := &translateStub{release: release}
	mux.Handle("POST /deeplx", translations)
	mux.Handle("/v1/", aiStub())
	pages := &pageLog{}
	mux.HandleFunc("GET /stub/pages", pages.serve)
	weather := &weatherStub{root: root}
	mux.HandleFunc("GET /stub/weather", weather.serveQueries)
	mux.HandleFunc("GET /fetch/api.open-meteo.com/v1/forecast", weather.serveForecast)
	mux.Handle("GET /fetch/{host}/{path...}", pages.record(peekPages(root, fetchStub(root))))
	// Counts by path, so a journey can prove that something was never asked.
	var countMu sync.Mutex
	counts := map[string]int{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stub/requests" {
			countMu.Lock()
			defer countMu.Unlock()
			writeJSON(w, counts)
			return
		}
		countMu.Lock()
		counts[r.URL.Path]++
		countMu.Unlock()
		mux.ServeHTTP(w, r)
	})
}

// rewriteResults edits every result URL in a SearXNG response, e.g. so later
// pages differ from page 1 and "Show more" and paging add new rows.
func rewriteResults(body []byte, edit func(i int, u *url.URL)) []byte {
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return body
	}
	results, _ := doc["results"].([]any)
	for i, r := range results {
		res, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if s, ok := res["url"].(string); ok {
			if u, err := url.Parse(s); err == nil {
				edit(i, u)
				res["url"] = u.String()
			}
		}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return body
	}
	return out
}

// replaceInfoboxes swaps body's infoboxes for those of another response.
func replaceInfoboxes(body, from []byte) []byte {
	var doc, src map[string]json.RawMessage
	if json.Unmarshal(body, &doc) != nil || json.Unmarshal(from, &src) != nil {
		return body
	}
	doc["infoboxes"] = src["infoboxes"]
	out, err := json.Marshal(doc)
	if err != nil {
		return body
	}
	return out
}

// nominatimStubPlaces returns disjoint OpenStreetMap-shaped jsonv2 places for
// Ghent center vs. Ghent east (Dampoort), and an empty list outside Ghent, so
// bounded area-search flows can run completely offline.
func nominatimStubPlaces(west, south, east, north float64, bounded bool) []map[string]any {
	centerPlaces := []map[string]any{
		{
			"osm_type":     "node",
			"osm_id":       13779471500,
			"lat":          "51.0445594",
			"lon":          "3.7266116",
			"category":     "shop",
			"type":         "bakery",
			"name":         "Mayana Bakery",
			"display_name": "Mayana Bakery, 99, Sint-Pietersnieuwstraat, Ghent, Belgium",
			"address": map[string]any{
				"house_number": "99",
				"road":         "Sint-Pietersnieuwstraat",
				"city":         "Ghent",
				"postcode":     "9000",
				"country":      "Belgium",
				"country_code": "be",
			},
			"extratags": map[string]any{
				"opening_hours": "Mo-Sa 11:00-18:00",
			},
		},
		{
			"osm_type":     "node",
			"osm_id":       13658591182,
			"lat":          "51.0457626",
			"lon":          "3.7222165",
			"category":     "shop",
			"type":         "bakery",
			"name":         "Norman bakery",
			"display_name": "Norman bakery, 9, Kortrijksepoortstraat, Ghent, Belgium",
			"address": map[string]any{
				"house_number": "9",
				"road":         "Kortrijksepoortstraat",
				"city":         "Ghent",
				"postcode":     "9000",
				"country":      "Belgium",
				"country_code": "be",
			},
			"extratags": map[string]any{
				"opening_hours": "Mo,Th,Fr 07:00-18:00; Sa 07:00-17:00; Su 07:00-14:00; Tu,We off",
			},
		},
		{
			"osm_type":     "node",
			"osm_id":       9562793369,
			"lat":          "51.0523000",
			"lon":          "3.7243186",
			"category":     "shop",
			"type":         "bakery",
			"name":         "Kultur Bakery",
			"display_name": "Kultur Bakery, 8, Voldersstraat, Ghent, Belgium",
			"address": map[string]any{
				"house_number": "8",
				"road":         "Voldersstraat",
				"city":         "Ghent",
				"postcode":     "9000",
				"country":      "Belgium",
				"country_code": "be",
			},
			"extratags": map[string]any{
				"opening_hours": "Tu-Fr 08:30-18:00, Sa 08:00-18:00, Su 08:00-13:00",
				"website":       "https://www.kultur-gent.com/",
				"phone":         "+32 9 430 07 00",
			},
		},
	}
	eastPlaces := []map[string]any{
		{
			"osm_type":     "node",
			"osm_id":       9900001001,
			"lat":          "51.0565000",
			"lon":          "3.7485000",
			"category":     "shop",
			"type":         "bakery",
			"name":         "Dampoort Boulangerie",
			"display_name": "Dampoort Boulangerie, 14, Dampoortstraat, Ghent, Belgium",
			"address": map[string]any{
				"house_number": "14",
				"road":         "Dampoortstraat",
				"city":         "Ghent",
				"postcode":     "9000",
				"country":      "Belgium",
				"country_code": "be",
			},
			"extratags": map[string]any{
				"opening_hours": "Mo-Su 07:30-18:00",
			},
		},
		{
			"osm_type":     "node",
			"osm_id":       9900001002,
			"lat":          "51.0592000",
			"lon":          "3.7532000",
			"category":     "shop",
			"type":         "bakery",
			"name":         "Sint-Amandsberg Bakery",
			"display_name": "Sint-Amandsberg Bakery, 22, Antwerpsesteenweg, Ghent, Belgium",
			"address": map[string]any{
				"house_number": "22",
				"road":         "Antwerpsesteenweg",
				"city":         "Ghent",
				"postcode":     "9040",
				"country":      "Belgium",
				"country_code": "be",
			},
			"extratags": map[string]any{
				"opening_hours": "Tu-Sa 08:00-17:30",
			},
		},
	}
	if !bounded {
		return centerPlaces
	}
	all := append(centerPlaces, eastPlaces...)
	out := make([]map[string]any, 0, len(all))
	for _, p := range all {
		lat, _ := strconv.ParseFloat(p["lat"].(string), 64)
		lon, _ := strconv.ParseFloat(p["lon"].(string), 64)
		if lat >= south && lat <= north && lon >= west && lon <= east {
			out = append(out, p)
		}
	}
	return out
}
