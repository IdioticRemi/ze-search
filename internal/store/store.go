// Package store persists mutable state (provider instances, preferences,
// domain rules, bangs, favicon cache) in SQLite.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// OwnerID is the single user until multi-user support lands.
const OwnerID int64 = 1

var ErrNotFound = errors.New("not found")

type Store struct {
	db      *sql.DB
	prefsMu sync.Mutex
}

type policyReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func Open(ctx context.Context, dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory %q: %w%s", dataDir, err, permissionHint(err))
	}
	if err := checkWritable(dataDir); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "ze-search.db")
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	if err != nil {
		db.Close()
		return nil, err
	}
	if _, err := p.Up(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// ---- provider instances ----

type ProviderInstance struct {
	ID       int64
	Type     string
	Name     string
	Config   json.RawMessage
	Secrets  json.RawMessage
	Enabled  bool
	Position int
}

func (s *Store) ProviderInstances(ctx context.Context) ([]ProviderInstance, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, type, name, config, secrets, enabled, position FROM provider_instances ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderInstance
	for rows.Next() {
		var p ProviderInstance
		var cfg, sec string
		if err := rows.Scan(&p.ID, &p.Type, &p.Name, &cfg, &sec, &p.Enabled, &p.Position); err != nil {
			return nil, err
		}
		p.Config, p.Secrets = json.RawMessage(cfg), json.RawMessage(sec)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreateProviderInstance(ctx context.Context, p ProviderInstance) (int64, error) {
	if len(p.Config) == 0 {
		p.Config = json.RawMessage("{}")
	}
	if len(p.Secrets) == 0 {
		p.Secrets = json.RawMessage("{}")
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO provider_instances (type, name, config, secrets, enabled, position) VALUES (?, ?, ?, ?, ?, ?)`,
		p.Type, p.Name, string(p.Config), string(p.Secrets), p.Enabled, p.Position)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateProviderInstance replaces name/config/enabled. Secrets are only
// replaced when non-nil (the API never returns them, so "unchanged" is nil).
func (s *Store) UpdateProviderInstance(ctx context.Context, p ProviderInstance) error {
	var res sql.Result
	var err error
	if p.Secrets != nil {
		res, err = s.db.ExecContext(ctx,
			`UPDATE provider_instances SET name = ?, config = ?, secrets = ?, enabled = ?, updated_at = unixepoch() WHERE id = ?`,
			p.Name, string(p.Config), string(p.Secrets), p.Enabled, p.ID)
	} else {
		res, err = s.db.ExecContext(ctx,
			`UPDATE provider_instances SET name = ?, config = ?, enabled = ?, updated_at = unixepoch() WHERE id = ?`,
			p.Name, string(p.Config), p.Enabled, p.ID)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteProviderInstance(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM provider_instances WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ReorderProviderInstances sets positions to the order of ids.
func (s *Store) ReorderProviderInstances(ctx context.Context, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE provider_instances SET position = ? WHERE id = ?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// NextProviderPosition returns a position after all existing instances.
func (s *Store) NextProviderPosition(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM provider_instances`).Scan(&n)
	return n, err
}

// ---- prefs ----

func DefaultPrefs() api.Prefs {
	return api.Prefs{SafeSearch: 0, Language: "auto", OpenInNewTab: false, Favicons: true, Suggestions: true, AIOnQuestion: true, CurrencyRates: true, PlacesInWeb: true,
		TagEffects: map[api.DomainTag]api.TagEffect{
			api.DomainTagPaywall: api.TagEffectLabel, api.DomainTagConsentWall: api.TagEffectLabel,
			api.DomainTagUnreliable: api.TagEffectLower, api.DomainTagTrusted: api.TagEffectRaise,
		},
		// Reputation lists are other people's judgements: all off until chosen.
		TagLists:            []string{},
		ArticlePaywallCheck: api.ArticlePaywallCheckOff,
	}
}

func (s *Store) Prefs(ctx context.Context, userID int64) (api.Prefs, error) {
	return readPrefs(ctx, s.db, userID)
}

func readPrefs(ctx context.Context, db policyReader, userID int64) (api.Prefs, error) {
	p := DefaultPrefs()
	var data string
	err := db.QueryRowContext(ctx, `SELECT data FROM prefs WHERE user_id = ?`, userID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	// Unmarshal over defaults so newly added fields get sane values.
	if err := json.Unmarshal([]byte(data), &p); err != nil {
		return DefaultPrefs(), nil
	}
	if p.TagEffects == nil {
		p.TagEffects = DefaultPrefs().TagEffects
	}
	if p.TagLists == nil {
		p.TagLists = []string{}
	}
	switch p.ArticlePaywallCheck {
	case api.ArticlePaywallCheckOff, api.ArticlePaywallCheckNews, api.ArticlePaywallCheckWebAndNews:
	default:
		p.ArticlePaywallCheck = api.ArticlePaywallCheckOff
	}
	return p, nil
}

func (s *Store) SetPrefs(ctx context.Context, userID int64, p api.Prefs) error {
	_, err := s.UpdatePrefs(ctx, userID, p, false, false)
	return err
}

// UpdatePrefs persists p atomically. When preserveTagLists or
// preservePaywallCheck is true, those omitted fields are copied from the
// latest stored row inside the same write transaction so concurrent or
// cross-device updates cannot overwrite an opt-out.
func (s *Store) UpdatePrefs(ctx context.Context, userID int64, p api.Prefs, preserveTagLists, preservePaywallCheck bool) (api.Prefs, error) {
	s.prefsMu.Lock()
	defer s.prefsMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()

	if preserveTagLists || preservePaywallCheck {
		current, err := readPrefs(ctx, tx, userID)
		if err != nil {
			return p, err
		}
		if preserveTagLists {
			p.TagLists = current.TagLists
		}
		if preservePaywallCheck {
			p.ArticlePaywallCheck = current.ArticlePaywallCheck
		}
	}

	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO prefs (user_id, data) VALUES (?, ?) ON CONFLICT (user_id) DO UPDATE SET data = excluded.data`,
		userID, string(b)); err != nil {
		return p, err
	}
	if err := tx.Commit(); err != nil {
		return p, err
	}
	return p, nil
}

// ---- domain rules ----

func (s *Store) DomainRules(ctx context.Context, userID int64) ([]api.DomainRule, error) {
	return readDomainRules(ctx, s.db, userID)
}

func readDomainRules(ctx context.Context, db policyReader, userID int64) ([]api.DomainRule, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, domain, action, created_at FROM domain_rules WHERE user_id = ? ORDER BY domain`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.DomainRule{}
	for rows.Next() {
		var r api.DomainRule
		var created int64
		if err := rows.Scan(&r.ID, &r.Domain, &r.Action, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpsertDomainRule(ctx context.Context, userID int64, domain string, action api.DomainAction) (api.DomainRule, error) {
	var r api.DomainRule
	var created int64
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO domain_rules (user_id, domain, action) VALUES (?, ?, ?)
		 ON CONFLICT (user_id, domain) DO UPDATE SET action = excluded.action
		 RETURNING id, domain, action, created_at`,
		userID, domain, action).Scan(&r.ID, &r.Domain, &r.Action, &created)
	r.CreatedAt = time.Unix(created, 0).UTC()
	return r, err
}

func (s *Store) DeleteDomainRule(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM domain_rules WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- bangs ----

func (s *Store) Bangs(ctx context.Context, userID int64) ([]api.Bang, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT trigger, name, url FROM bangs WHERE user_id = ? ORDER BY trigger`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Bang{}
	for rows.Next() {
		b := api.Bang{Source: api.BangSourceCustom}
		if err := rows.Scan(&b.Trigger, &b.Name, &b.URL); err != nil {
			return nil, err
		}
		if u, err := url.Parse(strings.ReplaceAll(b.URL, "{q}", "q")); err == nil {
			b.Domain = strings.TrimPrefix(u.Hostname(), "www.")
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) UpsertBang(ctx context.Context, userID int64, b api.BangInput) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO bangs (user_id, trigger, name, url) VALUES (?, ?, ?, ?)
		 ON CONFLICT (user_id, trigger) DO UPDATE SET name = excluded.name, url = excluded.url`,
		userID, b.Trigger, b.Name, b.URL)
	return err
}

func (s *Store) DeleteBang(ctx context.Context, userID int64, trigger string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM bangs WHERE user_id = ? AND trigger = ?`, userID, trigger)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- favicons ----

type Favicon struct {
	ContentType string
	Data        []byte // nil means a cached failure
	FetchedAt   time.Time
}

func (s *Store) Favicon(ctx context.Context, host string) (Favicon, error) {
	var f Favicon
	var ct sql.NullString
	var fetched int64
	err := s.db.QueryRowContext(ctx, `SELECT content_type, data, fetched_at FROM favicons WHERE host = ?`, host).
		Scan(&ct, &f.Data, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	f.ContentType = ct.String
	f.FetchedAt = time.Unix(fetched, 0)
	return f, err
}

func (s *Store) PutFavicon(ctx context.Context, host string, f Favicon) error {
	var ct any
	if f.Data != nil {
		ct = f.ContentType
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO favicons (host, content_type, data, fetched_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT (host) DO UPDATE SET content_type = excluded.content_type, data = excluded.data, fetched_at = excluded.fetched_at`,
		host, ct, f.Data, f.FetchedAt.Unix())
	return err
}

// checkWritable fails early with an actionable message instead of SQLite's
// opaque "unable to open database file (14)". SQLite in WAL mode needs to
// create files (-wal, -shm) next to the database, so the directory itself
// must be writable.
func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return fmt.Errorf("data directory %q is not writable: %w%s", dir, err, permissionHint(err))
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return nil
}

func permissionHint(err error) string {
	if !errors.Is(err, fs.ErrPermission) {
		return ""
	}
	uid := os.Getuid() // -1 on Windows
	if uid < 0 {
		return " (check the directory's permissions)"
	}
	return fmt.Sprintf(" (running as uid %d: chown the directory to that uid, or in Docker run the container as the directory's owner with `user: \"UID:GID\"`)", uid)
}

// ---- app settings ----

// Setting decodes the JSON document stored under key into dst. It returns
// ErrNotFound (leaving dst untouched) when the key has never been saved.
func (s *Store) Setting(ctx context.Context, key string, dst any) error {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), dst)
}

// SetSetting stores v as JSON under key.
func (s *Store) SetSetting(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO app_settings (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = unixepoch()`,
		key, string(b))
	return err
}
