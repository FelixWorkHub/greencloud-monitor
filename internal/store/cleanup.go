package store

import (
	"context"
	"time"
)

// CleanupOldData commits each batch separately so foreground queries can use the connection.
func (s *Store) CleanupOldData(ctx context.Context, nowMs int64) error {
	const batch = 250
	day := (24 * time.Hour).Milliseconds()
	for _, job := range []struct {
		query  string
		cutoff int64
	}{
		{`DELETE FROM system_logs WHERE id IN (SELECT id FROM system_logs WHERE created_at < ? LIMIT ?)`, nowMs - 14*day},
		{`DELETE FROM system_logs WHERE id IN (SELECT id FROM system_logs ORDER BY id DESC LIMIT ?2 OFFSET ?1)`, 10000},
		{`DELETE FROM stock_events WHERE id IN (SELECT id FROM stock_events WHERE observed_at < ? LIMIT ?)`, nowMs - 90*day},
		{`DELETE FROM fetch_runs WHERE id IN (SELECT id FROM fetch_runs WHERE started_at < ? LIMIT ?)`, nowMs - 7*day},
		{`DELETE FROM notification_logs WHERE id IN (SELECT id FROM notification_logs WHERE created_at < ?
          AND status IN ('accepted','failed','delivery_uncertain','expired','canceled') LIMIT ?)`, nowMs - 30*day},
	} {
		for {
			res, err := s.db.ExecContext(ctx, job.query, job.cutoff, batch)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n < batch {
				break
			}
		}
	}
	return nil
}
