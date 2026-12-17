package watch

import (
	"strconv"
	"testing"
	"time"

	"greencloud-monitor/internal/model"
)

func batchCards(qtys ...int) []model.ParsedProduct {
	cards := make([]model.ParsedProduct, len(qtys))
	for i, qty := range qtys {
		cards[i] = card(qty)
		cards[i].ExternalID = strconv.Itoa(i + 1)
	}
	return cards
}

func TestBatchDirectWatchesEpisodes(t *testing.T) {
	f := setup(t)
	f.apply(batchCards(3, 4, 1)...)
	in := DirectWatchInput{Enabled: true, MinQty: 2, NotifyCurrent: true}
	batch := func(mode string, wantCount int) []model.WatchRule {
		t.Helper()
		rules, count, err := f.e.BatchDirectWatches(f.ctx, []int64{2, 1, 2, 3}, mode, in)
		if err != nil || count != wantCount || len(rules) != 3 {
			t.Fatalf("%s rules=%v count=%d want=%d err=%v", mode, rules, count, wantCount, err)
		}
		for i, id := range []int64{2, 1, 3} {
			r := rules[i]
			if *r.ProductID != id || r.ID <= 0 || r.UpdatedAt != f.now.UnixMilli() || !r.NotifyCurrent || r.Enabled != in.Enabled {
				t.Fatalf("rule %d = %+v", i, r)
			}
		}
		return rules
	}
	first := batch("overwrite", 2)
	batch("overwrite", 0)
	if f.wakes != 1 {
		t.Fatalf("expected one wake, got %d", f.wakes)
	}
	f.apply(batchCards(4, 5, 1)...)
	in.Enabled = false
	batch("toggle", 0)
	var n int
	err := f.st.DB().QueryRow(`SELECT count(*) FROM rule_state WHERE last_eligible IS NULL AND last_episode_id='' AND last_enqueued_at IS NOT NULL`).Scan(&n)
	if err != nil || n != 2 {
		t.Fatalf("disabled states with history = %d, err=%v", n, err)
	}
	in.Enabled = true
	again := batch("toggle", 0)
	for i, r := range again {
		if first[i].ID != r.ID {
			t.Fatalf("rule ID changed: %d -> %d", first[i].ID, r.ID)
		}
	}
	// Lowering the threshold only rebaselines the newly qualifying third product.
	in.MinQty = 1
	batch("overwrite", 0)
	err = f.st.DB().QueryRow(`SELECT count(*) FROM rule_state WHERE last_eligible=1 AND last_episode_id<>''`).Scan(&n)
	if err != nil || n != 3 {
		t.Fatalf("eligible states = %d, err=%v", n, err)
	}
	f.assert("current_in_stock", "current_in_stock")
	if f.wakes != 1 {
		t.Fatalf("unexpected wake, got %d", f.wakes)
	}
}

func TestBatchDirectWatchesBaselineGuards(t *testing.T) {
	f := setup(t)
	f.apply(batchCards(4, 4, 4, 0, -1, -2, 4)...)
	_, err := f.st.DB().Exec(`UPDATE products SET identity_suspect=1 WHERE id=1;
        UPDATE products SET presence='archived' WHERE id=2;
        UPDATE products SET presence='missing' WHERE id=3`)
	if err != nil {
		t.Fatal(err)
	}
	in := DirectWatchInput{Enabled: true, MinQty: 1, NotifyCurrent: true, AcknowledgeIdentity: true}
	rules, count, err := f.e.BatchDirectWatches(f.ctx, []int64{1, 2, 3, 4, 5, 6}, "overwrite", in)
	if err != nil || count != 0 || len(rules) != 6 || !f.get().IdentitySuspect {
		t.Fatalf("baseline guards: count=%d, rules=%v, err=%v", count, rules, err)
	}
	for _, rule := range rules {
		if !rule.NotifyCurrent {
			t.Fatalf("configuration suppressed: %+v", rule)
		}
	}
	f.now = f.now.Add(10 * time.Minute)
	rules, count, err = f.e.BatchDirectWatches(f.ctx, []int64{7}, "toggle", in)
	if err != nil || count != 0 || len(rules) != 1 || !rules[0].NotifyCurrent || f.wakes != 0 {
		t.Fatalf("stale source: count=%d, rules=%v, wakes=%d, err=%v", count, rules, f.wakes, err)
	}
	f.assert()
}

func TestBatchDirectWatchesRollback(t *testing.T) {
	f := setup(t)
	f.apply(batchCards(4, 4)...)
	f.set(DirectWatchInput{MinQty: 3})
	// Fail the final state write after both outbox inserts and a rule update.
	_, err := f.st.DB().Exec(`CREATE TEMP TRIGGER reject_state BEFORE INSERT ON rule_state WHEN NEW.product_id=2
        BEGIN SELECT RAISE(ABORT, 'forced failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	rules, count, err := f.e.BatchDirectWatches(f.ctx, []int64{1, 2}, "overwrite", DirectWatchInput{Enabled: true, MinQty: 1, NotifyCurrent: true})
	if err == nil || count != 0 || len(rules) != 0 || f.wakes != 0 {
		t.Fatalf("rules=%v count=%d wakes=%d err=%v", rules, count, f.wakes, err)
	}
	var nr, ns, original int
	err = f.st.DB().QueryRow(`SELECT (SELECT count(*) FROM watch_rules), (SELECT count(*) FROM rule_state),
        (SELECT count(*) FROM watch_rules r JOIN rule_state s ON r.id=s.rule_id WHERE r.product_id=1 AND r.enabled=0 AND r.min_qty=3 AND s.last_eligible IS NULL AND s.last_enqueued_at IS NULL)`).Scan(&nr, &ns, &original)
	if err != nil || nr != 1 || ns != 1 || original != 1 {
		t.Fatalf("partial write: rules=%d states=%d original=%d err=%v", nr, ns, original, err)
	}
	f.assert()
}
