package main

import (
	"bytes"
	"encoding/json"
	"hash/fnv"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// braveFixtures maps Brave API endpoints to the adapter's own fixtures, so a
// Brave provider added to a dev or e2e stack answers offline.
var braveFixtures = map[string]string{
	"res/v1/web/search":    "search.json",
	"res/v1/images/search": "images.json",
	"res/v1/news/search":   "news.json",
	"res/v1/videos/search": "videos.json",
}

// fetchStub answers the untrusted fetches ze-search would otherwise make to
// the internet (ZE_FETCH_STUB): ECB rates, favicons, result images, and
// article pages for AI reading and paywall checks, plus the APIs of hosted
// providers (only Brave has fixtures here). Images are generated, one colour
// per URL, so screenshots show distinct thumbnails.
func fetchStub(root string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, path := r.PathValue("host"), r.PathValue("path")
		file := ""
		switch accept := r.Header.Get("Accept"); {
		case host == "api.search.brave.com":
			name, ok := braveFixtures[path]
			if !ok {
				http.Error(w, "no Brave fixture for this endpoint", http.StatusNotFound)
				return
			}
			file = "internal/providers/brave/testdata/" + name
			w.Header().Set("Content-Type", "application/json")
		case host == "api.mojeek.com" || host == "api2.marginalia-search.com":
			http.Error(w, "no fixtures for this provider", http.StatusNotFound)
			return
		case host == "www.ecb.europa.eu":
			file = "internal/rates/testdata/eurofxref-daily.xml"
			w.Header().Set("Content-Type", "text/xml")
		case strings.HasPrefix(accept, "image/"):
			w0, h0 := 240, 160
			if path == "favicon.ico" {
				w0, h0 = 32, 32
			}
			w.Header().Set("Content-Type", "image/png")
			png.Encode(w, swatch(host+"/"+path+"?"+r.URL.RawQuery, w0, h0))
			return
		case strings.Contains(host, "paywall"):
			file = "internal/paywall/testdata/restricted.html"
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		default:
			file = "internal/pages/testdata/article.html"
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		b, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if strings.Contains(host, "paywall") {
			// The classifier only trusts markup that names the page it was fetched from.
			b = bytes.ReplaceAll(b, []byte(restrictedFixtureURL), []byte("https://"+host+"/"+path))
		}
		w.Write(b)
	})
}

const restrictedFixtureURL = "https://news.example/2026/investigation"

func swatch(key string, w, h int) image.Image {
	f := fnv.New32a()
	f.Write([]byte(key))
	s := f.Sum32()
	c := color.RGBA{uint8(s), uint8(s >> 8), uint8(s >> 16), 255}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	return img
}

func writeJSON(w http.ResponseWriter, v any) {
	var buf bytes.Buffer
	json.NewEncoder(&buf).Encode(v)
	w.Header().Set("Content-Type", "application/json")
	w.Write(buf.Bytes())
}
