package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// Library limits keep the read-all-and-decrypt approach cheap in key mode.
const (
	MaxSavedItems       = 5000
	MaxSavedCollections = 100
)

var (
	ErrDuplicateCollection = errors.New("duplicate collection name")
	ErrUnknownCollection   = errors.New("unknown collection")
	ErrSavedLimit          = errors.New("saved library is full")
)

// savedItemPayload is what saved_items.data holds (JSON, sealed in key mode).
// Key is the item's stable identity, used to make saves idempotent.
type savedItemPayload struct {
	Key       string          `json:"key"`
	Kind      api.SavedKind   `json:"kind"`
	URL       string          `json:"url"`
	Host      string          `json:"host"`
	Title     string          `json:"title,omitempty"`
	Snippet   string          `json:"snippet,omitempty"`
	Publisher string          `json:"publisher,omitempty"`
	Published *time.Time      `json:"published,omitempty"`
	Image     *api.SavedImage `json:"image,omitempty"`
	Place     *api.SavedPlace `json:"place,omitempty"`
	Video     *api.SavedVideo `json:"video,omitempty"`
	Limited   bool            `json:"limited,omitempty"`
	Notes     string          `json:"notes,omitempty"`
	Tags      []string        `json:"tags,omitempty"`
}

type savedCollectionPayload struct {
	Name string `json:"name"`
}

type savedItemRow struct {
	id        int64
	createdAt int64
	updatedAt int64
	payload   savedItemPayload
}

func (r savedItemRow) item(collections []int64) api.SavedItem {
	p := r.payload
	tags := p.Tags
	if tags == nil {
		tags = []string{}
	}
	if collections == nil {
		collections = []int64{}
	}
	return api.SavedItem{
		ID: r.id, Kind: p.Kind, URL: p.URL, Host: p.Host, Title: p.Title, Snippet: p.Snippet,
		Publisher: p.Publisher, Published: p.Published, Image: p.Image, Place: p.Place, Video: p.Video,
		Limited: p.Limited, Notes: p.Notes, Tags: tags, CollectionIDs: collections,
		CreatedAt: time.Unix(r.createdAt, 0).UTC(), UpdatedAt: time.Unix(r.updatedAt, 0).UTC(),
	}
}

// savedPayloadFrom builds the stored form of a validated item. key is its
// stable identity (normalised by the server).
func savedPayloadFrom(key string, it api.SavedItem) savedItemPayload {
	return savedItemPayload{
		Key: key, Kind: it.Kind, URL: it.URL, Host: it.Host, Title: it.Title, Snippet: it.Snippet,
		Publisher: it.Publisher, Published: it.Published, Image: it.Image, Place: it.Place, Video: it.Video,
		Limited: it.Limited, Notes: it.Notes, Tags: it.Tags,
	}
}

// sealSaved encodes v for a saved_* data column: JSON in none mode, sealed
// under the profile key (bound to the row kind and id) in key mode.
func (s *Store) sealSaved(profileID, kind string, id int64, v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if s.keyring == nil {
		return string(b), nil
	}
	return s.keyring.ProfileSeal(profileID, kind, strconv.FormatInt(id, 10), b)
}

func (s *Store) openSaved(profileID, kind string, id int64, data string, dst any) error {
	b := []byte(data)
	if s.keyring != nil {
		pt, err := s.keyring.ProfileOpen(profileID, kind, strconv.FormatInt(id, 10), data)
		if err != nil {
			return fmt.Errorf("decrypt %s %d: %w", kind, id, err)
		}
		b = pt
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("decode %s %d: %w", kind, id, err)
	}
	return nil
}

func (s *Store) savedProfileID(ctx context.Context, db policyReader, userID int64) (string, error) {
	if s.keyring == nil {
		return "", nil
	}
	return queryProfileID(ctx, db, userID)
}

func (s *Store) readSavedItems(ctx context.Context, db policyReader, pid string, userID int64) ([]savedItemRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, data, created_at, updated_at FROM saved_items WHERE user_id = ? ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []savedItemRow{}
	for rows.Next() {
		var r savedItemRow
		var data string
		if err := rows.Scan(&r.id, &data, &r.createdAt, &r.updatedAt); err != nil {
			return nil, err
		}
		if err := s.openSaved(pid, "saved_item", r.id, data, &r.payload); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) readSavedCollections(ctx context.Context, db policyReader, pid string, userID int64) ([]api.SavedCollection, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, data, created_at FROM saved_collections WHERE user_id = ? ORDER BY position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.SavedCollection{}
	for rows.Next() {
		var c api.SavedCollection
		var data string
		var created int64
		if err := rows.Scan(&c.ID, &data, &created); err != nil {
			return nil, err
		}
		var p savedCollectionPayload
		if err := s.openSaved(pid, "saved_collection", c.ID, data, &p); err != nil {
			return nil, err
		}
		c.Name = p.Name
		c.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// readMemberships maps item id → collection ids for one profile.
func readMemberships(ctx context.Context, db policyReader, userID int64) (map[int64][]int64, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT m.item_id, m.collection_id FROM saved_memberships m
		JOIN saved_items i ON i.id = m.item_id
		WHERE i.user_id = ? ORDER BY m.collection_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var item, coll int64
		if err := rows.Scan(&item, &coll); err != nil {
			return nil, err
		}
		out[item] = append(out[item], coll)
	}
	return out, rows.Err()
}

// SavedLibrary returns every saved item (newest first) and collection.
func (s *Store) SavedLibrary(ctx context.Context, userID int64) (api.SavedLibrary, error) {
	pid, err := s.savedProfileID(ctx, s.db, userID)
	if err != nil {
		return api.SavedLibrary{}, err
	}
	rows, err := s.readSavedItems(ctx, s.db, pid, userID)
	if err != nil {
		return api.SavedLibrary{}, err
	}
	members, err := readMemberships(ctx, s.db, userID)
	if err != nil {
		return api.SavedLibrary{}, err
	}
	colls, err := s.readSavedCollections(ctx, s.db, pid, userID)
	if err != nil {
		return api.SavedLibrary{}, err
	}
	lib := api.SavedLibrary{Items: make([]api.SavedItem, 0, len(rows)), Collections: colls}
	for _, r := range rows {
		lib.Items = append(lib.Items, r.item(members[r.id]))
	}
	return lib, nil
}

// LookupSaved returns the saved state of each identity key that is saved.
func (s *Store) LookupSaved(ctx context.Context, userID int64, keys []string) (map[string]api.SavedRef, error) {
	pid, err := s.savedProfileID(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	rows, err := s.readSavedItems(ctx, s.db, pid, userID)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(keys))
	for _, k := range keys {
		want[k] = true
	}
	out := map[string]api.SavedRef{}
	var members map[int64][]int64
	for _, r := range rows {
		if !want[r.payload.Key] {
			continue
		}
		if members == nil {
			if members, err = readMemberships(ctx, s.db, userID); err != nil {
				return nil, err
			}
		}
		colls := members[r.id]
		if colls == nil {
			colls = []int64{}
		}
		out[r.payload.Key] = api.SavedRef{
			ID: r.id, CollectionIDs: colls,
			Annotated: r.payload.Notes != "" || len(r.payload.Tags) > 0,
		}
	}
	return out, nil
}

func checkCollections(ctx context.Context, tx *immediateTx, userID int64, ids []int64) error {
	for _, id := range ids {
		var owner int64
		err := tx.QueryRowContext(ctx, `SELECT user_id FROM saved_collections WHERE id = ?`, id).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != userID) {
			return ErrUnknownCollection
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func addMemberships(ctx context.Context, tx *immediateTx, itemID int64, ids []int64) error {
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO saved_memberships (item_id, collection_id) VALUES (?, ?)`, itemID, id); err != nil {
			return err
		}
	}
	return nil
}

func itemMemberships(ctx context.Context, tx *immediateTx, itemID int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT collection_id FROM saved_memberships WHERE item_id = ? ORDER BY collection_id`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SaveItem stores a validated item under its identity key. Saving a key that
// is already in the library returns the existing item (created=false), only
// adding it to any new collections in it.CollectionIDs.
func (s *Store) SaveItem(ctx context.Context, userID int64, key string, it api.SavedItem) (api.SavedItem, bool, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return api.SavedItem{}, false, err
	}
	defer tx.Rollback()
	pid, err := s.savedProfileID(ctx, tx, userID)
	if err != nil {
		return api.SavedItem{}, false, err
	}
	if err := checkCollections(ctx, tx, userID, it.CollectionIDs); err != nil {
		return api.SavedItem{}, false, err
	}
	rows, err := s.readSavedItems(ctx, tx, pid, userID)
	if err != nil {
		return api.SavedItem{}, false, err
	}
	for _, r := range rows {
		if r.payload.Key != key {
			continue
		}
		if err := addMemberships(ctx, tx, r.id, it.CollectionIDs); err != nil {
			return api.SavedItem{}, false, err
		}
		colls, err := itemMemberships(ctx, tx, r.id)
		if err != nil {
			return api.SavedItem{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return api.SavedItem{}, false, err
		}
		return r.item(colls), false, nil
	}
	if len(rows) >= MaxSavedItems {
		return api.SavedItem{}, false, ErrSavedLimit
	}
	now := s.now().UTC().Unix()
	res, err := tx.ExecContext(ctx, `INSERT INTO saved_items (user_id, data, created_at, updated_at) VALUES (?, '', ?, ?)`, userID, now, now)
	if err != nil {
		return api.SavedItem{}, false, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return api.SavedItem{}, false, err
	}
	row := savedItemRow{id: id, createdAt: now, updatedAt: now, payload: savedPayloadFrom(key, it)}
	data, err := s.sealSaved(pid, "saved_item", id, row.payload)
	if err != nil {
		return api.SavedItem{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE saved_items SET data = ? WHERE id = ?`, data, id); err != nil {
		return api.SavedItem{}, false, err
	}
	if err := addMemberships(ctx, tx, id, it.CollectionIDs); err != nil {
		return api.SavedItem{}, false, err
	}
	colls, err := itemMemberships(ctx, tx, id)
	if err != nil {
		return api.SavedItem{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return api.SavedItem{}, false, err
	}
	return row.item(colls), true, nil
}

func (s *Store) readSavedItem(ctx context.Context, tx *immediateTx, pid string, userID, id int64) (savedItemRow, error) {
	r := savedItemRow{id: id}
	var data string
	err := tx.QueryRowContext(ctx, `SELECT data, created_at, updated_at FROM saved_items WHERE user_id = ? AND id = ?`, userID, id).
		Scan(&data, &r.createdAt, &r.updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	return r, s.openSaved(pid, "saved_item", id, data, &r.payload)
}

// UpdateSavedItem applies the owner's edits. Fields left nil are unchanged.
func (s *Store) UpdateSavedItem(ctx context.Context, userID, id int64, upd api.SavedUpdate) (api.SavedItem, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return api.SavedItem{}, err
	}
	defer tx.Rollback()
	pid, err := s.savedProfileID(ctx, tx, userID)
	if err != nil {
		return api.SavedItem{}, err
	}
	r, err := s.readSavedItem(ctx, tx, pid, userID, id)
	if err != nil {
		return api.SavedItem{}, err
	}
	changed := false
	if upd.Title != nil {
		r.payload.Title, changed = *upd.Title, true
	}
	if upd.Notes != nil {
		r.payload.Notes, changed = *upd.Notes, true
	}
	if upd.Tags != nil {
		r.payload.Tags, changed = *upd.Tags, true
	}
	if changed {
		r.updatedAt = s.now().UTC().Unix()
		data, err := s.sealSaved(pid, "saved_item", id, r.payload)
		if err != nil {
			return api.SavedItem{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE saved_items SET data = ?, updated_at = ? WHERE id = ?`, data, r.updatedAt, id); err != nil {
			return api.SavedItem{}, err
		}
	}
	if upd.CollectionIDs != nil {
		if err := checkCollections(ctx, tx, userID, *upd.CollectionIDs); err != nil {
			return api.SavedItem{}, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM saved_memberships WHERE item_id = ?`, id); err != nil {
			return api.SavedItem{}, err
		}
		if err := addMemberships(ctx, tx, id, *upd.CollectionIDs); err != nil {
			return api.SavedItem{}, err
		}
	}
	if len(upd.AddCollectionIDs) > 0 {
		if err := checkCollections(ctx, tx, userID, upd.AddCollectionIDs); err != nil {
			return api.SavedItem{}, err
		}
		if err := addMemberships(ctx, tx, id, upd.AddCollectionIDs); err != nil {
			return api.SavedItem{}, err
		}
	}
	for _, cid := range upd.RemoveCollectionIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM saved_memberships WHERE item_id = ? AND collection_id = ?`, id, cid); err != nil {
			return api.SavedItem{}, err
		}
	}
	colls, err := itemMemberships(ctx, tx, id)
	if err != nil {
		return api.SavedItem{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return api.SavedItem{}, err
	}
	return r.item(colls), nil
}

func (s *Store) DeleteSavedItem(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM saved_items WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func sameCollectionName(a, b string) bool { return strings.EqualFold(a, b) }

// CreateSavedCollection adds a collection and, when fileItemID is set, files
// that item in it atomically (ErrNotFound if the item isn't the user's).
func (s *Store) CreateSavedCollection(ctx context.Context, userID int64, name string, fileItemID int64) (api.SavedCollection, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return api.SavedCollection{}, err
	}
	defer tx.Rollback()
	pid, err := s.savedProfileID(ctx, tx, userID)
	if err != nil {
		return api.SavedCollection{}, err
	}
	existing, err := s.readSavedCollections(ctx, tx, pid, userID)
	if err != nil {
		return api.SavedCollection{}, err
	}
	if len(existing) >= MaxSavedCollections {
		return api.SavedCollection{}, ErrSavedLimit
	}
	if slices.ContainsFunc(existing, func(c api.SavedCollection) bool { return sameCollectionName(c.Name, name) }) {
		return api.SavedCollection{}, ErrDuplicateCollection
	}
	now := s.now().UTC().Unix()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO saved_collections (user_id, data, position, created_at) VALUES (?, '', (SELECT COALESCE(MAX(position), -1) + 1 FROM saved_collections WHERE user_id = ?), ?)`,
		userID, userID, now)
	if err != nil {
		return api.SavedCollection{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return api.SavedCollection{}, err
	}
	data, err := s.sealSaved(pid, "saved_collection", id, savedCollectionPayload{Name: name})
	if err != nil {
		return api.SavedCollection{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE saved_collections SET data = ? WHERE id = ?`, data, id); err != nil {
		return api.SavedCollection{}, err
	}
	if fileItemID != 0 {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM saved_items WHERE id = ? AND user_id = ?`, fileItemID, userID).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return api.SavedCollection{}, ErrNotFound
			}
			return api.SavedCollection{}, err
		}
		if err := addMemberships(ctx, tx, fileItemID, []int64{id}); err != nil {
			return api.SavedCollection{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return api.SavedCollection{}, err
	}
	return api.SavedCollection{ID: id, Name: name, CreatedAt: time.Unix(now, 0).UTC()}, nil
}

func (s *Store) RenameSavedCollection(ctx context.Context, userID, id int64, name string) (api.SavedCollection, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return api.SavedCollection{}, err
	}
	defer tx.Rollback()
	pid, err := s.savedProfileID(ctx, tx, userID)
	if err != nil {
		return api.SavedCollection{}, err
	}
	existing, err := s.readSavedCollections(ctx, tx, pid, userID)
	if err != nil {
		return api.SavedCollection{}, err
	}
	var current *api.SavedCollection
	for i := range existing {
		if existing[i].ID == id {
			current = &existing[i]
		} else if sameCollectionName(existing[i].Name, name) {
			return api.SavedCollection{}, ErrDuplicateCollection
		}
	}
	if current == nil {
		return api.SavedCollection{}, ErrNotFound
	}
	data, err := s.sealSaved(pid, "saved_collection", id, savedCollectionPayload{Name: name})
	if err != nil {
		return api.SavedCollection{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE saved_collections SET data = ? WHERE user_id = ? AND id = ?`, data, userID, id); err != nil {
		return api.SavedCollection{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return api.SavedCollection{}, err
	}
	current.Name = name
	return *current, nil
}

// DeleteSavedCollection removes a collection; its items stay in the library.
func (s *Store) DeleteSavedCollection(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM saved_collections WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
