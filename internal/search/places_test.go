package search

import (
	"math"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func TestDistanceM(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		lat1, lon1, lat2, lon2 float64
		want                   int
	}{
		{"same", 51, 3, 51, 3, 0},
		{"Paris London", 48.8566, 2.3522, 51.5074, -0.1278, 343556},
		{"antimeridian", 0, 179.9, 0, -179.9, 22239},
		{"near pole", 89.9, 0, 89.9, 180, 22239},
		{"antipodes", 0, 0, 0, 180, 20015087},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := distanceM(tc.lat1, tc.lon1, tc.lat2, tc.lon2); math.Abs(got-float64(tc.want)) > 2 {
				t.Fatalf("got %f want %d", got, tc.want)
			}
		})
	}
}

func TestPlaceOrdering(t *testing.T) {
	resp := &api.SearchResponse{Results: []api.Result{
		{ID: "far", Place: &api.PlaceInfo{Lat: 1}},
		{ID: "second", Place: &api.PlaceInfo{Lat: 0.3}},
		{ID: "nearest", Place: &api.PlaceInfo{Lat: 0.1}},
		{ID: "boundary-in", Place: &api.PlaceInfo{Lat: 0.44965}},
		{ID: "boundary-out", Place: &api.PlaceInfo{Lat: 0.449663}},
	}}
	for _, near := range []bool{false, true} {
		got := applyPlaceRules(resp, &api.HomeArea{}, near)
		want := []string{"far", "second", "nearest", "boundary-in", "boundary-out"}
		if near {
			want = []string{"nearest", "second", "boundary-in"}
		}
		if len(got.Results) != len(want) {
			t.Fatalf("near=%v results=%v", near, got.Results)
		}
		for i, r := range got.Results {
			if r.ID != want[i] || r.Place.DistanceM == nil {
				t.Fatalf("near=%v result=%+v", near, r)
			}
		}
	}
	for _, r := range resp.Results {
		if r.Place.DistanceM != nil {
			t.Fatal("mutated input")
		}
	}
}
