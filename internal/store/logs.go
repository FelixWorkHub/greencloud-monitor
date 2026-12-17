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

func (s *Store) ListSystemLogs(ctx context.Context, f SystemLogFilter) ([]model.SystemLog, bool, error) {
	if f.Limit == 0 {
		f.Limit = 100
	}
	limit := min(200, max(1, f.Limit))
	q := `SELECT id,created_at,level,module,message,detail_json FROM system_logs WHERE 1=1`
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
	if f.BeforeID > 0 {
		q += ` AND id<?`
		args = append(args, f.BeforeID)
	}
	entries, err := list(ctx, s.db, func(row scanner) (model.SystemLog, error) {
		var v model.SystemLog
		err := row.Scan(&v.ID, &v.CreatedAt, &v.Level, &v.Module, &v.Message, &v.DetailJSON)
		return v, err
	}, q+` ORDER BY id DESC LIMIT ?`, append(args, limit+1)...)
	if len(entries) > limit {
		return entries[:limit], true, err
	}
	return entries, false, err
}
