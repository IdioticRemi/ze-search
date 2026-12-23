package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
)

// peekResults is what a zz-peek search returns on Web and News: one result
// per Peek outcome.
func peekResults() []byte {
	type result struct {
		URL     string   `json:"url"`
		Title   string   `json:"title"`
		Content string   `json:"content"`
		Engines []string `json:"engines"`
	}
	var results []result
	for _, r := range [][3]string{
		{"https://tides.example/2026/how-tides-work", "How tides work", "Why most coasts see two high tides a day."},
		{"https://proxy.example/guide", "Configuring a reverse proxy", "A short guide with configuration examples."},
		{"https://pdf.example/report.pdf", "Annual tide report (PDF)", "Tables for every port."},
		{"https://app.example/", "Tide dashboard", "A live dashboard that needs JavaScript."},
		{"https://refused.example/", "Members' tide forum", "Discussions about tides."},
		{"https://slow.example/", "Slow tide archive", "Historic tide records."},
		{"http://plain.example/", "Old tide tables", "Served without https."},
	} {
		results = append(results, result{r[0], r[1], r[2], []string{"duckduckgo"}})
	}
	b, _ := json.Marshal(map[string]any{
		"query": "", "results": results, "answers": []any{}, "corrections": []any{},
		"infoboxes": []any{}, "suggestions": []any{}, "unresponsive_engines": []any{},
	})
	return b
}

// peekPages answers for the hosts of peekResults and passes on the rest.
// slow.example never answers its first request, so a second press succeeds.
func peekPages(root string, next http.Handler) http.Handler {
	var mu sync.Mutex
	slow := 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.PathValue("host")
		if !wantsPage(r) {
			next.ServeHTTP(w, r)
			return
		}
		file := "reader.html"
		switch host {
		case "tides.example":
		case "slow.example":
			mu.Lock()
			slow++
			first := slow == 1
			mu.Unlock()
			if first {
				<-r.Context().Done()
				return
			}
		case "app.example":
			file = "shell.html"
		case "pdf.example":
			w.Header().Set("Content-Type", "application/pdf")
			w.Write([]byte("%PDF-1.7"))
			return
		case "refused.example":
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		default:
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeFile(w, r, filepath.Join(root, "internal/pages/testdata", file))
	})
}

func wantsPage(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Accept"), "text/html")
}

// pageLog lists the hosts whose pages were requested, in order, so journeys
// can prove that nothing is fetched before it is asked for.
type pageLog struct {
	mu    sync.Mutex
	hosts []string
}

func (l *pageLog) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantsPage(r) {
			l.mu.Lock()
			l.hosts = append(l.hosts, r.PathValue("host"))
			l.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

func (l *pageLog) serve(w http.ResponseWriter, _ *http.Request) {
	l.mu.Lock()
	hosts := append([]string{}, l.hosts...) // never null
	l.mu.Unlock()
	writeJSON(w, hosts)
}
