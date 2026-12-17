package store

import (
	"context"
	"database/sql"
	"errors"

	"greencloud-monitor/internal/model"
)

type scanner interface{ Scan(...any) error }

// Executor lets the collector persist its state alongside product changes in one transaction.
type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func list[T any](ctx context.Context, db queryer, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

const sourceSelect = `SELECT id,url,host,title,parser_key,enabled,interval_s,paused_reason,last_attempt_at,
    last_validated_at,last_body_at,next_due_at,last_http,last_error,consecutive_failures,last_valid_count,
    candidate_shrink_hash,etag,last_modified,last_alert_code,last_alert_at,recovery_streak FROM sources`

func scanSource(row scanner) (model.Source, error) {
	var v model.Source
	err := row.Scan(&v.ID, &v.URL, &v.Host, &v.Title, &v.ParserKey, &v.Enabled, &v.IntervalS, &v.PausedReason, &v.LastAttemptAt,
		&v.LastValidatedAt, &v.LastBodyAt, &v.NextDueAt, &v.LastHTTP, &v.LastError, &v.ConsecutiveFailures, &v.LastValidCount,
		&v.CandidateShrinkHash, &v.ETag, &v.LastModified, &v.LastAlertCode, &v.LastAlertAt, &v.RecoveryStreak)
	return v, err
}

func (s *Store) ListSources(ctx context.Context) ([]model.Source, error) {
	return list(ctx, s.db, scanSource, sourceSelect+` ORDER BY id`)
}

func (s *Store) GetSource(ctx context.Context, id int64) (model.Source, error) {
	return scanSource(s.db.QueryRowContext(ctx, sourceSelect+` WHERE id=?`, id))
}

func (s *Store) UpdateSourceConfig(ctx context.Context, id int64, enabled bool, intervalS int) error {
	return changed(s.db.ExecContext(ctx, `UPDATE sources SET enabled=?,interval_s=? WHERE id=?`, enabled, intervalS, id))
}

// ResumeSource clears manual pauses but preserves the host deadline, including Retry-After.
func (s *Store) ResumeSource(ctx context.Context, id, nowMs int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, `UPDATE sources SET paused_reason='',consecutive_failures=0,next_due_at=? WHERE id=?`, nowMs, id)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE host_limits SET paused_reason='',rate_limit_count=0
            WHERE host=(SELECT host FROM sources WHERE id=?) AND paused_reason<>''`, id)
		return err
	})
}

func (s *Store) UpdateSourceFetchState(ctx context.Context, v model.Source) error {
	return UpdateSourceFetchState(ctx, s.db, v)
}

// UpdateSourceFetchState leaves user-controlled configuration untouched.
func UpdateSourceFetchState(ctx context.Context, db Executor, v model.Source) error {
	return changed(db.ExecContext(ctx, `UPDATE sources SET title=?,paused_reason=?,last_attempt_at=?,last_validated_at=?,
        last_body_at=?,next_due_at=?,last_http=?,last_error=?,consecutive_failures=?,last_valid_count=?,
        candidate_shrink_hash=?,etag=?,last_modified=?,last_alert_code=?,last_alert_at=?,recovery_streak=? WHERE id=?`,
		v.Title, v.PausedReason, v.LastAttemptAt, v.LastValidatedAt, v.LastBodyAt, v.NextDueAt, v.LastHTTP, v.LastError,
		v.ConsecutiveFailures, v.LastValidCount, v.CandidateShrinkHash, v.ETag, v.LastModified, v.LastAlertCode, v.LastAlertAt, v.RecoveryStreak, v.ID))
}

// GetHostLimit returns an unrestricted baseline for a host with no previous requests.
func (s *Store) GetHostLimit(ctx context.Context, host string) (model.HostLimit, error) {
	v := model.HostLimit{Host: host}
	err := s.db.QueryRowContext(ctx, `SELECT not_before,rate_limit_count,paused_reason FROM host_limits WHERE host=?`, host).Scan(&v.NotBefore, &v.RateLimitCount, &v.PausedReason)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	return v, err
}

func (s *Store) UpsertHostLimit(ctx context.Context, v model.HostLimit) error {
	return UpsertHostLimit(ctx, s.db, v)
}

func UpsertHostLimit(ctx context.Context, db Executor, v model.HostLimit) error {
	_, err := db.ExecContext(ctx, `INSERT INTO host_limits(host,not_before,rate_limit_count,paused_reason) VALUES(?,?,?,?)
        ON CONFLICT(host) DO UPDATE SET not_before=excluded.not_before,rate_limit_count=excluded.rate_limit_count,
        paused_reason=excluded.paused_reason`, v.Host, v.NotBefore, v.RateLimitCount, v.PausedReason)
	return err
}

func (s *Store) InsertFetchRun(ctx context.Context, r model.FetchRun) error {
	if r.Outcome == "" {
		r.Outcome = "running"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO fetch_runs(id,source_id,trigger,started_at,finished_at,http_status,outcome,parsed_count,error_text)
        VALUES(?,?,?,?,?,?,?,?,?)`, r.ID, r.SourceID, r.Trigger, r.StartedAt, r.FinishedAt, r.HTTPStatus, r.Outcome, r.ParsedCount, r.ErrorText)
	return err
}

func (s *Store) FinishFetchRun(ctx context.Context, r model.FetchRun) error {
	return FinishFetchRun(ctx, s.db, r)
}

func FinishFetchRun(ctx context.Context, db Executor, r model.FetchRun) error {
	return changed(db.ExecContext(ctx, `UPDATE fetch_runs SET finished_at=?,http_status=?,outcome=?,parsed_count=?,error_text=? WHERE id=?`,
		r.FinishedAt, r.HTTPStatus, r.Outcome, r.ParsedCount, r.ErrorText, r.ID))
}

func (s *Store) GetFetchRun(ctx context.Context, sourceID int64, runID string) (model.FetchRun, error) {
	var r model.FetchRun
	err := s.db.QueryRowContext(ctx, `SELECT id,source_id,trigger,started_at,finished_at,http_status,outcome,parsed_count,error_text
 FROM fetch_runs WHERE source_id=? AND id=?`, sourceID, runID).Scan(&r.ID, &r.SourceID, &r.Trigger, &r.StartedAt, &r.FinishedAt, &r.HTTPStatus, &r.Outcome, &r.ParsedCount, &r.ErrorText)
	return r, err
}
