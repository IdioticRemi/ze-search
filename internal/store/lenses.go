package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"modernc.org/sqlite"
)

var ErrDuplicateLens = errors.New("duplicate lens name")

func readEncryptedLenses(ctx context.Context, db policyReader, kr *secrets.Keyring, userID int64) ([]api.Lens, error) {
	pid, err := queryProfileID(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, ciphertext FROM enc_lenses WHERE user_id = ? ORDER BY position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Lens{}
	for rows.Next() {
		var id int64
		var ct string
		if err := rows.Scan(&id, &ct); err != nil {
			return nil, err
		}
		pt, err := kr.ProfileOpen(pid, "lens", strconv.FormatInt(id, 10), ct)
		if err != nil {
			return nil, fmt.Errorf("decrypt lens %d: %w", id, err)
		}
		var payload encLensPayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			return nil, fmt.Errorf("decode lens %d: %w", id, err)
		}
		out = append(out, api.Lens{ID: id, Name: payload.Name, Domains: payload.Domains})
	}
	return out, rows.Err()
}

func (s *Store) Lenses(ctx context.Context, userID int64) ([]api.Lens, error) {
	if s.keyring != nil {
		return readEncryptedLenses(ctx, s.db, s.keyring, userID)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, domains FROM lenses WHERE user_id = ? ORDER BY position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Lens{}
	for rows.Next() {
		var lens api.Lens
		var domains string
		if err := rows.Scan(&lens.ID, &lens.Name, &domains); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(domains), &lens.Domains); err != nil {
			return nil, err
		}
		out = append(out, lens)
	}
	return out, rows.Err()
}

func (s *Store) Lens(ctx context.Context, userID, id int64) (api.Lens, error) {
	if s.keyring != nil {
		pid, err := queryProfileID(ctx, s.db, userID)
		if err != nil {
			return api.Lens{}, err
		}
		var ct string
		err = s.db.QueryRowContext(ctx, `SELECT ciphertext FROM enc_lenses WHERE user_id = ? AND id = ?`, userID, id).Scan(&ct)
		if errors.Is(err, sql.ErrNoRows) {
			return api.Lens{}, ErrNotFound
		}
		if err != nil {
			return api.Lens{}, err
		}
		pt, err := s.keyring.ProfileOpen(pid, "lens", strconv.FormatInt(id, 10), ct)
		if err != nil {
			return api.Lens{}, fmt.Errorf("decrypt lens %d: %w", id, err)
		}
		var payload encLensPayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			return api.Lens{}, fmt.Errorf("decode lens %d: %w", id, err)
		}
		return api.Lens{ID: id, Name: payload.Name, Domains: payload.Domains}, nil
	}
	var lens api.Lens
	var domains string
	err := s.db.QueryRowContext(ctx, `SELECT id, name, domains FROM lenses WHERE user_id = ? AND id = ?`, userID, id).Scan(&lens.ID, &lens.Name, &domains)
	if errors.Is(err, sql.ErrNoRows) {
		return lens, ErrNotFound
	}
	if err != nil {
		return lens, err
	}
	err = json.Unmarshal([]byte(domains), &lens.Domains)
	return lens, err
}

func lensWriteError(err error) error {
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == 2067 {
		return ErrDuplicateLens
	}
	return err
}

func (s *Store) CreateLens(ctx context.Context, userID int64, in api.LensInput) (api.Lens, error) {
	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return api.Lens{}, err
		}
		defer tx.Rollback()
		pid, err := queryProfileID(ctx, tx, userID)
		if err != nil {
			return api.Lens{}, err
		}
		existing, err := readEncryptedLenses(ctx, tx, s.keyring, userID)
		if err != nil {
			return api.Lens{}, err
		}
		for _, l := range existing {
			if l.Name == in.Name {
				return api.Lens{}, ErrDuplicateLens
			}
		}
		payload, err := json.Marshal(encLensPayload{Name: in.Name, Domains: in.Domains})
		if err != nil {
			return api.Lens{}, err
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO enc_lenses (user_id, position, ciphertext, created_at) VALUES (?, (SELECT COALESCE(MAX(position), -1) + 1 FROM enc_lenses WHERE user_id = ?), '', ?)`,
			userID, userID, s.now().UTC().Unix())
		if err != nil {
			return api.Lens{}, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return api.Lens{}, err
		}
		ct, err := s.keyring.ProfileSeal(pid, "lens", strconv.FormatInt(id, 10), payload)
		if err != nil {
			return api.Lens{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE enc_lenses SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, id); err != nil {
			return api.Lens{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return api.Lens{}, err
		}
		return api.Lens{ID: id, Name: in.Name, Domains: in.Domains}, nil
	}
	domains, err := json.Marshal(in.Domains)
	if err != nil {
		return api.Lens{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO lenses (user_id, name, domains, position) VALUES (?, ?, ?, (SELECT COALESCE(MAX(position), -1) + 1 FROM lenses WHERE user_id = ?))`, userID, in.Name, string(domains), userID)
	if err != nil {
		return api.Lens{}, lensWriteError(err)
	}
	id, err := res.LastInsertId()
	return api.Lens{ID: id, Name: in.Name, Domains: in.Domains}, err
}

func (s *Store) UpdateLens(ctx context.Context, userID, id int64, in api.LensInput) (api.Lens, error) {
	if s.keyring != nil {
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return api.Lens{}, err
		}
		defer tx.Rollback()
		pid, err := queryProfileID(ctx, tx, userID)
		if err != nil {
			return api.Lens{}, err
		}
		existing, err := readEncryptedLenses(ctx, tx, s.keyring, userID)
		if err != nil {
			return api.Lens{}, err
		}
		found := false
		for _, l := range existing {
			if l.ID == id {
				found = true
			} else if l.Name == in.Name {
				return api.Lens{}, ErrDuplicateLens
			}
		}
		if !found {
			return api.Lens{}, ErrNotFound
		}
		payload, err := json.Marshal(encLensPayload{Name: in.Name, Domains: in.Domains})
		if err != nil {
			return api.Lens{}, err
		}
		ct, err := s.keyring.ProfileSeal(pid, "lens", strconv.FormatInt(id, 10), payload)
		if err != nil {
			return api.Lens{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE enc_lenses SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, id); err != nil {
			return api.Lens{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return api.Lens{}, err
		}
		return api.Lens{ID: id, Name: in.Name, Domains: in.Domains}, nil
	}
	domains, err := json.Marshal(in.Domains)
	if err != nil {
		return api.Lens{}, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE lenses SET name = ?, domains = ? WHERE user_id = ? AND id = ?`, in.Name, string(domains), userID, id)
	if err != nil {
		return api.Lens{}, lensWriteError(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return api.Lens{}, ErrNotFound
	}
	return api.Lens{ID: id, Name: in.Name, Domains: in.Domains}, nil
}

func (s *Store) DeleteLens(ctx context.Context, userID, id int64) error {
	table := "lenses"
	if s.keyring != nil {
		table = "enc_lenses"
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
