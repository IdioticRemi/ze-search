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
	lens, err := s.CreateLens(ctx, OwnerID, api.LensInput{Name: "Forums", Domains: []string{"example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProviderInstance(ctx, ProviderInstance{Type: "searxng", Name: "S", UseMode: api.ProviderUseFallback, Config: json.RawMessage(`{"url":"https://x"}`), Enabled: true}); err != nil {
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
	if got, err := s.Lens(ctx, OwnerID, lens.ID); err != nil || got.Name != "Forums" || len(got.Domains) != 1 {
		t.Fatalf("lens=%+v err=%v", got, err)
	}
	rows, _ := s.ProviderInstances(ctx)
	got, _ := s.Prefs(ctx, OwnerID)
	if len(rows) != 1 || rows[0].UseMode != api.ProviderUseFallback || got.SafeSearch != 2 || got.PlacesInWeb || got.HomeArea == nil || *got.HomeArea != *p.HomeArea {
		t.Fatalf("rows=%+v prefs=%+v", rows, got)
	}
	if tags, err := s.DomainTags(ctx, OwnerID); err != nil || len(tags) != 1 || tags[0].Domain != "example.com" {
		t.Fatalf("tags=%+v err=%v", tags, err)
	}
}

func TestPrefsFromOlderVersionsGetDefaults(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	defer s.Close()
	for _, body := range []string{`{"safeSearch":1}`, `{"safeSearch":1,"tagEffects":{}}`, `{"safeSearch":1,"tagEffects":null}`, `{"safeSearch":1,"tagEffects":{"paywall":"hide"}}`, `{"safeSearch":1,"tagLists":null}`, `{"safeSearch":1,"articlePaywallCheck":""}`} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO prefs (user_id, data) VALUES (?, ?) ON CONFLICT (user_id) DO UPDATE SET data=excluded.data`, OwnerID, body); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Prefs(ctx, OwnerID)
		if got.SafeSearch != 1 || !got.Favicons || !got.Suggestions || got.Language != "auto" || !got.CurrencyRates || !got.PlacesInWeb || !got.Peek || got.Weather || got.HomeArea != nil || got.TagLists == nil || len(got.TagLists) != 0 || got.ArticlePaywallCheck != api.ArticlePaywallCheckOff || !slices.Equal(got.Shortcuts, DefaultPrefs().Shortcuts) {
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
	t.Run("lenses", func(t *testing.T) {
		in := api.LensInput{Name: "Forums", Domains: []string{"a.com", "b.com"}}
		first, err := s.CreateLens(ctx, OwnerID, in)
		if err != nil {
			t.Fatal(err)
		}
		second, err := s.CreateLens(ctx, OwnerID, api.LensInput{Name: "Docs", Domains: []string{"c.com"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateLens(ctx, OwnerID, in); !errors.Is(err, ErrDuplicateLens) {
			t.Fatalf("duplicate=%v", err)
		}
		if _, err := s.UpdateLens(ctx, OwnerID, second.ID, in); !errors.Is(err, ErrDuplicateLens) {
			t.Fatalf("duplicate update=%v", err)
		}
		in.Name = "Discussion"
		in.Domains = []string{"sub.a.com"}
		if _, err := s.UpdateLens(ctx, OwnerID, first.ID, in); err != nil {
			t.Fatal(err)
		}
		all, err := s.Lenses(ctx, OwnerID)
		if err != nil || len(all) != 2 || all[0].ID != first.ID || all[0].Name != in.Name || all[0].Domains[0] != "sub.a.com" {
			t.Fatalf("lenses=%+v err=%v", all, err)
		}
		for _, id := range []int64{first.ID, second.ID} {
			if _, err := s.Lens(ctx, OwnerID+1, id); !errors.Is(err, ErrNotFound) {
				t.Fatalf("other user read=%v", err)
			}
			if _, err := s.UpdateLens(ctx, OwnerID+1, id, in); !errors.Is(err, ErrNotFound) {
				t.Fatalf("other user update=%v", err)
			}
			if err := s.DeleteLens(ctx, OwnerID+1, id); !errors.Is(err, ErrNotFound) {
				t.Fatalf("other user delete=%v", err)
			}
			if err := s.DeleteLens(ctx, OwnerID, id); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteLens(ctx, OwnerID, id); !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing delete=%v", err)
			}
		}
		if all, err := s.Lenses(ctx, OwnerID); err != nil || len(all) != 0 {
			t.Fatalf("empty=%+v err=%v", all, err)
		}
		replacement, err := s.CreateLens(ctx, OwnerID, in)
		if err != nil {
			t.Fatal(err)
		}
		if replacement.ID <= second.ID {
			t.Fatalf("deleted lens ID reused: %d after %d", replacement.ID, second.ID)
		}
		for _, id := range []int64{first.ID, second.ID} {
			if _, err := s.Lens(ctx, OwnerID, id); !errors.Is(err, ErrNotFound) {
				t.Fatalf("deleted lens %d resolved: %v", id, err)
			}
		}
	})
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
		// A binary from before lists reads every domain_tags row as an owner
		// tag, so dismissals must never land there.
		var owned int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM domain_tags`).Scan(&owned); err != nil || owned != tt.count {
			t.Fatalf("domain_tags rows = %d, want %d (%v)", owned, tt.count, err)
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

func TestUpdatePrefsPreservesOmittedFieldsAtomically(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	defer s.Close()

	initial := DefaultPrefs()
	initial.TagLists = []string{"bpc-paywalls"}
	initial.ArticlePaywallCheck = api.ArticlePaywallCheckOff
	initial.Peek = false
	initial.Weather = true
	if err := s.SetPrefs(ctx, OwnerID, initial); err != nil {
		t.Fatal(err)
	}

	stale := DefaultPrefs()
	stale.Favicons = false
	stale.TagLists = []string{}
	stale.ArticlePaywallCheck = api.ArticlePaywallCheckNews
	saved, err := s.UpdatePrefs(ctx, OwnerID, stale, PreservePrefs{TagLists: true, ArticlePaywallCheck: true, Peek: true, Weather: true})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Favicons || saved.Peek || !saved.Weather || saved.ArticlePaywallCheck != api.ArticlePaywallCheckOff || !slices.Equal(saved.TagLists, []string{"bpc-paywalls"}) {
		t.Fatalf("saved = %+v, want preserved tagLists, off paywall check, off peek and on weather", saved)
	}
	got, err := s.Prefs(ctx, OwnerID)
	if err != nil || got.Favicons || got.Peek || got.ArticlePaywallCheck != api.ArticlePaywallCheckOff {
		t.Fatalf("stored prefs = %+v err=%v", got, err)
	}
}

// Decoding over the default list must not leak its fields into stored shortcuts.
func TestStoredShortcutsDoNotInheritDefaults(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	defer s.Close()
	want := []api.Shortcut{
		{Kind: api.ShortcutKindLink, Label: "NAS", URL: "http://nas/"},
		{Kind: api.ShortcutKindLens, Label: "Forums", LensID: 2},
	}
	p := DefaultPrefs()
	p.Shortcuts = want
	if err := s.SetPrefs(ctx, OwnerID, p); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Prefs(ctx, OwnerID); err != nil || !slices.Equal(got.Shortcuts, want) {
		t.Fatalf("shortcuts = %+v err=%v", got.Shortcuts, err)
	}
}

func TestProviderUsageStatsLifecycle(t *testing.T) {
	ctx := context.Background()

	checkMode := func(t *testing.T, s *Store) {
		t.Helper()
		id1, err := s.CreateProviderInstance(ctx, ProviderInstance{Type: "searxng", Name: "P1", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		id2, err := s.CreateProviderInstance(ctx, ProviderInstance{Type: "brave", Name: "P2", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}

		// Accumulate across two flushes on the same day plus an older >90d row.
		if err := s.FlushProviderUsage(ctx, []ProviderUsageDelta{
			{InstanceID: id1, Day: "2026-08-01", Requests: 5},
			{InstanceID: id1, Day: "2026-11-27", Requests: 10, Errors: 1, LatencySumMs: 1000, LatencyCount: 9},
			{InstanceID: id2, Day: "2026-11-27", Requests: 2, FallbackUsed: 2, RateLimited: 1, AuthErrors: 1, Errors: 2},
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.FlushProviderUsage(ctx, []ProviderUsageDelta{
			{InstanceID: id1, Day: "2026-11-27", Requests: 5, LatencySumMs: 500, LatencyCount: 5},
		}); err != nil {
			t.Fatal(err)
		}

		// Prune rows older than 90 days (cutoff 2026-08-29).
		if err := s.PruneProviderUsage(ctx, "2026-08-29"); err != nil {
			t.Fatal(err)
		}
		rows, err := s.ProviderUsageSince(ctx, "2026-01-01")
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("rows after prune = %+v, want 2", rows)
		}
		for _, r := range rows {
			if r.InstanceID == id1 && (r.Requests != 15 || r.LatencySumMs != 1500 || r.LatencyCount != 14) {
				t.Fatalf("p1 accumulated row = %+v", r)
			}
		}

		// Deleting provider instance removes its usage rows without touching others.
		if err := s.DeleteProviderInstance(ctx, id1); err != nil {
			t.Fatal(err)
		}
		// Late flush for the deleted instance ID must be ignored (no orphan row).
		if err := s.FlushProviderUsage(ctx, []ProviderUsageDelta{
			{InstanceID: id1, Day: "2026-11-27", Requests: 99},
		}); err != nil {
			t.Fatal(err)
		}
		rows, err = s.ProviderUsageSince(ctx, "2026-01-01")
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].InstanceID != id2 {
			t.Fatalf("rows after delete + late flush = %+v, want only id2", rows)
		}
	}

	t.Run("none mode", func(t *testing.T) {
		s := open(t, t.TempDir())
		defer s.Close()
		checkMode(t, s)
	})

	t.Run("key mode", func(t *testing.T) {
		s, _, err := OpenKeyMode(ctx, KeyModeOptions{
			DataDir:   t.TempDir(),
			SecretKey: "usage-test-secret-key-at-least-32-bytes",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		checkMode(t, s)
	})

	t.Run("none to key cutover preserves provider usage history", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		id, err := legacy.CreateProviderInstance(ctx, ProviderInstance{
			Type: "searxng", Name: "Primary", Config: json.RawMessage(`{"url":"http://127.0.0.1:1"}`), Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := legacy.FlushProviderUsage(ctx, []ProviderUsageDelta{
			{InstanceID: id, Day: "2026-11-27", Requests: 42, Errors: 1, LatencySumMs: 4100, LatencyCount: 41},
		}); err != nil {
			t.Fatal(err)
		}
		legacy.Close()

		km, _, err := OpenKeyMode(ctx, KeyModeOptions{
			DataDir:   dir,
			SecretKey: "cutover-usage-test-secret-key-32-bytes!",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer km.Close()
		rows, err := km.ProviderUsageSince(ctx, "2026-01-01")
		if err != nil || len(rows) != 1 || rows[0].InstanceID != id || rows[0].Requests != 42 || rows[0].LatencySumMs != 4100 {
			t.Fatalf("cutover usage rows = %+v err=%v", rows, err)
		}
	})
}
