package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/store"
)

type fakeBoundedProvider struct {
	calls      int
	lastQuery  provider.Query
	lastBounds api.MapBounds
}

func (f *fakeBoundedProvider) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb, provider.VerticalMaps}
}

func (f *fakeBoundedProvider) SupportsBoundedMaps() bool { return true }

func (f *fakeBoundedProvider) Search(_ context.Context, q provider.Query) (*provider.Response, error) {
	f.calls++
	f.lastQuery = q
	return &provider.Response{Results: []api.Result{{ID: "u1", Kind: api.ResultKindPlace, Place: &api.PlaceInfo{Lat: 51.05, Lon: 3.72}}}}, nil
}

func (f *fakeBoundedProvider) SearchBoundedMaps(_ context.Context, q provider.Query, bounds api.MapBounds) (*provider.Response, error) {
	f.calls++
	f.lastQuery = q
	f.lastBounds = bounds
	return &provider.Response{Results: []api.Result{
		{ID: "b1", Kind: api.ResultKindPlace, Title: "Dampoort Bakery", Place: &api.PlaceInfo{Lat: 51.056, Lon: 3.748}},
	}}, nil
}

func TestBoundedMapsEndpointsAndNearMeReplacement(t *testing.T) {
	srv, _ := newNoneModeMatrixServer(t)

	// 1. Unsupported installation advertises mapAreaSearch: false and returns 501.
	srv.search = search.NewService([]provider.Instance{{ID: 1, Name: "Plain", Type: "fake", Provider: &fakeProvider{maps: true}}})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/verticals", nil))
	var verts api.VerticalsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &verts); err != nil {
		t.Fatal(err)
	}
	if verts.MapAreaSearch {
		t.Fatal("expected mapAreaSearch=false without bounded provider")
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/search?q=bakery&type=maps&bbox=3.71,51.04,3.74,51.06", nil))
	if rec.Code != http.StatusNotImplemented || responseErrorCode(rec) != "area_search_unsupported" {
		t.Fatalf("got %d %s, want 501 area_search_unsupported", rec.Code, rec.Body.String())
	}

	// 2. Bounded provider advertises mapAreaSearch: true.
	bp := &fakeBoundedProvider{}
	srv.search = search.NewService([]provider.Instance{{ID: 2, Name: "Nominatim", Type: "nominatim", Provider: bp}})
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/verticals", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &verts); err != nil {
		t.Fatal(err)
	}
	if !verts.MapAreaSearch {
		t.Fatal("expected mapAreaSearch=true with bounded provider")
	}

	// 3. Invalid, dateline, duplicate, and non-maps bbox are rejected with 400.
	for _, target := range []string{
		"/api/search?q=bakery&type=maps&bbox=bad",
		"/api/search?q=bakery&type=maps&bbox=170,10,-170,20",
		"/api/search?q=bakery&type=maps&bbox=3,51,3,52",
		"/api/search?q=bakery&type=maps&bbox=3,51,4,52&bbox=3,51,4,52",
		"/api/search?q=bakery&type=web&bbox=3,51,4,52",
	} {
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		if rec.Code != http.StatusBadRequest || responseErrorCode(rec) != "invalid_bbox" {
			t.Errorf("%s -> %d %s, want 400 invalid_bbox", target, rec.Code, rec.Body.String())
		}
	}

	// 4. Viewport replaces "near me" without sending home location or filtering by 50km.
	prefs, _ := srv.store.Prefs(context.Background(), 1)
	prefs.HomeArea = &api.HomeArea{Label: "SecretHomeTown", Lat: 40.0, Lon: -74.0, Country: "US", CountryCode: "us"}
	if _, err := srv.store.UpdatePrefs(context.Background(), 1, prefs, store.PreservePrefs{}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/search?q=bakery+near+me&type=maps&lang=fr&bbox=3.74,51.05,3.76,51.06", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("bounded near-me = %d %s", rec.Code, rec.Body.String())
	}
	if bp.lastQuery.Text != "bakery" || bp.lastQuery.Language != "fr" {
		t.Fatalf("upstream query = %+v, want text=bakery lang=fr (no home location)", bp.lastQuery)
	}
	var sr api.SearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &sr); err != nil {
		t.Fatal(err)
	}
	if len(sr.Results) != 1 || sr.Results[0].ID != "b1" {
		t.Fatalf("expected far-from-home result to survive area search, got %+v", sr.Results)
	}

	// 5. Disabled maps tab hides mapAreaSearch and blocks bbox searches.
	disabled, err := srv.store.SetDisabledVerticals(context.Background(), []api.Vertical{api.VerticalMaps})
	if err != nil {
		t.Fatal(err)
	}
	srv.tabsOff.Store(&disabled)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/verticals", nil))
	verts = api.VerticalsResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &verts); err != nil {
		t.Fatal(err)
	}
	if verts.MapAreaSearch {
		t.Fatal("disabled maps tab must not advertise mapAreaSearch")
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/search?q=bakery&type=maps&bbox=3.74,51.05,3.76,51.06", nil))
	if rec.Code != http.StatusNotFound || responseErrorCode(rec) != "vertical_disabled" {
		t.Fatalf("disabled maps search = %d %s, want 404 vertical_disabled", rec.Code, rec.Body.String())
	}
}
