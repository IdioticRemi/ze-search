package store

import (
	"context"
	"fmt"
)

// ProviderUsageDelta holds aggregate daily counters for one provider instance
// on a single UTC day (YYYY-MM-DD). Never stores queries, URLs, or results.
type ProviderUsageDelta struct {
	InstanceID   int64
	Day          string
	Requests     int64
	Errors       int64
	RateLimited  int64
	AuthErrors   int64
	FallbackUsed int64
	LatencySumMs int64
	LatencyCount int64
}

// FlushProviderUsage adds buffered daily usage deltas into SQLite in a single
// write transaction. Deltas for instances that no longer exist are ignored so
// late in-flight searches cannot create orphan rows after deletion.
func (s *Store) FlushProviderUsage(ctx context.Context, deltas []ProviderUsageDelta) error {
	if len(deltas) == 0 {
		return nil
	}
	table := "provider_instances"
	if s.keyring != nil {
		table = "enc_provider_instances"
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := `
		INSERT INTO provider_usage_daily (
			instance_id, day, requests, errors, rate_limited, auth_errors, fallback_used, latency_sum_ms, latency_count
		)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE EXISTS (SELECT 1 FROM ` + table + ` WHERE id = ?)
		ON CONFLICT(instance_id, day) DO UPDATE SET
			requests       = requests       + excluded.requests,
			errors         = errors         + excluded.errors,
			rate_limited   = rate_limited   + excluded.rate_limited,
			auth_errors    = auth_errors    + excluded.auth_errors,
			fallback_used  = fallback_used  + excluded.fallback_used,
			latency_sum_ms = latency_sum_ms + excluded.latency_sum_ms,
			latency_count  = latency_count  + excluded.latency_count
	`
	for _, d := range deltas {
		if _, err := tx.ExecContext(ctx, query,
			d.InstanceID, d.Day, d.Requests, d.Errors, d.RateLimited, d.AuthErrors, d.FallbackUsed, d.LatencySumMs, d.LatencyCount,
			d.InstanceID,
		); err != nil {
			return fmt.Errorf("upsert provider usage: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// ProviderUsageSince returns daily usage rows with day >= sinceDay (YYYY-MM-DD UTC).
func (s *Store) ProviderUsageSince(ctx context.Context, sinceDay string) ([]ProviderUsageDelta, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT instance_id, day, requests, errors, rate_limited, auth_errors, fallback_used, latency_sum_ms, latency_count
		FROM provider_usage_daily
		WHERE day >= ?
	`, sinceDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderUsageDelta
	for rows.Next() {
		var d ProviderUsageDelta
		if err := rows.Scan(
			&d.InstanceID, &d.Day, &d.Requests, &d.Errors, &d.RateLimited, &d.AuthErrors, &d.FallbackUsed, &d.LatencySumMs, &d.LatencyCount,
		); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteProviderUsage removes all usage rows for one provider instance.
func (s *Store) DeleteProviderUsage(ctx context.Context, instanceID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM provider_usage_daily WHERE instance_id = ?`, instanceID)
	return err
}

// PruneProviderUsage deletes daily usage rows strictly older than cutoffDay (YYYY-MM-DD UTC).
func (s *Store) PruneProviderUsage(ctx context.Context, cutoffDay string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM provider_usage_daily WHERE day < ?`, cutoffDay)
	return err
}
