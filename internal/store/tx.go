package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
)

// immediateTx runs a write transaction using SQLite's BEGIN IMMEDIATE so
// concurrent writers (in-process goroutines or CLI processes) serialize cleanly
// via busy_timeout instead of hitting immediate SQLITE_BUSY on write upgrade.
type immediateTx struct {
	conn   *sql.Conn
	closed bool
}

func (s *Store) beginImmediate(ctx context.Context) (*immediateTx, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		conn.Close()
		return nil, err
	}
	return &immediateTx{conn: conn}, nil
}

func (t *immediateTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.conn.ExecContext(ctx, query, args...)
}

func (t *immediateTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.conn.QueryContext(ctx, query, args...)
}

func (t *immediateTx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return t.conn.QueryRowContext(ctx, query, args...)
}

func (t *immediateTx) Commit(ctx context.Context) error {
	if t.closed {
		return nil
	}
	t.closed = true
	// Avoid aborting COMMIT mid-flight on caller context cancellation; if COMMIT
	// still fails (e.g. SQLITE_FULL/IOERR), explicitly roll back so we never
	// return a pooled connection holding an open write transaction.
	_, err := t.conn.ExecContext(context.WithoutCancel(ctx), `COMMIT`)
	if err != nil {
		if _, rbErr := t.conn.ExecContext(context.Background(), `ROLLBACK`); rbErr != nil {
			// Ask database/sql to discard the connection rather than pooling a broken state.
			_ = t.conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		_ = t.conn.Close()
		return err
	}
	return t.conn.Close()
}

func (t *immediateTx) Rollback() {
	if t.closed {
		return
	}
	t.closed = true
	if _, err := t.conn.ExecContext(context.Background(), `ROLLBACK`); err != nil {
		_ = t.conn.Raw(func(any) error { return driver.ErrBadConn })
	}
	_ = t.conn.Close()
}

// queryProfileID resolves the non-secret profile_id bound to userID.
func queryProfileID(ctx context.Context, db policyReader, userID int64) (string, error) {
	var pid string
	err := db.QueryRowContext(ctx, `SELECT profile_id FROM profiles WHERE user_id = ?`, userID).Scan(&pid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return pid, err
}

func isSealedSettingKey(key string) bool {
	return key == "ai" || key == "imgproxy" || key == translateSettingKey
}

func isDuplicateErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE")
}
