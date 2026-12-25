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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// OwnerID is the single user in none mode, and the initial owner's internal
// user_id when migrating to key mode.
const OwnerID int64 = 1

var ErrNotFound = errors.New("not found")

type Store struct {
	db          *sql.DB
	keyring     *secrets.Keyring // non-nil in ZE_AUTH=key mode
	alertBox    *secrets.Box     // none mode: ZE_SECRET_KEY box sealing alerts (nil = unavailable)
	now         func() time.Time
	prefsMu     sync.Mutex
	lockRelease func()
}

type policyReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Open opens a legacy ZE_AUTH=none store. It fails closed if the directory
// has already been converted to ZE_AUTH=key or a cutover is in progress.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory %q: %w%s", dataDir, err, permissionHint(err))
	}
	if err := checkWritable(dataDir); err != nil {
		return nil, err
	}
	releaseLock, err := acquireDataLock(dataDir, false)
	if err != nil {
		return nil, err
	}
	if err := checkNotConverted(ctx, dataDir); err != nil {
		releaseLock()
		return nil, err
	}
	if err := sweepStalePreflightDirs(dataDir); err != nil {
		releaseLock()
		return nil, err
	}
	path := filepath.Join(dataDir, dbFilename)
	db, err := openSQLite(ctx, path)
	if err != nil {
		releaseLock()
		return nil, err
	}
	if err := runMigrations(ctx, db); err != nil {
		db.Close()
		releaseLock()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db, now: time.Now, lockRelease: releaseLock}, nil
}

func (s *Store) Close() error {
	err := s.db.Close()
	if s.lockRelease != nil {
		s.lockRelease()
		s.lockRelease = nil
	}
	return err
}

// KeyMode reports whether this store operates in encrypted ZE_AUTH=key mode.
func (s *Store) KeyMode() bool { return s.keyring != nil }

// Keyring returns the active key-mode keyring, or nil in none mode.
func (s *Store) Keyring() *secrets.Keyring { return s.keyring }

// SetClock overrides the store's clock (for tests).
func (s *Store) SetClock(fn func() time.Time) {
	if fn == nil {
		fn = time.Now
	}
	s.now = fn
}

// ---- encrypted payload envelopes ----

type encProviderPayload struct {
	Name    string              `json:"name"`
	UseMode api.ProviderUseMode `json:"useMode,omitempty"`
	Config  json.RawMessage     `json:"config"`
	Secrets json.RawMessage     `json:"secrets"`
}

type encDomainRulePayload struct {
	Domain string           `json:"domain"`
	Action api.DomainAction `json:"action"`
}

type encDomainTagsPayload struct {
	Domain    string          `json:"domain"`
	Tags      []api.DomainTag `json:"tags"`
	Dismissed []api.DomainTag `json:"dismissed"`
}

type encBangPayload struct {
	Trigger string `json:"trigger"`
	Name    string `json:"name"`
	URL     string `json:"url"`
}

type encLensPayload struct {
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

// ---- provider instances ----

type ProviderInstance struct {
	ID       int64
	Type     string
	Name     string
	UseMode  api.ProviderUseMode
	Config   json.RawMessage
	Secrets  json.RawMessage
	Enabled  bool
	Position int
}

func normalizeUseMode(m api.ProviderUseMode) api.ProviderUseMode {
	if m == api.ProviderUseFallback {
		return api.ProviderUseFallback
	}
	return api.ProviderUseAlways
}

func (s *Store) ProviderInstances(ctx context.Context) ([]ProviderInstance, error) {
	if s.keyring != nil {
		return s.readEncProviderInstances(ctx, s.db)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, type, name, config, secrets, enabled, position, use_mode FROM provider_instances ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderInstance
	for rows.Next() {
		var p ProviderInstance
		var cfg, sec, useMode string
		if err := rows.Scan(&p.ID, &p.Type, &p.Name, &cfg, &sec, &p.Enabled, &p.Position, &useMode); err != nil {
			return nil, err
		}
		p.Config, p.Secrets = json.RawMessage(cfg), json.RawMessage(sec)
		p.UseMode = normalizeUseMode(api.ProviderUseMode(useMode))
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) readEncProviderInstances(ctx context.Context, db policyReader) ([]ProviderInstance, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, type, enabled, position, ciphertext FROM enc_provider_instances ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderInstance
	for rows.Next() {
		var p ProviderInstance
		var ct string
		if err := rows.Scan(&p.ID, &p.Type, &p.Enabled, &p.Position, &ct); err != nil {
			return nil, err
		}
		pt, err := s.keyring.InstallOpen("provider", strconv.FormatInt(p.ID, 10), ct)
		if err != nil {
			return nil, fmt.Errorf("decrypt provider %d: %w", p.ID, err)
		}
		var payload encProviderPayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			return nil, fmt.Errorf("decode provider %d: %w", p.ID, err)
		}
		p.Name = payload.Name
		p.UseMode = normalizeUseMode(payload.UseMode)
		p.Config = payload.Config
		p.Secrets = payload.Secrets
		if len(p.Config) == 0 {
			p.Config = json.RawMessage("{}")
		}
		if len(p.Secrets) == 0 {
			p.Secrets = json.RawMessage("{}")
		}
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
	p.UseMode = normalizeUseMode(p.UseMode)
	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return 0, err
		}
		defer tx.Rollback()
		existing, err := s.readEncProviderInstances(ctx, tx)
		if err != nil {
			return 0, err
		}
		for _, ex := range existing {
			if ex.Name == p.Name {
				return 0, ErrDuplicateProvider
			}
		}
		now := s.now().UTC().Unix()
		res, err := tx.ExecContext(ctx,
			`INSERT INTO enc_provider_instances (type, enabled, position, ciphertext, created_at, updated_at) VALUES (?, ?, ?, '', ?, ?)`,
			p.Type, p.Enabled, p.Position, now, now)
		if err != nil {
			return 0, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return 0, err
		}
		payload, err := json.Marshal(encProviderPayload{Name: p.Name, UseMode: p.UseMode, Config: p.Config, Secrets: p.Secrets})
		if err != nil {
			return 0, err
		}
		ct, err := s.keyring.InstallSeal("provider", strconv.FormatInt(id, 10), payload)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE enc_provider_instances SET ciphertext = ? WHERE id = ?`, ct, id); err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return id, nil
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO provider_instances (type, name, config, secrets, enabled, position, use_mode) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.Type, p.Name, string(p.Config), string(p.Secrets), p.Enabled, p.Position, string(p.UseMode))
	if err != nil {
		if isDuplicateErr(err) {
			return 0, ErrDuplicateProvider
		}
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateProviderInstance replaces name/config/enabled (and use_mode when
// non-empty). Secrets are only replaced when non-nil (the API never returns
// them, so "unchanged" is nil).
func (s *Store) UpdateProviderInstance(ctx context.Context, p ProviderInstance) error {
	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		existing, err := s.readEncProviderInstances(ctx, tx)
		if err != nil {
			return err
		}
		var current *ProviderInstance
		for i := range existing {
			if existing[i].ID == p.ID {
				current = &existing[i]
			} else if existing[i].Name == p.Name {
				return ErrDuplicateProvider
			}
		}
		if current == nil {
			return ErrNotFound
		}
		sec := p.Secrets
		if sec == nil {
			sec = current.Secrets
		}
		cfg := p.Config
		if len(cfg) == 0 {
			cfg = json.RawMessage("{}")
		}
		useMode := current.UseMode
		if p.UseMode != "" {
			useMode = normalizeUseMode(p.UseMode)
		}
		payload, err := json.Marshal(encProviderPayload{Name: p.Name, UseMode: useMode, Config: cfg, Secrets: sec})
		if err != nil {
			return err
		}
		ct, err := s.keyring.InstallSeal("provider", strconv.FormatInt(p.ID, 10), payload)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE enc_provider_instances SET enabled = ?, ciphertext = ?, updated_at = ? WHERE id = ?`,
			p.Enabled, ct, s.now().UTC().Unix(), p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return tx.Commit(ctx)
	}
	var res sql.Result
	var err error
	switch {
	case p.Secrets != nil && p.UseMode != "":
		res, err = s.db.ExecContext(ctx,
			`UPDATE provider_instances SET name = ?, config = ?, secrets = ?, enabled = ?, use_mode = ?, updated_at = unixepoch() WHERE id = ?`,
			p.Name, string(p.Config), string(p.Secrets), p.Enabled, string(normalizeUseMode(p.UseMode)), p.ID)
	case p.Secrets != nil:
		res, err = s.db.ExecContext(ctx,
			`UPDATE provider_instances SET name = ?, config = ?, secrets = ?, enabled = ?, updated_at = unixepoch() WHERE id = ?`,
			p.Name, string(p.Config), string(p.Secrets), p.Enabled, p.ID)
	case p.UseMode != "":
		res, err = s.db.ExecContext(ctx,
			`UPDATE provider_instances SET name = ?, config = ?, enabled = ?, use_mode = ?, updated_at = unixepoch() WHERE id = ?`,
			p.Name, string(p.Config), p.Enabled, string(normalizeUseMode(p.UseMode)), p.ID)
	default:
		res, err = s.db.ExecContext(ctx,
			`UPDATE provider_instances SET name = ?, config = ?, enabled = ?, updated_at = unixepoch() WHERE id = ?`,
			p.Name, string(p.Config), p.Enabled, p.ID)
	}
	if err != nil {
		if isDuplicateErr(err) {
			return ErrDuplicateProvider
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateProviderSecrets replaces only the stored secrets column for a legacy
// none-mode provider row when it still matches expectedOld (used to seal
// existing plaintext rows on startup without overwriting concurrent saves).
func (s *Store) UpdateProviderSecrets(ctx context.Context, id int64, expectedOld, sec json.RawMessage) error {
	if s.keyring != nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE provider_instances SET secrets = ?, updated_at = unixepoch() WHERE id = ? AND secrets = ?`,
		string(sec), id, string(expectedOld))
	return err
}

func (s *Store) DeleteProviderInstance(ctx context.Context, id int64) error {
	table := "provider_instances"
	if s.keyring != nil {
		table = "enc_provider_instances"
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM provider_usage_daily WHERE instance_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ReorderProviderInstances sets positions to the order of ids.
func (s *Store) ReorderProviderInstances(ctx context.Context, ids []int64) error {
	table := "provider_instances"
	if s.keyring != nil {
		table = "enc_provider_instances"
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET position = ? WHERE id = ?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// NextProviderPosition returns a position after all existing instances.
func (s *Store) NextProviderPosition(ctx context.Context) (int, error) {
	table := "provider_instances"
	if s.keyring != nil {
		table = "enc_provider_instances"
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM `+table).Scan(&n)
	return n, err
}

// ---- prefs ----

func DefaultPrefs() api.Prefs {
	return api.Prefs{SafeSearch: 0, Language: "auto", OpenInNewTab: false, Favicons: true, Suggestions: true, AIOnQuestion: true, CurrencyRates: true, PlacesInWeb: true, Peek: true,
		TagEffects: map[api.DomainTag]api.TagEffect{
			api.DomainTagPaywall: api.TagEffectLabel, api.DomainTagConsentWall: api.TagEffectLabel,
			api.DomainTagUnreliable: api.TagEffectLower, api.DomainTagTrusted: api.TagEffectRaise,
		},
		// Reputation lists are other people's judgements: all off until chosen.
		TagLists:            []string{},
		ArticlePaywallCheck: api.ArticlePaywallCheckOff,
		Shortcuts: []api.Shortcut{
			{Kind: api.ShortcutKindBang, Label: "Wikipedia", Trigger: "w"},
			{Kind: api.ShortcutKindBang, Label: "YouTube", Trigger: "yt"},
			{Kind: api.ShortcutKindBang, Label: "GitHub", Trigger: "gh"},
			{Kind: api.ShortcutKindBang, Label: "Reddit", Trigger: "r"},
		},
		Frontends: []api.Frontend{},
	}
}

// decodePrefs unmarshals data over defaults, so fields added since it was
// stored get sane values.
func decodePrefs(data []byte, defaults api.Prefs) (api.Prefs, error) {
	p := defaults
	// Decoding into a non-empty slice reuses its elements, so stored shortcuts
	// would inherit fields from the default at the same position.
	p.Shortcuts = nil
	if err := json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	return normalizePrefs(p), nil
}

func normalizePrefs(p api.Prefs) api.Prefs {
	if p.TagEffects == nil {
		p.TagEffects = DefaultPrefs().TagEffects
	}
	if p.TagLists == nil {
		p.TagLists = []string{}
	}
	if p.Shortcuts == nil {
		p.Shortcuts = DefaultPrefs().Shortcuts
	}
	if p.Frontends == nil {
		p.Frontends = []api.Frontend{}
	}
	switch p.ArticlePaywallCheck {
	case api.ArticlePaywallCheckOff, api.ArticlePaywallCheckNews, api.ArticlePaywallCheckWebAndNews:
	default:
		p.ArticlePaywallCheck = api.ArticlePaywallCheckOff
	}
	return p
}

func (s *Store) Prefs(ctx context.Context, userID int64) (api.Prefs, error) {
	if s.keyring != nil {
		return readEncryptedPrefs(ctx, s.db, s.keyring, userID)
	}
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
	p, err = decodePrefs([]byte(data), p)
	if err != nil {
		return DefaultPrefs(), nil
	}
	return p, nil
}

func readEncryptedPrefs(ctx context.Context, db policyReader, kr *secrets.Keyring, userID int64) (api.Prefs, error) {
	pid, err := queryProfileID(ctx, db, userID)
	if err != nil {
		return api.Prefs{}, err
	}
	var ct string
	err = db.QueryRowContext(ctx, `SELECT ciphertext FROM enc_prefs WHERE user_id = ?`, userID).Scan(&ct)
	if errors.Is(err, sql.ErrNoRows) {
		return NewMemberPrefs(), nil
	}
	if err != nil {
		return api.Prefs{}, err
	}
	pt, err := kr.ProfileOpen(pid, "prefs", "prefs", ct)
	if err != nil {
		return api.Prefs{}, fmt.Errorf("decrypt prefs: %w", err)
	}
	p, err := decodePrefs(pt, NewMemberPrefs())
	if err != nil {
		return api.Prefs{}, fmt.Errorf("decode prefs: %w", err)
	}
	return p, nil
}

func writeEncryptedPrefsTx(ctx context.Context, tx *immediateTx, kr *secrets.Keyring, userID int64, profileID string, p api.Prefs) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	ct, err := kr.ProfileSeal(profileID, "prefs", "prefs", b)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO enc_prefs (user_id, ciphertext, updated_at) VALUES (?, ?, unixepoch())
		 ON CONFLICT (user_id) DO UPDATE SET ciphertext = excluded.ciphertext, updated_at = unixepoch()`,
		userID, ct)
	return err
}

func (s *Store) SetPrefs(ctx context.Context, userID int64, p api.Prefs) error {
	_, err := s.UpdatePrefs(ctx, userID, p, PreservePrefs{})
	return err
}

// PreservePrefs marks fields an update omitted, which keep their stored value.
type PreservePrefs struct {
	TagLists, ArticlePaywallCheck, Shortcuts, Peek, Frontends, Weather, TranslateTo bool
}

func (k PreservePrefs) apply(p *api.Prefs, current api.Prefs) {
	if k.TagLists {
		p.TagLists = current.TagLists
	}
	if k.ArticlePaywallCheck {
		p.ArticlePaywallCheck = current.ArticlePaywallCheck
	}
	if k.Shortcuts {
		p.Shortcuts = current.Shortcuts
	}
	if k.Peek {
		p.Peek = current.Peek
	}
	if k.Frontends {
		p.Frontends = current.Frontends
	}
	if k.Weather {
		p.Weather = current.Weather
	}
	if k.TranslateTo {
		p.TranslateTo = current.TranslateTo
	}
}

// UpdatePrefs persists p atomically. Fields marked in preserve are copied from
// the latest stored row inside the same write transaction so concurrent or
// cross-device updates cannot overwrite an opt-out.
func (s *Store) UpdatePrefs(ctx context.Context, userID int64, p api.Prefs, preserve PreservePrefs) (api.Prefs, error) {
	s.prefsMu.Lock()
	defer s.prefsMu.Unlock()

	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return p, err
		}
		defer tx.Rollback()
		pid, err := queryProfileID(ctx, tx, userID)
		if err != nil {
			return p, err
		}
		if preserve != (PreservePrefs{}) {
			current, err := readEncryptedPrefs(ctx, tx, s.keyring, userID)
			if err != nil {
				return p, err
			}
			preserve.apply(&p, current)
		}
		if err := writeEncryptedPrefsTx(ctx, tx, s.keyring, userID, pid, p); err != nil {
			return p, err
		}
		if err := tx.Commit(ctx); err != nil {
			return p, err
		}
		return p, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()

	if preserve != (PreservePrefs{}) {
		current, err := readPrefs(ctx, tx, userID)
		if err != nil {
			return p, err
		}
		preserve.apply(&p, current)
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
	if s.keyring != nil {
		return readEncryptedDomainRules(ctx, s.db, s.keyring, userID)
	}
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

func readEncryptedDomainRules(ctx context.Context, db policyReader, kr *secrets.Keyring, userID int64) ([]api.DomainRule, error) {
	pid, err := queryProfileID(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id, ciphertext, created_at FROM enc_domain_rules WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.DomainRule{}
	for rows.Next() {
		var id, created int64
		var ct string
		if err := rows.Scan(&id, &ct, &created); err != nil {
			return nil, err
		}
		pt, err := kr.ProfileOpen(pid, "domain_rule", strconv.FormatInt(id, 10), ct)
		if err != nil {
			return nil, fmt.Errorf("decrypt domain rule %d: %w", id, err)
		}
		var payload encDomainRulePayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			return nil, fmt.Errorf("decode domain rule %d: %w", id, err)
		}
		out = append(out, api.DomainRule{
			ID:        id,
			Domain:    payload.Domain,
			Action:    payload.Action,
			CreatedAt: time.Unix(created, 0).UTC(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b api.DomainRule) int { return strings.Compare(a.Domain, b.Domain) })
	return out, nil
}

func (s *Store) UpsertDomainRule(ctx context.Context, userID int64, domain string, action api.DomainAction) (api.DomainRule, error) {
	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return api.DomainRule{}, err
		}
		defer tx.Rollback()
		pid, err := queryProfileID(ctx, tx, userID)
		if err != nil {
			return api.DomainRule{}, err
		}
		existing, err := readEncryptedDomainRules(ctx, tx, s.keyring, userID)
		if err != nil {
			return api.DomainRule{}, err
		}
		payload, err := json.Marshal(encDomainRulePayload{Domain: domain, Action: action})
		if err != nil {
			return api.DomainRule{}, err
		}
		for _, r := range existing {
			if r.Domain == domain {
				ct, err := s.keyring.ProfileSeal(pid, "domain_rule", strconv.FormatInt(r.ID, 10), payload)
				if err != nil {
					return api.DomainRule{}, err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE enc_domain_rules SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, r.ID); err != nil {
					return api.DomainRule{}, err
				}
				if err := tx.Commit(ctx); err != nil {
					return api.DomainRule{}, err
				}
				r.Action = action
				return r, nil
			}
		}
		now := s.now().UTC().Unix()
		res, err := tx.ExecContext(ctx, `INSERT INTO enc_domain_rules (user_id, ciphertext, created_at) VALUES (?, '', ?)`, userID, now)
		if err != nil {
			return api.DomainRule{}, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return api.DomainRule{}, err
		}
		ct, err := s.keyring.ProfileSeal(pid, "domain_rule", strconv.FormatInt(id, 10), payload)
		if err != nil {
			return api.DomainRule{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE enc_domain_rules SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, id); err != nil {
			return api.DomainRule{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return api.DomainRule{}, err
		}
		return api.DomainRule{ID: id, Domain: domain, Action: action, CreatedAt: time.Unix(now, 0).UTC()}, nil
	}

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
	table := "domain_rules"
	if s.keyring != nil {
		table = "enc_domain_rules"
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- bangs ----

type encBangRow struct {
	id   int64
	bang api.Bang
}

func readEncryptedBangs(ctx context.Context, db policyReader, kr *secrets.Keyring, userID int64) ([]encBangRow, error) {
	pid, err := queryProfileID(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, ciphertext FROM enc_bangs WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []encBangRow{}
	for rows.Next() {
		var id int64
		var ct string
		if err := rows.Scan(&id, &ct); err != nil {
			return nil, err
		}
		pt, err := kr.ProfileOpen(pid, "bang", strconv.FormatInt(id, 10), ct)
		if err != nil {
			return nil, fmt.Errorf("decrypt bang %d: %w", id, err)
		}
		var payload encBangPayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			return nil, fmt.Errorf("decode bang %d: %w", id, err)
		}
		b := api.Bang{Trigger: payload.Trigger, Name: payload.Name, URL: payload.URL, Source: api.BangSourceCustom}
		if u, err := url.Parse(strings.ReplaceAll(b.URL, "{q}", "q")); err == nil {
			b.Domain = strings.TrimPrefix(u.Hostname(), "www.")
		}
		out = append(out, encBangRow{id: id, bang: b})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b encBangRow) int { return strings.Compare(a.bang.Trigger, b.bang.Trigger) })
	return out, nil
}

func (s *Store) Bangs(ctx context.Context, userID int64) ([]api.Bang, error) {
	if s.keyring != nil {
		rows, err := readEncryptedBangs(ctx, s.db, s.keyring, userID)
		if err != nil {
			return nil, err
		}
		out := make([]api.Bang, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.bang)
		}
		return out, nil
	}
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
	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		pid, err := queryProfileID(ctx, tx, userID)
		if err != nil {
			return err
		}
		existing, err := readEncryptedBangs(ctx, tx, s.keyring, userID)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(encBangPayload{Trigger: b.Trigger, Name: b.Name, URL: b.URL})
		if err != nil {
			return err
		}
		for _, row := range existing {
			if row.bang.Trigger == b.Trigger {
				ct, err := s.keyring.ProfileSeal(pid, "bang", strconv.FormatInt(row.id, 10), payload)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE enc_bangs SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, row.id); err != nil {
					return err
				}
				return tx.Commit(ctx)
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO enc_bangs (user_id, ciphertext) VALUES (?, '')`, userID)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		ct, err := s.keyring.ProfileSeal(pid, "bang", strconv.FormatInt(id, 10), payload)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE enc_bangs SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, id); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO bangs (user_id, trigger, name, url) VALUES (?, ?, ?, ?)
		 ON CONFLICT (user_id, trigger) DO UPDATE SET name = excluded.name, url = excluded.url`,
		userID, b.Trigger, b.Name, b.URL)
	return err
}

func (s *Store) DeleteBang(ctx context.Context, userID int64, trigger string) error {
	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		existing, err := readEncryptedBangs(ctx, tx, s.keyring, userID)
		if err != nil {
			return err
		}
		for _, row := range existing {
			if row.bang.Trigger == trigger {
				if _, err := tx.ExecContext(ctx, `DELETE FROM enc_bangs WHERE user_id = ? AND id = ?`, userID, row.id); err != nil {
					return err
				}
				return tx.Commit(ctx)
			}
		}
		return ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM bangs WHERE user_id = ? AND trigger = ?`, userID, trigger)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- favicons (used in none mode; key mode uses transient memory cache) ----

type Favicon struct {
	ContentType string
	Data        []byte // nil means a cached failure
	FetchedAt   time.Time
}

func (s *Store) Favicon(ctx context.Context, host string) (Favicon, error) {
	if s.keyring != nil {
		return Favicon{}, ErrNotFound
	}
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
	if s.keyring != nil {
		// Key mode never writes visited hosts to SQLite.
		return nil
	}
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
// In key mode, sensitive installation settings ("ai", "imgproxy") are
// transparently opened with the installation subkey.
func (s *Store) Setting(ctx context.Context, key string, dst any) error {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if s.keyring != nil && isSealedSettingKey(key) {
		pt, err := s.keyring.InstallOpen("app_setting", key, raw)
		if err != nil {
			return fmt.Errorf("decrypt setting %q: %w", key, err)
		}
		return json.Unmarshal(pt, dst)
	}
	return json.Unmarshal([]byte(raw), dst)
}

// SetSetting stores v as JSON under key. In key mode, sensitive installation
// settings ("ai", "imgproxy", "translate") are sealed under the installation subkey.
func (s *Store) SetSetting(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	stored := string(b)
	if s.keyring != nil && isSealedSettingKey(key) {
		ct, err := s.keyring.InstallSeal("app_setting", key, b)
		if err != nil {
			return err
		}
		stored = ct
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO app_settings (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = unixepoch()`,
		key, stored)
	return err
}
