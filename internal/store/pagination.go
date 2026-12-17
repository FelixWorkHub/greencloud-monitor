package store

import (
	"context"
	"database/sql"
	"errors"

	"greencloud-monitor/internal/model"
)

type PageRequest struct {
	Page     int
	PageSize int
}

type PageInfo struct {
	Total      int  `json:"total"`
	Page       int  `json:"page"`
	PageSize   int  `json:"page_size"`
	TotalPages int  `json:"total_pages"`
	Capped     bool `json:"capped"`
}

// listPage counts and reads the same filtered rows within one SQLite snapshot.
// Only SQL fragments defined by the store are passed in. All values are bound.
func listPage[T any](ctx context.Context, s *Store, req PageRequest, scan func(scanner) (T, error), columns, from, order string, args []any) ([]T, *PageInfo, error) {
	if req.Page < 1 || !model.ValidPageSize(req.PageSize) {
		return nil, nil, errors.New("invalid pagination")
	}
	info := &PageInfo{Page: 1, PageSize: req.PageSize, TotalPages: 1}
	var items []T
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&info.Total); err != nil {
			return err
		}
		limit := req.PageSize
		if limit == 0 {
			limit = 1000
			info.Capped = info.Total > limit
		} else if info.Total > 0 {
			info.TotalPages = 1 + (info.Total-1)/limit
			info.Page = min(req.Page, info.TotalPages)
		}
		offset := (info.Page - 1) * limit
		var err error
		items, err = list(ctx, tx, scan, columns+from+order+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
		return err
	})
	return items, info, err
}
