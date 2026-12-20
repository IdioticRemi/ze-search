package nominatim

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

func TestConfigValidation(t *testing.T) {
	for _, cfg := range []Config{
		{},
		{URL: "ftp://nominatim.local"},
		{URL: "http://user:pass@nominatim.local"},
		{URL: "http://nominatim.local", TimeoutMs: 500},
		{URL: "http://nominatim.local", TimeoutMs: 40000},
		{URL: "http://nominatim.local", MaxConcurrent: 20},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("expected error for config %+v", cfg)
		}
	}
}

func TestSearchAndBoundedMapsDisjointAreas(t *testing.T) {
	var gotQueries []string
	var lastLang string
	var lastBounded string
	var lastViewbox string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		gotQueries = append(gotQueries, r.URL.RawQuery)
		lastLang = q.Get("accept-language")
		lastBounded = q.Get("bounded")
		lastViewbox = q.Get("viewbox")
		if q.Get("format") != "jsonv2" || q.Get("addressdetails") != "1" || q.Get("extratags") != "1" {
			t.Errorf("missing required nominatim params: %s", r.URL.RawQuery)
		}

		var out []map[string]any
		switch lastViewbox {
		case "3.71,51.04,3.73,51.055":
			out = []map[string]any{
				{
					"osm_type": "node", "osm_id": 1001,
					"lat": "51.0445", "lon": "3.7266",
					"type": "bakery", "name": "Center Bakery",
					"address": map[string]any{
						"house_number": "99", "road": "Main Street",
						"city": "Ghent", "postcode": "9000",
						"country": "Belgium", "country_code": "be",
					},
					"extratags": map[string]any{
						"opening_hours": "Mo-Sa 08:00-18:00",
						"website":       "https://center.example.com",
						"contact:phone": "+32 9 123 45 67",
					},
				},
			}
		case "3.74,51.05,3.76,51.065":
			out = []map[string]any{
				{
					"osm_type": "node", "osm_id": 2002,
					"lat": 51.0565, "lon": 3.7485,
					"type": "bakery", "name": "East Bakery",
					"address": map[string]any{
						"house_number": "14", "road": "Dampoortstraat",
						"city": "Ghent", "postcode": "9000",
						"country": "Belgium", "country_code": "be",
					},
					"extratags": map[string]any{
						"website": "javascript:alert(1)",
						"phone":   "not-a-phone",
					},
				},
			}
		default:
			out = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()

	c, err := New(Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !provider.CanSearchBoundedMaps(c) {
		t.Fatal("nominatim must advertise bounded maps capability")
	}

	// Unbounded search omits viewbox/bounded and auto language.
	if _, err := c.Search(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalMaps, Language: "auto"}); err != nil {
		t.Fatal(err)
	}
	if lastViewbox != "" || lastBounded != "" || lastLang != "" {
		t.Fatalf("unexpected unbounded params: viewbox=%q bounded=%q lang=%q", lastViewbox, lastBounded, lastLang)
	}

	// Two disjoint areas with identical text return disjoint OSM IDs.
	center, err := c.SearchBoundedMaps(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalMaps, Language: "nl"}, api.MapBounds{West: 3.71, South: 51.04, East: 3.73, North: 51.055})
	if err != nil {
		t.Fatal(err)
	}
	if lastLang != "nl" || lastBounded != "1" {
		t.Fatalf("bounded params missing: lang=%q bounded=%q", lastLang, lastBounded)
	}
	if len(center.Results) != 1 {
		t.Fatalf("center results=%d, want 1", len(center.Results))
	}
	p0 := center.Results[0].Place
	if p0 == nil || p0.Address != "Main Street 99, 9000 Ghent, Belgium" || p0.OpeningHours != "Mo-Sa 08:00-18:00" || p0.Website != "https://center.example.com" || p0.Phone != "+32 9 123 45 67" {
		t.Fatalf("unexpected center place: %+v", p0)
	}

	east, err := c.SearchBoundedMaps(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalMaps, Language: "all"}, api.MapBounds{West: 3.74, South: 51.05, East: 3.76, North: 51.065})
	if err != nil {
		t.Fatal(err)
	}
	if lastLang != "" {
		t.Fatalf("language=all must omit accept-language, got %q", lastLang)
	}
	if len(east.Results) != 1 {
		t.Fatalf("east results=%d, want 1", len(east.Results))
	}
	if east.Results[0].ID == center.Results[0].ID {
		t.Fatalf("expected disjoint IDs, both got %s", east.Results[0].ID)
	}
	if east.Results[0].Place.Website != "" || east.Results[0].Place.Phone != "" {
		t.Fatalf("unsafe contact leaked: %+v", east.Results[0].Place)
	}

	// Non-maps vertical is rejected.
	if _, err := c.Search(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalWeb}); !errors.Is(err, provider.ErrUnsupportedVertical) {
		t.Fatalf("expected ErrUnsupportedVertical, got %v", err)
	}
	if _, err := c.SearchBoundedMaps(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalMaps}, api.MapBounds{West: 170, South: 0, East: -170, North: 10}); !errors.Is(err, provider.ErrDatelineBounds) {
		t.Fatalf("expected ErrDatelineBounds, got %v", err)
	}
}

func TestErrorsAndTestProbe(t *testing.T) {
	status := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":0,"message":"OK"}`))
		case "/search":
			if status != http.StatusOK {
				w.Header().Set("Retry-After", "45")
				w.WriteHeader(status)
				return
			}
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()

	c, err := New(Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.SearchBoundedMaps(context.Background(), provider.Query{Text: "secret-bakery", Vertical: provider.VerticalMaps}, api.MapBounds{West: 3, South: 51, East: 4, North: 52})
	var rl *provider.RateLimitedError
	if !errors.As(err, &rl) {
		t.Fatalf("expected RateLimitedError, got %v", err)
	}
	if strings.Contains(err.Error(), "secret-bakery") || strings.Contains(err.Error(), srv.URL) {
		t.Fatalf("error leaked query or URL: %v", err)
	}

	status = http.StatusServiceUnavailable
	_, err = c.SearchBoundedMaps(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalMaps}, api.MapBounds{West: 3, South: 51, East: 4, North: 52})
	if !errors.Is(err, provider.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}

	status = http.StatusOK
	res, err := c.Test(context.Background())
	if err != nil || !res.OK {
		t.Fatalf("Test() = %+v, err=%v", res, err)
	}
}

func TestRejectsRedirectsAndNullBody(t *testing.T) {
	var redirected bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected = true
		_, _ = w.Write([]byte(`[]`))
	}))
	defer target.Close()

	mode := "redirect"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode == "redirect" {
			http.Redirect(w, r, target.URL+"/search", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("null"))
	}))
	defer srv.Close()

	c, err := New(Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	box := api.MapBounds{West: 3, South: 51, East: 4, North: 52}
	if _, err := c.SearchBoundedMaps(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalMaps}, box); err == nil {
		t.Fatal("expected redirect to be rejected")
	}
	if redirected {
		t.Fatal("client followed redirect to another origin")
	}

	mode = "null"
	if _, err := c.SearchBoundedMaps(context.Background(), provider.Query{Text: "bakery", Vertical: provider.VerticalMaps}, box); !errors.Is(err, provider.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for JSON null, got %v", err)
	}
	if res, err := c.Test(context.Background()); err != nil || res.OK {
		t.Fatalf("expected Test() to reject JSON null, got %+v err=%v", res, err)
	}
}
