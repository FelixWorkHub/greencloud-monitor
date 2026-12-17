package store

import (
	"context"
	"encoding/json"

	"greencloud-monitor/internal/model"
)

// ProductWithWatch includes disabled direct rules so the UI can restore saved thresholds.
type ProductWithWatch struct {
	model.Product
	LocationDisplay string           `json:"location_display"`
	Watch           *model.WatchRule `json:"watch,omitempty"`
}

const productColumns = `p.id,p.source_id,p.external_id,p.name,p.slug,p.order_url,p.price_raw,p.price_minor,p.currency,
    p.cycle_raw,p.cycle,p.features_json,p.notes_json,p.location_display,p.location_key,p.ram_mb,p.cores,p.disk_gb,
    p.stock_state,p.qty,p.qty_raw,p.parse_reason,p.last_numeric_qty,p.last_numeric_at,p.presence,p.missing_count,
    p.no_qty_count,p.identity_suspect,p.first_seen_at,p.last_seen_at,p.changed_at,p.revision`

func scanProduct(row scanner, extra ...any) (ProductWithWatch, error) {
	var p ProductWithWatch
	var features, notes []byte
	cols := []any{&p.ID, &p.SourceID, &p.ExternalID, &p.Name, &p.Slug, &p.OrderURL, &p.PriceRaw, &p.PriceMinor, &p.Currency,
		&p.CycleRaw, &p.Cycle, &features, &notes, &p.LocationDisplay, &p.LocationKey, &p.RAMMB, &p.Cores, &p.DiskGB,
		&p.StockState, &p.Qty, &p.QtyRaw, &p.ParseReason, &p.LastNumericQty, &p.LastNumericAt, &p.Presence, &p.MissingCount,
		&p.NoQtyCount, &p.IdentitySuspect, &p.FirstSeenAt, &p.LastSeenAt, &p.ChangedAt, &p.Revision}
	if err := row.Scan(append(cols, extra...)...); err != nil {
		return p, err
	}
	if err := json.Unmarshal(features, &p.Features); err != nil {
		return p, err
	}
	if err := json.Unmarshal(notes, &p.Notes); err != nil {
		return p, err
	}
	return p, nil
}

func (s *Store) GetProduct(ctx context.Context, id int64) (model.Product, error) {
	p, err := scanProduct(s.db.QueryRowContext(ctx, `SELECT `+productColumns+` FROM products p WHERE p.id=?`, id))
	return p.Product, err
}

func (s *Store) ListProductsWithWatch(ctx context.Context, sourceID int64) ([]ProductWithWatch, error) {
	const query = `SELECT ` + productColumns + `,w.id,COALESCE(w.name,''),COALESCE(w.enabled,0),COALESCE(w.filter_json,''),
        COALESCE(w.min_qty,0),COALESCE(w.notify_current,0),COALESCE(w.notify_increase,0),COALESCE(w.notify_sold_out,0),
        COALESCE(w.notify_unmetered,0),COALESCE(w.cooldown_s,0),COALESCE(w.updated_at,0)
        FROM products p LEFT JOIN watch_rules w ON w.source_id=p.source_id AND w.product_id=p.id AND w.kind='direct'
        WHERE p.source_id=? ORDER BY length(p.external_id),p.external_id`
	return list(ctx, s.db, func(row scanner) (ProductWithWatch, error) {
		var id *int64
		var r model.WatchRule
		p, err := scanProduct(row, &id, &r.Name, &r.Enabled, &r.FilterJSON, &r.MinQty, &r.NotifyCurrent, &r.NotifyIncrease,
			&r.NotifySoldOut, &r.NotifyUnmetered, &r.CooldownS, &r.UpdatedAt)
		if id != nil {
			r.ID, r.SourceID, r.ProductID, r.Kind = *id, p.SourceID, &p.ID, model.RuleKindDirect
			p.Watch = &r
		}
		return p, err
	}, query, sourceID)
}

func pageSize(limit int) int {
	if limit <= 0 {
		return 50
	}
	return min(limit, 500)
}

type EventFilter struct {
	ProductID             int64
	Kind, Location, Query string
}

const eventColumns = `SELECT e.id,e.product_id,p.external_id,p.name,p.location_display,p.location_key,
    e.revision,e.kind,COALESCE(e.before_json,''),e.after_json,e.observed_at`
const eventOrder = ` ORDER BY e.observed_at DESC,e.id DESC`

func scanEvent(row scanner) (model.StockEvent, error) {
	var e model.StockEvent
	err := row.Scan(&e.ID, &e.ProductID, &e.ExternalID, &e.ProductName, &e.LocationDisplay, &e.LocationKey,
		&e.Revision, &e.Kind, &e.BeforeJSON, &e.AfterJSON, &e.ObservedAt)
	return e, err
}

func eventFrom(f EventFilter) (string, []any) {
	query := ` FROM stock_events e JOIN products p ON p.id=e.product_id WHERE 1=1`
	var args []any
	if f.ProductID != 0 {
		query += ` AND e.product_id=?`
		args = append(args, f.ProductID)
	}
	if f.Kind != "" {
		query += ` AND e.kind=?`
		args = append(args, f.Kind)
	}
	if f.Location != "" {
		query += ` AND p.location_key=?`
		args = append(args, f.Location)
	}
	if f.Query != "" {
		query += ` AND (instr(lower(p.name),lower(?))>0 OR instr(lower(p.external_id),lower(?))>0 OR instr(lower(p.location_display),lower(?))>0)`
		args = append(args, f.Query, f.Query, f.Query)
	}
	return query, args
}

// ListEvents uses the last event ID of the previous page as an exclusive cursor. Zero means first page.
func (s *Store) ListEvents(ctx context.Context, productID int64, kind string, cursor int64, limit int) ([]model.StockEvent, error) {
	return s.ListFilteredEvents(ctx, EventFilter{ProductID: productID, Kind: kind}, cursor, limit)
}

func (s *Store) ListFilteredEvents(ctx context.Context, f EventFilter, cursor int64, limit int) ([]model.StockEvent, error) {
	from, args := eventFrom(f)
	if cursor != 0 {
		from += ` AND (e.observed_at,e.id)<(SELECT observed_at,id FROM stock_events WHERE id=?)`
		args = append(args, cursor)
	}
	return list(ctx, s.db, scanEvent, eventColumns+from+eventOrder+` LIMIT ?`, append(args, pageSize(limit))...)
}

func (s *Store) ListEventsPage(ctx context.Context, f EventFilter, req PageRequest) ([]model.StockEvent, *PageInfo, error) {
	from, args := eventFrom(f)
	return listPage(ctx, s, req, scanEvent, eventColumns, from, eventOrder, args)
}
