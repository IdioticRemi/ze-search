package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
	if err := s.SetPrefs(ctx, OwnerID, p); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s = open(t, dir) // migrations run again against an existing database
	defer s.Close()
	rows, _ := s.ProviderInstances(ctx)
	got, _ := s.Prefs(ctx, OwnerID)
	if len(rows) != 1 || got.SafeSearch != 2 {
		t.Fatalf("rows=%d prefs=%+v", len(rows), got)
	}
}

func TestPrefsFromOlderVersionsGetDefaults(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	defer s.Close()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO prefs (user_id, data) VALUES (?, ?)`, OwnerID, `{"safeSearch":1}`); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Prefs(ctx, OwnerID)
	if got.SafeSearch != 1 || !got.Favicons || !got.Suggestions || got.Language != "auto" {
		t.Errorf("prefs = %+v", got)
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
