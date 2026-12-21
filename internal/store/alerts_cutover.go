package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/IdioticRemi/ze-search/internal/secrets"
)

// Converting a none-mode installation to key mode carries the owner's watches,
// dedup state and inbox across: opened with the legacy ZE_SECRET_KEY box and
// resealed under the owner profile key, preserving IDs and schedule.

type legacyWatch struct {
	ID        int64
	Def       WatchDef
	State     WatchState
	Paused    bool
	Revision  int64
	Status    string
	Failures  int
	NextRunAt int64
	LastRunAt sql.NullInt64
	CreatedAt int64
	UpdatedAt int64
}

type legacyWatchItem struct {
	ID      int64
	WatchID int64
	Payload WatchItemPayload
	FoundAt int64
	ReadAt  sql.NullInt64
}

type legacyAlerts struct {
	watches []legacyWatch
	items   []legacyWatchItem
	// sqlite_sequence values so AUTOINCREMENT never reuses deleted IDs.
	watchSeq, itemSeq int64
}

func openLegacyAlert(kind string, id int64, sealed string, opts KeyModeOptions, dst any) error {
	pt, err := decryptLegacySecret(legacyAlertPurpose(kind, id), sealed, opts.SecretKey, opts.LegacySecretKey)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(pt, dst); err != nil {
		return fmt.Errorf("corrupt legacy %s %d: %w", kind, id, secrets.ErrMalformed)
	}
	return nil
}

// readLegacyAlerts reads and decrypts every owner watch and item. It is used
// both by the read-only preflight (to fail before touching the data dir) and
// by the locked snapshot.
func readLegacyAlerts(ctx context.Context, db policyReader, opts KeyModeOptions) (*legacyAlerts, error) {
	out := &legacyAlerts{}
	var found string
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='watches'`).Scan(&found); err != nil {
		if err == sql.ErrNoRows {
			return out, nil
		}
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, ciphertext, state, paused, revision, status, failures, next_run_at, last_run_at, created_at, updated_at FROM watches WHERE user_id = ? ORDER BY id`, OwnerID)
	if err != nil {
		return nil, fmt.Errorf("read legacy watches: %w", err)
	}
	type rawWatch struct {
		w         legacyWatch
		ct, state string
	}
	var raws []rawWatch
	for rows.Next() {
		var r rawWatch
		if err := rows.Scan(&r.w.ID, &r.ct, &r.state, &r.w.Paused, &r.w.Revision, &r.w.Status, &r.w.Failures, &r.w.NextRunAt, &r.w.LastRunAt, &r.w.CreatedAt, &r.w.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		raws = append(raws, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, r := range raws {
		if err := openLegacyAlert(kindWatch, r.w.ID, r.ct, opts, &r.w.Def); err != nil {
			return nil, err
		}
		if r.state != "" {
			if err := openLegacyAlert(kindWatchState, r.w.ID, r.state, opts, &r.w.State); err != nil {
				return nil, err
			}
		}
		out.watches = append(out.watches, r.w)
	}

	irows, err := db.QueryContext(ctx, `SELECT id, watch_id, ciphertext, found_at, read_at FROM watch_items WHERE user_id = ? ORDER BY id`, OwnerID)
	if err != nil {
		return nil, fmt.Errorf("read legacy watch items: %w", err)
	}
	type rawItem struct {
		it legacyWatchItem
		ct string
	}
	var items []rawItem
	for irows.Next() {
		var r rawItem
		if err := irows.Scan(&r.it.ID, &r.it.WatchID, &r.ct, &r.it.FoundAt, &r.it.ReadAt); err != nil {
			irows.Close()
			return nil, err
		}
		items = append(items, r)
	}
	if err := irows.Err(); err != nil {
		irows.Close()
		return nil, err
	}
	irows.Close()
	for _, r := range items {
		if err := openLegacyAlert(kindWatchItem, r.it.ID, r.ct, opts, &r.it.Payload); err != nil {
			return nil, err
		}
		out.items = append(out.items, r.it)
	}
	_ = db.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'watches'`).Scan(&out.watchSeq)
	_ = db.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'watch_items'`).Scan(&out.itemSeq)
	return out, nil
}

func setSequence(ctx context.Context, db *sql.DB, table string, seq int64) error {
	if seq <= 0 {
		return nil
	}
	res, err := db.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = MAX(seq, ?) WHERE name = ?`, seq, table)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = db.ExecContext(ctx, `INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)`, table, seq)
	}
	return err
}

// writeMigratedAlerts reseals legacy alerts under the owner's profile key.
func writeMigratedAlerts(ctx context.Context, db *sql.DB, kr *secrets.Keyring, pid string, la *legacyAlerts) error {
	if la == nil {
		return nil
	}
	c := alertCodec{kr: kr, pid: pid}
	maxWatch, maxItem := la.watchSeq, la.itemSeq
	for _, w := range la.watches {
		maxWatch = max(maxWatch, w.ID)
		ct, err := c.seal(kindWatch, w.ID, w.Def)
		if err != nil {
			return err
		}
		st, err := c.seal(kindWatchState, w.ID, w.State)
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO watches (id, user_id, ciphertext, state, paused, revision, status, failures, next_run_at, last_run_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			w.ID, OwnerID, ct, st, w.Paused, w.Revision, w.Status, w.Failures, w.NextRunAt, w.LastRunAt, w.CreatedAt, w.UpdatedAt); err != nil {
			return fmt.Errorf("migrate watch %d: %w", w.ID, err)
		}
	}
	for _, it := range la.items {
		maxItem = max(maxItem, it.ID)
		ct, err := c.seal(kindWatchItem, it.ID, it.Payload)
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO watch_items (id, watch_id, user_id, ciphertext, found_at, read_at) VALUES (?, ?, ?, ?, ?, ?)`,
			it.ID, it.WatchID, OwnerID, ct, it.FoundAt, it.ReadAt); err != nil {
			return fmt.Errorf("migrate watch item %d: %w", it.ID, err)
		}
	}
	if err := setSequence(ctx, db, "watches", maxWatch); err != nil {
		return fmt.Errorf("update watch sequence: %w", err)
	}
	if err := setSequence(ctx, db, "watch_items", maxItem); err != nil {
		return fmt.Errorf("update watch item sequence: %w", err)
	}
	return nil
}

// validateMigratedAlerts reads every migrated record back through the
// key-mode codec and compares it with the legacy snapshot.
func validateMigratedAlerts(ctx context.Context, st *Store, la *legacyAlerts) error {
	if la == nil {
		return nil
	}
	got, err := st.Watches(ctx, OwnerID)
	if err != nil {
		return fmt.Errorf("readback watches: %w", err)
	}
	if len(got) != len(la.watches) {
		return fmt.Errorf("watches count mismatch: got %d want %d", len(got), len(la.watches))
	}
	for i, w := range la.watches {
		if got[i].ID != w.ID || got[i].Query != w.Def.Query || got[i].Vertical != w.Def.Vertical || got[i].Paused != w.Paused {
			return fmt.Errorf("watch %d mismatch after migration", w.ID)
		}
	}
	items, err := st.AlertItems(ctx, OwnerID, 0, false, len(la.items)+1)
	if err != nil {
		return fmt.Errorf("readback watch items: %w", err)
	}
	if len(items.Items) != len(la.items) {
		return fmt.Errorf("watch items count mismatch: got %d want %d", len(items.Items), len(la.items))
	}
	byID := make(map[int64]WatchItemPayload, len(la.items))
	for _, it := range la.items {
		byID[it.ID] = it.Payload
	}
	for _, it := range items.Items {
		if want, ok := byID[it.ID]; !ok || want.URL != it.URL || want.Title != it.Title {
			return fmt.Errorf("watch item %s mismatch after migration", strconv.FormatInt(it.ID, 10))
		}
	}
	return nil
}
