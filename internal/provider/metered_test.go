package provider_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/providers/brave"
	"github.com/IdioticRemi/ze-search/internal/providers/marginalia"
	"github.com/IdioticRemi/ze-search/internal/providers/mojeek"
	"github.com/IdioticRemi/ze-search/internal/providers/searxng"
)

// IsMetered is the shared contract background features (alerts and others)
// use to refuse per-request billed traffic. Paid APIs must declare Metered in
// their registration; anything unregistered is treated as paid.
func TestIsMeteredMatchesRegistryMetadata(t *testing.T) {
	for _, tc := range []struct {
		typ     string
		metered bool
	}{
		{brave.Type, true},
		{mojeek.Type, true},
		{searxng.Type, false},
		{marginalia.Type, false},
	} {
		info, ok := provider.TypeInfo(tc.typ)
		if !ok {
			t.Fatalf("%s is not registered", tc.typ)
		}
		if info.Metered != tc.metered || provider.IsMetered(tc.typ) != tc.metered {
			t.Errorf("%s: registry Metered=%v IsMetered=%v, want %v", tc.typ, info.Metered, provider.IsMetered(tc.typ), tc.metered)
		}
	}
}

func TestIsMeteredTreatsUnknownTypesAsPaid(t *testing.T) {
	for _, typ := range []string{"", "not-a-provider", "BRAVE", "searxng "} {
		if !provider.IsMetered(typ) {
			t.Errorf("IsMetered(%q) = false, want true for an unregistered type", typ)
		}
		if _, ok := provider.TypeInfo(typ); ok {
			t.Errorf("TypeInfo(%q) reported a registration", typ)
		}
	}
}

func TestIsMeteredReadsLaterRegistrations(t *testing.T) {
	none := func(json.RawMessage, json.RawMessage) (provider.Provider, error) { return nil, errors.New("test only") }
	provider.Register(api.ProviderType{Type: "metered-test-free", Name: "Free"}, none)
	provider.Register(api.ProviderType{Type: "metered-test-paid", Name: "Paid", Metered: true}, none)
	if provider.IsMetered("metered-test-free") {
		t.Error("explicitly free type reported as metered")
	}
	if !provider.IsMetered("metered-test-paid") {
		t.Error("explicitly paid type reported as free")
	}
}

// The metadata also reaches the provider picker so the UI can label paid types.
func TestMeteredIsPublishedInTypes(t *testing.T) {
	for _, info := range provider.Types() {
		if info.Type == brave.Type && !info.Metered {
			t.Error("Types() hides Brave's Metered flag")
		}
		if info.Type == searxng.Type && info.Metered {
			t.Error("Types() marks SearXNG as metered")
		}
	}
}
