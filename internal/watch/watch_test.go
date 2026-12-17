package watch

import (
	"context"
	"encoding/json"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	t     *testing.T
	ctx   context.Context
	path  string
	st    *store.Store
	e     *Engine
	now   time.Time
	wakes int
}

func setup(t *testing.T) *fixture {
	f := &fixture{t: t, ctx: t.Context(), path: filepath.Join(t.TempDir(), "test.db"), now: time.Unix(1700000000, 0)}
	f.open()
	t.Cleanup(func() { f.st.Close() })
	return f
}

func (f *fixture) open() {
	var err error
	f.st, err = store.Open(f.path, 60)
	if err != nil {
		f.t.Fatal(err)
	}
	f.e = New(f.st, WithClock(func() time.Time { return f.now }), WithOnEnqueue(func() {
		f.wakes++
		if err := f.st.Ping(f.ctx); err != nil {
			f.t.Fatal(err)
		}
	}))
}

func card(n int) model.ParsedProduct {
	p := model.ParsedProduct{ExternalID: "1", Name: "Sample", Slug: "sample", StockState: model.StockStateInStock, Qty: &n}
	switch n {
	case 0:
		p.StockState = model.StockStateOutOfStock
	case -1:
		p.StockState = model.StockStateUnknown
		p.Qty = nil
	case -2:
		p.StockState = model.StockStateUnmetered
		p.Qty = nil
	}
	return p
}

func (f *fixture) apply(products ...model.ParsedProduct) ApplyResult {
	f.t.Helper()
	f.now = f.now.Add(time.Minute)
	a, err := f.e.ApplySnapshot(f.ctx, 1, &model.ParseResult{Products: products}, f.now.UnixMilli(), SnapshotMeta{})
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func (f *fixture) set(in DirectWatchInput) bool {
	f.t.Helper()
	_, added, err := f.e.UpsertDirectWatch(f.ctx, 1, in)
	if err != nil {
		f.t.Fatal(err)
	}
	return added
}

func (f *fixture) assert(kinds ...string) {
	f.t.Helper()
	logs, err := f.st.ListNotifications(f.ctx, "stock", "", 50)
	if err != nil || len(logs) != len(kinds) {
		f.t.Fatalf("got %d logs, want %v: %v", len(logs), kinds, err)
	}
	for i, kind := range kinds {
		var p model.NotificationPayload
		if err := json.Unmarshal([]byte(logs[len(logs)-1-i].PayloadJSON), &p); err != nil || p.TriggerType != kind {
			f.t.Fatalf("got %v want %v", p, kind)
		}
	}
}

func (f *fixture) get() model.Product {
	p, err := f.st.GetProduct(f.ctx, 1)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func TestRestart(t *testing.T) {
	f := setup(t)
	f.apply(card(0))
	f.set(DirectWatchInput{Enabled: true, MinQty: 1, NotifyCurrent: true})
	f.apply(card(3))
	f.assert("restocked")
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	f.open()
	for _, n := range []int{3, 5, 0, 2} {
		f.apply(card(n))
	}
	f.assert("restocked", "restocked")
	if f.wakes != 2 || f.get().Revision != 5 {
		t.Fatal(f.wakes, f.get())
	}
}

func TestUnknownFreezesBaseline(t *testing.T) {
	f := setup(t)
	f.apply(card(3))
	f.set(DirectWatchInput{Enabled: true, MinQty: 1})
	f.apply(card(-1))
	f.apply(card(3))
	f.assert()
	f.apply(card(0))
	f.apply(card(-1))
	f.apply(card(3))
	f.assert("restocked")
}

func TestWatchOptions(t *testing.T) {
	f := setup(t)
	f.apply(card(3))
	in := DirectWatchInput{Enabled: true, MinQty: 2, NotifyCurrent: true, NotifyIncrease: true, NotifySoldOut: true, CooldownS: 120}
	if !f.set(in) || f.set(in) {
		t.Fatal("non-idempotent current")
	}
	f.apply(card(4))
	f.apply(card(5))
	f.apply(card(6))
	f.apply(card(0))
	f.apply(card(1))
	f.apply(card(2))
	f.assert("current_in_stock", "qty_increased", "sold_out", "restocked")
	in.Enabled = false
	f.set(in)
	in.Enabled = true
	if f.set(in) {
		t.Fatal("repeated current episode")
	}
	f.apply(card(2))
	f.assert("current_in_stock", "qty_increased", "sold_out", "restocked")
}

func TestUnmetered(t *testing.T) {
	for _, on := range []bool{false, true} {
		f := setup(t)
		f.apply(card(0))
		f.set(DirectWatchInput{Enabled: true, MinQty: 1, NotifyUnmetered: on})
		f.apply(card(-2))
		if f.get().ParseReason != "first_missing_qty_guard" {
			t.Fatal(f.get())
		}
		f.assert()
		f.apply(card(-2))
		f.apply(card(-2))
		if f.get().StockState != "unmetered" {
			t.Fatal(f.get())
		}
		if on {
			f.assert("became_unmetered")
		} else {
			f.assert()
		}
	}
}

func TestPresenceAndIdentity(t *testing.T) {
	f := setup(t)
	var list []model.ParsedProduct
	for i := 1; i <= 4; i++ {
		p := card(0)
		p.ExternalID = strconv.Itoa(i)
		list = append(list, p)
	}
	f.apply(list...)
	f.set(DirectWatchInput{Enabled: true, MinQty: 1})
	if !f.apply(list[1:]...).ShrinkPending || f.get().MissingCount != 0 {
		t.Fatal("premature shrink")
	}
	if f.apply(list[1:]...).ShrinkPending || f.get().Presence != "missing" {
		t.Fatal(f.get())
	}
	f.apply(list[1:]...)
	f.apply(list[1:]...)
	if f.get().Presence != "archived" || f.get().Revision != 3 {
		t.Fatal(f.get())
	}
	f.apply(list...)
	if f.get().Presence != "active" {
		t.Fatal(f.get())
	}
	list[0] = card(5)
	list[0].Slug = "new"
	list[0].Name = "other"
	f.apply(list...)
	if !f.get().IdentitySuspect {
		t.Fatal(f.get())
	}
	f.assert()
	f.set(DirectWatchInput{Enabled: true, MinQty: 1, AcknowledgeIdentity: true})
	if f.get().IdentitySuspect {
		t.Fatal(f.get())
	}
}

func TestAtomicRollback(t *testing.T) {
	f := setup(t)
	f.apply(card(0))
	f.set(DirectWatchInput{Enabled: true, MinQty: 1})
	bad := card(1)
	bad.ExternalID = "2"
	bad.Qty = nil
	if _, err := f.e.ApplySnapshot(f.ctx, 1, &model.ParseResult{Products: []model.ParsedProduct{card(2), bad}}, f.now.UnixMilli(), SnapshotMeta{}); err == nil {
		t.Fatal("invalid qty accepted")
	}
	if f.get().Revision != 1 || f.wakes != 0 {
		t.Fatal("partial commit")
	}
	f.assert()
	f.apply(card(2))
	f.assert("restocked")
}

func TestWatchReenableAndFreshness(t *testing.T) {
	f := setup(t)
	in := DirectWatchInput{Enabled: true, MinQty: 1, NotifyCurrent: true}
	f.apply(card(4))
	if !f.set(in) {
		t.Fatal("fresh current stock was not enqueued")
	}
	f.apply(card(5))
	in.Enabled = false
	f.set(in)
	in.Enabled = true
	if f.set(in) {
		t.Fatal("same episode after quantity increase")
	}
	in.Enabled = false
	f.set(in)
	f.apply(card(0))
	f.apply(card(3))
	in.Enabled = true
	if !f.set(in) {
		t.Fatal("new episode during disabled interval")
	}
	f.assert("current_in_stock", "current_in_stock")
	g := setup(t)
	g.apply(card(3))
	g.now = g.now.Add(10 * time.Minute)
	if g.set(in) {
		t.Fatal("current email for stale snapshot")
	}
	g.apply(card(3))
	g.assert()
}

func TestFilterAndInvalidRules(t *testing.T) {
	f := setup(t)
	f.apply(card(0))
	for _, in := range []DirectWatchInput{{MinQty: 0}, {MinQty: 1, CooldownS: -1}} {
		if _, _, err := f.e.UpsertDirectWatch(f.ctx, 1, in); err == nil {
			t.Fatal("invalid rule accepted")
		}
	}
	if _, err := f.st.DB().Exec(`INSERT INTO watch_rules(source_id,kind,filter_json,updated_at) VALUES(1,'filter','{"locations":["Tokyo"],"min_ram_mb":2048}',?)`, f.now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	p := card(3)
	p.LocationKey = "tokyo"
	p.RAMMB = new(1024)
	f.apply(p)
	f.assert()
	p.RAMMB = new(4096)
	f.apply(p)
	f.apply(p)
	f.assert("restocked")
	p.LocationKey = "other"
	f.apply(p)
	p.LocationKey = "tokyo"
	f.apply(p)
	f.assert("restocked", "restocked")
}

func TestWatchLogsCommittedEvents(t *testing.T) {
	f := setup(t)
	WithLogger(syslog.New(f.st))(f.e)
	f.apply(card(0))
	f.set(DirectWatchInput{Enabled: true, MinQty: 1})
	f.apply(card(2))
	f.apply(card(3))
	f.apply(card(0))
	for _, q := range []string{model.EventRestocked, model.EventQtyIncreased, model.EventSoldOut, `"enqueued_count":1`} {
		logs, _, err := f.st.ListSystemLogs(f.ctx, store.SystemLogFilter{Module: "watch", Level: "INFO", Query: q})
		if err != nil || len(logs) != 1 {
			t.Fatal(q, err, len(logs))
		}
	}
}

func TestInitializationCollapseAndCommitEvidence(t *testing.T) {
	f := setup(t)
	WithLogger(syslog.New(f.st))(f.e)
	cards := make([]model.ParsedProduct, 42)
	for i := range cards {
		cards[i] = card([]int{0, 1, -1, -2}[i%4])
		cards[i].ExternalID = strconv.Itoa(i + 1)
	}
	f.apply(cards...)
	logs, _, err := f.st.ListSystemLogs(f.ctx, store.SystemLogFilter{Module: "watch"})
	if err != nil || len(logs) != 1 || logs[0].Message != "首次采集初始化：发现 42 款机型（有货 11 / 售罄 11 / 无数量限制 10 / 未知 10）" || !strings.Contains(logs[0].DetailJSON, "watch.initialized") {
		t.Fatal(logs, err)
	}
	var n int
	if err = f.st.DB().QueryRow("SELECT count(*) FROM stock_events WHERE kind='discovered'").Scan(&n); err != nil || n != 42 {
		t.Fatal(err, n)
	}
	if err = f.st.Close(); err != nil {
		t.Fatal(err)
	}
	f.open()
	WithLogger(syslog.New(f.st))(f.e)
	f.apply(cards...)
	if !f.apply(cards[:2]...).ShrinkPending {
		t.Fatal("missing shrink gate")
	}
	if _, err := f.st.DB().Exec(`CREATE TRIGGER stop_events BEFORE INSERT ON stock_events BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	cards[0] = card(5)
	if _, err = f.e.ApplySnapshot(f.ctx, 1, &model.ParseResult{Products: cards}, f.now.UnixMilli(), SnapshotMeta{}); err == nil {
		t.Fatal("no rollback")
	}
	logs, _, err = f.st.ListSystemLogs(f.ctx, store.SystemLogFilter{Module: "watch"})
	if err != nil || len(logs) != 1 {
		t.Fatal("spurious event", err, len(logs))
	}
}
func TestStockEvidenceUsesActualRule(t *testing.T) {
	f := setup(t)
	WithLogger(syslog.New(f.st))(f.e)
	f.apply(card(0))
	f.set(DirectWatchInput{Enabled: true, MinQty: 3, NotifySoldOut: true, NotifyUnmetered: true})
	if _, err := f.st.DB().Exec(`UPDATE watch_rules SET name='东京补货'`); err != nil {
		t.Fatal(err)
	}
	f.apply(card(1))
	c := card(4)
	c.LocationDisplay = "东京"
	c.PriceRaw = "$25"
	c.Currency = "USD"
	c.Cycle = "yearly"
	c.PriceMinor = new(int64(2500))
	f.apply(c)
	f.apply(card(0))
	f.apply(card(-2))
	f.apply(card(-2))
	other := card(0)
	other.ExternalID = "2"
	f.apply(card(-2), other)
	for event, keys := range map[string][]string{
		"restocked":        {`"prev_qty":0`, `"curr_qty":1`, `"triggered_rules":[]`, `"matched_count":1`},
		"qty_increased":    {`"trigger_type":"restocked"`, `"name":"东京补货"`, `"triggered_count":1`, `"price_raw":"$25"`, `"location":"东京"`, `"after":4`, `"before":1`},
		"sold_out":         {`"curr_qty":0`, `"prev_qty":4`, `"trigger_type":"sold_out"`},
		"became_unmetered": {`"curr_qty":null`, `"trigger_type":"became_unmetered"`},
		"discovered":       {`"external_id":"2"`, `"prev_state":null`},
	} {
		rows, _, err := f.st.ListSystemLogs(f.ctx, store.SystemLogFilter{Module: "watch", Query: "watch." + event})
		if err != nil || len(rows) != 1 {
			t.Errorf("%s %v %d", event, err, len(rows))
			continue
		}
		for _, key := range keys {
			if !strings.Contains(rows[0].DetailJSON, key) {
				t.Errorf("missing %s in %s", key, rows[0].DetailJSON)
			}
		}
	}
}
