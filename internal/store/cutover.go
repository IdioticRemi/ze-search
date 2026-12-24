package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/pressly/goose/v3"
)

const (
	dbFilename                = "ze-search.db"
	stagingFilename           = "ze-search.db.staging"
	readyFilename             = "ze-search.db.ready"
	legacyCleanupFilename     = "ze-search.db.legacy-cleanup"
	dataLockFilename          = "ze-search.data.lock"
	legacyPreflightTempPrefix = "ze-search-legacy-preflight-"

	metaAuthMode       = "auth_mode"
	metaCryptoVersion  = "crypto_version"
	metaMasterSentinel = "master_sentinel"
	metaOwnerProfileID = "owner_profile_id"
	metaLastUserID     = "last_user_id"
)

var (
	// ErrConvertedStore is returned when ZE_AUTH=none tries to open a directory
	// that was already converted to ZE_AUTH=key.
	ErrConvertedStore = errors.New("this data directory was converted to ZE_AUTH=key and cannot be opened with ZE_AUTH=none")
	// ErrWrongSecretKey is returned when ZE_SECRET_KEY does not match the
	// store's master sentinel or existing legacy sealed values.
	ErrWrongSecretKey = errors.New("ZE_SECRET_KEY does not match existing encrypted data")
	// ErrKeyModeUninitialized is returned when CLI commands run against a data
	// directory that has not yet been initialized in ZE_AUTH=key mode.
	ErrKeyModeUninitialized = errors.New("data directory is not initialized in ZE_AUTH=key mode; start the server with ZE_AUTH=key first")
	// ErrUpgradeInProgress is returned when another running ze-search process
	// (an active upgrade or a running ZE_AUTH=none server) holds the data lock.
	ErrUpgradeInProgress = errors.New("data directory is currently locked by another running ze-search process (stop any running server before upgrading)")
)

// KeyModeOptions configures opening or converting a store in ZE_AUTH=key mode.
type KeyModeOptions struct {
	DataDir                string
	SecretKey              string
	LegacySecretKey        string
	SuppressBootstrapClaim bool
	// ExistingOnly refuses to initialize a fresh DB or convert a legacy DB.
	// Used by container CLI subcommands so they never mutate an unconverted volume.
	ExistingOnly bool
	// Now overrides the clock for tests. Defaults to time.Now.
	Now func() time.Time
}

// BootstrapResult describes one-time initialization output when key mode is
// initialized for the first time (fresh volume or legacy upgrade).
type BootstrapResult struct {
	Initialized          bool
	MigratedFromLegacy   bool
	OwnerProfileID       string
	OwnerClaimToken      string
	OwnerClaimExpiresAt  time.Time
	ManagementKeyPending bool
}

func openSQLite(ctx context.Context, path string) (*sql.DB, error) {
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

func openSQLiteReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	// When no -wal/-shm/-journal sidecars exist, immutable=1 prevents SQLite from
	// creating sidecars in a writable directory even on WAL-mode databases.
	// When any sidecar exists (unclean shutdown), omit immutable=1 so WAL or
	// hot-journal frames are still read cleanly.
	dsn := "file:" + filepath.ToSlash(path) + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(10000)"
	if !fileExists(path+"-wal") && !fileExists(path+"-shm") && !fileExists(path+"-journal") {
		dsn += "&immutable=1"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open read-only %s: %w", path, err)
	}
	return db, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// sameDir reports whether a and b name the same directory, including through
// relative paths, symlinks or junctions.
func sameDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}

// legacyPreflightPrefixFor names this volume's preflight copies in the shared
// temp dir. It hashes a canonical path (absolute, symlinks resolved, and
// case-folded on Windows) so a restart that spells ZE_DATA_DIR differently
// still finds and sweeps a copy left by a crash.
func legacyPreflightPrefixFor(dataDir string) string {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = filepath.Clean(dataDir)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	sum := sha256.Sum256([]byte(filepath.ToSlash(abs)))
	return legacyPreflightTempPrefix + hex.EncodeToString(sum[:6]) + "-"
}

// sweepStalePreflightDirs cleans all leftover legacy preflight temp copies
// belonging to dataDir with no age floor: every preflight dir inside dataDir
// (whatever path it was hashed from, so remounting the volume elsewhere still
// finds it), and only this dataDir's prefix in the shared os.TempDir(), returning an error if any removal fails so a plaintext copy can never
// survive cutover silently. Safe to call under either the exclusive key-mode
// startup lock or the shared none-mode lock (no exclusive legacy preflight can
// be active concurrently).
func sweepStalePreflightDirs(dataDir string) error {
	cleanDir := func(base, prefix string) error {
		if base == "" {
			return nil
		}
		info, statErr := os.Stat(base)
		if statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("stat dir %s for stale preflight cleanup: %w", base, statErr)
		}
		if !info.IsDir() {
			return fmt.Errorf("stale preflight cleanup path %s is not a directory", base)
		}
		entries, err := os.ReadDir(base)
		if err != nil {
			return fmt.Errorf("read dir %s for stale preflight cleanup: %w", base, err)
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
				continue
			}
			if err := os.RemoveAll(filepath.Join(base, e.Name())); err != nil {
				return fmt.Errorf("remove stale preflight dir %s: %w", e.Name(), err)
			}
		}
		return nil
	}
	tmp := os.TempDir()
	sharedTmp := tmp != "" && sameDir(tmp, dataDir)
	dataPrefix := legacyPreflightTempPrefix
	if sharedTmp {
		// ZE_DATA_DIR is the shared temp dir: other volumes' copies live here too.
		dataPrefix = legacyPreflightPrefixFor(dataDir)
	}
	if err := cleanDir(dataDir, dataPrefix); err != nil {
		return err
	}
	if tmp != "" && !sharedTmp {
		if err := cleanDir(tmp, legacyPreflightPrefixFor(dataDir)); err != nil {
			return err
		}
	}
	return nil
}

// probeStoreMetaImmutable reads store_meta directly from the main SQLite file
// with mode=ro&immutable=1 (zero sidecar creation, zero -shm reader-mark writes,
// zero temp copies). Must ONLY be called when no live writer can be mutating
// the file (either under the exclusive data lock, or when no WAL/SHM/journal
// sidecars exist while holding a shared data lock).
func probeStoreMetaImmutable(ctx context.Context, path string) (map[string]string, bool, error) {
	dsn := "file:" + filepath.ToSlash(path) + "?mode=ro&immutable=1&_pragma=query_only(1)&_pragma=busy_timeout(10000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return nil, false, err
	}
	return readMetaMap(ctx, db)
}

// probeStoreMetaSafe reads store_meta without creating plaintext temp copies.
// When hasExclusiveLock is true (no live writer can exist) or no SQLite
// sidecars exist, it uses immutable=1 so no sidecars or -shm reader marks are
// created. When sidecars already exist alongside a shared lock (e.g. a live
// WAL-mode server is running concurrently with CLI or ZE_AUTH=none), it opens
// with normal SQLite WAL/SHM read-only locking so concurrent checkpoints never
// cause SQLITE_CORRUPT.
func probeStoreMetaSafe(ctx context.Context, path string, hasExclusiveLock bool) (map[string]string, bool, error) {
	hasWAL := fileExists(path + "-wal")
	hasSHM := fileExists(path + "-shm")
	hasJournal := fileExists(path + "-journal")
	if !hasWAL && !hasSHM && !hasJournal {
		return probeStoreMetaImmutable(ctx, path)
	}
	if hasExclusiveLock {
		meta, exists, err := probeStoreMetaImmutable(ctx, path)
		if err == nil || !hasWAL {
			return meta, exists, err
		}
		// immutable=1 ignores the WAL, so a crash mid-checkpoint can leave the
		// main file unreadable on its own. No writer can be live under the
		// exclusive lock, so read through the WAL instead of failing every restart.
	}
	db, err := openSQLiteReadOnly(ctx, path)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	return readMetaMap(ctx, db)
}

// openLegacyPreflightIsolated opens a legacy DB strictly read-only without
// creating sidecars, modifying -shm reader marks, or mutating a single byte in
// ZE_DATA_DIR. Called ONLY under the exclusive startup data lock so any
// throwaway temp copy uses legacyPreflightPrefixFor and is removed before
// cutover proceeds (returning any removal error so callers fail closed).
func openLegacyPreflightIsolated(ctx context.Context, path string) (*sql.DB, func() error, error) {
	hasWAL := fileExists(path + "-wal")
	hasSHM := fileExists(path + "-shm")
	hasJournal := fileExists(path + "-journal")

	if !hasJournal && !hasWAL && !hasSHM {
		db, err := openSQLiteReadOnly(ctx, path)
		if err != nil {
			return nil, nil, err
		}
		return db, func() error { return db.Close() }, nil
	}
	prefix := legacyPreflightPrefixFor(filepath.Dir(path))
	tmpDir, err := os.MkdirTemp("", prefix)
	if err != nil {
		// Fall back to the data directory on read_only rootfs containers where /tmp is unwritable.
		tmpDir, err = os.MkdirTemp(filepath.Dir(path), prefix)
		if err != nil {
			return nil, nil, fmt.Errorf("create preflight temp dir: %w", err)
		}
	}
	tmpDB := filepath.Join(tmpDir, filepath.Base(path))
	if err := copyFile(path, tmpDB); err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, nil, fmt.Errorf("stage preflight db copy: %w", err)
	}
	// Copy -wal/-journal into tmpDir; omit -shm because SQLite rebuilds it from -wal.
	for _, suffix := range []string{"-wal", "-journal"} {
		if fileExists(path + suffix) {
			if err := copyFile(path+suffix, tmpDB+suffix); err != nil {
				_ = os.RemoveAll(tmpDir)
				return nil, nil, fmt.Errorf("stage preflight sidecar %s: %w", suffix, err)
			}
		}
	}
	var db *sql.DB
	if hasJournal {
		// SQLite needs write access on the throwaway copy to roll back a hot journal.
		dsn := "file:" + filepath.ToSlash(tmpDB) + "?_pragma=busy_timeout(10000)"
		db, err = sql.Open("sqlite", dsn)
		if err == nil {
			err = db.PingContext(ctx)
		}
	} else {
		db, err = openSQLiteReadOnly(ctx, tmpDB)
	}
	if err != nil {
		if db != nil {
			_ = db.Close()
		}
		_ = os.RemoveAll(tmpDir)
		return nil, nil, err
	}
	return db, func() error {
		closeErr := db.Close()
		rmErr := os.RemoveAll(tmpDir)
		if rmErr != nil {
			return rmErr
		}
		return closeErr
	}, nil
}

func runMigrations(ctx context.Context, db *sql.DB) error {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}

func checkpointAndClose(ctx context.Context, db *sql.DB, dbPath string) error {
	var busy, logFrames, ckpt int
	cpErr := db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &ckpt)
	closeErr := db.Close()
	if cpErr != nil {
		return cpErr
	}
	if busy != 0 {
		return fmt.Errorf("sqlite wal_checkpoint busy=%d log=%d checkpointed=%d", busy, logFrames, ckpt)
	}
	if closeErr != nil {
		return closeErr
	}
	if err := removeSQLiteSidecars(dbPath); err != nil {
		return fmt.Errorf("remove staging sidecars: %w", err)
	}
	if err := syncFile(dbPath); err != nil {
		return fmt.Errorf("fsync %s: %w", dbPath, err)
	}
	return nil
}

func removeFileIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func removeSQLiteSidecars(dbPath string) error {
	var firstErr error
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := removeFileIfExists(dbPath + suffix); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func removeDBAndSidecars(dbPath string) error {
	err1 := removeFileIfExists(dbPath)
	err2 := removeSQLiteSidecars(dbPath)
	if err1 != nil {
		return err1
	}
	return err2
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readMetaMap(ctx context.Context, db policyReader) (map[string]string, bool, error) {
	var tableName string
	err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='store_meta'`).Scan(&tableName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM store_meta`)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, false, err
		}
		m[k] = v
	}
	return m, true, rows.Err()
}

// checkNotConverted fails closed when ZE_AUTH=none attempts to open a converted
// or mid-cutover ZE_AUTH=key data directory without modifying existing files.
func checkNotConverted(ctx context.Context, dataDir string) error {
	for _, artifact := range []string{readyFilename, legacyCleanupFilename} {
		if fileExists(filepath.Join(dataDir, artifact)) {
			return ErrConvertedStore
		}
	}
	dbPath := filepath.Join(dataDir, dbFilename)
	if fileExists(dbPath) {
		// Shared lock is held by Open(): uses immutable=1 when no sidecars exist
		// and normal WAL/SHM read-only locking when a live key-mode server is running.
		meta, exists, err := probeStoreMetaSafe(ctx, dbPath, false)
		if err != nil && fileExists(dbPath+"-journal") && !fileExists(dbPath+"-wal") {
			// A hot rollback journal (crash of a DELETE-mode legacy store) can only be
			// replayed by a writer, so the read-only probe fails with
			// SQLITE_READONLY_ROLLBACK. Key-mode stores always run in WAL mode, so
			// read the marker from the main file and let openSQLite replay the journal.
			meta, exists, err = probeStoreMetaImmutable(ctx, dbPath)
		}
		if err != nil {
			return err
		}
		if exists && meta[metaAuthMode] == "key" {
			return ErrConvertedStore
		}
	}
	// Open() already holds the shared OS data lock, so a live upgrade cannot be
	// running here. Any leftover .staging file is an abandoned Phase 1 artifact
	// whose legacy database is untouched; clean it so rollback to none succeeds.
	if staging := filepath.Join(dataDir, stagingFilename); fileExists(staging) {
		if err := removeDBAndSidecars(staging); err != nil {
			return fmt.Errorf("clean abandoned staging artifact: %w", err)
		}
	}
	return nil
}

// OpenKeyMode opens an existing ZE_AUTH=key store or performs a fail-closed,
// staged, crash-resumable initialization/conversion from a fresh or legacy volume.
func OpenKeyMode(ctx context.Context, opts KeyModeOptions) (*Store, *BootstrapResult, error) {
	keyring, err := secrets.NewKeyring(opts.SecretKey)
	if err != nil {
		return nil, nil, err
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create data directory %q: %w%s", opts.DataDir, err, permissionHint(err))
	}
	if err := checkWritable(opts.DataDir); err != nil {
		return nil, nil, err
	}

	dbPath := filepath.Join(opts.DataDir, dbFilename)
	stagingPath := filepath.Join(opts.DataDir, stagingFilename)
	readyPath := filepath.Join(opts.DataDir, readyFilename)
	legacyCleanupPath := filepath.Join(opts.DataDir, legacyCleanupFilename)

	// Shared-lock fast path for CLI subcommands (ExistingOnly) running alongside a
	// live ZE_AUTH=key server: fails closed if an exclusive cutover is in progress,
	// never creates plaintext temp copies, and uses normal WAL locking if sidecars exist.
	if opts.ExistingOnly {
		sharedUnlock, err := acquireDataLock(opts.DataDir, false)
		if err != nil {
			return nil, nil, err
		}
		if fileExists(dbPath) && !fileExists(readyPath) {
			st, converted, err := tryOpenConverted(ctx, dbPath, keyring, nowFn, false)
			if err != nil {
				sharedUnlock()
				return nil, nil, err
			}
			if converted {
				st.lockRelease = sharedUnlock
				return st, &BootstrapResult{}, nil
			}
		}
		sharedUnlock()
		return nil, nil, ErrKeyModeUninitialized
	}

	unlock, err := acquireDataLock(opts.DataDir, true)
	if err != nil {
		return nil, nil, err
	}
	var releaseOnce sync.Once
	releaseExclusive := func() { releaseOnce.Do(unlock) }
	defer releaseExclusive()

	attachSharedLock := func(st *Store) error {
		releaseExclusive()
		sharedUnlock, err := acquireDataLock(opts.DataDir, false)
		if err != nil {
			_ = st.Close()
			return err
		}
		st.lockRelease = sharedUnlock
		return nil
	}

	// Sweep any abandoned legacy preflight temp dirs from an earlier crash (failing
	// closed if cleanup fails), and clean any abandoned Phase 1 staging file.
	if err := sweepStalePreflightDirs(opts.DataDir); err != nil {
		return nil, nil, err
	}
	if err := removeDBAndSidecars(stagingPath); err != nil {
		return nil, nil, fmt.Errorf("clean staging leftovers: %w", err)
	}

	// Resume interrupted Phase 2 cutover if a validated ready DB exists.
	// Never delete readyPath on transient errors (e.g. SIGTERM, I/O error):
	// readyPath is only created via atomic rename after checkpoint + fsync.
	if fileExists(readyPath) {
		if err := verifyConvertedFile(ctx, readyPath, keyring); err != nil {
			return nil, nil, fmt.Errorf("verify ready cutover database (restore from backup or remove %s to retry from backup): %w", readyFilename, err)
		}
		if err := commitReadyFile(dbPath, readyPath, legacyCleanupPath, nil); err != nil {
			return nil, nil, fmt.Errorf("resume cutover: %w", err)
		}
		st, converted, err := tryOpenConverted(ctx, dbPath, keyring, nowFn, true)
		if err != nil {
			return nil, nil, err
		}
		if !converted {
			return nil, nil, errors.New("resumed database missing key-mode metadata")
		}
		if err := attachSharedLock(st); err != nil {
			return nil, nil, err
		}
		return st, &BootstrapResult{}, nil
	}

	// If ze-search.db already exists, probe immutably under the exclusive lock
	// whether it's already converted (zero temp copy, zero -shm writes) or legacy.
	if fileExists(dbPath) {
		st, converted, err := tryOpenConverted(ctx, dbPath, keyring, nowFn, true)
		if err != nil {
			return nil, nil, err
		}
		if converted {
			// Finish any leftover cleanup from a crash right after rename.
			if err := removeDBAndSidecars(legacyCleanupPath); err != nil {
				st.Close()
				return nil, nil, fmt.Errorf("clean legacy leftover: %w", err)
			}
			if err := attachSharedLock(st); err != nil {
				return nil, nil, err
			}
			return st, &BootstrapResult{}, nil
		}
		// Genuine legacy DB -> perform preflight + staged encrypted cutover.
		boot, err := convertLegacyDB(ctx, dbPath, stagingPath, readyPath, legacyCleanupPath, keyring, opts, nowFn)
		if err != nil {
			_ = removeDBAndSidecars(stagingPath)
			return nil, nil, err
		}
		st, converted, err = tryOpenConverted(ctx, dbPath, keyring, nowFn, true)
		if err != nil {
			return nil, nil, err
		}
		if !converted {
			return nil, nil, errors.New("converted database failed post-cutover verification")
		}
		if err := attachSharedLock(st); err != nil {
			return nil, nil, err
		}
		return st, boot, nil
	}

	// Fresh volume: if a legacy cleanup file existed without dbPath (shouldn't happen
	// unless externally deleted), fail closed instead of silently creating an empty DB.
	if fileExists(legacyCleanupPath) {
		return nil, nil, errors.New("incomplete cutover detected with missing target database; restore from backup")
	}

	boot, err := initFreshKeyDB(ctx, dbPath, stagingPath, readyPath, keyring, opts, nowFn)
	if err != nil {
		_ = removeDBAndSidecars(stagingPath)
		_ = removeDBAndSidecars(readyPath)
		return nil, nil, err
	}
	st, converted, err := tryOpenConverted(ctx, dbPath, keyring, nowFn, true)
	if err != nil {
		return nil, nil, err
	}
	if !converted {
		return nil, nil, errors.New("fresh key-mode database failed verification")
	}
	if err := attachSharedLock(st); err != nil {
		return nil, nil, err
	}
	return st, boot, nil
}

func tryOpenConverted(ctx context.Context, dbPath string, keyring *secrets.Keyring, nowFn func() time.Time, hasExclusiveLock bool) (*Store, bool, error) {
	meta, exists, err := probeStoreMetaSafe(ctx, dbPath, hasExclusiveLock)
	if err != nil {
		return nil, false, err
	}
	if !exists || meta[metaAuthMode] != "key" {
		return nil, false, nil
	}
	sentinel := meta[metaMasterSentinel]
	if sentinel == "" {
		return nil, false, errors.New("corrupt key-mode store: missing master_sentinel")
	}
	if err := keyring.VerifySentinel(sentinel); err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrWrongSecretKey, err)
	}

	db, err := openSQLite(ctx, dbPath)
	if err != nil {
		return nil, false, err
	}
	if err := runMigrations(ctx, db); err != nil {
		db.Close()
		return nil, false, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db, keyring: keyring, now: nowFn}, true, nil
}

func verifyConvertedFile(ctx context.Context, path string, keyring *secrets.Keyring) error {
	db, err := openSQLiteReadOnly(ctx, path)
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		return fmt.Errorf("integrity check failed: %s (%v)", integrity, err)
	}
	meta, exists, err := readMetaMap(ctx, db)
	if err != nil || !exists || meta[metaAuthMode] != "key" {
		return errors.New("not a converted key-mode database")
	}
	if err := keyring.VerifySentinel(meta[metaMasterSentinel]); err != nil {
		return fmt.Errorf("%w: %v", ErrWrongSecretKey, err)
	}
	return nil
}

func commitReadyFile(dbPath, readyPath, legacyCleanupPath string, releaseLegacyLock func()) error {
	dir := filepath.Dir(dbPath)
	if err := syncFile(readyPath); err != nil {
		return fmt.Errorf("fsync ready db: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("fsync data dir before swap: %w", err)
	}
	// On Windows, open handles block renaming dbPath, so release the legacy
	// exclusive lock immediately before moving dbPath aside (accepted tiny window;
	// operators are instructed to stop any running server first). On Unix/Linux,
	// keep the exclusive lock held through moving dbPath aside and release it
	// right after the rename so sqlite3WalClose cannot unlink sidecars created
	// after readyPath is activated at dbPath.
	if runtime.GOOS == "windows" && releaseLegacyLock != nil {
		releaseLegacyLock()
	}
	if fileExists(dbPath) {
		if err := removeDBAndSidecars(legacyCleanupPath); err != nil {
			return fmt.Errorf("clean previous legacy backup: %w", err)
		}
		if err := os.Rename(dbPath, legacyCleanupPath); err != nil {
			return fmt.Errorf("move legacy db aside: %w", err)
		}
	}
	if releaseLegacyLock != nil {
		releaseLegacyLock()
	}
	// Always clean sidecars at dbPath even if dbPath was already moved aside
	// before a crash during a prior Phase 2 attempt.
	if err := removeSQLiteSidecars(dbPath); err != nil {
		return fmt.Errorf("remove legacy sidecars: %w", err)
	}
	if err := os.Rename(readyPath, dbPath); err != nil {
		return fmt.Errorf("activate converted db: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("fsync data dir after activation: %w", err)
	}
	if err := removeSQLiteSidecars(readyPath); err != nil {
		return fmt.Errorf("remove ready sidecars: %w", err)
	}
	if err := removeDBAndSidecars(legacyCleanupPath); err != nil {
		return fmt.Errorf("remove legacy backup and sidecars: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("fsync data dir after cleanup: %w", err)
	}
	return nil
}

// initFreshKeyDB builds a brand-new key-mode database in staging, verifies it,
// and activates it atomically.
func initFreshKeyDB(ctx context.Context, dbPath, stagingPath, readyPath string, keyring *secrets.Keyring, opts KeyModeOptions, nowFn func() time.Time) (*BootstrapResult, error) {
	db, err := openSQLite(ctx, stagingPath)
	if err != nil {
		return nil, err
	}
	if err := runMigrations(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate fresh db: %w", err)
	}

	st := &Store{db: db, keyring: keyring, now: nowFn}
	boot, err := bootstrapIdentityAndMeta(ctx, st, opts.SuppressBootstrapClaim, false)
	if err != nil {
		db.Close()
		return nil, err
	}
	// Neutral defaults for a brand-new key-mode installation.
	if err := st.SetPrefs(ctx, OwnerID, NewMemberPrefs()); err != nil {
		db.Close()
		return nil, fmt.Errorf("seed owner prefs: %w", err)
	}

	var integrity string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		db.Close()
		return nil, fmt.Errorf("staging integrity check failed: %s (%v)", integrity, err)
	}
	if err := checkpointAndClose(ctx, db, stagingPath); err != nil {
		return nil, fmt.Errorf("finalize staging db: %w", err)
	}
	dir := filepath.Dir(dbPath)
	if err := os.Rename(stagingPath, readyPath); err != nil {
		return nil, fmt.Errorf("stage ready db: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return nil, fmt.Errorf("fsync data dir: %w", err)
	}
	if err := os.Rename(readyPath, dbPath); err != nil {
		return nil, fmt.Errorf("activate fresh db: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return nil, fmt.Errorf("fsync data dir after activation: %w", err)
	}
	return boot, nil
}

// legacySnapshot holds all data read during read-only preflight of a legacy DB.
type legacySnapshot struct {
	hasPrefs      bool
	prefs         api.Prefs
	rules         []legacyRule
	tags          []api.DomainTags
	bangs         []legacyBang
	lenses        []legacyLens
	lensSeq       int64
	saved         legacySaved
	providers     []legacyProvider
	providerUsage []ProviderUsageDelta
	hasAI         bool
	aiSettings    legacyAISettings
	aiPlainAPIKey string
	hasImgProxy   bool
	imgProxyRaw   json.RawMessage
	hasRates      bool
	ratesRaw      json.RawMessage
	hasTabs       bool
	tabsRaw       json.RawMessage
	hasJapanese   bool
	japaneseRaw   json.RawMessage
	hasTranslate  bool
	translateRaw  json.RawMessage
	// setupCompleted carries first-run setup's completion marker across.
	setupCompleted bool
	// alerts are the owner's watches and inbox, decrypted for resealing.
	alerts *legacyAlerts
}

type legacyBang struct {
	ID      int64
	Trigger string
	Name    string
	URL     string
}

type legacyRule struct {
	ID        int64
	Domain    string
	Action    api.DomainAction
	CreatedAt int64
}

type legacyLens struct {
	ID        int64
	Name      string
	Domains   []string
	Position  int
	CreatedAt int64
}

type legacyProvider struct {
	ID        int64
	Type      string
	Name      string
	UseMode   api.ProviderUseMode
	Config    json.RawMessage
	Secrets   json.RawMessage
	Enabled   bool
	Position  int
	CreatedAt int64
	UpdatedAt int64
}

type legacyAISettings struct {
	Enabled      bool   `json:"enabled"`
	BaseURL      string `json:"baseUrl"`
	Model        string `json:"model"`
	MaxTokens    int    `json:"maxTokens,omitempty"`
	APIKeySealed string `json:"apiKeySealed,omitempty"`
	ReadPages    bool   `json:"readPages,omitempty"`
}

// preflightVerifyLegacyKey validates ZE_SECRET_KEY / ZE_LEGACY_SECRET_KEY
// against any legacy sealed AI key or sealed provider secrets without creating
// sidecars or modifying a single byte in ZE_DATA_DIR (even when -wal exists
// without -shm). Fails closed if removing the throwaway preflight copy fails so
// plaintext copies never survive.
func preflightVerifyLegacyKey(ctx context.Context, dbPath string, opts KeyModeOptions) (retErr error) {
	db, cleanup, err := openLegacyPreflightIsolated(ctx, dbPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := cleanup(); cerr != nil && retErr == nil {
			retErr = fmt.Errorf("remove legacy preflight copy: %w", cerr)
		}
	}()

	var found string
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='app_settings'`).Scan(&found); err == nil {
		var raw string
		err = db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = 'ai'`).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read legacy ai settings: %w", err)
		}
		if err == nil {
			var aiCfg legacyAISettings
			if err := json.Unmarshal([]byte(raw), &aiCfg); err != nil {
				return fmt.Errorf("parse legacy ai settings: %w", err)
			}
			if aiCfg.APIKeySealed != "" {
				if _, err := decryptLegacyAIKey(aiCfg.APIKeySealed, opts.SecretKey, opts.LegacySecretKey); err != nil {
					return err
				}
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	var provTable string
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='provider_instances'`).Scan(&provTable); err == nil {
		rows, err := db.QueryContext(ctx, `SELECT id, secrets FROM provider_instances`)
		if err != nil {
			return fmt.Errorf("read legacy provider secrets: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var sec string
			if err := rows.Scan(&id, &sec); err != nil {
				return err
			}
			if secrets.IsSealed(sec) {
				if _, err := decryptLegacyProviderSecrets(sec, opts.SecretKey, opts.LegacySecretKey); err != nil {
					return err
				}
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := readLegacyAlerts(ctx, db, opts); err != nil {
		return err
	}
	return nil
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked")
}

// lockAndReadLegacy acquires an exclusive SQLite lock on the legacy DB, reads
// a consistent snapshot, and returns a release callback so the caller can hold
// the lock across staging, validation, and (on Unix) atomic cutover swap.
func lockAndReadLegacy(ctx context.Context, dbPath string, opts KeyModeOptions) (*legacySnapshot, func(), error) {
	dsn := "file:" + filepath.ToSlash(dbPath) + "?_pragma=busy_timeout(100)"
	rawDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, nil, err
	}
	if err := rawDB.PingContext(ctx); err != nil {
		rawDB.Close()
		return nil, nil, err
	}
	db, err := rawDB.Conn(ctx)
	if err != nil {
		rawDB.Close()
		return nil, nil, err
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			_, _ = db.ExecContext(context.Background(), `ROLLBACK`)
			_ = db.Close()
			_ = rawDB.Close()
		})
	}
	if _, err := db.ExecContext(ctx, `PRAGMA locking_mode = EXCLUSIVE`); err != nil {
		release()
		if isSQLiteBusy(err) {
			return nil, nil, ErrUpgradeInProgress
		}
		return nil, nil, err
	}
	if _, err := db.ExecContext(ctx, `BEGIN EXCLUSIVE`); err != nil {
		release()
		if isSQLiteBusy(err) {
			return nil, nil, ErrUpgradeInProgress
		}
		return nil, nil, err
	}

	snap, err := readLegacySnapshot(ctx, db, opts)
	if err != nil {
		release()
		return nil, nil, err
	}
	return snap, release, nil
}

func readLegacySnapshot(ctx context.Context, db *sql.Conn, opts KeyModeOptions) (*legacySnapshot, error) {

	hasTable := func(name string) bool {
		var found string
		return db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&found) == nil
	}

	snap := &legacySnapshot{tags: []api.DomainTags{}}

	// 1. Check app_settings first so we fail fast on wrong ZE_SECRET_KEY / ZE_LEGACY_SECRET_KEY.
	if hasTable("app_settings") {
		rows, err := db.QueryContext(ctx, `SELECT key, value FROM app_settings`)
		if err != nil {
			return nil, fmt.Errorf("read legacy app_settings: %w", err)
		}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				rows.Close()
				return nil, err
			}
			switch k {
			case "ai":
				var aiCfg legacyAISettings
				if err := json.Unmarshal([]byte(v), &aiCfg); err != nil {
					rows.Close()
					return nil, fmt.Errorf("parse legacy ai settings: %w", err)
				}
				if aiCfg.APIKeySealed != "" {
					plain, err := decryptLegacyAIKey(aiCfg.APIKeySealed, opts.SecretKey, opts.LegacySecretKey)
					if err != nil {
						rows.Close()
						return nil, err
					}
					snap.aiPlainAPIKey = plain
				}
				snap.hasAI = true
				snap.aiSettings = aiCfg
			case "imgproxy":
				snap.hasImgProxy = true
				snap.imgProxyRaw = json.RawMessage(v)
			case "rates":
				snap.hasRates = true
				snap.ratesRaw = json.RawMessage(v)
			case tabsSettingKey:
				snap.hasTabs = true
				snap.tabsRaw = json.RawMessage(v)
			case japaneseSettingKey:
				snap.hasJapanese = true
				snap.japaneseRaw = json.RawMessage(v)
			case translateSettingKey:
				snap.hasTranslate = true
				snap.translateRaw = json.RawMessage(v)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	if hasTable("store_meta") {
		var v string
		switch err := db.QueryRowContext(ctx, `SELECT value FROM store_meta WHERE key = ?`, metaSetupCompleted).Scan(&v); {
		case err == nil:
			snap.setupCompleted = true
		case !errors.Is(err, sql.ErrNoRows):
			return nil, fmt.Errorf("read legacy store_meta: %w", err)
		}
	}

	// 2. Prefs (preserve exact values including disabled settings).
	if hasTable("prefs") {
		var raw string
		err := db.QueryRowContext(ctx, `SELECT data FROM prefs WHERE user_id = ?`, OwnerID).Scan(&raw)
		if err == nil {
			p, err := decodePrefs([]byte(raw), DefaultPrefs())
			if err != nil {
				return nil, fmt.Errorf("parse legacy prefs: %w", err)
			}
			snap.hasPrefs = true
			snap.prefs = p
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("read legacy prefs: %w", err)
		}
	}

	// 3. Domain rules (preserving IDs and created_at).
	if hasTable("domain_rules") {
		rows, err := db.QueryContext(ctx, `SELECT id, domain, action, created_at FROM domain_rules WHERE user_id = ? ORDER BY id`, OwnerID)
		if err != nil {
			return nil, fmt.Errorf("read legacy domain_rules: %w", err)
		}
		for rows.Next() {
			var r legacyRule
			if err := rows.Scan(&r.ID, &r.Domain, &r.Action, &r.CreatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			snap.rules = append(snap.rules, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// 4. Domain tags + dismissals.
	if hasTable("domain_tags") {
		if hasTable("domain_tag_dismissals") {
			tags, err := readDomainTags(ctx, db, OwnerID)
			if err != nil {
				return nil, fmt.Errorf("read legacy domain_tags: %w", err)
			}
			snap.tags = tags
		} else {
			rows, err := db.QueryContext(ctx, `SELECT domain, tag FROM domain_tags WHERE user_id = ? ORDER BY domain, tag`, OwnerID)
			if err != nil {
				return nil, fmt.Errorf("read legacy domain_tags: %w", err)
			}
			for rows.Next() {
				var domain string
				var tag api.DomainTag
				if err := rows.Scan(&domain, &tag); err != nil {
					rows.Close()
					return nil, err
				}
				if len(snap.tags) == 0 || snap.tags[len(snap.tags)-1].Domain != domain {
					snap.tags = append(snap.tags, api.DomainTags{Domain: domain, Tags: []api.DomainTag{}, Dismissed: []api.DomainTag{}})
				}
				snap.tags[len(snap.tags)-1].Tags = append(snap.tags[len(snap.tags)-1].Tags, tag)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return nil, err
			}
			rows.Close()
		}
	}

	// 5. Custom bangs (preserving row IDs).
	if hasTable("bangs") {
		rows, err := db.QueryContext(ctx, `SELECT id, trigger, name, url FROM bangs WHERE user_id = ? ORDER BY trigger`, OwnerID)
		if err != nil {
			return nil, fmt.Errorf("read legacy bangs: %w", err)
		}
		for rows.Next() {
			var b legacyBang
			if err := rows.Scan(&b.ID, &b.Trigger, &b.Name, &b.URL); err != nil {
				rows.Close()
				return nil, err
			}
			snap.bangs = append(snap.bangs, b)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// 6. Lenses + sqlite_sequence so deleted lens IDs are never reused.
	if hasTable("lenses") {
		rows, err := db.QueryContext(ctx, `SELECT id, name, domains, position, created_at FROM lenses WHERE user_id = ? ORDER BY id`, OwnerID)
		if err != nil {
			return nil, fmt.Errorf("read legacy lenses: %w", err)
		}
		for rows.Next() {
			var l legacyLens
			var domainsRaw string
			if err := rows.Scan(&l.ID, &l.Name, &domainsRaw, &l.Position, &l.CreatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			if err := json.Unmarshal([]byte(domainsRaw), &l.Domains); err != nil {
				rows.Close()
				return nil, fmt.Errorf("parse legacy lens %d: %w", l.ID, err)
			}
			snap.lenses = append(snap.lenses, l)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		if hasTable("sqlite_sequence") {
			_ = db.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'lenses'`).Scan(&snap.lensSeq)
		}
	}

	// 6b. Saved library (owner's bookmarks, collections and memberships).
	saved, err := readLegacySaved(ctx, db, hasTable)
	if err != nil {
		return nil, err
	}
	snap.saved = saved

	// 7. Provider instances.
	if hasTable("provider_instances") {
		hasUseMode := false
		colRows, err := db.QueryContext(ctx, `PRAGMA table_info(provider_instances)`)
		if err != nil {
			return nil, fmt.Errorf("inspect legacy provider_instances columns: %w", err)
		}
		for colRows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := colRows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				colRows.Close()
				return nil, fmt.Errorf("scan legacy provider_instances columns: %w", err)
			}
			if name == "use_mode" {
				hasUseMode = true
			}
		}
		if err := colRows.Err(); err != nil {
			colRows.Close()
			return nil, fmt.Errorf("iterate legacy provider_instances columns: %w", err)
		}
		colRows.Close()
		query := `SELECT id, type, name, config, secrets, enabled, position, created_at, updated_at, 'always' FROM provider_instances ORDER BY id`
		if hasUseMode {
			query = `SELECT id, type, name, config, secrets, enabled, position, created_at, updated_at, use_mode FROM provider_instances ORDER BY id`
		}
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			return nil, fmt.Errorf("read legacy provider_instances: %w", err)
		}
		for rows.Next() {
			var p legacyProvider
			var cfg, sec, useMode string
			if err := rows.Scan(&p.ID, &p.Type, &p.Name, &cfg, &sec, &p.Enabled, &p.Position, &p.CreatedAt, &p.UpdatedAt, &useMode); err != nil {
				rows.Close()
				return nil, err
			}
			p.UseMode = normalizeUseMode(api.ProviderUseMode(useMode))
			p.Config = json.RawMessage(cfg)
			if secrets.IsSealed(sec) {
				plain, err := decryptLegacyProviderSecrets(sec, opts.SecretKey, opts.LegacySecretKey)
				if err != nil {
					rows.Close()
					return nil, err
				}
				p.Secrets = plain
			} else if strings.TrimSpace(sec) == "" {
				p.Secrets = json.RawMessage("{}")
			} else {
				p.Secrets = json.RawMessage(sec)
			}
			snap.providers = append(snap.providers, p)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	if hasTable("provider_usage_daily") && len(snap.providers) > 0 {
		provIDs := make(map[int64]struct{}, len(snap.providers))
		for _, p := range snap.providers {
			provIDs[p.ID] = struct{}{}
		}
		rows, err := db.QueryContext(ctx,
			`SELECT instance_id, day, requests, errors, rate_limited, auth_errors, fallback_used, latency_sum_ms, latency_count FROM provider_usage_daily ORDER BY instance_id, day`)
		if err != nil {
			return nil, fmt.Errorf("read legacy provider_usage_daily: %w", err)
		}
		for rows.Next() {
			var d ProviderUsageDelta
			if err := rows.Scan(&d.InstanceID, &d.Day, &d.Requests, &d.Errors, &d.RateLimited, &d.AuthErrors, &d.FallbackUsed, &d.LatencySumMs, &d.LatencyCount); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan legacy provider_usage_daily: %w", err)
			}
			if _, exists := provIDs[d.InstanceID]; exists {
				snap.providerUsage = append(snap.providerUsage, d)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	la, err := readLegacyAlerts(ctx, db, opts)
	if err != nil {
		return nil, err
	}
	snap.alerts = la

	// Note: legacy favicons table is intentionally excluded (key mode uses transient memory cache).
	return snap, nil
}

func decryptLegacySecret(purpose, sealed, masterSecret, legacySecret string) ([]byte, error) {
	sealed = strings.TrimSpace(sealed)
	candidates := []string{}
	if legacySecret != "" {
		candidates = append(candidates, legacySecret)
	}
	if masterSecret != "" && masterSecret != legacySecret {
		candidates = append(candidates, masterSecret)
	}
	for _, secret := range candidates {
		box, err := secrets.New(secret)
		if err != nil || box == nil {
			continue
		}
		if pt, err := box.Open(purpose, sealed); err == nil {
			return pt, nil
		}
	}
	return nil, fmt.Errorf("%w: could not decrypt existing sealed %s (if upgrading from a shorter or different legacy key, set ZE_LEGACY_SECRET_KEY during cutover)", ErrWrongSecretKey, purpose)
}

func decryptLegacyAIKey(sealed, masterSecret, legacySecret string) (string, error) {
	pt, err := decryptLegacySecret("ai.apiKey", sealed, masterSecret, legacySecret)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

func decryptLegacyProviderSecrets(sealed, masterSecret, legacySecret string) (json.RawMessage, error) {
	pt, err := decryptLegacySecret(secrets.ProviderSecretsPurpose, sealed, masterSecret, legacySecret)
	if err != nil {
		return nil, err
	}
	if !json.Valid(pt) {
		return nil, fmt.Errorf("corrupt legacy provider secrets: %w", secrets.ErrMalformed)
	}
	return json.RawMessage(pt), nil
}

func convertLegacyDB(ctx context.Context, dbPath, stagingPath, readyPath, legacyCleanupPath string, keyring *secrets.Keyring, opts KeyModeOptions, nowFn func() time.Time) (*BootstrapResult, error) {
	// Phase 0: read-only isolated preflight validates ZE_SECRET_KEY /
	// ZE_LEGACY_SECRET_KEY without creating sidecars or mutating ZE_DATA_DIR.
	if err := preflightVerifyLegacyKey(ctx, dbPath, opts); err != nil {
		return nil, err
	}
	// Phase 1a: acquire an exclusive SQLite lock on the legacy DB and hold it
	// across staging, validation, and (on Unix) atomic cutover swap so even an
	// un-upgraded binary that ignores ze-search.data.lock cannot commit writes.
	snap, releaseLegacyLock, err := lockAndReadLegacy(ctx, dbPath, opts)
	if err != nil {
		return nil, err
	}
	defer releaseLegacyLock()

	// Phase 1: build clean encrypted replacement in stagingPath (never touches legacy tables).
	db, err := openSQLite(ctx, stagingPath)
	if err != nil {
		return nil, err
	}
	if err := runMigrations(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate staging db: %w", err)
	}

	st := &Store{db: db, keyring: keyring, now: nowFn}
	boot, err := bootstrapIdentityAndMeta(ctx, st, opts.SuppressBootstrapClaim, true)
	if err != nil {
		db.Close()
		return nil, err
	}
	pid := boot.OwnerProfileID

	// Migrate prefs (preserving exact owner settings, or DefaultPrefs if untouched).
	ownerPrefs := DefaultPrefs()
	if snap.hasPrefs {
		ownerPrefs = snap.prefs
	}
	if err := st.SetPrefs(ctx, OwnerID, ownerPrefs); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate prefs: %w", err)
	}

	// Migrate domain rules preserving exact IDs and created_at.
	for _, r := range snap.rules {
		payload, err := json.Marshal(encDomainRulePayload{Domain: r.Domain, Action: r.Action})
		if err != nil {
			db.Close()
			return nil, err
		}
		ct, err := keyring.ProfileSeal(pid, "domain_rule", strconv.FormatInt(r.ID, 10), payload)
		if err != nil {
			db.Close()
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO enc_domain_rules (id, user_id, ciphertext, created_at) VALUES (?, ?, ?, ?)`, r.ID, OwnerID, ct, r.CreatedAt); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate domain rule %d: %w", r.ID, err)
		}
	}

	// Migrate domain tags + dismissals.
	for _, dt := range snap.tags {
		if err := st.SetDomainTags(ctx, OwnerID, dt); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate domain tags: %w", err)
		}
	}

	// Migrate custom bangs preserving exact row IDs.
	for _, b := range snap.bangs {
		payload, err := json.Marshal(encBangPayload{Trigger: b.Trigger, Name: b.Name, URL: b.URL})
		if err != nil {
			db.Close()
			return nil, err
		}
		ct, err := keyring.ProfileSeal(pid, "bang", strconv.FormatInt(b.ID, 10), payload)
		if err != nil {
			db.Close()
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO enc_bangs (id, user_id, ciphertext) VALUES (?, ?, ?)`, b.ID, OwnerID, ct); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate bang %d: %w", b.ID, err)
		}
	}

	// Migrate lenses preserving exact IDs, positions, created_at, and sqlite_sequence.
	var maxLensID int64
	for _, l := range snap.lenses {
		if l.ID > maxLensID {
			maxLensID = l.ID
		}
		payload, err := json.Marshal(encLensPayload{Name: l.Name, Domains: l.Domains})
		if err != nil {
			db.Close()
			return nil, err
		}
		ct, err := keyring.ProfileSeal(pid, "lens", strconv.FormatInt(l.ID, 10), payload)
		if err != nil {
			db.Close()
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO enc_lenses (id, user_id, position, ciphertext, created_at) VALUES (?, ?, ?, ?, ?)`, l.ID, OwnerID, l.Position, ct, l.CreatedAt); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate lens %d: %w", l.ID, err)
		}
	}
	targetSeq := snap.lensSeq
	if maxLensID > targetSeq {
		targetSeq = maxLensID
	}
	if targetSeq > 0 {
		// Ensure AUTOINCREMENT on enc_lenses never reuses any previously deleted legacy lens ID.
		res, err := db.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = ? WHERE name = 'enc_lenses'`, targetSeq)
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("update lens sequence: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := db.ExecContext(ctx, `INSERT INTO sqlite_sequence (name, seq) VALUES ('enc_lenses', ?)`, targetSeq); err != nil {
				db.Close()
				return nil, fmt.Errorf("insert lens sequence: %w", err)
			}
		}
	}

	if err := migrateLegacySaved(ctx, db, keyring, pid, snap.saved); err != nil {
		db.Close()
		return nil, err
	}

	if err := writeMigratedAlerts(ctx, db, keyring, pid, snap.alerts); err != nil {
		db.Close()
		return nil, err
	}

	// Migrate provider instances preserving exact IDs, order, use_mode, config, and secrets.
	for _, p := range snap.providers {
		payload, err := json.Marshal(encProviderPayload{Name: p.Name, UseMode: p.UseMode, Config: p.Config, Secrets: p.Secrets})
		if err != nil {
			db.Close()
			return nil, err
		}
		ct, err := keyring.InstallSeal("provider", strconv.FormatInt(p.ID, 10), payload)
		if err != nil {
			db.Close()
			return nil, err
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO enc_provider_instances (id, type, enabled, position, ciphertext, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Type, p.Enabled, p.Position, ct, p.CreatedAt, p.UpdatedAt); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate provider %d: %w", p.ID, err)
		}
	}
	if len(snap.providerUsage) > 0 {
		if err := st.FlushProviderUsage(ctx, snap.providerUsage); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate provider usage: %w", err)
		}
	}

	// Migrate app_settings: re-seal AI config + API key, seal imgproxy key, copy public rates.
	if snap.hasAI {
		nextAI := snap.aiSettings
		if snap.aiPlainAPIKey != "" {
			resealed, err := keyring.InstallBox().Seal("ai.apiKey", []byte(snap.aiPlainAPIKey))
			if err != nil {
				db.Close()
				return nil, fmt.Errorf("reseal ai api key: %w", err)
			}
			nextAI.APIKeySealed = resealed
		}
		if err := st.SetSetting(ctx, "ai", nextAI); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate ai settings: %w", err)
		}
	}
	if snap.hasImgProxy {
		if err := st.SetSetting(ctx, "imgproxy", snap.imgProxyRaw); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate imgproxy key: %w", err)
		}
	}
	if snap.hasRates {
		if err := st.SetSetting(ctx, "rates", snap.ratesRaw); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate rates: %w", err)
		}
	}
	if snap.hasTabs {
		if err := st.SetSetting(ctx, tabsSettingKey, snap.tabsRaw); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate tabs: %w", err)
		}
	}
	if snap.hasJapanese {
		if err := st.SetSetting(ctx, japaneseSettingKey, snap.japaneseRaw); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate Japanese dictionary setting: %w", err)
		}
	}
	if snap.hasTranslate {
		if err := st.SetSetting(ctx, translateSettingKey, snap.translateRaw); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate translation settings: %w", err)
		}
	}
	if snap.setupCompleted {
		if err := st.MarkSetupCompleted(ctx); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate setup marker: %w", err)
		}
	}

	// Validate every migrated record in staging before committing cutover.
	if err := validateStagedMigration(ctx, st, snap, ownerPrefs); err != nil {
		db.Close()
		return nil, fmt.Errorf("validate staged migration: %w", err)
	}

	var integrity string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		db.Close()
		return nil, fmt.Errorf("staging integrity check failed: %s (%v)", integrity, err)
	}
	if err := checkpointAndClose(ctx, db, stagingPath); err != nil {
		return nil, fmt.Errorf("checkpoint staging db: %w", err)
	}

	// Phase 2: commit & remove legacy DB/WAL/temp files while holding the legacy
	// exclusive lock across the swap on Unix (and releasing just before rename on Windows).
	if err := os.Rename(stagingPath, readyPath); err != nil {
		return nil, fmt.Errorf("mark staging ready: %w", err)
	}
	if err := commitReadyFile(dbPath, readyPath, legacyCleanupPath, releaseLegacyLock); err != nil {
		return nil, fmt.Errorf("commit cutover: %w", err)
	}
	return boot, nil
}

func jsonEqual(a, b []byte) bool {
	var ca, cb bytes.Buffer
	if err := json.Compact(&ca, a); err != nil {
		return strings.TrimSpace(string(a)) == strings.TrimSpace(string(b))
	}
	if err := json.Compact(&cb, b); err != nil {
		return strings.TrimSpace(string(a)) == strings.TrimSpace(string(b))
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

func validateStagedMigration(ctx context.Context, st *Store, snap *legacySnapshot, wantPrefs api.Prefs) error {
	gotPrefs, err := st.Prefs(ctx, OwnerID)
	if err != nil {
		return fmt.Errorf("readback prefs: %w", err)
	}
	wantJSON, _ := json.Marshal(wantPrefs)
	gotJSON, _ := json.Marshal(gotPrefs)
	if string(wantJSON) != string(gotJSON) {
		return errors.New("prefs mismatch after encryption")
	}

	gotRules, err := st.DomainRules(ctx, OwnerID)
	if err != nil || len(gotRules) != len(snap.rules) {
		return fmt.Errorf("domain rules count mismatch: got %d want %d (%v)", len(gotRules), len(snap.rules), err)
	}
	ruleByID := make(map[int64]api.DomainRule, len(gotRules))
	for _, r := range gotRules {
		ruleByID[r.ID] = r
	}
	for _, want := range snap.rules {
		got, ok := ruleByID[want.ID]
		if !ok || got.Domain != want.Domain || got.Action != want.Action {
			return fmt.Errorf("domain rule %d value mismatch after encryption", want.ID)
		}
	}

	gotTags, err := st.DomainTags(ctx, OwnerID)
	if err != nil || len(gotTags) != len(snap.tags) {
		return fmt.Errorf("domain tags count mismatch: got %d want %d (%v)", len(gotTags), len(snap.tags), err)
	}
	wantTags := snap.tags
	if wantTags == nil {
		wantTags = []api.DomainTags{}
	}
	wantTagsJSON, _ := json.Marshal(wantTags)
	gotTagsJSON, _ := json.Marshal(gotTags)
	if string(wantTagsJSON) != string(gotTagsJSON) {
		return errors.New("domain tags value mismatch after encryption")
	}

	// Verify exact preserved bang IDs and decrypted values.
	pid, err := queryProfileID(ctx, st.db, OwnerID)
	if err != nil {
		return fmt.Errorf("readback owner profile id: %w", err)
	}
	bangRows, err := st.db.QueryContext(ctx, `SELECT id, ciphertext FROM enc_bangs WHERE user_id = ?`, OwnerID)
	if err != nil {
		return fmt.Errorf("readback enc_bangs: %w", err)
	}
	bangByID := make(map[int64]encBangPayload, len(snap.bangs))
	for bangRows.Next() {
		var id int64
		var ct string
		if err := bangRows.Scan(&id, &ct); err != nil {
			bangRows.Close()
			return err
		}
		pt, err := st.keyring.ProfileOpen(pid, "bang", strconv.FormatInt(id, 10), ct)
		if err != nil {
			bangRows.Close()
			return fmt.Errorf("decrypt bang %d: %w", id, err)
		}
		var payload encBangPayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			bangRows.Close()
			return err
		}
		bangByID[id] = payload
	}
	if err := bangRows.Err(); err != nil {
		bangRows.Close()
		return err
	}
	bangRows.Close()
	if len(bangByID) != len(snap.bangs) {
		return fmt.Errorf("bangs count mismatch: got %d want %d", len(bangByID), len(snap.bangs))
	}
	for _, want := range snap.bangs {
		got, ok := bangByID[want.ID]
		if !ok || got.Trigger != want.Trigger || got.Name != want.Name || got.URL != want.URL {
			return fmt.Errorf("bang %d value mismatch after encryption", want.ID)
		}
	}

	// Verify exact preserved lens IDs, positions, created_at and decrypted values.
	type gotLensRow struct {
		position  int
		createdAt int64
		payload   encLensPayload
	}
	lensRows, err := st.db.QueryContext(ctx, `SELECT id, position, created_at, ciphertext FROM enc_lenses WHERE user_id = ?`, OwnerID)
	if err != nil {
		return fmt.Errorf("readback enc_lenses: %w", err)
	}
	lensByID := make(map[int64]gotLensRow, len(snap.lenses))
	for lensRows.Next() {
		var id, createdAt int64
		var pos int
		var ct string
		if err := lensRows.Scan(&id, &pos, &createdAt, &ct); err != nil {
			lensRows.Close()
			return err
		}
		pt, err := st.keyring.ProfileOpen(pid, "lens", strconv.FormatInt(id, 10), ct)
		if err != nil {
			lensRows.Close()
			return fmt.Errorf("decrypt lens %d: %w", id, err)
		}
		var payload encLensPayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			lensRows.Close()
			return err
		}
		lensByID[id] = gotLensRow{position: pos, createdAt: createdAt, payload: payload}
	}
	if err := lensRows.Err(); err != nil {
		lensRows.Close()
		return err
	}
	lensRows.Close()
	if len(lensByID) != len(snap.lenses) {
		return fmt.Errorf("lenses count mismatch: got %d want %d", len(lensByID), len(snap.lenses))
	}
	for _, want := range snap.lenses {
		got, ok := lensByID[want.ID]
		if !ok || got.payload.Name != want.Name || got.position != want.Position || got.createdAt != want.CreatedAt {
			return fmt.Errorf("lens %d value mismatch after encryption", want.ID)
		}
		wDom, _ := json.Marshal(want.Domains)
		gDom, _ := json.Marshal(got.payload.Domains)
		if string(wDom) != string(gDom) {
			return fmt.Errorf("lens %d domains mismatch after encryption", want.ID)
		}
	}

	if err := validateLegacySaved(ctx, st, snap.saved); err != nil {
		return err
	}

	gotProviders, err := st.ProviderInstances(ctx)
	if err != nil || len(gotProviders) != len(snap.providers) {
		return fmt.Errorf("providers count mismatch: got %d want %d (%v)", len(gotProviders), len(snap.providers), err)
	}
	provByID := make(map[int64]ProviderInstance, len(gotProviders))
	for _, p := range gotProviders {
		provByID[p.ID] = p
	}
	for _, want := range snap.providers {
		got, ok := provByID[want.ID]
		if !ok || got.Type != want.Type || got.Name != want.Name || got.UseMode != want.UseMode || got.Enabled != want.Enabled || got.Position != want.Position ||
			!jsonEqual(got.Config, want.Config) || !jsonEqual(got.Secrets, want.Secrets) {
			return fmt.Errorf("provider %d value mismatch after encryption", want.ID)
		}
	}
	if len(snap.providerUsage) > 0 {
		gotUsage, err := st.ProviderUsageSince(ctx, "")
		if err != nil || len(gotUsage) != len(snap.providerUsage) {
			return fmt.Errorf("provider usage count mismatch: got %d want %d (%v)", len(gotUsage), len(snap.providerUsage), err)
		}
		type key struct {
			id  int64
			day string
		}
		usageByKey := make(map[key]ProviderUsageDelta, len(gotUsage))
		for _, d := range gotUsage {
			usageByKey[key{d.InstanceID, d.Day}] = d
		}
		for _, want := range snap.providerUsage {
			if got, ok := usageByKey[key{want.InstanceID, want.Day}]; !ok || got != want {
				return fmt.Errorf("provider usage (%d, %s) mismatch after cutover", want.InstanceID, want.Day)
			}
		}
	}

	if snap.hasAI {
		var aiCfg legacyAISettings
		if err := st.Setting(ctx, "ai", &aiCfg); err != nil {
			return fmt.Errorf("readback ai settings: %w", err)
		}
		if aiCfg.Enabled != snap.aiSettings.Enabled || aiCfg.BaseURL != snap.aiSettings.BaseURL ||
			aiCfg.Model != snap.aiSettings.Model || aiCfg.MaxTokens != snap.aiSettings.MaxTokens ||
			aiCfg.ReadPages != snap.aiSettings.ReadPages {
			return errors.New("ai settings metadata mismatch after encryption")
		}
		if snap.aiPlainAPIKey != "" {
			pt, err := st.keyring.InstallBox().Open("ai.apiKey", aiCfg.APIKeySealed)
			if err != nil || string(pt) != snap.aiPlainAPIKey {
				return errors.New("ai api key mismatch after reseal")
			}
		}
	}
	if snap.hasImgProxy {
		var raw json.RawMessage
		if err := st.Setting(ctx, "imgproxy", &raw); err != nil || !jsonEqual(raw, snap.imgProxyRaw) {
			return fmt.Errorf("readback imgproxy mismatch: %v", err)
		}
	}
	if snap.hasRates {
		var raw json.RawMessage
		if err := st.Setting(ctx, "rates", &raw); err != nil || !jsonEqual(raw, snap.ratesRaw) {
			return fmt.Errorf("readback rates mismatch: %v", err)
		}
	}
	if snap.hasTabs {
		var raw json.RawMessage
		if err := st.Setting(ctx, tabsSettingKey, &raw); err != nil || !jsonEqual(raw, snap.tabsRaw) {
			return fmt.Errorf("readback tabs mismatch: %v", err)
		}
	}
	if snap.hasJapanese {
		var raw json.RawMessage
		if err := st.Setting(ctx, japaneseSettingKey, &raw); err != nil || !jsonEqual(raw, snap.japaneseRaw) {
			return fmt.Errorf("readback Japanese dictionary setting mismatch: %v", err)
		}
	}
	if snap.hasTranslate {
		var raw json.RawMessage
		if err := st.Setting(ctx, translateSettingKey, &raw); err != nil || !jsonEqual(raw, snap.translateRaw) {
			return fmt.Errorf("readback translation settings mismatch: %v", err)
		}
	}
	return validateMigratedAlerts(ctx, st, snap.alerts)
}

func bootstrapIdentityAndMeta(ctx context.Context, st *Store, suppressClaim, migrated bool) (*BootstrapResult, error) {
	now := st.now().UTC()
	nowUnix := now.Unix()

	ownerProfileID, err := secrets.GenerateProfileID()
	if err != nil {
		return nil, err
	}
	mgmtKey, err := secrets.GenerateBearerKey()
	if err != nil {
		return nil, err
	}
	mgmtVerifier := st.keyring.ManagementKeyVerifier(mgmtKey)
	mgmtDelivery, err := st.keyring.SealManagementDelivery(mgmtKey)
	if err != nil {
		return nil, err
	}
	sentinel, err := st.keyring.SealSentinel()
	if err != nil {
		return nil, err
	}

	var claimToken string
	var claimVerifier string
	var claimExpires time.Time
	if !suppressClaim {
		claimToken, err = secrets.GenerateBearerKey()
		if err != nil {
			return nil, err
		}
		claimVerifier, err = st.keyring.ClaimVerifier(secrets.ClaimKindOwner, claimToken)
		if err != nil {
			return nil, err
		}
		claimExpires = now.Add(OwnerClaimTTL)
	}

	tx, err := st.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Neutralize legacy synthetic user name; profile is an ordinary unclaimed profile.
	if _, err := tx.ExecContext(ctx, `UPDATE users SET name = 'profile' WHERE id = ?`, OwnerID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO profiles (user_id, profile_id, key_verifier, created_at, updated_at) VALUES (?, ?, NULL, ?, ?)`,
		OwnerID, ownerProfileID, nowUnix, nowUnix); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO management_state (id, key_verifier, delivery_sealed, created_at, updated_at) VALUES (1, ?, ?, ?, ?)`,
		mgmtVerifier, mgmtDelivery, nowUnix, nowUnix); err != nil {
		return nil, err
	}
	if claimVerifier != "" {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO claims (verifier, kind, user_id, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
			claimVerifier, secrets.ClaimKindOwner, OwnerID, nowUnix, claimExpires.Unix()); err != nil {
			return nil, err
		}
	}
	for k, v := range map[string]string{
		metaAuthMode:       "key",
		metaCryptoVersion:  "2",
		metaMasterSentinel: sentinel,
		metaOwnerProfileID: ownerProfileID,
		metaLastUserID:     strconv.FormatInt(OwnerID, 10),
	} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO store_meta (key, value) VALUES (?, ?)`, k, v); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &BootstrapResult{
		Initialized:          true,
		MigratedFromLegacy:   migrated,
		OwnerProfileID:       ownerProfileID,
		OwnerClaimToken:      claimToken,
		OwnerClaimExpiresAt:  claimExpires,
		ManagementKeyPending: true,
	}, nil
}
