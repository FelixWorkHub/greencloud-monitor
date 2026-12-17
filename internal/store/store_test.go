package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"greencloud-monitor/internal/crypto"
	"greencloud-monitor/internal/model"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openTest(t *testing.T, path string) *Store {
	t.Helper()
	if path == "" {
		path = filepath.Join(t.TempDir(), "store.db")
	}
	s, err := Open(path, 60)
	must(t, err)
	t.Cleanup(func() { must(t, s.Close()) })
	return s
}

func exec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	_, err := s.DB().ExecContext(t.Context(), query, args...)
	must(t, err)
}

func count(t *testing.T, s *Store, table string, want int) {
	t.Helper()
	var n int
	must(t, s.db.QueryRow(`SELECT count(*) FROM `+table).Scan(&n))
	if n != want {
		t.Fatalf("%s: got %d rows, want %d", table, n, want)
	}
}

func TestOpenMigrationAndLock(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "private data", "green #1.db")
	s := openTest(t, path)
	must(t, s.Ping(ctx))
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if s.DB().Stats().MaxOpenConnections != 1 {
		t.Fatal("writer pool must be serialized")
	}
	for name, want := range map[string]string{"foreign_keys": "1", "journal_mode": "wal", "synchronous": "2", "busy_timeout": "5000"} {
		var value string
		must(t, s.db.QueryRow("PRAGMA "+name).Scan(&value))
		if value != want {
			t.Errorf("%s=%s want %s", name, value, want)
		}
	}
	if other, err := Open(path, 120); err == nil {
		other.Close()
		t.Fatal("second Open unexpectedly acquired the lock")
	}
	sources, err := s.ListSources(ctx)
	must(t, err)
	if len(sources) != 1 {
		t.Fatal(sources)
	}
	src := sources[0]
	if !src.Enabled || src.URL != model.DefaultSourceURL || src.Host != model.DefaultSourceHost || src.Title != model.DefaultSourceTitle || src.ParserKey != model.DefaultSourceParserKey || src.IntervalS != 60 || src.NextDueAt != 0 {
		t.Errorf("seed: %+v", src)
	}
	must(t, s.UpdateSourceConfig(ctx, src.ID, false, 90))
	must(t, s.Close())
	s = openTest(t, path)
	count(t, s, "schema_migrations", 3)
	count(t, s, "sources", 1)
	src, err = s.GetSource(ctx, src.ID)
	must(t, err)
	if src.Enabled || src.IntervalS != 90 {
		t.Errorf("lost configuration: %+v", src)
	}
}

func TestFailedMigrationReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	if s, err := Open(path, 1); err == nil {
		s.Close()
		t.Fatal("accepted invalid seed interval")
	}
	s := openTest(t, path)
	count(t, s, "schema_migrations", 3)
}

const insertProduct = `INSERT INTO products(source_id,external_id,name,stock_state,qty,first_seen_at,last_seen_at,changed_at)
    VALUES(1,?,'Plan',?,?,1,1,1)`

func TestProductConstraints(t *testing.T) {
	s := openTest(t, "")
	for _, tc := range []struct {
		state string
		qty   any
	}{
		{"in_stock", nil}, {"in_stock", 0}, {"in_stock", -1}, {"in_stock", 2.5}, {"in_stock", "many"}, {"in_stock", 2147483648},
		{"out_of_stock", nil}, {"out_of_stock", 1}, {"out_of_stock", -1}, {"unmetered", 0}, {"unknown", 1}, {"invalid", nil},
	} {
		if _, err := s.db.Exec(insertProduct, "bad", tc.state, tc.qty); err == nil || !strings.Contains(err.Error(), "CHECK") {
			t.Errorf("stock constraint %+v: %v", tc, err)
		}
	}
	exec(t, s, insertProduct, "1", "in_stock", 1)
	exec(t, s, insertProduct, "2", "out_of_stock", 0)
	exec(t, s, insertProduct, "3", "unmetered", nil)
	exec(t, s, insertProduct, "4", "unknown", nil)
	if _, err := s.db.Exec(insertProduct, "1", "unknown", nil); err == nil {
		t.Error("duplicate product")
	}
	count(t, s, "products", 4)
}

func TestSourceStateAndTransactions(t *testing.T) {
	s := openTest(t, "")
	ctx := t.Context()
	src, err := s.GetSource(ctx, 1)
	must(t, err)
	host, err := s.GetHostLimit(ctx, src.Host)
	must(t, err)
	if host.Host != src.Host || host.NotBefore != 0 {
		t.Fatal(host)
	}
	host.NotBefore, host.PausedReason, host.RateLimitCount = 5000, "limited", 3
	src.LastHTTP, src.LastAlertAt, src.ETag, src.PausedReason, src.NextDueAt = new(429), new(int64(12)), "cached", "pause", 5000
	run := model.FetchRun{ID: "r", SourceID: src.ID, Trigger: "manual", StartedAt: 1}
	must(t, s.InsertFetchRun(ctx, run))
	run.FinishedAt, run.HTTPStatus, run.Outcome = new(int64(2)), src.LastHTTP, "paused"
	stop := errors.New("test rollback")
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := UpdateSourceFetchState(ctx, tx, src); err != nil {
			return err
		}
		if err := UpsertHostLimit(ctx, tx, host); err != nil {
			return err
		}
		if err := FinishFetchRun(ctx, tx, run); err != nil {
			return err
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	count(t, s, "host_limits", 0)
	count(t, s, `sources WHERE last_http IS NULL`, 1)
	count(t, s, `fetch_runs WHERE outcome='running'`, 1)
	must(t, s.UpdateSourceFetchState(ctx, src))
	must(t, s.UpsertHostLimit(ctx, host))
	must(t, s.FinishFetchRun(ctx, run))
	count(t, s, `fetch_runs WHERE http_status=429 AND outcome='paused'`, 1)
	got, err := s.GetSource(ctx, 1)
	must(t, err)
	if !reflect.DeepEqual(src, got) {
		t.Fatalf("round trip %+v", got)
	}
	must(t, s.ResumeSource(ctx, src.ID, 3000))
	got, err = s.GetSource(ctx, 1)
	must(t, err)
	h, err := s.GetHostLimit(ctx, src.Host)
	must(t, err)
	if got.PausedReason != "" || got.NextDueAt != 3000 || h.PausedReason != "" || h.RateLimitCount != 0 || h.NotBefore != 5000 {
		t.Fatalf("resume: %+v %+v", got, h)
	}
}

func TestSMTPSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s := openTest(t, path)
	ctx := t.Context()
	_, _, _, exists, err := s.LoadSMTPSettings(ctx)
	must(t, err)
	if exists {
		t.Fatal("unexpected SMTP settings")
	}
	cfg := model.SMTPSettings{Host: "smtp.example.org", Port: 465, Password: "test-secret", To: []string{"recipient@example.org"}}
	c, err := crypto.NewCipher(make([]byte, crypto.KeySize))
	must(t, err)
	sealed, nonce, err := c.Encrypt([]byte(cfg.Password))
	must(t, err)
	must(t, s.SaveSMTPSettings(ctx, cfg, sealed, nonce, 100))
	cfg.Port = 587
	must(t, s.SaveSMTPSettings(ctx, cfg, sealed, nonce, 200))
	must(t, s.Close())
	s = openTest(t, path)
	var raw string
	must(t, s.db.QueryRow(`SELECT value_json FROM settings WHERE key='smtp' AND updated_at=200`).Scan(&raw))
	if strings.Contains(raw, cfg.Password) || strings.Contains(raw, "password") {
		t.Fatal("plaintext secret in JSON")
	}
	got, ct, iv, exists, err := s.LoadSMTPSettings(ctx)
	must(t, err)
	decrypted, err := c.Decrypt(ct, iv)
	must(t, err)
	if !exists || string(decrypted) != cfg.Password || !bytes.Equal(ct, sealed) || !bytes.Equal(iv, nonce) {
		t.Error("ciphertext did not persist")
	}
	cfg.Password = ""
	if !reflect.DeepEqual(got, cfg) {
		t.Error("SMTP settings changed")
	}
}

func TestCleanupOldData(t *testing.T) {
	s := openTest(t, "")
	day := (24 * time.Hour).Milliseconds()
	now := 100 * day
	exec(t, s, insertProduct, "5", "in_stock", 2)
	exec(t, s, `INSERT INTO stock_events(product_id,revision,kind,after_json,observed_at) VALUES(1,1,'discovered','{}',?),(1,2,'restocked','{}',?)`, 10*day-1, 10*day)
	exec(t, s, `WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<601)
        INSERT INTO fetch_runs(id,source_id,trigger,started_at,outcome) SELECT i,1,'manual',?,'ok' FROM seq`, 93*day-1)
	exec(t, s, `INSERT INTO fetch_runs(id,source_id,trigger,started_at,outcome) VALUES('fresh',1,'scheduled',?,'ok')`, 93*day)
	for _, status := range []string{"accepted", "failed", "expired", "canceled", "delivery_uncertain", "pending", "sending", "retry"} {
		exec(t, s, `INSERT INTO notification_logs(event_id,category,dedupe_key,status,created_at) VALUES(1,'stock',?,?,?)`, status, status, 70*day-1)
	}
	exec(t, s, `INSERT INTO notification_logs(event_id,category,dedupe_key,status,created_at) VALUES(2,'stock','fresh','accepted',?)`, 70*day)
	must(t, s.CleanupOldData(t.Context(), now))
	count(t, s, "products", 1)
	count(t, s, "stock_events", 1)
	count(t, s, "fetch_runs", 1)
	count(t, s, "notification_logs", 4)
	count(t, s, `notification_logs WHERE event_id IS NULL AND status IN ('pending','sending','retry')`, 3)
	count(t, s, `notification_logs WHERE event_id=2 AND dedupe_key='fresh'`, 1)
}

func TestWatchAndEventQueries(t *testing.T) {
	s := openTest(t, "")
	ctx := t.Context()
	exec(t, s, insertProduct, "22", "in_stock", 2)
	exec(t, s, insertProduct, "5", "out_of_stock", 0)
	exec(t, s, `UPDATE products SET features_json='[{"label":"RAM","value":"4GB"}]',notes_json='["Note"]',location_display='Example' WHERE id=1`)
	const rule = `INSERT INTO watch_rules(source_id,kind,product_id,enabled,min_qty,updated_at) VALUES(1,'direct',1,0,3,1)`
	exec(t, s, rule)
	if _, err := s.db.Exec(rule); err == nil {
		t.Fatal("duplicate watch")
	}
	exec(t, s, `INSERT INTO watch_rules(source_id,kind,updated_at) VALUES(1,'filter',1),(1,'filter',1)`)
	products, err := s.ListProductsWithWatch(ctx, 1)
	must(t, err)
	if len(products) != 2 || products[0].Watch != nil || products[0].ExternalID != "5" {
		t.Fatal(products)
	}
	w := products[1].Watch
	if w == nil || w.Enabled || w.MinQty != 3 || w.Kind != "direct" || w.ProductID == nil || *w.ProductID != 1 || !w.NotifyCurrent {
		t.Fatal(w)
	}
	p, err := s.GetProduct(ctx, 1)
	must(t, err)
	if !reflect.DeepEqual(p, products[1].Product) || products[1].LocationDisplay != "Example" || p.Notes[0] != "Note" || p.Features[0].Value != "4GB" {
		t.Fatal(p)
	}
	exec(t, s, `INSERT INTO stock_events(product_id,revision,kind,after_json,observed_at) VALUES
        (1,1,'discovered','{}',100),(1,2,'restocked','{}',200),(2,1,'discovered','{}',200)`)
	first, err := s.ListEvents(ctx, 0, "", 0, 1)
	must(t, err)
	if len(first) != 1 || first[0].ExternalID != "5" {
		t.Fatal(first)
	}
	second, err := s.ListEvents(ctx, 1, "restocked", first[0].ID, 0)
	must(t, err)
	if len(second) != 1 || second[0].ID != 2 || second[0].ProductName != "Plan" {
		t.Fatal(second)
	}
}

func TestRetryNotification(t *testing.T) {
	s := openTest(t, "")
	ctx := t.Context()
	const insert = `INSERT INTO notification_logs(category,dedupe_key,status,created_at,attempts) VALUES('stock',?,?,100,4)`
	for _, status := range []string{"failed", "delivery_uncertain", "accepted", "pending", "expired", "canceled", "retry", "sending"} {
		exec(t, s, insert, status, status)
	}
	if _, err := s.db.Exec(insert, "failed", "pending"); err == nil {
		t.Fatal("duplicate dedupe key")
	}
	logs, err := s.ListNotifications(ctx, "stock", "failed", 1)
	must(t, err)
	if len(logs) != 1 || logs[0].ID != 1 {
		t.Fatal(logs)
	}
	for id := int64(1); id <= 8; id++ {
		err := s.RetryNotification(ctx, id, 123)
		if id > 2 {
			if !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("unexpected retry of %d: %v", id, err)
			}
			continue
		}
		must(t, err)
		n, err := s.GetNotification(ctx, id)
		must(t, err)
		if n.Status != "retry" || n.NextTryAt == nil || *n.NextTryAt != 123 || n.Attempts != 0 {
			t.Error(n)
		}
		if err := s.RetryNotification(ctx, id, 124); !errors.Is(err, sql.ErrNoRows) {
			t.Error("duplicate retry")
		}
	}
}

func TestUpgradeV1AndGetRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	must(t, err)
	_, err = db.Exec(schemaV1)
	must(t, err)
	_, err = db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY);
 INSERT INTO schema_migrations VALUES(1);
 INSERT INTO sources(url,host,title,parser_key,interval_s,next_due_at) VALUES('https://example.org','example.org','old','whmcs',120,123)`)
	must(t, err)
	_, err = db.Exec(insertProduct, "old-id", "in_stock", 3)
	must(t, err)
	_, err = db.Exec(`INSERT INTO watch_rules(source_id,kind,product_id,name,updated_at) VALUES(1,'direct',1,'saved',55)`)
	must(t, err)
	must(t, db.Close())
	s := openTest(t, path)
	ctx := t.Context()
	count(t, s, "schema_migrations WHERE version=2", 1)
	count(t, s, "schema_migrations WHERE version=3", 1)
	count(t, s, "sources", 1)
	count(t, s, `sources s JOIN products p ON s.id=p.source_id JOIN watch_rules r ON p.id=r.product_id
 WHERE s.title='old' AND s.interval_s=120 AND p.external_id='old-id' AND p.qty=3 AND r.name='saved'`, 1)
	count(t, s, "proxies", 0)
	count(t, s, "system_logs", 0)
	r := model.FetchRun{ID: "run", SourceID: 1, Trigger: "manual", StartedAt: 10, FinishedAt: new(int64(11)), HTTPStatus: new(200), ParsedCount: 9, Outcome: "ok"}
	must(t, s.InsertFetchRun(ctx, r))
	got, err := s.GetFetchRun(ctx, 1, "run")
	must(t, err)
	if !reflect.DeepEqual(got, r) {
		t.Fatal(got)
	}
	if _, err = s.GetFetchRun(ctx, 2, "run"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
}

func TestProxyStore(t *testing.T) {
	s := openTest(t, "")
	ctx := t.Context()
	cfg, err := s.GetProxyPolicy(ctx)
	must(t, err)
	if cfg.SMTPUseProxy {
		t.Fatal(cfg)
	}
	cfg.SMTPUseProxy = true
	must(t, s.SaveProxyPolicy(ctx, cfg, 20))
	got, err := s.GetProxyPolicy(ctx)
	must(t, err)
	if got != cfg {
		t.Fatal(got)
	}
	v := model.Proxy{Name: "example", Scheme: "https", Host: "gateway", Port: 8888, Username: "local", PasswordEnc: "encrypted", Enabled: true, CreatedAt: 1, UpdatedAt: 2}
	v.ID, err = s.CreateProxy(ctx, v)
	must(t, err)
	all, err := s.ListEnabledProxies(ctx)
	must(t, err)
	if !reflect.DeepEqual(all, []model.Proxy{v}) {
		t.Fatal(all)
	}
	v.Name = "new"
	must(t, s.UpdateProxy(ctx, v))
	must(t, s.SetProxyEnabled(ctx, v.ID, false, 5))
	must(t, s.UpdateProxyTestResult(ctx, v.ID, "ok", new(201), new(int64(8)), "", 9))
	all, err = s.ListEnabledProxies(ctx)
	must(t, err)
	if len(all) != 0 {
		t.Fatal(all)
	}
	all, err = s.ListProxies(ctx)
	must(t, err)
	if len(all) != 1 || all[0].Name != "new" || all[0].UpdatedAt != 5 || *all[0].LastTestHTTP != 201 || *all[0].LastTestAt != 9 || *all[0].LastTestMS != 8 {
		t.Fatal(all)
	}
	must(t, s.DeleteProxy(ctx, v.ID))
	if _, err = s.GetProxy(ctx, v.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
}

func TestSystemLogs(t *testing.T) {
	s := openTest(t, "")
	ctx := t.Context()
	now := time.Now().UnixMilli()
	for _, v := range []model.SystemLog{
		{Module: "proxy", Level: "WARN", Message: "test ok"},
		{Module: "proxy", Level: "INFO", Message: "TEST"},
		{Module: "collector", Level: "WARN", Message: "test fail"},
		{Module: "proxy", Level: "WARN", Message: "fail", DetailJSON: `{"detail":"TesT"}`},
	} {
		v.CreatedAt = now
		must(t, s.InsertSystemLog(ctx, v))
	}
	f := SystemLogFilter{Module: "proxy", Level: "WARN", Query: "teSt", Limit: 1}
	a, more, err := s.ListSystemLogs(ctx, f)
	must(t, err)
	if len(a) != 1 || a[0].ID != 4 || !more {
		t.Fatal(a, more)
	}
	f.BeforeID = a[0].ID
	a, more, err = s.ListSystemLogs(ctx, f)
	must(t, err)
	if len(a) != 1 || a[0].ID != 1 || more {
		t.Fatal(a, more)
	}
	exec(t, s, `WITH RECURSIVE seq(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM seq WHERE x<10500)
 INSERT INTO system_logs(created_at,module,level,message) SELECT ?,'system','INFO',x FROM seq`, now)
	boundary := now - (14 * 24 * time.Hour).Milliseconds()
	exec(t, s, `INSERT INTO system_logs(created_at,module,level,message) VALUES(?,'system','INFO','boundary'),(?,'system','INFO','old')`, boundary, boundary-1)
	must(t, s.CleanupOldData(ctx, now))
	count(t, s, "system_logs", 10000)
	count(t, s, "system_logs WHERE message='old' OR id<=505", 0)
	count(t, s, "system_logs WHERE message='boundary'", 1)
	for limit, want := range map[int]int{0: 100, 500: 200, -10: 1} {
		a, more, err = s.ListSystemLogs(ctx, SystemLogFilter{Limit: limit})
		must(t, err)
		if len(a) != want || !more {
			t.Fatal(limit, len(a))
		}
	}
}

func TestV2UpgradeRollbackAndFutureVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v2.db")
	db, err := sql.Open("sqlite", path)
	must(t, err)
	_, err = db.Exec(schemaV1 + schemaV2 + `CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY); INSERT INTO schema_migrations VALUES (1),(2);
 INSERT INTO proxies(scheme,host,port,password_enc,enabled,last_test_status,last_test_at,created_at,updated_at) VALUES('http','example',123,'encrypted',0,'ok',4,2,3);
 ALTER TABLE proxies ADD COLUMN last_exit_city TEXT;`)
	must(t, err)
	s := &Store{db: db}
	if s.migrate(60) == nil {
		t.Fatal("duplicate column must fail")
	}
	count(t, s, "schema_migrations", 2)
	count(t, s, "pragma_table_info('proxies') WHERE name='last_exit_ip'", 0)
	_, err = db.Exec(`ALTER TABLE proxies DROP COLUMN last_exit_city`)
	must(t, err)
	must(t, s.migrate(60))
	must(t, s.migrate(60))
	count(t, s, "schema_migrations", 3)
	count(t, s, "sqlite_master WHERE name='idx_proxies_enabled'", 1)
	v, err := s.GetProxy(t.Context(), 1)
	must(t, err)
	if v.Enabled || v.PasswordEnc != "encrypted" || v.LastTestStage != "" || v.LastTestStatus != "ok" || *v.LastTestAt != 4 || v.LastExitIP != nil {
		t.Fatal(v)
	}
	if _, err = db.Exec(`UPDATE proxies SET last_exit_country_code='Sg'`); err == nil {
		t.Fatal("country check missing")
	}
	_, err = db.Exec(`INSERT INTO schema_migrations VALUES(4)`)
	must(t, err)
	if s.migrate(60) == nil {
		t.Fatal("future version")
	}
	must(t, db.Close())
}
func TestProxyCASAndReset(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "cas.db"))
	ctx := t.Context()
	v := model.Proxy{Scheme: "http", Host: "example", Port: 443, UpdatedAt: 7}
	id, err := s.CreateProxy(ctx, v)
	must(t, err)
	u := ProxyTestUpdate{Status: "ok", Stage: "complete", HTTPStatus: new(200), ElapsedMS: new(int64(0)), TestedAt: 6, ExitIP: new("8.8.8.8"), ExitCountry: new("美国"), ExitCountryCode: new("US"), ExitRegion: new("CA"), ExitCity: new("LA")}
	v, ok, err := s.UpdateProxyTestResultCAS(ctx, id, 7, nil, u)
	must(t, err)
	if !ok || *v.LastExitCountryCode != "US" {
		t.Fatal(v)
	}
	if _, ok, err = s.UpdateProxyTestResultCAS(ctx, id, 7, nil, u); err != nil || ok {
		t.Fatal("stale measurement")
	}
	v, ok, err = s.UpdateProxyTestResultCAS(ctx, id, 7, v.LastTestAt, u)
	must(t, err)
	if !ok || *v.LastTestAt != 7 {
		t.Fatal(v)
	}
	v.Name = "changed"
	v.Enabled = true
	must(t, s.UpdateProxy(ctx, v))
	v, ok, err = s.UpdateProxyTestResultCAS(ctx, id, 7, v.LastTestAt, u)
	must(t, err)
	if ok || *v.LastExitCity != "LA" || v.UpdatedAt != 8 {
		t.Fatal(v)
	}
	for _, f := range []func(*model.Proxy){func(v *model.Proxy) { v.Scheme = "https" }, func(v *model.Proxy) { v.Host = "other" }, func(v *model.Proxy) { v.Port++ }, func(v *model.Proxy) { v.Username = "another" }, func(v *model.Proxy) { v.PasswordEnc = "new" }, func(v *model.Proxy) { v.PasswordEnc = "" }} {
		f(&v)
		must(t, s.UpdateProxy(ctx, v))
		v, err = s.GetProxy(ctx, id)
		must(t, err)
		if v.LastTestAt != nil || v.LastTestError != "" || v.LastTestStatus != "" || v.LastTestHTTP != nil || v.LastTestMS != nil || v.LastTestStage != "" || v.LastExitIP != nil || v.LastExitCountry != nil || v.LastExitCountryCode != nil || v.LastExitRegion != nil || v.LastExitCity != nil {
			t.Fatal(v)
		}
		v, ok, err = s.UpdateProxyTestResultCAS(ctx, id, v.UpdatedAt, nil, u)
		must(t, err)
		if !ok {
			t.Fatal("CAS miss")
		}
	}
}

func TestPageOrderFiltersAndSnapshot(t *testing.T) {
	s := openTest(t, "")
	ctx := t.Context()
	exec(t, s, insertProduct, "a_b", "unknown", nil)
	exec(t, s, `INSERT INTO stock_events(product_id,revision,kind,after_json,observed_at) VALUES
        (1,1,'discovered','{}',20),(1,2,'restocked','{}',20),(1,3,'sold_out','{}',10)`)
	exec(t, s, `INSERT INTO notification_logs(category,dedupe_key,status,created_at) VALUES
        ('test','one','failed',20),('test','two','failed',20),('test','three','failed',10)`)
	exec(t, s, `INSERT INTO system_logs(created_at,level,module,message,detail_json) VALUES
        (20,'INFO','system','A_B','{}'),(20,'INFO','system','other','{"value":"a_b"}'),(10,'INFO','system','axb','{}')`)
	req := PageRequest{Page: 9, PageSize: 20}
	events, page, err := s.ListEventsPage(ctx, EventFilter{Query: "A_B"}, req)
	must(t, err)
	if *page != (PageInfo{Total: 3, Page: 1, PageSize: 20, TotalPages: 1}) || len(events) != 3 || events[0].ID != 2 || events[1].ID != 1 || events[2].ID != 3 {
		t.Fatalf("event page = %+v %+v", page, events)
	}
	notes, page, err := s.ListNotificationsPage(ctx, "test", "failed", req)
	must(t, err)
	if page.Total != 3 || len(notes) != 3 || notes[0].ID != 2 || notes[1].ID != 1 || notes[2].ID != 3 {
		t.Fatalf("notification page = %+v %+v", page, notes)
	}
	logs, page, err := s.ListSystemLogsPage(ctx, SystemLogFilter{Query: "a_b", BeforeID: 1, Limit: 1}, req)
	must(t, err)
	if page.Total != 2 || len(logs) != 2 || logs[0].ID != 2 || logs[1].ID != 1 {
		t.Fatalf("log page = %+v %+v", page, logs)
	}
	for _, invalid := range []PageRequest{{Page: 0, PageSize: 20}, {Page: 1, PageSize: -1}, {Page: 1, PageSize: 15}} {
		if _, _, err := s.ListEventsPage(ctx, EventFilter{}, invalid); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
	// A failed SELECT after counting must release the single connection.
	exec(t, s, `UPDATE stock_events SET observed_at='invalid' WHERE id=1`)
	if _, _, err := s.ListEventsPage(ctx, EventFilter{}, req); err == nil {
		t.Fatal("scan failure ignored")
	}
	if s.db.Stats().InUse != 0 {
		t.Fatal("page read leaked transaction")
	}
}

func TestErrorWatermarkAtRetentionLimit(t *testing.T) {
	s := openTest(t, "")
	exec(t, s, `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<10000)
	INSERT INTO system_logs(created_at,level,module,message) SELECT n,'INFO','system','ok' FROM seq`)
	for _, want := range []int64{0, 9999} {
		samples := 50
		if want > 0 {
			samples = 1000 // Fast primary-key lookups can take less than a Windows clock tick.
			exec(t, s, `UPDATE system_logs SET module='auth',level='ERROR',created_at=0 WHERE id=?`, want)
		}
		start := time.Now()
		for range samples {
			id, err := s.LatestErrorLogID(t.Context())
			must(t, err)
			if id != want {
				t.Fatalf("watermark %d, want %d", id, want)
			}
		}
		avg := time.Since(start) / time.Duration(samples)
		t.Logf("10000 rows, latest ERROR id %d, mean query latency %s", want, avg)
		if avg > 100*time.Millisecond {
			t.Fatalf("watermark query too slow: %s", avg)
		}
	}
}

func TestLegacySMTPAndTemplateSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	s := openTest(t, path)
	ctx := t.Context()
	for _, legacy := range []bool{false, true} {
		if legacy {
			exec(t, s, `INSERT INTO settings(key,value_json,updated_at) VALUES('smtp','{"to":["a@example.com"]}',1)`)
		}
		cfg, _, _, ok, err := s.LoadSMTPSettings(ctx)
		must(t, err)
		if cfg.TestCooldownS != 10 || ok != legacy {
			t.Fatal(cfg, ok)
		}
	}
	for _, sec := range []int{300, 10, 0} {
		must(t, s.SaveSMTPSettings(ctx, model.SMTPSettings{TestCooldownS: sec}, []byte("cipher"), []byte("nonce"), 2))
		cfg, _, _, _, err := s.LoadSMTPSettings(ctx)
		must(t, err)
		if cfg.TestCooldownS != sec {
			t.Fatal(cfg)
		}
	}
	if _, ok, err := s.LoadNotificationTemplates(ctx); ok || err != nil {
		t.Fatal(ok, err)
	}
	bundle := model.NotificationTemplates{}
	for _, key := range []string{"stock", "alert", "recovery", "test"} {
		bundle[key] = model.NotificationTemplate{Mode: "text", Subject: key, BodyText: "hello", AccentColor: "#0123ab"}
	}
	for _, ms := range []int64{3, 4} {
		must(t, s.SaveNotificationTemplates(ctx, bundle, ms))
	}
	must(t, s.Close())
	s = openTest(t, path)
	var version, ms int
	must(t, s.DB().QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version))
	must(t, s.DB().QueryRow(`SELECT updated_at FROM settings WHERE key='notification_templates'`).Scan(&ms))
	got, ok, err := s.LoadNotificationTemplates(ctx)
	must(t, err)
	cfg, ct, nonce, _, err := s.LoadSMTPSettings(ctx)
	must(t, err)
	if version != 3 || ms != 4 || !ok || !reflect.DeepEqual(got, bundle) || cfg.TestCooldownS != 0 || string(ct) != "cipher" || string(nonce) != "nonce" {
		t.Fatal(version, ms, got, cfg)
	}
}
