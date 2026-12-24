package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

// PrepareDataDir creates dataDir and checks it is writable, with the same
// actionable errors as opening a store, before startup writes anything.
func PrepareDataDir(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data directory %q: %w%s", dataDir, err, permissionHint(err))
	}
	return checkWritable(dataDir)
}

// DataDirFresh reports whether dataDir holds no database yet (and no
// interrupted key-mode cutover), i.e. this is a brand-new install.
func DataDirFresh(dataDir string) bool {
	for _, name := range []string{dbFilename, readyFilename, legacyCleanupFilename} {
		if fileExists(filepath.Join(dataDir, name)) {
			return false
		}
	}
	return true
}

const metaSetupCompleted = "setup_completed"

// DirState is what startup needs to know about an existing data directory.
type DirState struct {
	// AuthMode is "key" for converted (or mid-cutover) stores, "none" when
	// first-run setup recorded it, and "" for fresh directories and older
	// none-mode databases.
	AuthMode string
	// SetupCompleted is set once first-run setup has finished.
	SetupCompleted bool
}

// ReadDirState probes dataDir read-only.
func ReadDirState(ctx context.Context, dataDir string) (DirState, error) {
	for _, artifact := range []string{readyFilename, legacyCleanupFilename} {
		if fileExists(filepath.Join(dataDir, artifact)) {
			return DirState{AuthMode: "key"}, nil
		}
	}
	dbPath := filepath.Join(dataDir, dbFilename)
	if !fileExists(dbPath) {
		return DirState{}, nil
	}
	unlock, err := acquireDataLock(dataDir, false)
	if err != nil {
		return DirState{}, err
	}
	defer unlock()
	meta, _, err := probeStoreMetaSafe(ctx, dbPath, false)
	if err != nil {
		return DirState{}, err
	}
	var st DirState
	if m := meta[metaAuthMode]; m == "key" || m == "none" {
		st.AuthMode = m
	}
	st.SetupCompleted = meta[metaSetupCompleted] != ""
	return st, nil
}

// MarkSetupCompleted records that first-run setup finished, so a stray setup
// file can never reopen setup on this database.
func (s *Store) MarkSetupCompleted(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO store_meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		metaSetupCompleted, s.now().UTC().Format(time.RFC3339))
	return err
}

// RecordAuthModeNone stores auth_mode=none so later starts without ZE_AUTH use
// it. Only first-run setup calls this; older none databases stay unmarked.
func (s *Store) RecordAuthModeNone(ctx context.Context) error {
	if s.keyring != nil {
		return errors.New("key-mode store")
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO store_meta (key, value) VALUES (?, 'none') ON CONFLICT (key) DO NOTHING`, metaAuthMode)
	return err
}

// OwnerProfileID returns the initial owner's profile handle in key mode.
func (s *Store) OwnerProfileID(ctx context.Context) (string, error) {
	var pid string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM store_meta WHERE key = ?`, metaOwnerProfileID).Scan(&pid)
	if err != nil {
		return "", err
	}
	return pid, nil
}

// DeleteSetting removes an app setting; missing keys are not an error.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, key)
	return err
}

// japaneseSettingKey belongs to internal/japanese: whether its dictionary is
// on and when it was last checked for updates.
const japaneseSettingKey = "japanese"

// translateSettingKey belongs to internal/translate. It holds the address of a
// service on the owner's network, so it is sealed like the AI endpoint.
const translateSettingKey = "translate"

const tabsSettingKey = "tabs"

type tabsSetting struct {
	Disabled []api.Vertical `json:"disabled"`
}

// DisabledVerticals returns the installation-wide turned-off tabs, in known
// vertical order. Nothing stored means every tab is on.
func (s *Store) DisabledVerticals(ctx context.Context) ([]api.Vertical, error) {
	var t tabsSetting
	if err := s.Setting(ctx, tabsSettingKey, &t); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	return normalizeDisabled(t.Disabled), nil
}

// SetDisabledVerticals stores the turned-off tabs. Web can't be turned off and
// unknown values are dropped.
func (s *Store) SetDisabledVerticals(ctx context.Context, disabled []api.Vertical) ([]api.Vertical, error) {
	out := normalizeDisabled(disabled)
	return out, s.SetSetting(ctx, tabsSettingKey, tabsSetting{Disabled: out})
}

func normalizeDisabled(in []api.Vertical) []api.Vertical {
	out := []api.Vertical{}
	for _, v := range provider.KnownVerticals() {
		if v != api.VerticalWeb && slices.Contains(in, v) {
			out = append(out, v)
		}
	}
	return out
}
