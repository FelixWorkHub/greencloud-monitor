package store

import (
	"context"

	"greencloud-monitor/internal/model"
)

type SystemLogFilter struct {
	Module, Level, Query string
	BeforeID             int64
	Limit                int
}

func (s *Store) InsertSystemLog(ctx context.Context, v model.SystemLog) error {
	if v.DetailJSON == "" {
		v.DetailJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO system_logs(created_at,level,module,message,detail_json) VALUES(?,?,?,?,?)`, v.CreatedAt, v.Level, v.Module, v.Message, v.DetailJSON)
	return err
}

const logColumns = `SELECT id,created_at,level,module,message,detail_json`
const logOrder = ` ORDER BY id DESC`

func scanSystemLog(row scanner) (model.SystemLog, error) {
	var v model.SystemLog
	err := row.Scan(&v.ID, &v.CreatedAt, &v.Level, &v.Module, &v.Message, &v.DetailJSON)
	return v, err
}

func logFrom(f SystemLogFilter) (string, []any) {
	q := ` FROM system_logs WHERE 1=1`
	var args []any
	if f.Module != "" {
		q += ` AND module=?`
		args = append(args, f.Module)
	}
	if f.Level != "" {
		q += ` AND level=?`
		args = append(args, f.Level)
	}
	if f.Query != "" {
		q += ` AND (instr(lower(message),lower(?))>0 OR instr(lower(detail_json),lower(?))>0)`
		args = append(args, f.Query, f.Query)
	}
	return q, args
}

func (s *Store) ListSystemLogsPage(ctx context.Context, f SystemLogFilter, req PageRequest) ([]model.SystemLog, *PageInfo, error) {
	from, args := logFrom(f)
	return listPage(ctx, s, req, scanSystemLog, logColumns, from, logOrder, args)
}

func (s *Store) ListSystemLogs(ctx context.Context, f SystemLogFilter) ([]model.SystemLog, bool, error) {
	if f.Limit == 0 {
		f.Limit = 100
	}
	limit := min(200, max(1, f.Limit))
	q, args := logFrom(f)
	if f.BeforeID > 0 {
		q += ` AND id<?`
		args = append(args, f.BeforeID)
	}
	entries, err := list(ctx, s.db, scanSystemLog, logColumns+q+logOrder+` LIMIT ?`, append(args, limit+1)...)
	if len(entries) > limit {
		return entries[:limit], true, err
	}
	return entries, false, err
}

func (s *Store) LatestErrorLogID(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM system_logs WHERE level='ERROR'`).Scan(&id)
	return id, err
}
