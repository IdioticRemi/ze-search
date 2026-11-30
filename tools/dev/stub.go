package main

import (
	"net/http"
	"os"
	"path/filepath"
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

// stubHandler serves the SearXNG endpoints ze-search calls. Fixtures are read
// per request, so edits show up without a restart. It never logs queries.
func stubHandler(dir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		name, ok := stubCategories[r.URL.Query().Get("categories")]
		if !ok {
			http.Error(w, "no fixture for this category", http.StatusNotFound)
			return
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	})
	mux.HandleFunc("GET /autocompleter", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
	})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{}"))
	})
	return mux
}
