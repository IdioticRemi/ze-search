package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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
//	zz-hang      no answer until POST /stub/release (or the client gives up)
//	zz-paywall   the first result moves to paywall.example, whose articles are restricted
const (
	scenarioEmpty   = "zz-empty"
	scenarioDown    = "zz-down"
	scenarioHang    = "zz-hang"
	scenarioPaywall = "zz-paywall"
)

// stubHandler serves everything a dev or e2e stack reaches out to: the
// SearXNG endpoints ze-search calls, an OpenAI-compatible AI endpoint under
// /v1, and /fetch/{host}/{path} for the untrusted fetches internal/fetch
// routes here (ZE_FETCH_STUB). root is the repository root. Fixtures are read
// per request, so edits show up without a restart. It never logs queries.
func stubHandler(root string) http.Handler {
	searxng := filepath.Join(root, fixtures)
	var mu sync.Mutex
	release := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		switch {
		case strings.Contains(q, scenarioDown):
			http.Error(w, "stub: down", http.StatusServiceUnavailable)
			return
		case strings.Contains(q, scenarioHang):
			mu.Lock()
			ch := release
			mu.Unlock()
			select {
			case <-ch:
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
		mu.Lock()
		close(release)
		release = make(chan struct{})
		mu.Unlock()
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
	mux.Handle("/v1/", aiStub())
	mux.Handle("GET /fetch/{host}/{path...}", fetchStub(root))
	return mux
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
