package search

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

type unboundedOnlyMaps struct {
	calls atomic.Int32
}

func (u *unboundedOnlyMaps) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalMaps}
}

func (u *unboundedOnlyMaps) Search(_ context.Context, _ provider.Query) (*provider.Response, error) {
	u.calls.Add(1)
	return &provider.Response{Results: []api.Result{{ID: "unbounded", Kind: api.ResultKindPlace, Place: &api.PlaceInfo{Lat: 51, Lon: 3}}}}, nil
}

type boundedStub struct {
	calls atomic.Int32
	fail  atomic.Bool
}

func (b *boundedStub) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalMaps}
}

func (b *boundedStub) SupportsBoundedMaps() bool { return true }

func (b *boundedStub) Search(_ context.Context, _ provider.Query) (*provider.Response, error) {
	b.calls.Add(1)
	return &provider.Response{Results: []api.Result{{ID: "stub-unbounded", Kind: api.ResultKindPlace, Place: &api.PlaceInfo{Lat: 51, Lon: 3}}}}, nil
}

func (b *boundedStub) SearchBoundedMaps(_ context.Context, _ provider.Query, bounds api.MapBounds) (*provider.Response, error) {
	b.calls.Add(1)
	if b.fail.Load() {
		return nil, provider.ErrUnavailable
	}
	return &provider.Response{
		Results: []api.Result{
			{ID: fmt.Sprintf("area-%.2f", bounds.West), Kind: api.ResultKindPlace, Place: &api.PlaceInfo{Lat: bounds.South, Lon: bounds.West}},
		},
	}, nil
}

func TestBoundedMapsCapabilityAndUnsupported(t *testing.T) {
	plain := &unboundedOnlyMaps{}
	svc := NewService([]provider.Instance{{ID: 1, Name: "Plain", Type: "searxng", Provider: plain}})
	if svc.CanSearchBoundedMaps() {
		t.Fatal("must not advertise bounded maps without a capable provider")
	}
	box := api.MapBounds{West: 3.7, South: 51.0, East: 3.8, North: 51.1}
	_, err := svc.Search(context.Background(), Request{Text: "bakery", Vertical: provider.VerticalMaps, Bounds: &box})
	if !errors.Is(err, ErrBoundedMapsUnsupported) {
		t.Fatalf("got %v, want ErrBoundedMapsUnsupported", err)
	}
	if plain.calls.Load() != 0 {
		t.Fatal("unbounded-only provider must never be called for a bounded search")
	}
}

func TestBoundedMapsCacheSeparationRetryAndFallback(t *testing.T) {
	plain := &unboundedOnlyMaps{}
	bounded := &boundedStub{}
	svc := NewService([]provider.Instance{
		{ID: 1, Name: "Plain", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: plain},
		{ID: 2, Name: "Nominatim", Type: "nominatim", UseMode: api.ProviderUseFallback, Provider: bounded},
	})
	if !svc.CanSearchBoundedMaps() {
		t.Fatal("expected bounded maps capability")
	}

	areaA := api.MapBounds{West: 3.71, South: 51.04, East: 3.73, North: 51.05}
	areaB := api.MapBounds{West: 3.74, South: 51.05, East: 3.76, North: 51.06}

	// Area A runs bounded fallback directly without calling plain.
	resA, err := svc.Search(context.Background(), Request{Scope: "p1", Text: "bakery", Vertical: provider.VerticalMaps, Bounds: &areaA})
	if err != nil {
		t.Fatal(err)
	}
	if resA.Results[0].ID != "area-3.71" || plain.calls.Load() != 0 || bounded.calls.Load() != 1 {
		t.Fatalf("areaA=%+v plain=%d bounded=%d", resA.Results, plain.calls.Load(), bounded.calls.Load())
	}

	// Repeat area A hits cache.
	if _, err := svc.Search(context.Background(), Request{Scope: "p1", Text: "bakery", Vertical: provider.VerticalMaps, Bounds: &areaA}); err != nil {
		t.Fatal(err)
	}
	if bounded.calls.Load() != 1 {
		t.Fatalf("expected cache hit for areaA, calls=%d", bounded.calls.Load())
	}

	// Profile p2 does not share p1's cached area response.
	if _, err := svc.Search(context.Background(), Request{Scope: "p2", Text: "bakery", Vertical: provider.VerticalMaps, Bounds: &areaA}); err != nil {
		t.Fatal(err)
	}
	if bounded.calls.Load() != 2 {
		t.Fatalf("expected separate cache entry for p2, calls=%d", bounded.calls.Load())
	}

	// Transient failure on area B is never cached; retry succeeds.
	bounded.fail.Store(true)
	if _, err := svc.Search(context.Background(), Request{Scope: "p1", Text: "bakery", Vertical: provider.VerticalMaps, Bounds: &areaB}); err == nil {
		t.Fatal("expected failure on areaB")
	}
	bounded.fail.Store(false)
	resB, err := svc.Search(context.Background(), Request{Scope: "p1", Text: "bakery", Vertical: provider.VerticalMaps, Bounds: &areaB})
	if err != nil || resB.Results[0].ID != "area-3.74" {
		t.Fatalf("retry areaB=%+v err=%v", resB, err)
	}
	if bounded.calls.Load() != 4 {
		t.Fatalf("expected failure + retry = 4 total calls, got %d", bounded.calls.Load())
	}

	// Invalid vertical with bounds is rejected.
	if _, err := svc.Search(context.Background(), Request{Text: "bakery", Vertical: provider.VerticalWeb, Bounds: &areaA}); !errors.Is(err, ErrBadBounds) {
		t.Fatalf("expected ErrBadBounds for web with bounds, got %v", err)
	}
}
