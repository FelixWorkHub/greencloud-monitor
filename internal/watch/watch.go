// Package watch reconciles validated list pages and persists notification decisions.
package watch

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
)

type Engine struct {
	log  *syslog.Logger
	st   *store.Store
	now  func() time.Time
	wake func()
}

type Option func(*Engine)

func WithLogger(l *syslog.Logger) Option { return func(e *Engine) { e.log = l } }

func WithClock(f func() time.Time) Option { return func(e *Engine) { e.now = f } }
func WithOnEnqueue(f func()) Option       { return func(e *Engine) { e.wake = f } }

func New(st *store.Store, opts ...Option) *Engine {
	e := &Engine{st: st, now: time.Now}
	for _, o := range opts {
		o(e)
	}
	return e
}

type SnapshotMeta struct {
	ETag, LastModified string
	NextDueAt          int64
	// Run, when provided, is completed atomically with this HTTP 200 snapshot.
	Run *model.FetchRun
}

type ApplyResult struct {
	ShrinkPending bool
	Enqueued      int
}

func loadSource(ctx context.Context, tx *sql.Tx, id int64) (model.Source, error) {
	var s model.Source
	err := tx.QueryRowContext(ctx, `SELECT id,url,host,title,interval_s,paused_reason,last_validated_at,last_body_at,
 consecutive_failures,last_error,last_valid_count,candidate_shrink_hash,etag,last_modified,last_alert_code,last_alert_at,recovery_streak
 FROM sources WHERE id=?`, id).Scan(&s.ID, &s.URL, &s.Host, &s.Title, &s.IntervalS, &s.PausedReason, &s.LastValidatedAt, &s.LastBodyAt,
		&s.ConsecutiveFailures, &s.LastError, &s.LastValidCount, &s.CandidateShrinkHash, &s.ETag, &s.LastModified, &s.LastAlertCode, &s.LastAlertAt, &s.RecoveryStreak)
	return s, err
}

func (e *Engine) ApplySnapshot(ctx context.Context, sourceID int64, res *model.ParseResult, observedAtMs int64, meta SnapshotMeta) (ApplyResult, error) {
	if res == nil || len(res.Products) == 0 {
		return ApplyResult{}, errors.New("empty snapshot")
	}
	ids := make([]string, len(res.Products))
	for i, p := range res.Products {
		ids[i] = p.ExternalID
	}
	slices.Sort(ids)
	if ids[0] == "" || len(slices.Compact(ids)) != len(res.Products) {
		return ApplyResult{}, errors.New("missing or duplicate product identifier")
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(ids, "\n"))))
	var result ApplyResult
	// Emit events only after commit. SQLite has a single writer connection.
	var events []stockChange
	var initial bool
	err := e.st.WithTx(ctx, func(tx *sql.Tx) error {
		s, err := loadSource(ctx, tx, sourceID)
		if err != nil {
			return err
		}
		n, status := len(ids), 200
		s.LastAttemptAt, s.LastValidatedAt, s.LastHTTP = &observedAtMs, &observedAtMs, &status
		s.NextDueAt = meta.NextDueAt
		if s.NextDueAt == 0 {
			s.NextDueAt = observedAtMs + int64(s.IntervalS)*1000
		}
		if s.LastValidCount != nil && n*100 < *s.LastValidCount*80 && s.CandidateShrinkHash != hash {
			// Keep the previous validators. The next request must fetch an independent body.
			s.CandidateShrinkHash = hash
			result.ShrinkPending = true
		} else {
			s.CandidateShrinkHash = ""
			initial = s.LastValidCount == nil
			s.LastBodyAt, s.LastValidCount = &observedAtMs, &n
			s.ETag, s.LastModified = meta.ETag, meta.LastModified
			if res.Title != "" {
				s.Title = res.Title
			}
			result.Enqueued, err = reconcile(ctx, tx, s, res.Products, observedAtMs, &events, &initial)
			if err != nil {
				return err
			}
			healthy, err := e.HandleSourceHealthy(ctx, tx, &s, observedAtMs)
			if err != nil {
				return err
			}
			if healthy {
				result.Enqueued++
			}
		}
		if err = store.UpdateSourceFetchState(ctx, tx, s); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE host_limits SET rate_limit_count=0 WHERE host=?`, s.Host); err != nil {
			return err
		}
		if meta.Run != nil {
			r := *meta.Run
			r.Outcome = "ok"
			r.ParsedCount = n
			r.FinishedAt = &observedAtMs
			r.HTTPStatus = &status
			if result.ShrinkPending {
				r.Outcome = "shrink_pending"
			}
			return store.FinishFetchRun(ctx, tx, r)
		}
		return nil
	})
	if err != nil {
		return ApplyResult{}, err
	}
	if result.Enqueued > 0 && e.wake != nil {
		e.wake()
	}
	if e.log != nil && len(events) > 0 {
		e.logChanges(ctx, sourceID, meta.Run, initial, events)
	}
	return result, nil
}

type product struct {
	model.ParsedProduct
	ID              int64  `json:"id"`
	SourceID        int64  `json:"source_id"`
	Revision        int64  `json:"revision"`
	Presence        string `json:"presence"`
	MissingCount    int    `json:"missing_count"`
	NoQtyCount      int    `json:"no_qty_count"`
	LastNumericQty  *int   `json:"last_numeric_qty"`
	LastNumericAt   *int64 `json:"last_numeric_at"`
	IdentitySuspect bool   `json:"identity_suspect"`
	FirstSeenAt     int64  `json:"first_seen_at"`
	LastSeenAt      int64  `json:"last_seen_at"`
	ChangedAt       int64  `json:"changed_at"`
}

func products(ctx context.Context, tx *sql.Tx, where string, id int64) ([]product, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,source_id,external_id,name,slug,order_url,price_raw,price_minor,currency,cycle_raw,cycle,
 features_json,notes_json,location_display,location_key,ram_mb,cores,disk_gb,stock_state,qty,qty_raw,parse_reason,last_numeric_qty,last_numeric_at,
 presence,missing_count,no_qty_count,identity_suspect,first_seen_at,last_seen_at,changed_at,revision FROM products WHERE `+where, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []product
	for rows.Next() {
		var p product
		var features, notes []byte
		if err := rows.Scan(&p.ID, &p.SourceID, &p.ExternalID, &p.Name, &p.Slug, &p.OrderURL, &p.PriceRaw, &p.PriceMinor, &p.Currency, &p.CycleRaw, &p.Cycle,
			&features, &notes, &p.LocationDisplay, &p.LocationKey, &p.RAMMB, &p.Cores, &p.DiskGB, &p.StockState, &p.Qty, &p.QtyRaw, &p.ParseReason, &p.LastNumericQty, &p.LastNumericAt,
			&p.Presence, &p.MissingCount, &p.NoQtyCount, &p.IdentitySuspect, &p.FirstSeenAt, &p.LastSeenAt, &p.ChangedAt, &p.Revision); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(features, &p.Features); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(notes, &p.Notes); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

type stockChange struct {
	kind       string
	prev, curr product
	event      *int64
	matched    int
	rules      []map[string]any
}

func reconcile(ctx context.Context, tx *sql.Tx, s model.Source, cards []model.ParsedProduct, now int64, events *[]stockChange, initial *bool) (int, error) {
	existing, err := products(ctx, tx, "source_id=?", s.ID)
	if err != nil {
		return 0, err
	}
	*initial = *initial && len(existing) == 0
	old := make(map[string]product, len(existing))
	for _, p := range existing {
		old[p.ExternalID] = p
	}
	rules, err := loadRules(ctx, tx, s.ID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, card := range cards {
		prev := old[card.ExternalID]
		delete(old, card.ExternalID)
		p := prev
		p.ParsedProduct = card
		p.SourceID = s.ID
		p.Presence = model.PresenceActive
		p.MissingCount = 0
		p.LastSeenAt = now
		if prev.ID == 0 {
			p.FirstSeenAt = now
		}
		switch card.StockState {
		case model.StockStateUnmetered:
			p.NoQtyCount++
			p.Qty = nil
			if p.LastNumericQty != nil && p.NoQtyCount < 2 {
				p.StockState = model.StockStateUnknown
				p.ParseReason = "first_missing_qty_guard"
			}
		case model.StockStateUnknown:
			p.NoQtyCount = 0
			p.Qty = nil
		case model.StockStateInStock, model.StockStateOutOfStock:
			p.NoQtyCount = 0
			p.LastNumericQty = p.Qty
			p.LastNumericAt = &now
		}
		kind := change(prev, p)
		if kind == model.EventIdentityChanged {
			p.IdentitySuspect = true
		}
		event, err := saveProduct(ctx, tx, prev, &p, kind, now)
		if err != nil {
			return 0, err
		}
		entry := stockChange{kind: kind, prev: prev, curr: p, event: event, rules: []map[string]any{}}
		if p.IdentitySuspect {
			if event != nil {
				*events = append(*events, entry)
			}
			continue
		}
		for _, r := range rules {
			if !matches(r, p) {
				if r.Kind == model.RuleKindFilter && p.StockState != model.StockStateUnknown {
					// Leaving a filter ends that episode without a sold-out signal.
					_, err := tx.ExecContext(ctx, `UPDATE rule_state SET last_eligible=0,last_episode_id='',last_qty=NULL,
                        last_unmetered=0,evaluated_revision=? WHERE rule_id=? AND product_id=?`, p.Revision, r.ID, p.ID)
					if err != nil {
						return 0, err
					}
				}
				continue
			}
			entry.matched++
			state, err := loadState(ctx, tx, r.ID, p.ID)
			if err != nil {
				return 0, err
			}
			added, err := evaluate(ctx, tx, s, r, p, state, event, now, false)
			if err != nil {
				return 0, err
			}
			if added {
				count++
				// Read the actual action in this transaction: a rule crossing its
				// threshold need not have the same type as the inventory event.
				var name, action string
				err = tx.QueryRowContext(ctx, `SELECT r.name,json_extract(n.payload_json,'$.trigger_type') FROM notification_logs n JOIN watch_rules r ON r.id=n.rule_id WHERE n.product_id=? AND n.rule_id=? AND n.category='stock' ORDER BY n.id DESC LIMIT 1`, p.ID, r.ID).Scan(&name, &action)
				if err != nil {
					return 0, err
				}
				entry.rules = append(entry.rules, map[string]any{"rule_id": r.ID, "name": name, "kind": r.Kind, "min_qty": r.MinQty, "trigger_type": action})
			}
		}
		if event != nil || len(entry.rules) > 0 {
			if event == nil {
				entry.kind = "rule_enqueued"
			}
			*events = append(*events, entry)
		}
	}
	for _, prev := range old {
		if prev.Presence == model.PresenceArchived {
			continue
		}
		p := prev
		p.MissingCount++
		p.NoQtyCount = 0
		p.Presence = model.PresenceMissing
		kind := ""
		if p.MissingCount >= 3 {
			kind = model.EventArchived
			p.Presence = model.PresenceArchived
		} else if prev.Presence == model.PresenceActive {
			kind = model.EventMissing
		}
		event, err := saveProduct(ctx, tx, prev, &p, kind, now)
		if err != nil {
			return 0, err
		}
		if kind != "" {
			*events = append(*events, stockChange{kind: kind, prev: prev, curr: p, event: event, rules: []map[string]any{}})
		}
	}
	return count, nil
}

func same[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

// The event table has one row per revision. Identity and presence changes take
// priority over simultaneous stock/spec changes, which remain in the JSON pair.
func change(old, p product) string {
	switch {
	case old.ID == 0:
		return model.EventDiscovered
	case old.Name != p.Name && old.Slug != "" && p.Slug != "" && old.Slug != p.Slug:
		return model.EventIdentityChanged
	case old.Presence != model.PresenceActive:
		return model.EventReappeared
	case p.StockState != old.StockState:
		switch p.StockState {
		case model.StockStateUnknown:
			return model.EventBecameUnknown
		case model.StockStateUnmetered:
			return model.EventBecameUnmetered
		case model.StockStateOutOfStock:
			return model.EventSoldOut
		default:
			return model.EventRestocked
		}
	case !same(p.Qty, old.Qty):
		if p.Qty != nil && old.Qty != nil && *p.Qty > *old.Qty {
			return model.EventQtyIncreased
		}
		return model.EventQtyDecreased
	case p.Name != old.Name || p.Slug != old.Slug || p.OrderURL != old.OrderURL ||
		p.PriceRaw != old.PriceRaw || !same(p.PriceMinor, old.PriceMinor) || p.Currency != old.Currency ||
		p.CycleRaw != old.CycleRaw || p.Cycle != old.Cycle || p.LocationDisplay != old.LocationDisplay || p.LocationKey != old.LocationKey ||
		!same(p.RAMMB, old.RAMMB) || !same(p.Cores, old.Cores) || !same(p.DiskGB, old.DiskGB) ||
		!slices.Equal(p.Features, old.Features) || !slices.Equal(p.Notes, old.Notes):
		return model.EventSpecChanged
	}
	return ""
}

func saveProduct(ctx context.Context, tx *sql.Tx, prev product, p *product, kind string, now int64) (*int64, error) {
	if kind != "" {
		p.Revision++
		p.ChangedAt = now
	}
	features, _ := json.Marshal(p.Features)
	notes, _ := json.Marshal(p.Notes)
	err := tx.QueryRowContext(ctx, `INSERT INTO products(source_id,external_id,name,slug,order_url,price_raw,price_minor,currency,cycle_raw,cycle,
 features_json,notes_json,location_display,location_key,ram_mb,cores,disk_gb,stock_state,qty,qty_raw,parse_reason,last_numeric_qty,last_numeric_at,
 presence,missing_count,no_qty_count,identity_suspect,first_seen_at,last_seen_at,changed_at,revision)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(source_id,external_id) DO UPDATE SET
 name=excluded.name,slug=excluded.slug,order_url=excluded.order_url,price_raw=excluded.price_raw,price_minor=excluded.price_minor,
 currency=excluded.currency,cycle_raw=excluded.cycle_raw,cycle=excluded.cycle,features_json=excluded.features_json,notes_json=excluded.notes_json,
 location_display=excluded.location_display,location_key=excluded.location_key,ram_mb=excluded.ram_mb,cores=excluded.cores,disk_gb=excluded.disk_gb,
 stock_state=excluded.stock_state,qty=excluded.qty,qty_raw=excluded.qty_raw,parse_reason=excluded.parse_reason,last_numeric_qty=excluded.last_numeric_qty,
 last_numeric_at=excluded.last_numeric_at,presence=excluded.presence,missing_count=excluded.missing_count,no_qty_count=excluded.no_qty_count,
 identity_suspect=excluded.identity_suspect,last_seen_at=excluded.last_seen_at,changed_at=excluded.changed_at,revision=excluded.revision RETURNING id`,
		p.SourceID, p.ExternalID, p.Name, p.Slug, p.OrderURL, p.PriceRaw, p.PriceMinor, p.Currency, p.CycleRaw, p.Cycle,
		string(features), string(notes), p.LocationDisplay, p.LocationKey, p.RAMMB, p.Cores, p.DiskGB, p.StockState, p.Qty, p.QtyRaw,
		p.ParseReason, p.LastNumericQty, p.LastNumericAt, p.Presence, p.MissingCount, p.NoQtyCount, p.IdentitySuspect,
		p.FirstSeenAt, p.LastSeenAt, p.ChangedAt, p.Revision).Scan(&p.ID)
	if err != nil || kind == "" {
		return nil, err
	}
	var before *string
	if prev.ID != 0 {
		b, _ := json.Marshal(prev)
		v := string(b)
		before = &v
	}
	after, _ := json.Marshal(p)
	var event int64
	err = tx.QueryRowContext(ctx, `INSERT INTO stock_events(product_id,revision,kind,before_json,after_json,observed_at) VALUES(?,?,?,?,?,?) RETURNING id`, p.ID, p.Revision, kind, before, string(after), now).Scan(&event)
	return &event, err
}

var actionNames = map[string]string{
	model.EventDiscovered: "新增机型", model.EventRestocked: "补货", model.EventSoldOut: "售罄", model.EventQtyIncreased: "库存增加", model.EventQtyDecreased: "库存减少", model.EventBecameUnmetered: "转为未标余量", model.EventBecameUnknown: "库存状态未知", model.EventSpecChanged: "规格变更", model.EventMissing: "暂时缺席", model.EventReappeared: "重新出现", model.EventArchived: "已归档", model.EventIdentityChanged: "机型身份变化", "rule_enqueued": "规则通知已入队",
}

func (e *Engine) logChanges(ctx context.Context, sourceID int64, run *model.FetchRun, initial bool, events []stockChange) {
	contextFields := func() map[string]any {
		fields := map[string]any{"source_id": sourceID}
		if run != nil {
			fields["run_id"] = run.ID
		}
		return fields
	}
	if initial && !slices.ContainsFunc(events, func(c stockChange) bool { return c.kind != model.EventDiscovered }) {
		counts := map[string]int{}
		for _, entry := range events {
			counts[entry.curr.StockState]++
		}
		in, out, un := counts[model.StockStateInStock], counts[model.StockStateOutOfStock], counts[model.StockStateUnmetered]
		unknown := len(events) - in - out - un
		msg := fmt.Sprintf("首次采集初始化：发现 %d 款机型（有货 %d / 售罄 %d / 无数量限制 %d", len(events), in, out, un)
		if unknown > 0 {
			msg += fmt.Sprintf(" / 未知 %d", unknown)
		}
		fields := contextFields()
		fields["parsed_count"] = len(events)
		fields["in_stock_count"] = in
		fields["out_of_stock_count"] = out
		fields["unmetered_count"] = un
		fields["unknown_count"] = unknown
		e.log.Info(ctx, model.LogModWatch, msg+"）", syslog.BuildDetailV1("watch.initialized", "watch", "", "", "无数量限制仅表示页面未标余量，需核验可购，不计入有货。", fields))
		return
	}
	for _, entry := range events {
		p, old := entry.curr, entry.prev
		fields := contextFields()
		fields["product_id"] = p.ID
		fields["external_id"] = p.ExternalID
		fields["revision"] = p.Revision
		fields["event_id"] = entry.event
		fields["product_name"] = syslog.SafeText(p.Name)
		fields["location"] = syslog.SafeText(p.LocationDisplay)
		fields["price_raw"] = syslog.SafeText(p.PriceRaw)
		fields["price_minor"] = p.PriceMinor
		fields["currency"] = p.Currency
		fields["cycle"] = p.Cycle
		fields["prev_state"] = nil
		if old.ID != 0 {
			fields["prev_state"] = old.StockState
		}
		fields["curr_state"] = p.StockState
		fields["prev_qty"] = old.Qty
		fields["curr_qty"] = p.Qty
		fields["matched_count"] = entry.matched
		fields["triggered_count"] = len(entry.rules)
		fields["enqueued_count"] = len(entry.rules)
		detail := syslog.BuildDetailV1("watch."+entry.kind, "watch", "", "", "", fields)
		detail["triggered_rules"] = entry.rules
		changes := []map[string]any{}
		add := func(field string, before, after any) {
			changes = append(changes, map[string]any{"field": field, "before": before, "after": after})
		}
		if !same(old.Qty, p.Qty) {
			add("qty", old.Qty, p.Qty)
		}
		if old.StockState != p.StockState {
			add("stock_state", fields["prev_state"], p.StockState)
		}
		if old.ID != 0 && old.PriceRaw != p.PriceRaw {
			add("price_raw", old.PriceRaw, p.PriceRaw)
		}
		if old.ID != 0 && !same(old.PriceMinor, p.PriceMinor) {
			add("price_minor", old.PriceMinor, p.PriceMinor)
		}
		detail["changes"] = changes
		msg := syslog.SafeText(p.Name)
		if p.LocationDisplay != "" {
			msg += " · " + syslog.SafeText(p.LocationDisplay)
		}
		msg += " " + actionNames[entry.kind]
		if old.Qty != nil && p.Qty != nil && *old.Qty != *p.Qty {
			msg += fmt.Sprintf(" %d → %d", *old.Qty, *p.Qty)
		}
		msg += fmt.Sprintf("，触发 %d 条规则", len(entry.rules))
		e.log.Info(ctx, model.LogModWatch, msg, detail)
	}
}
