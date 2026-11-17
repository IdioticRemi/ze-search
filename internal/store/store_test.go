package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigrationsRerunAndDataSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	s := open(t, dir)
	if _, err := s.CreateProviderInstance(ctx, ProviderInstance{Type: "searxng", Name: "S", Config: json.RawMessage(`{"url":"https://x"}`), Enabled: true}); err != nil {
		t.Fatal(err)
	}
	p := DefaultPrefs()
	p.SafeSearch = 2
	if err := s.SetDomainTags(ctx, OwnerID, api.DomainTags{Domain: "example.com", Tags: []api.DomainTag{api.DomainTagPaywall}}); err != nil {
		t.Fatal(err)
	}
	p.PlacesInWeb = false
	p.HomeArea = &api.HomeArea{Label: "Ghent", Lat: 51.05, Lon: 3.72, CountryCode: "be"}
	if err := s.SetPrefs(ctx, OwnerID, p); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s = open(t, dir) // migrations run again against an existing database
	defer s.Close()
	rows, _ := s.ProviderInstances(ctx)
	got, _ := s.Prefs(ctx, OwnerID)
	if len(rows) != 1 || got.SafeSearch != 2 || got.PlacesInWeb || got.HomeArea == nil || *got.HomeArea != *p.HomeArea {
		t.Fatalf("rows=%d prefs=%+v", len(rows), got)
	}
	if tags, err := s.DomainTags(ctx, OwnerID); err != nil || len(tags) != 1 || tags[0].Domain != "example.com" {
		t.Fatalf("tags=%+v err=%v", tags, err)
	}
}

func TestPrefsFromOlderVersionsGetDefaults(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	defer s.Close()
	for _, body := range []string{`{"safeSearch":1}`, `{"safeSearch":1,"tagEffects":{}}`, `{"safeSearch":1,"tagEffects":null}`, `{"safeSearch":1,"tagEffects":{"paywall":"hide"}}`, `{"safeSearch":1,"tagLists":null}`} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO prefs (user_id, data) VALUES (?, ?) ON CONFLICT (user_id) DO UPDATE SET data=excluded.data`, OwnerID, body); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Prefs(ctx, OwnerID)
		if got.SafeSearch != 1 || !got.Favicons || !got.Suggestions || got.Language != "auto" || !got.CurrencyRates || !got.PlacesInWeb || got.HomeArea != nil || got.TagLists == nil || len(got.TagLists) != 0 {
			t.Errorf("prefs = %+v", got)
		}
		wantPaywall := api.TagEffectLabel
		if strings.Contains(body, `"hide"`) {
			wantPaywall = api.TagEffectHide
		}
		if len(got.TagEffects) != 4 || got.TagEffects[api.DomainTagPaywall] != wantPaywall || got.TagEffects[api.DomainTagTrusted] != api.TagEffectRaise || got.TagEffects[api.DomainTagUnreliable] != api.TagEffectLower {
			t.Errorf("effects=%+v", got.TagEffects)
		}
	}
}

func TestBangsAndDomainRules(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	defer s.Close()
	if err := s.UpsertBang(ctx, OwnerID, api.BangInput{Trigger: "hn", Name: "HN", URL: "https://www.hn.example/?q={q}"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Bangs(ctx, OwnerID); len(b) != 1 || b[0].Domain != "hn.example" || b[0].Source != api.BangSourceCustom {
		t.Errorf("bangs = %+v", b)
	}
	if err := s.DeleteBang(ctx, OwnerID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing bang: %v", err)
	}
	r, err := s.UpsertDomainRule(ctx, OwnerID, "a.com", api.DomainActionBlock)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.UpsertDomainRule(ctx, OwnerID, "a.com", api.DomainActionPin)
	if err != nil || updated.ID != r.ID || updated.Action != api.DomainActionPin {
		t.Fatalf("upsert=%+v err=%v", updated, err)
	}
	if rules, err := s.DomainRules(ctx, OwnerID); err != nil || len(rules) != 1 || rules[0].Action != api.DomainActionPin {
		t.Fatalf("rules=%+v err=%v", rules, err)
	}
	if err := s.DeleteDomainRule(ctx, OwnerID, r.ID); err != nil {
		t.Error(err)
	}
	for _, tt := range []struct {
		tags      []api.DomainTag
		count     int
		dismissed []api.DomainTag
	}{
		{[]api.DomainTag{api.DomainTagPaywall, api.DomainTagPaywall}, 1, nil},
		{[]api.DomainTag{api.DomainTagConsentWall, api.DomainTagTrusted}, 2, nil},
		{[]api.DomainTag{api.DomainTagUnreliable}, 1, []api.DomainTag{api.DomainTagPaywall}},
		// A domain with only dismissals is still listed.
		{nil, 0, []api.DomainTag{api.DomainTagUnreliable}},
		{nil, 0, nil},
	} {
		if err := s.SetDomainTags(ctx, OwnerID, api.DomainTags{Domain: "a.com", Tags: tt.tags, Dismissed: tt.dismissed}); err != nil {
			t.Fatal(err)
		}
		got, err := s.DomainTags(ctx, OwnerID)
		if err != nil {
			t.Fatal(err)
		}
		if tt.count == 0 && tt.dismissed == nil {
			if len(got) != 0 {
				t.Fatal(got)
			}
			continue
		}
		if len(got) != 1 || len(got[0].Tags) != tt.count || (tt.count > 0 && !slices.Contains(got[0].Tags, tt.tags[0])) || !slices.Equal(got[0].Dismissed, append([]api.DomainTag{}, tt.dismissed...)) {
			t.Fatalf("tags=%+v", got)
		}
	}
}

func TestPermissionHintOnlyForPermissionErrors(t *testing.T) {
	if permissionHint(errors.New("disk full")) != "" {
		t.Error("non-permission errors must not get a hint")
	}
	if permissionHint(fmt.Errorf("open: %w", fs.ErrPermission)) == "" {
		t.Error("permission errors need an actionable hint")
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	defer s.Close()
	var v struct{ A int }
	if err := s.Setting(ctx, "x", &v); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
	if err := s.SetSetting(ctx, "x", struct{ A int }{7}); err != nil {
		t.Fatal(err)
	}
	if err := s.Setting(ctx, "x", &v); err != nil || v.A != 7 {
		t.Fatalf("got %+v %v", v, err)
	}
}
