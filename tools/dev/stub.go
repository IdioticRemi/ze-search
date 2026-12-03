package main

import (
	"net/http"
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
const (
	scenarioEmpty = "zz-empty"
	scenarioDown  = "zz-down"
	scenarioHang  = "zz-hang"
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
		switch {
		case strings.Contains(q, scenarioEmpty):
			body = []byte(`{"query":"","number_of_results":0,"results":[],"answers":[],"corrections":[],"infoboxes":[],"suggestions":[],"unresponsive_engines":[]}`)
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
