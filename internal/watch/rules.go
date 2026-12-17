package watch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"greencloud-monitor/internal/model"
)

type DirectWatchInput struct {
	Enabled             bool `json:"enabled"`
	MinQty              int  `json:"min_qty"`
	NotifyCurrent       bool `json:"notify_current"`
	NotifyIncrease      bool `json:"notify_increase"`
	NotifySoldOut       bool `json:"notify_sold_out"`
	NotifyUnmetered     bool `json:"notify_unmetered"`
	CooldownS           int  `json:"cooldown_s"`
	AcknowledgeIdentity bool `json:"acknowledge_identity"`
}

func loadRules(ctx context.Context, tx *sql.Tx, source int64) ([]model.WatchRule, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,kind,product_id,filter_json,min_qty,notify_current,notify_increase,notify_sold_out,notify_unmetered,cooldown_s FROM watch_rules WHERE source_id=? AND enabled=1`, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rules []model.WatchRule
	for rows.Next() {
		var r model.WatchRule
		if err := rows.Scan(&r.ID, &r.Kind, &r.ProductID, &r.FilterJSON, &r.MinQty, &r.NotifyCurrent, &r.NotifyIncrease, &r.NotifySoldOut, &r.NotifyUnmetered, &r.CooldownS); err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, rows.Err()
}

func matches(r model.WatchRule, p product) bool {
	if r.Kind == model.RuleKindDirect {
		return r.ProductID != nil && *r.ProductID == p.ID
	}
	var f struct {
		Locations []string `json:"locations"`
		MinRAM    int      `json:"min_ram_mb"`
		MaxPrice  *int64   `json:"max_price_minor"`
		Cycle     string   `json:"cycle"`
	}
	d := json.NewDecoder(strings.NewReader(r.FilterJSON))
	d.DisallowUnknownFields()
	if !strings.HasPrefix(strings.TrimSpace(r.FilterJSON), "{") || !json.Valid([]byte(r.FilterJSON)) || d.Decode(&f) != nil {
		return false
	}
	return (f.MinRAM == 0 || p.RAMMB != nil && *p.RAMMB >= f.MinRAM) && (f.MaxPrice == nil || p.PriceMinor != nil && *p.PriceMinor <= *f.MaxPrice) && (f.Cycle == "" || p.Cycle == f.Cycle) &&
		(len(f.Locations) == 0 || slices.ContainsFunc(f.Locations, func(l string) bool { return strings.EqualFold(l, p.LocationKey) }))
}

func loadState(ctx context.Context, tx *sql.Tx, ruleID, productID int64) (model.RuleState, error) {
	s := model.RuleState{RuleID: ruleID, ProductID: productID}
	err := tx.QueryRowContext(ctx, `SELECT last_eligible,last_qty,last_unmetered,last_episode_id,last_enqueued_at,last_increase_at,evaluated_revision
 FROM rule_state WHERE rule_id=? AND product_id=?`, ruleID, productID).Scan(
		&s.LastEligible, &s.LastQty, &s.LastUnmetered, &s.LastEpisodeID, &s.LastEnqueuedAt, &s.LastIncreaseAt, &s.EvaluatedRevision)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return s, err
}

func saveState(ctx context.Context, tx *sql.Tx, s model.RuleState) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO rule_state(rule_id,product_id,last_eligible,last_qty,last_unmetered,last_episode_id,last_enqueued_at,last_increase_at,evaluated_revision)
 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(rule_id,product_id) DO UPDATE SET last_eligible=excluded.last_eligible,last_qty=excluded.last_qty,last_unmetered=excluded.last_unmetered,
 last_episode_id=excluded.last_episode_id,last_enqueued_at=excluded.last_enqueued_at,last_increase_at=excluded.last_increase_at,evaluated_revision=excluded.evaluated_revision`,
		s.RuleID, s.ProductID, s.LastEligible, s.LastQty, s.LastUnmetered, s.LastEpisodeID, s.LastEnqueuedAt, s.LastIncreaseAt, s.EvaluatedRevision)
	return err
}

var ErrInvalidWatchBatch = errors.New("invalid watch batch")
var ErrWatchProductMissing = fmt.Errorf("watch product missing: %w", sql.ErrNoRows)

func (e *Engine) UpsertDirectWatch(ctx context.Context, productID int64, in DirectWatchInput) (model.WatchRule, bool, error) {
	if in.MinQty < 1 || in.CooldownS < 0 {
		return model.WatchRule{}, false, errors.New("min_qty must be positive and cooldown_s non-negative")
	}
	rules, count, err := e.upsertDirectWatches(ctx, []int64{productID}, in, false)
	if err != nil {
		return model.WatchRule{}, false, err
	}
	return rules[0], count > 0, nil
}

// BatchDirectWatches returns one committed rule per distinct product in request
// order and the number of immediate notifications inserted by this transaction.
func (e *Engine) BatchDirectWatches(ctx context.Context, productIDs []int64, mode string, in DirectWatchInput) ([]model.WatchRule, int, error) {
	if len(productIDs) == 0 || len(productIDs) > 200 || (mode != "toggle" && mode != "overwrite") ||
		(mode == "overwrite" && (in.MinQty < 1 || in.CooldownS < 0)) {
		return nil, 0, ErrInvalidWatchBatch
	}
	ids := make([]int64, 0, len(productIDs))
	seen := make(map[int64]bool, len(productIDs))
	for _, id := range productIDs {
		if id <= 0 {
			return nil, 0, ErrInvalidWatchBatch
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	in.AcknowledgeIdentity = false
	return e.upsertDirectWatches(ctx, ids, in, mode == "toggle")
}

func (e *Engine) upsertDirectWatches(ctx context.Context, ids []int64, in DirectWatchInput, toggle bool) ([]model.WatchRule, int, error) {
	if in.NotifyIncrease && in.CooldownS == 0 {
		in.CooldownS = 1800
	}
	now := e.now().UnixMilli()
	rules := make([]model.WatchRule, 0, len(ids))
	count := 0
	err := e.st.WithTx(ctx, func(tx *sql.Tx) error {
		// Resolve the entire selection in the same snapshot before writing.
		targets := make([]product, 0, len(ids))
		for _, id := range ids {
			rows, err := products(ctx, tx, "id=?", id)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return ErrWatchProductMissing
			}
			targets = append(targets, rows[0])
		}
		for _, p := range targets {
			rule, added, err := upsertDirectWatchTx(ctx, tx, p, in, toggle, now)
			if err != nil {
				return err
			}
			rules = append(rules, rule)
			if added {
				count++
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if count > 0 && e.wake != nil {
		e.wake()
	}
	return rules, count, nil
}

func upsertDirectWatchTx(ctx context.Context, tx *sql.Tx, p product, in DirectWatchInput, toggle bool, now int64) (model.WatchRule, bool, error) {
	var old DirectWatchInput
	err := tx.QueryRowContext(ctx, `SELECT enabled,min_qty,notify_current,notify_increase,notify_sold_out,notify_unmetered,cooldown_s
 FROM watch_rules WHERE kind='direct' AND source_id=? AND product_id=?`, p.SourceID, p.ID).Scan(
		&old.Enabled, &old.MinQty, &old.NotifyCurrent, &old.NotifyIncrease, &old.NotifySoldOut, &old.NotifyUnmetered, &old.CooldownS)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return model.WatchRule{}, false, err
	}
	if toggle {
		enabled := in.Enabled
		in = old
		if errors.Is(err, sql.ErrNoRows) {
			in = DirectWatchInput{MinQty: 1, NotifyCurrent: true, CooldownS: 1800}
		}
		in.Enabled = enabled
	}
	r := model.WatchRule{
		Kind: model.RuleKindDirect, SourceID: p.SourceID, ProductID: &p.ID, Enabled: in.Enabled, MinQty: in.MinQty,
		NotifyCurrent: in.NotifyCurrent, NotifyIncrease: in.NotifyIncrease, NotifySoldOut: in.NotifySoldOut,
		NotifyUnmetered: in.NotifyUnmetered, CooldownS: in.CooldownS, UpdatedAt: now,
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO watch_rules(source_id,kind,product_id,enabled,min_qty,notify_current,notify_increase,notify_sold_out,notify_unmetered,cooldown_s,updated_at)
 VALUES(?,'direct',?,?,?,?,?,?,?,?,?) ON CONFLICT(source_id,product_id) WHERE kind='direct' DO UPDATE SET enabled=excluded.enabled,min_qty=excluded.min_qty,notify_current=excluded.notify_current,
 notify_increase=excluded.notify_increase,notify_sold_out=excluded.notify_sold_out,notify_unmetered=excluded.notify_unmetered,cooldown_s=excluded.cooldown_s,updated_at=excluded.updated_at RETURNING id,name`,
		p.SourceID, p.ID, r.Enabled, r.MinQty, r.NotifyCurrent, r.NotifyIncrease, r.NotifySoldOut, r.NotifyUnmetered, r.CooldownS, now).Scan(&r.ID, &r.Name)
	if err != nil {
		return model.WatchRule{}, false, err
	}
	added, err := updateDirectState(ctx, tx, p, old, r, in.AcknowledgeIdentity, now)
	return r, added, err
}

// Evaluate a copy so suppressing a baseline notification never changes the
// configuration returned to the caller.
func updateDirectState(ctx context.Context, tx *sql.Tx, p product, old DirectWatchInput, r model.WatchRule, acknowledgeIdentity bool, now int64) (bool, error) {
	ack := acknowledgeIdentity && p.IdentitySuspect
	if ack {
		if _, err := tx.ExecContext(ctx, `UPDATE products SET identity_suspect=0 WHERE id=?`, p.ID); err != nil {
			return false, err
		}
		p.IdentitySuspect = false
	}
	state, err := loadState(ctx, tx, r.ID, p.ID)
	if err != nil {
		return false, err
	}
	if !r.Enabled {
		state.LastEligible = nil
		state.LastEpisodeID = ""
		return false, saveState(ctx, tx, state)
	}
	if old.Enabled && !ack && old.MinQty == r.MinQty {
		return false, nil
	}
	src, err := loadSource(ctx, tx, p.SourceID)
	if err != nil {
		return false, err
	}
	if ack {
		state.LastEligible = nil
		state.LastEpisodeID = ""
	}
	r.NotifyCurrent = r.NotifyCurrent && (!old.Enabled || ack) && !model.IsSourceStale(src, now) &&
		p.Presence == model.PresenceActive && !p.IdentitySuspect
	if !ack && r.NotifyCurrent && state.LastEnqueuedAt != nil && p.Qty != nil && *p.Qty >= r.MinQty {
		// A change to price or quantity alone does not start a new episode.
		// If the last stock alert is still current, restore its episode ID
		// so an in-flight retry can also pass the mailer's preflight check.
		var prior string
		err := tx.QueryRowContext(ctx, `SELECT episode_id FROM notification_logs n
              WHERE rule_id=? AND product_id=? AND category='stock'
                AND json_extract(payload_json,'$.trigger_type') IN ('current_in_stock','restocked','qty_increased')
                AND NOT EXISTS (SELECT 1 FROM stock_events e WHERE e.product_id=n.product_id AND e.observed_at>n.created_at
                 AND (json_extract(e.after_json,'$.qty')<? OR json_extract(e.after_json,'$.stock_state')='unmetered' OR e.kind='identity_changed'))
              ORDER BY id DESC LIMIT 1`, r.ID, p.ID, r.MinQty).Scan(&prior)
		if err == nil {
			state.LastEligible = new(true)
			state.LastEpisodeID = prior
		} else if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	return evaluate(ctx, tx, src, r, p, state, nil, now, true)
}

// Editing a rule establishes a baseline. Only an explicit opt-in can emit mail
// for that baseline. Future polls compare with the last trustworthy observation.
func evaluate(ctx context.Context, tx *sql.Tx, src model.Source, r model.WatchRule, p product, state model.RuleState, event *int64, now int64, baseline bool) (bool, error) {
	state.EvaluatedRevision = p.Revision
	if p.StockState == model.StockStateUnknown {
		return false, saveState(ctx, tx, state)
	}
	was := state.LastEligible != nil && *state.LastEligible
	eligible := p.StockState == model.StockStateInStock && p.Qty != nil && *p.Qty >= r.MinQty
	unmetered := p.StockState == model.StockStateUnmetered
	kind := ""
	episode := state.LastEpisodeID
	switch {
	case eligible && !was:
		episode = fmt.Sprintf("r%d-p%d-rev%d", r.ID, p.ID, p.Revision)
		state.LastEpisodeID = episode
		if !baseline {
			kind = model.EventRestocked
		} else if r.NotifyCurrent {
			kind = "current_in_stock"
		}
	case eligible:
		cooled := func(last *int64) bool { return last == nil || (now-*last)/1000 >= int64(r.CooldownS) }
		if !baseline && r.NotifyIncrease && state.LastQty != nil && *p.Qty > *state.LastQty && cooled(state.LastIncreaseAt) && cooled(state.LastEnqueuedAt) {
			kind = model.EventQtyIncreased
		}
	default:
		state.LastEpisodeID = ""
		if !baseline && was && p.StockState == model.StockStateOutOfStock && r.NotifySoldOut {
			kind = model.EventSoldOut
		}
		if !baseline && !was && unmetered && !state.LastUnmetered && state.LastQty != nil && *state.LastQty == 0 && r.NotifyUnmetered {
			kind = model.EventBecameUnmetered
		}
	}
	var added bool
	if kind != "" {
		key := fmt.Sprintf("stock:%d:%d:%s", r.ID, p.ID, episode)
		if kind != "current_in_stock" && kind != model.EventRestocked {
			key = fmt.Sprintf("stock:%d:%d:%s:%d", r.ID, p.ID, kind, p.Revision)
		}
		payload, subject := stockPayload(src, p, state, kind, now)
		var err error
		added, err = enqueue(ctx, tx, model.NotifCategoryStock, src.ID, &p.ID, &r.ID, event, episode, key, subject, payload)
		if err != nil {
			return false, err
		}
		if added {
			state.LastEnqueuedAt = &now
			if kind == model.EventQtyIncreased {
				state.LastIncreaseAt = &now
			}
		}
	}
	state.LastEligible = &eligible
	state.LastQty = p.Qty
	state.LastUnmetered = unmetered
	return added, saveState(ctx, tx, state)
}

func stockPayload(s model.Source, p product, state model.RuleState, kind string, now int64) (model.NotificationPayload, string) {
	v := model.NotificationPayload{
		TriggerType: kind, ProductName: p.Name, ExternalID: p.ExternalID, Location: p.LocationDisplay,
		PriceRaw: p.PriceRaw, CycleRaw: p.CycleRaw, PrevQty: state.LastQty, CurrQty: p.Qty, CurrState: p.StockState,
		OrderURL: p.OrderURL, SourceURL: s.URL, SourceTitle: s.Title, Notes: strings.Join(p.Notes, " · "),
		ObservedAt: now,
	}
	v.PrevState = model.StockStateUnknown
	switch {
	case state.LastUnmetered:
		v.PrevState = model.StockStateUnmetered
	case state.LastQty != nil && *state.LastQty == 0:
		v.PrevState = model.StockStateOutOfStock
	case state.LastQty != nil:
		v.PrevState = model.StockStateInStock
	}
	for _, f := range p.Features {
		switch strings.ToLower(f.Label) {
		case "cpu":
			v.CPU = f.Value
		case "ram":
			v.RAM = f.Value
		case "storage", "hard drive", "disk":
			v.Disk = f.Value
		case "bandwidth", "traffic":
			v.Bandwidth = f.Value
		}
	}
	label := map[string]string{model.EventRestocked: "补货", "current_in_stock": "当前有货", model.EventQtyIncreased: "库存增加", model.EventSoldOut: "已售罄", model.EventBecameUnmetered: "未标余量（请核验可购）"}[kind]
	text := func(q *int, st string) string {
		if q != nil {
			return fmt.Sprint(*q)
		}
		if st == model.StockStateUnmetered {
			return "未标余量"
		}
		return "未知"
	}
	return v, fmt.Sprintf("[绿云%s] %s | %s → %s | %s/%s", label, p.Name, text(v.PrevQty, v.PrevState), text(p.Qty, p.StockState), p.PriceRaw, p.CycleRaw)
}

func enqueue(ctx context.Context, tx *sql.Tx, category string, src int64, product, rule, event *int64, episode, key, subject string, payload model.NotificationPayload) (bool, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO notification_logs(category,source_id,product_id,rule_id,event_id,episode_id,dedupe_key,subject,payload_json,status,created_at)
 VALUES(?,?,?,?,?,?,?,?,?,'pending',?) ON CONFLICT(dedupe_key) DO NOTHING`, category, src, product, rule, event, episode, key, strings.Join(strings.Fields(subject), " "), string(b), payload.ObservedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (e *Engine) EnqueueSourceAlert(ctx context.Context, tx *sql.Tx, s *model.Source, code, detail string, now int64) (bool, error) {
	// A second alert type can intervene. Look up each code's actual send window.
	var last *int64
	err := tx.QueryRowContext(ctx, `SELECT max(created_at) FROM notification_logs WHERE source_id=? AND category='alert' AND json_extract(payload_json,'$.alert_code')=?`, s.ID, code).Scan(&last)
	if err != nil {
		return false, err
	}
	if s.LastAlertCode == code && s.LastAlertAt != nil && (last == nil || *s.LastAlertAt > *last) {
		last = s.LastAlertAt
	}
	s.LastAlertCode = code
	s.RecoveryStreak = 0
	if last != nil && now-*last < (24*time.Hour).Milliseconds() {
		s.LastAlertAt = last
		return false, nil
	}
	s.LastAlertAt = &now
	return enqueue(ctx, tx, model.NotifCategoryAlert, s.ID, nil, nil, nil, "",
		fmt.Sprintf("alert:%d:%s:%d", s.ID, code, now), "[绿云监控告警] "+s.Title+" | "+code,
		model.NotificationPayload{TriggerType: "alert", AlertCode: code, AlertDetail: detail, SourceURL: s.URL, SourceTitle: s.Title, ObservedAt: now})
}

func (e *Engine) HandleSourceHealthy(ctx context.Context, tx *sql.Tx, s *model.Source, now int64) (bool, error) {
	s.ConsecutiveFailures = 0
	s.LastError = ""
	if s.LastAlertCode == "" {
		return false, nil
	}
	s.RecoveryStreak++
	if s.RecoveryStreak < 2 {
		return false, nil
	}
	code := s.LastAlertCode
	s.LastAlertCode = ""
	s.RecoveryStreak = 0
	return enqueue(ctx, tx, model.NotifCategoryRecovery, s.ID, nil, nil, nil, "",
		fmt.Sprintf("recovery:%d:%d", s.ID, now), "[绿云监控恢复] "+s.Title,
		model.NotificationPayload{TriggerType: "recovery", AlertCode: code, SourceURL: s.URL, SourceTitle: s.Title, ObservedAt: now})
}
