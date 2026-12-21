package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/IdioticRemi/ze-search/internal/secrets"
)

// legacySaved is the owner's saved library read from a ZE_AUTH=none store
// during cutover. data columns hold plain JSON there.
type legacySaved struct {
	items       []legacySavedRow
	collections []legacySavedRow
	memberships [][2]int64
	itemSeq     int64
	collSeq     int64
}

type legacySavedRow struct {
	id, position, createdAt, updatedAt int64
	data                               string
}

func readLegacySaved(ctx context.Context, db *sql.Conn, hasTable func(string) bool) (legacySaved, error) {
	var out legacySaved
	if !hasTable("saved_items") {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT id, data, created_at, updated_at FROM saved_items WHERE user_id = ? ORDER BY id`, OwnerID)
	if err != nil {
		return out, fmt.Errorf("read legacy saved_items: %w", err)
	}
	for rows.Next() {
		var r legacySavedRow
		if err := rows.Scan(&r.id, &r.data, &r.createdAt, &r.updatedAt); err != nil {
			rows.Close()
			return out, err
		}
		var p savedItemPayload
		if err := json.Unmarshal([]byte(r.data), &p); err != nil {
			rows.Close()
			return out, fmt.Errorf("parse legacy saved item %d: %w", r.id, err)
		}
		out.items = append(out.items, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()

	rows, err = db.QueryContext(ctx, `SELECT id, data, position, created_at FROM saved_collections WHERE user_id = ? ORDER BY id`, OwnerID)
	if err != nil {
		return out, fmt.Errorf("read legacy saved_collections: %w", err)
	}
	for rows.Next() {
		var r legacySavedRow
		if err := rows.Scan(&r.id, &r.data, &r.position, &r.createdAt); err != nil {
			rows.Close()
			return out, err
		}
		var p savedCollectionPayload
		if err := json.Unmarshal([]byte(r.data), &p); err != nil {
			rows.Close()
			return out, fmt.Errorf("parse legacy saved collection %d: %w", r.id, err)
		}
		out.collections = append(out.collections, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()

	rows, err = db.QueryContext(ctx, `
		SELECT m.item_id, m.collection_id FROM saved_memberships m
		JOIN saved_items i ON i.id = m.item_id
		WHERE i.user_id = ? ORDER BY m.item_id, m.collection_id`, OwnerID)
	if err != nil {
		return out, fmt.Errorf("read legacy saved_memberships: %w", err)
	}
	for rows.Next() {
		var m [2]int64
		if err := rows.Scan(&m[0], &m[1]); err != nil {
			rows.Close()
			return out, err
		}
		out.memberships = append(out.memberships, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	_ = db.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'saved_items'`).Scan(&out.itemSeq)
	_ = db.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'saved_collections'`).Scan(&out.collSeq)
	return out, nil
}

func setSequenceAtLeast(ctx context.Context, db *sql.DB, table string, seq int64) error {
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

// migrateLegacySaved seals the owner's library into the staging key-mode
// database, keeping row ids (and so memberships) and never reusing deleted ids.
func migrateLegacySaved(ctx context.Context, db *sql.DB, keyring *secrets.Keyring, pid string, snap legacySaved) error {
	maxColl := snap.collSeq
	for _, c := range snap.collections {
		ct, err := keyring.ProfileSeal(pid, "saved_collection", strconv.FormatInt(c.id, 10), []byte(c.data))
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO saved_collections (id, user_id, data, position, created_at) VALUES (?, ?, ?, ?, ?)`,
			c.id, OwnerID, ct, c.position, c.createdAt); err != nil {
			return fmt.Errorf("migrate saved collection %d: %w", c.id, err)
		}
		maxColl = max(maxColl, c.id)
	}
	maxItem := snap.itemSeq
	for _, it := range snap.items {
		ct, err := keyring.ProfileSeal(pid, "saved_item", strconv.FormatInt(it.id, 10), []byte(it.data))
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO saved_items (id, user_id, data, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			it.id, OwnerID, ct, it.createdAt, it.updatedAt); err != nil {
			return fmt.Errorf("migrate saved item %d: %w", it.id, err)
		}
		maxItem = max(maxItem, it.id)
	}
	for _, m := range snap.memberships {
		if _, err := db.ExecContext(ctx, `INSERT INTO saved_memberships (item_id, collection_id) VALUES (?, ?)`, m[0], m[1]); err != nil {
			return fmt.Errorf("migrate saved membership: %w", err)
		}
	}
	if err := setSequenceAtLeast(ctx, db, "saved_items", maxItem); err != nil {
		return fmt.Errorf("update saved item sequence: %w", err)
	}
	if err := setSequenceAtLeast(ctx, db, "saved_collections", maxColl); err != nil {
		return fmt.Errorf("update saved collection sequence: %w", err)
	}
	return nil
}

// validateLegacySaved reads the sealed library back and compares it with the
// legacy rows before cutover commits.
func validateLegacySaved(ctx context.Context, st *Store, snap legacySaved) error {
	lib, err := st.SavedLibrary(ctx, OwnerID)
	if err != nil {
		return fmt.Errorf("readback saved library: %w", err)
	}
	if len(lib.Items) != len(snap.items) || len(lib.Collections) != len(snap.collections) {
		return fmt.Errorf("saved library count mismatch: got %d/%d want %d/%d",
			len(lib.Items), len(lib.Collections), len(snap.items), len(snap.collections))
	}
	pid, err := queryProfileID(ctx, st.db, OwnerID)
	if err != nil {
		return err
	}
	rows, err := st.readSavedItems(ctx, st.db, pid, OwnerID)
	if err != nil {
		return err
	}
	got := make(map[int64]savedItemRow, len(rows))
	for _, r := range rows {
		got[r.id] = r
	}
	for _, want := range snap.items {
		r, ok := got[want.id]
		b, _ := json.Marshal(r.payload)
		var wantPayload savedItemPayload
		_ = json.Unmarshal([]byte(want.data), &wantPayload)
		wb, _ := json.Marshal(wantPayload)
		if !ok || r.createdAt != want.createdAt || r.updatedAt != want.updatedAt || string(b) != string(wb) {
			return fmt.Errorf("saved item %d mismatch after encryption", want.id)
		}
	}
	collByID := map[int64]string{}
	for _, c := range lib.Collections {
		collByID[c.ID] = c.Name
	}
	for _, want := range snap.collections {
		var p savedCollectionPayload
		_ = json.Unmarshal([]byte(want.data), &p)
		if name, ok := collByID[want.id]; !ok || name != p.Name {
			return fmt.Errorf("saved collection %d mismatch after encryption", want.id)
		}
	}
	members := 0
	for _, it := range lib.Items {
		members += len(it.CollectionIDs)
	}
	if members != len(snap.memberships) {
		return fmt.Errorf("saved memberships mismatch: got %d want %d", members, len(snap.memberships))
	}
	return nil
}
