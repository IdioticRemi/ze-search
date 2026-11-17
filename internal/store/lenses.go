package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/IdioticRemi/ze-search/internal/api"
	"modernc.org/sqlite"
)

var ErrDuplicateLens = errors.New("duplicate lens name")

func (s *Store) Lenses(ctx context.Context, userID int64) ([]api.Lens, error) {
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
	res, err := s.db.ExecContext(ctx, `DELETE FROM lenses WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
