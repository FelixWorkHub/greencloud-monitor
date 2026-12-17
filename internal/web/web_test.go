package web

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"greencloud-monitor/internal/collector"
	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/crypto"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/notify"
	"greencloud-monitor/internal/parser"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/version"
	"greencloud-monitor/internal/watch"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock(t time.Time) *testClock { return &testClock{t: t} }

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fixtureOptions struct {
	mailerOpts []notify.Option
	poolOpts   []proxypool.Option
	noFixture  bool
}

type fixtureOption func(*fixtureOptions)

func withMailerOptions(opts ...notify.Option) fixtureOption {
	return func(o *fixtureOptions) { o.mailerOpts = append(o.mailerOpts, opts...) }
}

func withoutFixture() fixtureOption { return func(o *fixtureOptions) { o.noFixture = true } }

func withPoolOptions(opts ...proxypool.Option) fixtureOption {
	return func(o *fixtureOptions) { o.poolOpts = append(o.poolOpts, opts...) }
}

type webFixture struct {
	t        *testing.T
	st       *store.Store
	eng      *watch.Engine
	col      *collector.Collector
	mailer   *notify.Mailer
	pool     *proxypool.Pool
	cfg      config.Config
	clock    *testClock
	handler  http.Handler
	requests atomic.Int64
	parsed   *model.ParseResult
}

func newWebFixture(t *testing.T, opts ...fixtureOption) *webFixture {
	t.Helper()
	fo := &fixtureOptions{}
	for _, o := range opts {
		o(fo)
	}
	clock := newTestClock(time.Unix(1700000000, 0).UTC())
	st, err := store.Open(filepath.Join(t.TempDir(), "monitor.db"), 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ciph, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		TZ:                     "Asia/Shanghai",
		ListenAddr:             ":8080",
		DBPath:                 "unused",
		AuthEnabled:            true,
		AdminUsername:          "admin",
		AdminPassword:          "test-admin-pass-9f3a",
		DefaultIntervalSeconds: 60,
		HTTPUserAgent:          "web-test",
	}
	f := &webFixture{t: t, st: st, cfg: cfg, clock: clock}
	sysLog := syslog.New(st)
	f.eng = watch.New(st, watch.WithClock(clock.Now))
	mailerOpts := []notify.Option{notify.WithClock(clock.Now), notify.WithAllowPrivateNet(true)}
	mailerOpts = append(mailerOpts, fo.mailerOpts...)
	f.mailer = notify.New(st, ciph, cfg, mailerOpts...)
	poolOpts := []proxypool.Option{proxypool.WithClock(clock.Now), proxypool.WithLogger(sysLog)}
	poolOpts = append(poolOpts, fo.poolOpts...)
	f.pool = proxypool.New(st, ciph, cfg, poolOpts...)
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		f.requests.Add(1)
		h := make(http.Header)
		h.Set("Content-Type", "text/html")
		return &http.Response{StatusCode: http.StatusNotModified, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	f.col = collector.New(st, f.eng, cfg,
		collector.WithClock(clock.Now),
		collector.WithHTTPClient(&http.Client{Transport: rt}),
		collector.WithJitter(func(d time.Duration) time.Duration { return d }),
	)
	f.handler = NewHandler(st, f.eng, f.col, f.mailer, cfg, WithClock(clock.Now), WithProxyPool(f.pool), WithLogger(sysLog))
	if !fo.noFixture {
		f.loadFixture()
	}
	return f
}

func (f *webFixture) loadFixture() {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "budget_kvm_42.html"))
	if err != nil {
		f.t.Fatal(err)
	}
	res, err := parser.ParseWHMCS(model.DefaultSourceURL, raw)
	if err != nil {
		f.t.Fatal(err)
	}
	f.parsed = res
	now := f.clock.Now()
	if _, err := f.eng.ApplySnapshot(context.Background(), 1, res, now.UnixMilli(), watch.SnapshotMeta{NextDueAt: now.Add(60 * time.Second).UnixMilli()}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *webFixture) applyParsed(mutate func(*model.ParseResult), at time.Time) {
	f.t.Helper()
	res := *f.parsed
	products := make([]model.ParsedProduct, len(f.parsed.Products))
	copy(products, f.parsed.Products)
	res.Products = products
	if mutate != nil {
		mutate(&res)
	}
	if _, err := f.eng.ApplySnapshot(context.Background(), 1, &res, at.UnixMilli(), watch.SnapshotMeta{NextDueAt: at.Add(60 * time.Second).UnixMilli()}); err != nil {
		f.t.Fatal(err)
	}
}

type reqOption func(*http.Request)

func withoutAuth(r *http.Request) { r.Header.Del("Authorization") }

func withoutOrigin(r *http.Request) { r.Header.Del("Origin") }

func withTLS(r *http.Request) { r.TLS = &tls.ConnectionState{} }

func withBasicAuth(user, pass string) reqOption {
	return func(r *http.Request) { r.SetBasicAuth(user, pass) }
}

func withHeader(key, value string) reqOption {
	return func(r *http.Request) { r.Header.Set(key, value) }
}

func fromIP(remoteAddr string) reqOption {
	return func(r *http.Request) { r.RemoteAddr = remoteAddr }
}

func (f *webFixture) request(method, path string, body any, opts ...reqOption) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		switch b := body.(type) {
		case []byte:
			reader = bytes.NewReader(b)
		case string:
			reader = strings.NewReader(b)
		default:
			raw, err := json.Marshal(body)
			if err != nil {
				f.t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = "monitor.local"
	req.RemoteAddr = "198.51.100.10:4321"
	req.SetBasicAuth(f.cfg.AdminUsername, f.cfg.AdminPassword)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		// Browsers always send Origin on mutating same-origin fetch() calls.
		req.Header.Set("Origin", "http://"+req.Host)
	}
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return v
}

func assertSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "no-referrer",
		"Content-Security-Policy": contentSecurityPolicy,
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestStaticAssetsAndSecurityHeaders(t *testing.T) {
	f := newWebFixture(t)

	rec := f.request(http.MethodGet, "/", nil, withoutAuth)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET / unauthenticated = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != authRealm {
		t.Fatalf("WWW-Authenticate = %q, want %q", got, authRealm)
	}
	assertSecurityHeaders(t, rec)

	rec = f.request(http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("GET / Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "GreenCloud 库存监控") {
		t.Error("GET / did not serve index.html")
	}
	assertSecurityHeaders(t, rec)

	css := f.request(http.MethodGet, "/app.css", nil)
	if css.Code != http.StatusOK || css.Header().Get("Content-Type") != "text/css; charset=utf-8" || css.Body.Len() == 0 {
		t.Errorf("GET /app.css status=%d ct=%q len=%d", css.Code, css.Header().Get("Content-Type"), css.Body.Len())
	}
	js := f.request(http.MethodGet, "/app.js", nil)
	if js.Code != http.StatusOK || js.Header().Get("Content-Type") != "application/javascript; charset=utf-8" || js.Body.Len() == 0 {
		t.Errorf("GET /app.js status=%d ct=%q len=%d", js.Code, js.Header().Get("Content-Type"), js.Body.Len())
	}
	assertSecurityHeaders(t, css)
	assertSecurityHeaders(t, js)

	for _, path := range []string{"/unknown", "/api/v1/unknown", "/static/index.html", "/app.js/extra"} {
		rec = f.request(http.MethodGet, path, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "GreenCloud 库存监控") {
			t.Errorf("GET %s fell back to index.html", path)
		}
		assertSecurityHeaders(t, rec)
	}
	if f.requests.Load() != 0 {
		t.Fatalf("static serving triggered %d external requests", f.requests.Load())
	}
}

func TestAuth(t *testing.T) {
	checkHealth := func(t *testing.T, rec *httptest.ResponseRecorder) healthResponse {
		t.Helper()
		for _, key := range []string{"version", "app_version", "commit", "build_date"} {
			if strings.Contains(rec.Body.String(), `"`+key+`"`) {
				t.Errorf("unauthenticated /healthz leaked %s", key)
			}
		}
		return decodeBody[healthResponse](t, rec)
	}

	t.Run("healthz is unauthenticated and healthy", func(t *testing.T) {
		f := newWebFixture(t)
		f.col.Start(t.Context())
		waitFor(t, time.Second, func() bool { return f.col.IsHealthy(30 * time.Second) })

		rec := f.request(http.MethodGet, "/healthz", nil, withoutAuth)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		body := checkHealth(t, rec)
		if body.Status != "ok" || body.DB != "ok" || !body.SchedulerAlive || body.Time == "" {
			t.Fatalf("healthz body = %+v", body)
		}
		if _, err := time.Parse(time.RFC3339, body.Time); err != nil {
			t.Errorf("healthz time %q is not RFC3339: %v", body.Time, err)
		}
		assertSecurityHeaders(t, rec)
		if f.requests.Load() != 0 {
			t.Fatalf("healthz triggered %d external requests", f.requests.Load())
		}
	})

	t.Run("healthz reports dead scheduler", func(t *testing.T) {
		f := newWebFixture(t)
		rec := f.request(http.MethodGet, "/healthz", nil, withoutAuth)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /healthz before Start = %d, want 503", rec.Code)
		}
		body := checkHealth(t, rec)
		if body.SchedulerAlive || body.DB != "ok" {
			t.Fatalf("healthz body = %+v", body)
		}
	})

	t.Run("healthz reports db failure", func(t *testing.T) {
		f := newWebFixture(t)
		f.col.Start(t.Context())
		waitFor(t, time.Second, func() bool { return f.col.IsHealthy(30 * time.Second) })

		closed, err := store.Open(filepath.Join(t.TempDir(), "closed.db"), 60)
		if err != nil {
			t.Fatal(err)
		}
		if err := closed.Close(); err != nil {
			t.Fatal(err)
		}
		h := NewHandler(closed, f.eng, f.col, f.mailer, f.cfg, WithClock(f.clock.Now))
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.Host = "monitor.local"
		req.RemoteAddr = "198.51.100.10:4321"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /healthz with closed DB = %d, want 503", rec.Code)
		}
		body := checkHealth(t, rec)
		if body.DB != "error" || !body.SchedulerAlive {
			t.Fatalf("healthz body = %+v", body)
		}
	})

	t.Run("api requires auth and missing credentials do not lock", func(t *testing.T) {
		f := newWebFixture(t)
		rec := f.request(http.MethodGet, "/api/v1/products", nil, withoutAuth)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET products unauthenticated = %d, want 401", rec.Code)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != authRealm {
			t.Fatalf("WWW-Authenticate = %q", got)
		}
		for i := 0; i < 6; i++ {
			rec = f.request(http.MethodGet, "/api/v1/products", nil, withoutAuth)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("missing-auth attempt %d = %d, want 401", i+1, rec.Code)
			}
		}

		rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP("198.51.100.11:4321"), withBasicAuth("admin", "wrong"))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password = %d, want 401", rec.Code)
		}
		rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP("198.51.100.12:4321"), withBasicAuth("root", "test-admin-password"))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong username = %d, want 401", rec.Code)
		}
		rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP("198.51.100.13:4321"), withHeader("Authorization", "Bearer nonsense"))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("malformed Authorization = %d, want 401", rec.Code)
		}
		rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP("198.51.100.14:4321"))
		if rec.Code != http.StatusOK {
			t.Fatalf("valid Basic Auth = %d, want 200", rec.Code)
		}
	})

	t.Run("brute force lockout", func(t *testing.T) {
		f := newWebFixture(t)
		ip := "203.0.113.5:5555"
		for i := 1; i <= 4; i++ {
			rec := f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip), withBasicAuth("admin", "wrong"))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d = %d, want 401", i, rec.Code)
			}
		}
		rec := f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip), withBasicAuth("admin", "wrong"))
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("5th failed attempt = %d, want 429", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "300" {
			t.Fatalf("Retry-After = %q, want 300", got)
		}
		body := decodeBody[rateLimitResponse](t, rec)
		wantRetry := f.clock.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339)
		if body.Error == "" || body.RetryAt != wantRetry {
			t.Fatalf("lockout body = %+v, want retry_at %s", body, wantRetry)
		}

		// Even valid or missing credentials are rejected while the IP is locked.
		if rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip)); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("valid credentials while locked = %d, want 429", rec.Code)
		}
		if rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip), withoutAuth); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("missing credentials while locked = %d, want 429", rec.Code)
		}
		// Another IP is unaffected.
		if rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP("203.0.113.6:5555")); rec.Code != http.StatusOK {
			t.Fatalf("other IP while locked = %d, want 200", rec.Code)
		}

		f.clock.Advance(4*time.Minute + 59*time.Second)
		if rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip)); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("still locked at 4m59s = %d, want 429", rec.Code)
		}
		f.clock.Advance(2 * time.Second)
		if rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip)); rec.Code != http.StatusOK {
			t.Fatalf("lock expiry at 5m1s = %d, want 200", rec.Code)
		}
	})

	t.Run("failures outside one minute window do not lock", func(t *testing.T) {
		f := newWebFixture(t)
		ip := "203.0.113.7:5555"
		for i := 0; i < 4; i++ {
			rec := f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip), withBasicAuth("admin", "wrong"))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d = %d, want 401", i+1, rec.Code)
			}
		}
		f.clock.Advance(61 * time.Second)
		rec := f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip), withBasicAuth("admin", "wrong"))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure after window = %d, want 401", rec.Code)
		}
		if rec = f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip)); rec.Code != http.StatusOK {
			t.Fatalf("valid login = %d, want 200", rec.Code)
		}
	})
}

func TestAuthLimiterBurstPreservesLockout(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0))
	limiter := newAuthLimiter(clock.Now)
	s := &Server{cfg: config.Config{AuthEnabled: true}, limiter: limiter, now: clock.Now}
	handler := s.authMiddleware(http.NotFoundHandler())
	fail := func(ip string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/products", nil)
		req.RemoteAddr = ip + ":4321"
		req.SetBasicAuth("admin", "wrong")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s got HTTP %d, want %d", ip, rec.Code, want)
		}
	}
	const target = "203.0.113.5"
	for range authMaxFailures - 1 {
		fail(target, http.StatusUnauthorized)
	}
	fail(target, http.StatusTooManyRequests)
	// Make the lockout older than all the noise, still within the same second.
	clock.Advance(time.Millisecond)
	for i := range maxAuthLimiterEntries + 1024 {
		fail(fmt.Sprintf("10.0.%d.%d", i/256, i%256), http.StatusUnauthorized)
		if got, want := len(limiter.entries), min(i+2, maxAuthLimiterEntries); got != want {
			t.Fatalf("after %d distinct IPs got %d entries, want %d", i+2, got, want)
		}
	}
	fail(target, http.StatusTooManyRequests)
}

func TestAuthLimiterAllLockedEviction(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0))
	l := newAuthLimiter(clock.Now)
	l.maxEntries = 4
	for i, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"} {
		if i >= 2 {
			clock.Advance(time.Second)
		}
		for range authMaxFailures {
			l.recordFailure(ip)
		}
		if locked, _ := l.check(ip); !locked {
			t.Fatalf("%s was not locked", ip)
		}
	}
	// The first two locks expire together. Revisit both after the others
	// so the earliest expiry takes priority over the oldest request.
	clock.Advance(time.Second)
	l.check("192.0.2.2")
	clock.Advance(time.Second)
	l.check("192.0.2.1")
	for i := 1; i <= authMaxFailures; i++ {
		_, _, attempts := l.recordFailure("192.0.2.5")
		if len(l.entries) != l.maxEntries || attempts != i {
			t.Fatalf("attempt %d got %d entries and %d failures", i, len(l.entries), attempts)
		}
	}
	if l.entries["192.0.2.2"] != nil {
		t.Fatal("expected eviction of the least recently seen IP among the earliest expiring locks")
	}
}

func TestAuthLimiterEvictsOldestUnlocked(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0))
	l := newAuthLimiter(clock.Now)
	l.maxEntries = 2
	l.recordFailure("192.0.2.1")
	clock.Advance(time.Second)
	l.recordFailure("192.0.2.2")
	clock.Advance(time.Second)
	l.recordFailure("192.0.2.1")
	l.recordFailure("192.0.2.3")
	if len(l.entries) != 2 || l.entries["192.0.2.2"] != nil {
		t.Fatal("expected the oldest unlocked IP to be evicted")
	}
	if _, _, attempts := l.recordFailure("192.0.2.1"); attempts != 3 {
		t.Fatalf("retained IP has %d failures, want 3", attempts)
	}
}

func TestAuthLimiterForcesExpiryAtCapacity(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0))
	l := newAuthLimiter(clock.Now)
	l.maxEntries = 3
	l.check("192.0.2.1") // Start the periodic sweep timer.
	clock.Advance(10 * time.Second)
	l.recordFailure("192.0.2.1")
	l.recordFailure("192.0.2.2")
	clock.Advance(50 * time.Second)
	l.recordFailure("192.0.2.3") // Periodic sweep, all entries still fresh.
	clock.Advance(10 * time.Second)
	l.recordFailure("192.0.2.4")
	if len(l.entries) != 2 || l.entries["192.0.2.3"] == nil || l.entries["192.0.2.4"] == nil {
		t.Fatal("expected both expired entries to be swept and both fresh entries to remain")
	}
}

func TestAuthDisabledAllowsAnonymous(t *testing.T) {
	f := newWebFixture(t)
	cfg := f.cfg
	cfg.AuthEnabled = false
	h := NewHandler(f.st, f.eng, f.col, f.mailer, cfg, WithClock(f.clock.Now))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/products", nil)
	req.Host = "monitor.local"
	req.RemoteAddr = "198.51.100.10:4321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("anonymous GET products with AUTH_ENABLED=false = %d, want 200", rec.Code)
	}
}

func TestCSRFOrigin(t *testing.T) {
	f := newWebFixture(t)

	// GET requests are not subject to the Origin check.
	rec := f.request(http.MethodGet, "/api/v1/sources", nil, withHeader("Origin", "https://evil.example"))
	if rec.Code != http.StatusOK {
		t.Fatalf("cross-origin GET = %d, want 200", rec.Code)
	}

	// Cross-origin state-changing requests are rejected before reaching handlers.
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withHeader("Origin", "https://evil.example"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin PATCH = %d, want 403", rec.Code)
	}
	if body := decodeBody[errorResponse](t, rec); body.Error == "" {
		t.Fatal("403 response missing JSON error")
	}
	src, err := f.st.GetSource(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if src.IntervalS != 60 {
		t.Fatalf("cross-origin PATCH changed interval to %d", src.IntervalS)
	}

	if rec = f.request(http.MethodPost, "/api/v1/sources/1/refresh", nil, withHeader("Origin", "https://evil.example")); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST refresh = %d, want 403", rec.Code)
	}
	if rec = f.request(http.MethodPut, "/api/v1/settings/smtp", map[string]any{}, withHeader("Origin", "https://evil.example")); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin PUT smtp = %d, want 403", rec.Code)
	}
	if rec = f.request(http.MethodDelete, "/api/v1/sources/1", nil, withHeader("Origin", "https://evil.example")); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin DELETE = %d, want 403", rec.Code)
	}

	// Malformed, opaque, non-HTTP, and credentialed origins are rejected.
	for _, origin := range []string{
		"null",
		"file:///etc/passwd",
		"file://monitor.local/app.js",
		"javascript:alert(1)",
		"://bad",
		"https://monitor.local.evil.example",
		"http://user@monitor.local",
		"http://monitor.local@evil.example",
	} {
		rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withHeader("Origin", origin))
		if rec.Code != http.StatusForbidden {
			t.Errorf("Origin %q = %d, want 403", origin, rec.Code)
		}
	}

	// Referer mismatch is rejected when Origin is absent.
	rec = f.request(http.MethodPost, "/api/v1/sources/1/resume", nil, withoutOrigin, withHeader("Referer", "https://evil.example/page"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin Referer = %d, want 403", rec.Code)
	}

	// Same-origin Origin (host compare is case-insensitive) is accepted.
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withHeader("Origin", "https://MONITOR.LOCAL"))
	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin Origin PATCH = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if patched := decodeBody[sourceResponse](t, rec); patched.Source.IntervalS != 120 {
		t.Fatalf("PATCH interval_s = %d, want 120", patched.Source.IntervalS)
	}

	// Same-origin Referer is accepted when Origin is absent.
	rec = f.request(http.MethodPost, "/api/v1/sources/1/resume", nil, withoutOrigin, withHeader("Referer", "http://monitor.local/#settings"))
	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin Referer = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	// Default ports for the origin's scheme are normalized.
	for _, origin := range []string{"http://monitor.local:80", "https://monitor.local:443", "HTTP://Monitor.Local"} {
		rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withHeader("Origin", origin))
		if rec.Code != http.StatusOK {
			t.Errorf("same-origin Origin %q = %d, want 200 (%s)", origin, rec.Code, rec.Body.String())
		}
	}

	// Requests with neither Origin nor Referer are rejected for all mutating methods.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rec = f.request(method, "/api/v1/sources/1", nil, withoutOrigin)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s with no Origin/Referer = %d, want 403", method, rec.Code)
			continue
		}
		if body := decodeBody[errorResponse](t, rec); body.Error != "missing origin or referer header" {
			t.Errorf("%s missing Origin/Referer error = %q", method, body.Error)
		}
	}
	// Empty Origin/Referer header values count as absent.
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 90},
		withoutOrigin, withHeader("Origin", ""), withHeader("Referer", ""))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("empty Origin/Referer PATCH = %d, want 403", rec.Code)
	}
	src, err = f.st.GetSource(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if src.IntervalS != 120 {
		t.Fatalf("rejected requests changed interval to %d, want 120", src.IntervalS)
	}

	// A mismatched Origin wins even when the Referer is same-origin.
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 100},
		withHeader("Origin", "https://evil.example"), withHeader("Referer", "http://monitor.local/"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("mismatched Origin with matching Referer = %d, want 403", rec.Code)
	}

	// Sec-Fetch-Site: cross-site is rejected (case-insensitive) even with a same-origin Origin.
	for _, site := range []string{"cross-site", "Cross-Site", "CROSS-SITE"} {
		rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 100}, withHeader("Sec-Fetch-Site", site))
		if rec.Code != http.StatusForbidden {
			t.Errorf("Sec-Fetch-Site %q = %d, want 403", site, rec.Code)
		}
	}
	rec = f.request(http.MethodPost, "/api/v1/sources/1/resume", nil,
		withoutOrigin, withHeader("Sec-Fetch-Site", "cross-site"), withHeader("Referer", "http://monitor.local/"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("Sec-Fetch-Site cross-site with same-origin Referer = %d, want 403", rec.Code)
	}
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 110}, withHeader("Sec-Fetch-Site", "same-origin"))
	if rec.Code != http.StatusOK {
		t.Fatalf("Sec-Fetch-Site same-origin PATCH = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	// Over TLS, HTTP origins are rejected (prevents HTTP->HTTPS downgrade CSRF).
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withTLS, withHeader("Origin", "http://monitor.local"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("TLS request with HTTP Origin = %d, want 403", rec.Code)
	}
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withTLS, withHeader("Origin", "http://monitor.local:80"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("TLS request with HTTP default-port Origin = %d, want 403", rec.Code)
	}
	rec = f.request(http.MethodPost, "/api/v1/sources/1/resume", nil, withTLS, withoutOrigin, withHeader("Referer", "http://monitor.local/"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("TLS request with HTTP Referer = %d, want 403", rec.Code)
	}
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withTLS, withHeader("Origin", "https://monitor.local"))
	if rec.Code != http.StatusOK {
		t.Fatalf("TLS request with HTTPS Origin = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120}, withTLS, withHeader("Origin", "https://monitor.local:443"))
	if rec.Code != http.StatusOK {
		t.Fatalf("TLS request with HTTPS default-port Origin = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	rec = f.request(http.MethodPost, "/api/v1/sources/1/resume", nil, withTLS, withoutOrigin, withHeader("Referer", "https://monitor.local/"))
	if rec.Code != http.StatusOK {
		t.Fatalf("TLS request with HTTPS Referer = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	rec = f.request(http.MethodPost, "/api/v1/sources/1/resume", nil, withTLS, withoutOrigin)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("TLS request with no Origin/Referer = %d, want 403", rec.Code)
	}
}

func TestProductsAPIAndETag(t *testing.T) {
	f := newWebFixture(t)
	rec := f.request(http.MethodGet, "/api/v1/products", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET products = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	etag := rec.Header().Get("ETag")
	if len(etag) < 10 || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q, want quoted hash", etag)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}
	if f.requests.Load() != 0 {
		t.Fatalf("GET products triggered %d external requests", f.requests.Load())
	}

	typed := decodeBody[productsResponse](t, rec)
	if _, err := time.Parse(time.RFC3339, typed.ServerTime); err != nil {
		t.Errorf("server_time %q is not RFC3339: %v", typed.ServerTime, err)
	}
	if typed.SMTPConfigured {
		t.Error("smtp_configured = true before SMTP setup")
	}
	if typed.Source.ID != 1 || typed.Source.Health != "healthy" || !typed.Source.Enabled || typed.Source.IntervalS != 60 ||
		typed.Source.Stale || typed.Source.PausedReason != "" || typed.Source.HostPausedReason != "" || typed.Source.HostNotBefore != nil ||
		typed.Source.LastValidCount == nil || *typed.Source.LastValidCount != 42 || typed.Source.LastHTTP == nil || *typed.Source.LastHTTP != 200 {
		t.Fatalf("source DTO = %+v", typed.Source)
	}
	if typed.Stats != (statsDTO{Total: 42, OutOfStock: 41, Unmetered: 1}) {
		t.Fatalf("stats = %+v", typed.Stats)
	}
	if len(typed.Products) != 42 {
		t.Fatalf("products length = %d, want 42", len(typed.Products))
	}

	byExt := make(map[string]productDTO, len(typed.Products))
	for _, p := range typed.Products {
		byExt[p.ExternalID] = p
	}
	p1245, ok := byExt["1245"]
	if !ok {
		t.Fatal("product 1245 missing")
	}
	if p1245.StockState != model.StockStateUnmetered || p1245.Qty != nil ||
		p1245.LocationDisplay != "Coventry, UK" || p1245.LocationKey != "coventry, uk" ||
		p1245.RAMMB == nil || *p1245.RAMMB != 8192 || p1245.Cores == nil || *p1245.Cores != 4 ||
		p1245.DiskGB == nil || *p1245.DiskGB != 60 ||
		p1245.CPUText != "4 cores @ Intel E5v4" || p1245.RAMText != "8192MB" ||
		p1245.DiskText != "60GB SSD RAID-10" || p1245.BandwidthText != "8TB" ||
		p1245.PriceRaw != "$45.00 USD" || p1245.PriceMinor == nil || *p1245.PriceMinor != 4500 ||
		p1245.Currency != "USD" || p1245.Cycle != "annual" || p1245.CycleRaw != "Annually" ||
		p1245.Slug != "budgetkvmcuk-3" || p1245.OrderURL != model.DefaultSourceURL+"/budgetkvmcuk-3" ||
		p1245.Presence != model.PresenceActive || p1245.Stale || p1245.Revision < 1 || p1245.Watch != defaultWatchDTO() {
		t.Fatalf("product 1245 = %+v", p1245)
	}
	if len(p1245.Features) == 0 || len(p1245.Notes) == 0 || !strings.Contains(strings.Join(p1245.Notes, " "), "No refund") {
		t.Fatalf("product 1245 features=%v notes=%v", p1245.Features, p1245.Notes)
	}
	if p2125 := byExt["2125"]; p2125.LocationDisplay != "Ogden, UT" || p2125.LocationKey != "ogden, ut" {
		t.Fatalf("product 2125 location = %q / %q", p2125.LocationDisplay, p2125.LocationKey)
	}
	if p1331 := byExt["1331"]; p1331.CPUText != "2 core @ E5v4" || p1331.Cores == nil || *p1331.Cores != 2 {
		t.Fatalf("product 1331 cpu = %q cores=%v", p1331.CPUText, p1331.Cores)
	}
	if p2623 := byExt["2623"]; p2623.StockState != model.StockStateOutOfStock || p2623.Qty == nil || *p2623.Qty != 0 {
		t.Fatalf("product 2623 stock = %q qty=%v", p2623.StockState, p2623.Qty)
	}

	// Required JSON keys and explicit nulls must be present for the frontend.
	var raw struct {
		Products []map[string]json.RawMessage `json:"products"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	requiredKeys := []string{
		"id", "source_id", "external_id", "name", "slug", "order_url", "price_raw", "price_minor", "currency",
		"cycle_raw", "cycle", "location_display", "location_key", "ram_mb", "cores", "disk_gb", "cpu_text",
		"ram_text", "disk_text", "bandwidth_text", "features", "notes", "stock_state", "qty", "qty_raw",
		"parse_reason", "last_numeric_qty", "presence", "identity_suspect", "stale", "first_seen_at",
		"last_seen_at", "changed_at", "revision", "watch",
	}
	for _, k := range requiredKeys {
		if _, ok := raw.Products[0][k]; !ok {
			t.Errorf("product JSON missing key %q", k)
		}
	}
	for _, m := range raw.Products {
		if string(m["external_id"]) == `"1245"` {
			if string(m["qty"]) != "null" {
				t.Errorf("product 1245 qty JSON = %s, want null", m["qty"])
			}
			if _, ok := m["watch"]; !ok || string(m["watch"]) == "null" {
				t.Errorf("product 1245 watch JSON = %s, want object", m["watch"])
			}
		}
	}

	// ETag revalidation returns 304 with an empty body.
	rec304 := f.request(http.MethodGet, "/api/v1/products", nil, withHeader("If-None-Match", etag))
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Errorf("304 body length = %d, want 0", rec304.Body.Len())
	}
	if rec304.Header().Get("ETag") != etag || rec304.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("304 headers ETag=%q Cache-Control=%q", rec304.Header().Get("ETag"), rec304.Header().Get("Cache-Control"))
	}
	assertSecurityHeaders(t, rec304)

	// Advancing the clock changes server_time but not the ETag while data is unchanged.
	f.clock.Advance(5 * time.Second)
	recStable := f.request(http.MethodGet, "/api/v1/products", nil, withHeader("If-None-Match", etag))
	if recStable.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match after clock advance = %d, want 304", recStable.Code)
	}
	recWeak := f.request(http.MethodGet, "/api/v1/products", nil, withHeader("If-None-Match", `"other", W/`+etag))
	if recWeak.Code != http.StatusNotModified {
		t.Fatalf("weak/list If-None-Match = %d, want 304", recWeak.Code)
	}
	recFresh := f.request(http.MethodGet, "/api/v1/products", nil)
	if recFresh.Code != http.StatusOK || recFresh.Header().Get("ETag") != etag {
		t.Fatalf("fresh GET after clock advance = %d etag=%q, want 200 with stable etag %q", recFresh.Code, recFresh.Header().Get("ETag"), etag)
	}
	if fresh := decodeBody[productsResponse](t, recFresh); fresh.ServerTime == typed.ServerTime {
		t.Errorf("server_time did not advance: %q", fresh.ServerTime)
	}

	// Changing watch state changes the payload and therefore the ETag.
	p2623 := byExt["2623"]
	recPut := f.request(http.MethodPut, fmt.Sprintf("/api/v1/products/%d/watch", p2623.ID), watch.DirectWatchInput{Enabled: true, MinQty: 1, NotifyCurrent: true, CooldownS: 1800})
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT watch = %d (%s)", recPut.Code, recPut.Body.String())
	}
	recChanged := f.request(http.MethodGet, "/api/v1/products", nil, withHeader("If-None-Match", etag))
	if recChanged.Code != http.StatusOK {
		t.Fatalf("If-None-Match after watch change = %d, want 200", recChanged.Code)
	}
	if recChanged.Header().Get("ETag") == etag {
		t.Fatal("ETag did not change after watch mutation")
	}
}

func TestWatchPut(t *testing.T) {
	f := newWebFixture(t)
	items, err := f.st.ListProductsWithWatch(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var p2623 store.ProductWithWatch
	for _, it := range items {
		if it.ExternalID == "2623" {
			p2623 = it
		}
	}
	if p2623.ID == 0 {
		t.Fatal("product 2623 not found")
	}
	path := fmt.Sprintf("/api/v1/products/%d/watch", p2623.ID)

	rec := f.request(http.MethodPut, path, map[string]any{
		"enabled": true, "min_qty": 2, "notify_current": true, "notify_increase": true,
		"notify_sold_out": true, "notify_unmetered": true, "cooldown_s": 900, "acknowledge_identity": false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT watch = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	body := decodeBody[putWatchResponse](t, rec)
	if body.Watch.RuleID <= 0 || !body.Watch.Enabled || body.Watch.MinQty != 2 || !body.Watch.NotifyCurrent ||
		!body.Watch.NotifyIncrease || !body.Watch.NotifySoldOut || !body.Watch.NotifyUnmetered || body.Watch.CooldownS != 900 {
		t.Fatalf("watch response = %+v", body.Watch)
	}
	if body.EnqueuedImmediate {
		t.Fatal("out-of-stock product must not enqueue an immediate alert")
	}

	// The products payload reflects the saved rule and watched count.
	rec = f.request(http.MethodGet, "/api/v1/products", nil)
	products := decodeBody[productsResponse](t, rec)
	if products.Stats.Watched != 1 {
		t.Fatalf("stats.watched = %d, want 1", products.Stats.Watched)
	}
	found := false
	for _, p := range products.Products {
		if p.ID == p2623.ID {
			found = true
			if p.Watch.RuleID != body.Watch.RuleID || !p.Watch.Enabled || p.Watch.MinQty != 2 || !p.Watch.NotifySoldOut || p.Watch.CooldownS != 900 {
				t.Fatalf("product watch DTO = %+v", p.Watch)
			}
		}
	}
	if !found {
		t.Fatal("product missing from products payload")
	}

	// Disabling keeps the rule (and its ID) persisted.
	rec = f.request(http.MethodPut, path, watch.DirectWatchInput{Enabled: false, MinQty: 2, NotifyCurrent: true, NotifyIncrease: true, NotifySoldOut: true, NotifyUnmetered: true, CooldownS: 900})
	if rec.Code != http.StatusOK {
		t.Fatalf("disable watch = %d, want 200", rec.Code)
	}
	disabled := decodeBody[putWatchResponse](t, rec)
	if disabled.Watch.Enabled || disabled.Watch.RuleID != body.Watch.RuleID {
		t.Fatalf("disabled watch = %+v", disabled.Watch)
	}

	// Validation errors.
	for _, tc := range []struct {
		name string
		body any
	}{
		{"min_qty zero", watch.DirectWatchInput{Enabled: true, MinQty: 0}},
		{"negative cooldown", watch.DirectWatchInput{Enabled: true, MinQty: 1, CooldownS: -1}},
		{"malformed json", `{"enabled":`},
		{"unknown field", map[string]any{"enabled": true, "min_qty": 1, "bogus": 1}},
		{"wrong type", `{"enabled":"yes","min_qty":1}`},
	} {
		rec := f.request(http.MethodPut, path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", tc.name, rec.Code)
		}
	}
	if rec = f.request(http.MethodPut, "/api/v1/products/999999/watch", watch.DirectWatchInput{Enabled: true, MinQty: 1}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown product = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodPut, "/api/v1/products/not-a-number/watch", watch.DirectWatchInput{Enabled: true, MinQty: 1}); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid product id = %d, want 400", rec.Code)
	}

	// Request body size limit (1 MiB).
	huge := append([]byte(`{"enabled":true,"min_qty":1,"cooldown_s":0,"pad":"`), bytes.Repeat([]byte("a"), 1<<20)...)
	huge = append(huge, []byte(`"}`)...)
	if rec = f.request(http.MethodPut, path, huge); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body = %d, want 413", rec.Code)
	}
}

func TestEventsPaginationAndFilters(t *testing.T) {
	f := newWebFixture(t)
	rec := f.request(http.MethodGet, "/api/v1/events?limit=10", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET events = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	page := decodeBody[eventsResponse](t, rec)
	if len(page.Events) != 10 || page.NextCursor == "" {
		t.Fatalf("first page len=%d next_cursor=%q", len(page.Events), page.NextCursor)
	}
	first := page.Events[0]
	if first.Kind != model.EventDiscovered || first.ExternalID == "" || first.ProductName == "" || first.Revision != 1 || first.ProductID == 0 {
		t.Fatalf("first event = %+v", first)
	}
	if string(first.Before) != "null" {
		t.Fatalf("discovered event before = %s, want null", first.Before)
	}
	var after map[string]any
	if err := json.Unmarshal(first.After, &after); err != nil || len(after) == 0 {
		t.Fatalf("discovered event after = %s (err=%v)", first.After, err)
	}
	if _, err := time.Parse(time.RFC3339, first.ObservedAt); err != nil {
		t.Errorf("observed_at %q is not RFC3339: %v", first.ObservedAt, err)
	}

	// Raw event keys.
	var rawEvents struct {
		Events []map[string]json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawEvents); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "product_id", "external_id", "product_name", "revision", "kind", "before", "after", "observed_at"} {
		if _, ok := rawEvents.Events[0][k]; !ok {
			t.Errorf("event JSON missing key %q", k)
		}
	}

	// Walk every page: no duplicates, all 42 discovered events covered.
	seen := make(map[int64]bool)
	for _, e := range page.Events {
		if seen[e.ID] {
			t.Fatalf("duplicate event %d", e.ID)
		}
		seen[e.ID] = true
	}
	cursor := page.NextCursor
	for pages := 1; cursor != ""; pages++ {
		if pages > 10 {
			t.Fatal("pagination did not terminate")
		}
		rec := f.request(http.MethodGet, "/api/v1/events?limit=10&cursor="+cursor, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET events cursor=%s = %d", cursor, rec.Code)
		}
		p := decodeBody[eventsResponse](t, rec)
		for _, e := range p.Events {
			if seen[e.ID] {
				t.Fatalf("duplicate event %d across pages", e.ID)
			}
			seen[e.ID] = true
		}
		cursor = p.NextCursor
	}
	if len(seen) != 42 {
		t.Fatalf("paginated events = %d, want 42", len(seen))
	}

	// Exact page size must not report a next cursor.
	rec = f.request(http.MethodGet, "/api/v1/events?limit=42", nil)
	all := decodeBody[eventsResponse](t, rec)
	if len(all.Events) != 42 || all.NextCursor != "" {
		t.Fatalf("limit=42 len=%d next_cursor=%q", len(all.Events), all.NextCursor)
	}

	// Apply a second snapshot where one product restocks.
	const targetExt = "2623"
	f.applyParsed(func(res *model.ParseResult) {
		for i := range res.Products {
			if res.Products[i].ExternalID == targetExt {
				q := 3
				res.Products[i].StockState = model.StockStateInStock
				res.Products[i].Qty = &q
				res.Products[i].QtyRaw = "3 Available"
			}
		}
	}, f.clock.Now().Add(time.Minute))

	items, err := f.st.ListProductsWithWatch(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var targetID int64
	for _, it := range items {
		if it.ExternalID == targetExt {
			targetID = it.ID
		}
	}
	rec = f.request(http.MethodGet, fmt.Sprintf("/api/v1/events?product_id=%d", targetID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET events by product = %d", rec.Code)
	}
	productEvents := decodeBody[eventsResponse](t, rec)
	if len(productEvents.Events) != 2 {
		t.Fatalf("product events = %d, want 2", len(productEvents.Events))
	}
	if productEvents.Events[0].Kind != model.EventRestocked || productEvents.Events[1].Kind != model.EventDiscovered {
		t.Fatalf("product event kinds = %q, %q", productEvents.Events[0].Kind, productEvents.Events[1].Kind)
	}
	if string(productEvents.Events[0].Before) == "null" || string(productEvents.Events[0].After) == "null" {
		t.Fatalf("restocked before/after = %s / %s", productEvents.Events[0].Before, productEvents.Events[0].After)
	}
	var beforeSnap map[string]any
	if err := json.Unmarshal(productEvents.Events[0].Before, &beforeSnap); err != nil {
		t.Fatal(err)
	}
	if beforeSnap["stock_state"] != model.StockStateOutOfStock {
		t.Fatalf("restocked before stock_state = %v", beforeSnap["stock_state"])
	}

	rec = f.request(http.MethodGet, "/api/v1/events?kind=restocked", nil)
	restocked := decodeBody[eventsResponse](t, rec)
	if len(restocked.Events) != 1 || restocked.Events[0].Kind != model.EventRestocked {
		t.Fatalf("kind=restocked events = %+v", restocked.Events)
	}

	rec = f.request(http.MethodGet, "/api/v1/events?kind=missing", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"events":[]`) || !strings.Contains(rec.Body.String(), `"next_cursor":""`) {
		t.Fatalf("empty events payload = %s", rec.Body.String())
	}

	for _, qs := range []string{"limit=0", "limit=abc", "product_id=x", "cursor=-1"} {
		rec := f.request(http.MethodGet, "/api/v1/events?"+qs, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("events?%s = %d, want 400", qs, rec.Code)
		}
	}
	if rec = f.request(http.MethodGet, "/api/v1/events?limit=9999", nil); rec.Code != http.StatusOK {
		t.Errorf("events?limit=9999 = %d, want 200", rec.Code)
	}
}

func TestSourcesAPIAndResume(t *testing.T) {
	f := newWebFixture(t)
	rec := f.request(http.MethodGet, "/api/v1/sources", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sources = %d, want 200", rec.Code)
	}
	list := decodeBody[sourcesResponse](t, rec)
	if len(list.Sources) != 1 {
		t.Fatalf("sources length = %d, want 1", len(list.Sources))
	}
	src := list.Sources[0]
	if src.ID != 1 || src.URL != model.DefaultSourceURL || src.Host != model.DefaultSourceHost || src.Title != "Budget KVM Sale" ||
		!src.Enabled || src.IntervalS != 60 || src.Health != "healthy" || src.Stale || src.PausedReason != "" ||
		src.HostNotBefore != nil || src.HostPausedReason != "" || src.ConsecutiveFailures != 0 ||
		src.LastValidCount == nil || *src.LastValidCount != 42 || src.LastHTTP == nil || *src.LastHTTP != 200 ||
		src.LastValidatedAt == nil || src.LastAttemptAt == nil || src.LastBodyAt == nil {
		t.Fatalf("source DTO = %+v", src)
	}
	if _, err := time.Parse(time.RFC3339, src.NextDueAt); err != nil {
		t.Errorf("next_due_at %q is not RFC3339: %v", src.NextDueAt, err)
	}

	// Validation and errors.
	for _, body := range []any{
		map[string]any{"interval_s": 29},
		map[string]any{"interval_s": 3601},
		map[string]any{"interval_s": 0},
		`{"interval_s":`,
		map[string]any{"unknown": true},
	} {
		rec := f.request(http.MethodPatch, "/api/v1/sources/1", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("PATCH body %v = %d, want 400", body, rec.Code)
		}
	}
	if rec = f.request(http.MethodPatch, "/api/v1/sources/999", map[string]any{"interval_s": 60}); rec.Code != http.StatusNotFound {
		t.Errorf("PATCH unknown source = %d, want 404", rec.Code)
	}

	// Update both fields; disabling maps to health "disabled".
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"enabled": false, "interval_s": 30})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH source = %d (%s)", rec.Code, rec.Body.String())
	}
	patched := decodeBody[sourceResponse](t, rec)
	if patched.Source.Enabled || patched.Source.IntervalS != 30 || patched.Source.Health != "disabled" {
		t.Fatalf("patched source = %+v", patched.Source)
	}
	rec = f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"enabled": true, "interval_s": 120})
	if rec.Code != http.StatusOK {
		t.Fatalf("re-enable source = %d", rec.Code)
	}
	patched = decodeBody[sourceResponse](t, rec)
	if !patched.Source.Enabled || patched.Source.IntervalS != 120 || patched.Source.Health != "healthy" {
		t.Fatalf("re-enabled source = %+v", patched.Source)
	}

	// Paused source + host limit surface in the DTO.
	now := f.clock.Now()
	notBefore := now.Add(2 * time.Minute).UnixMilli()
	if err := f.st.UpsertHostLimit(t.Context(), model.HostLimit{Host: model.DefaultSourceHost, NotBefore: notBefore, RateLimitCount: 3, PausedReason: "rate_limited_3x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB().ExecContext(t.Context(), `UPDATE sources SET paused_reason='rate_limited_3x',consecutive_failures=3 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	rec = f.request(http.MethodGet, "/api/v1/sources", nil)
	paused := decodeBody[sourcesResponse](t, rec).Sources[0]
	if paused.Health != "paused" || paused.PausedReason != "rate_limited_3x" || paused.HostPausedReason != "rate_limited_3x" ||
		paused.ConsecutiveFailures != 3 || paused.HostNotBefore == nil || *paused.HostNotBefore != model.FormatRFC3339Ms(notBefore) {
		t.Fatalf("paused source DTO = %+v", paused)
	}

	// Resume clears pauses but preserves the host deadline (Retry-After).
	rec = f.request(http.MethodPost, "/api/v1/sources/1/resume", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST resume = %d (%s)", rec.Code, rec.Body.String())
	}
	resumed := decodeBody[sourceResponse](t, rec)
	if resumed.Source.PausedReason != "" || resumed.Source.HostPausedReason != "" || resumed.Source.ConsecutiveFailures != 0 ||
		resumed.Source.Health != "healthy" || resumed.Source.HostNotBefore == nil || *resumed.Source.HostNotBefore != model.FormatRFC3339Ms(notBefore) {
		t.Fatalf("resumed source DTO = %+v", resumed.Source)
	}
	if rec = f.request(http.MethodPost, "/api/v1/sources/999/resume", nil); rec.Code != http.StatusNotFound {
		t.Errorf("resume unknown source = %d, want 404", rec.Code)
	}
}

func TestSourceRefresh(t *testing.T) {
	f := newWebFixture(t)
	rec := f.request(http.MethodPost, "/api/v1/sources/1/refresh", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST refresh = %d, want 202 (%s)", rec.Code, rec.Body.String())
	}
	accepted := decodeBody[refreshResponse](t, rec)
	if accepted.Status != "running" || accepted.RunID == "" {
		t.Fatalf("refresh response = %+v", accepted)
	}

	// The manual run executes asynchronously; wait for the mock 304 to be recorded.
	waitFor(t, 2*time.Second, func() bool {
		s, err := f.st.GetSource(context.Background(), 1)
		return err == nil && s.LastHTTP != nil && *s.LastHTTP == http.StatusNotModified
	})
	if got := f.requests.Load(); got != 1 {
		t.Fatalf("fetch requests = %d, want 1", got)
	}

	// An immediate second refresh is rejected by the 30s host floor.
	rec = f.request(http.MethodPost, "/api/v1/sources/1/refresh", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("immediate refresh = %d, want 429 (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "30" {
		t.Fatalf("Retry-After = %q, want 30", got)
	}
	limited := decodeBody[refreshRateLimitResponse](t, rec)
	wantRetry := f.clock.Now().Add(30 * time.Second).UTC().Format(time.RFC3339)
	if limited.Error != "刷新冷却中，请稍后再试" || limited.RetryAfter != wantRetry || limited.RetryAfterSeconds != 30 {
		t.Fatalf("rate limit body = %+v, want retry_after %s seconds 30", limited, wantRetry)
	}

	// Advancing past the floor allows another refresh.
	f.clock.Advance(31 * time.Second)
	t1 := f.clock.Now()
	rec = f.request(http.MethodPost, "/api/v1/sources/1/refresh", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("refresh after floor = %d, want 202 (%s)", rec.Code, rec.Body.String())
	}
	waitFor(t, 2*time.Second, func() bool {
		s, err := f.st.GetSource(context.Background(), 1)
		return err == nil && s.LastAttemptAt != nil && *s.LastAttemptAt == t1.UnixMilli()
	})
	if got := f.requests.Load(); got != 2 {
		t.Fatalf("fetch requests = %d, want 2", got)
	}

	// Paused sources are rejected with 409.
	if _, err := f.st.DB().ExecContext(t.Context(), `UPDATE sources SET paused_reason='http_403' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	rec = f.request(http.MethodPost, "/api/v1/sources/1/refresh", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("paused refresh = %d, want 409", rec.Code)
	}
	if body := decodeBody[errorResponse](t, rec); body.Error == "" {
		t.Fatal("409 response missing JSON error")
	}

	if rec = f.request(http.MethodPost, "/api/v1/sources/999/refresh", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown source refresh = %d, want 404", rec.Code)
	}
}

type smtpTestServer struct {
	addr      string
	tlsConfig *tls.Config
	messages  chan []byte
}

func startTestSMTPServer(t *testing.T) *smtpTestServer {
	t.Helper()
	certSrv := httptest.NewTLSServer(nil)
	cert := certSrv.Certificate()
	certs := certSrv.TLS.Certificates
	certSrv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	messages := make(chan []byte, 8)
	serverTLS := &tls.Config{Certificates: certs, MinVersion: tls.VersionTLS12}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSMTPTestConn(conn, serverTLS, messages)
		}
	}()
	return &smtpTestServer{
		addr:      ln.Addr().String(),
		tlsConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		messages:  messages,
	}
}

func serveSMTPTestConn(raw net.Conn, tc *tls.Config, messages chan<- []byte) {
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	conn := tls.Server(raw, tc)
	if err := conn.Handshake(); err != nil {
		return
	}
	defer conn.Close()
	r := textproto.NewReader(bufio.NewReader(conn))
	fmt.Fprint(conn, "220 localhost test ESMTP\r\n")
	for {
		line, err := r.ReadLine()
		if err != nil {
			return
		}
		cmd, _, _ := strings.Cut(line, " ")
		switch strings.ToUpper(cmd) {
		case "EHLO", "HELO":
			fmt.Fprint(conn, "250-localhost\r\n250 OK\r\n")
		case "MAIL", "RCPT":
			fmt.Fprint(conn, "250 OK\r\n")
		case "DATA":
			fmt.Fprint(conn, "354 End data with <CR><LF>.<CR><LF>\r\n")
			body, err := r.ReadDotBytes()
			if err != nil {
				return
			}
			messages <- body
			fmt.Fprint(conn, "250 OK queued\r\n")
		case "QUIT":
			fmt.Fprint(conn, "221 Bye\r\n")
			return
		default:
			fmt.Fprint(conn, "250 OK\r\n")
		}
	}
}

func TestSMTPConfigAndTestEmail(t *testing.T) {
	srv := startTestSMTPServer(t)
	f := newWebFixture(t, withMailerOptions(notify.WithTLSConfig(srv.tlsConfig)))

	rec := f.request(http.MethodGet, "/api/v1/settings/smtp", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET smtp = %d, want 200", rec.Code)
	}
	dto := decodeBody[model.SMTPSettingsDTO](t, rec)
	if dto.TestCooldownS != 10 || dto.Configured || dto.PasswordSet || dto.Host != "" || len(dto.EnvLocked) != 7 {
		t.Fatalf("initial SMTP DTO = %+v", dto)
	}

	// Testing before configuring returns 400 ok:false and consumes the default cooldown slot.
	rec = f.request(http.MethodPost, "/api/v1/settings/smtp/test", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST smtp test before config = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	failed := decodeBody[testEmailResponse](t, rec)
	if failed.OK || failed.Error == "" {
		t.Fatalf("failed test email body = %+v", failed)
	}
	rec = f.request(http.MethodPost, "/api/v1/settings/smtp/test", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second smtp test = %d, want 429 (%s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 response missing Retry-After")
	}
	if limited := decodeBody[rateLimitResponse](t, rec); !strings.Contains(limited.Error, "10 秒") || limited.RetryAt == "" {
		t.Fatalf("smtp rate limit body = %+v", limited)
	}
	f.clock.Advance(61 * time.Second)

	host, portStr, err := net.SplitHostPort(srv.addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}

	// Invalid configurations are rejected with 400.
	for _, body := range []map[string]any{
		{"host": "https://bad", "port": 465, "tls_mode": "implicit_tls", "from": "a@example.org", "to": "b@example.net"},
		{"host": host, "port": 0, "tls_mode": "implicit_tls", "from": "a@example.org", "to": "b@example.net"},
		{"host": host, "port": port, "tls_mode": "plaintext", "from": "a@example.org", "to": "b@example.net"},
		{"host": host, "port": port, "tls_mode": "implicit_tls", "from": "not-an-email", "to": "b@example.net"},
	} {
		rec := f.request(http.MethodPut, "/api/v1/settings/smtp", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("invalid SMTP config %v = %d, want 400", body, rec.Code)
		}
	}
	if rec = f.request(http.MethodPut, "/api/v1/settings/smtp", `{"host":`); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed SMTP body = %d, want 400", rec.Code)
	}

	// Save a valid config; the password must never be echoed or stored in plaintext.
	const smtpPassword = "test-smtp-pass-7c1d"
	payload := map[string]any{
		"host": host, "port": port, "tls_mode": "implicit_tls", "username": "",
		"password": smtpPassword, "clear_password": false, "from": "user@example.org", "to": "user@example.net",
	}
	rec = f.request(http.MethodPut, "/api/v1/settings/smtp", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT smtp = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), smtpPassword) {
		t.Fatal("PUT SMTP response leaked plaintext password")
	}
	var rawSMTP map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rawSMTP); err != nil {
		t.Fatal(err)
	}
	if _, hasPassword := rawSMTP["password"]; hasPassword {
		t.Fatal("PUT SMTP response contains top-level password key")
	}
	saved := decodeBody[model.SMTPSettingsDTO](t, rec)
	if !saved.Configured || !saved.PasswordSet || saved.Host != host || saved.Port != port ||
		saved.TLSMode != "implicit_tls" || saved.From != "user@example.org" || saved.To != "user@example.net" {
		t.Fatalf("saved SMTP DTO = %+v", saved)
	}
	var ciphertext, nonce []byte
	if err := f.st.DB().QueryRowContext(t.Context(), `SELECT ciphertext,nonce FROM settings WHERE key='smtp'`).Scan(&ciphertext, &nonce); err != nil {
		t.Fatal(err)
	}
	if len(ciphertext) == 0 || len(nonce) == 0 || bytes.Contains(ciphertext, []byte(smtpPassword)) {
		t.Fatal("SMTP password not encrypted at rest")
	}

	// GET returns the masked DTO without the password.
	rec = f.request(http.MethodGet, "/api/v1/settings/smtp", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), smtpPassword) {
		t.Fatalf("GET smtp = %d body=%s", rec.Code, rec.Body.String())
	}
	got := decodeBody[model.SMTPSettingsDTO](t, rec)
	if !got.Configured || !got.PasswordSet {
		t.Fatalf("GET smtp DTO = %+v", got)
	}

	// Saving with an empty password preserves the stored secret.
	payload["password"] = ""
	rec = f.request(http.MethodPut, "/api/v1/settings/smtp", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT smtp empty password = %d (%s)", rec.Code, rec.Body.String())
	}
	if kept := decodeBody[model.SMTPSettingsDTO](t, rec); !kept.PasswordSet {
		t.Fatal("empty password save cleared stored password")
	}

	// Products payload reports smtp_configured.
	rec = f.request(http.MethodGet, "/api/v1/products", nil)
	if products := decodeBody[productsResponse](t, rec); !products.SMTPConfigured {
		t.Fatal("smtp_configured = false after saving SMTP settings")
	}

	// Sending a test email succeeds against the local SMTP server.
	rec = f.request(http.MethodPost, "/api/v1/settings/smtp/test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST smtp test = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	okResp := decodeBody[testEmailResponse](t, rec)
	if !okResp.OK || okResp.Message != "测试邮件已由 SMTP 服务器接收，请检查收件箱及垃圾箱。" {
		t.Fatalf("test email response = %+v", okResp)
	}
	select {
	case msg := <-srv.messages:
		if !bytes.Contains(msg, []byte("Subject:")) {
			t.Errorf("delivered message missing headers: %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SMTP server did not receive the test message")
	}

	// Second test within the default cooldown is rate limited with retry_at and Retry-After.
	rec = f.request(http.MethodPost, "/api/v1/settings/smtp/test", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("immediate second test email = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "10" {
		t.Errorf("Retry-After = %q, want 10", got)
	}
	limited := decodeBody[rateLimitResponse](t, rec)
	wantRetry := f.clock.Now().Add(10 * time.Second).UTC().Format(time.RFC3339)
	if !strings.Contains(limited.Error, "10 秒") || limited.RetryAt != wantRetry {
		t.Fatalf("rate limit body = %+v, want retry_at %s", limited, wantRetry)
	}
}

func TestSMTPTestEmailFailure(t *testing.T) {
	// Reserve then release a loopback port so the SMTP dial fails fast.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	f := newWebFixture(t)
	rec := f.request(http.MethodPut, "/api/v1/settings/smtp", map[string]any{
		"host": host, "port": port, "tls_mode": "implicit_tls", "username": "", "password": "pw",
		"clear_password": false, "from": "user@example.org", "to": "user@example.net",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT smtp = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = f.request(http.MethodPost, "/api/v1/settings/smtp/test", nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("test email to closed port = %d, want 502 (%s)", rec.Code, rec.Body.String())
	}
	body := decodeBody[testEmailResponse](t, rec)
	if body.OK || body.Error == "" {
		t.Fatalf("502 body = %+v", body)
	}
}

func TestNotificationsAPI(t *testing.T) {
	f := newWebFixture(t)
	rec := f.request(http.MethodGet, "/api/v1/notifications", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"notifications":[]`) {
		t.Fatalf("empty notifications = %d %s", rec.Code, rec.Body.String())
	}

	now := f.clock.Now().UnixMilli()
	insert := func(category, status, subject string, created, accepted int64, attempts int, lastErr string) int64 {
		t.Helper()
		var acceptedAt any
		if accepted > 0 {
			acceptedAt = accepted
		}
		var id int64
		err := f.st.DB().QueryRowContext(t.Context(), `INSERT INTO notification_logs(category,dedupe_key,subject,payload_json,recipients_masked,status,attempts,last_error,created_at,accepted_at)
			VALUES(?,?,?,'{}','u***@example.net',?,?,?,?,?) RETURNING id`,
			category, fmt.Sprintf("k-%s-%d", status, created), subject, status, attempts, lastErr, created, acceptedAt).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	idFailed := insert(model.NotifCategoryStock, model.NotifStatusFailed, "failed subject", now-1000, 0, 1, "SMTP 535 认证失败")
	idAccepted := insert(model.NotifCategoryStock, model.NotifStatusAccepted, "accepted subject", now-2000, now-1500, 1, "")
	idUncertain := insert(model.NotifCategoryAlert, model.NotifStatusDeliveryUncertain, "uncertain subject", now-500, 0, 2, "回执不明")
	idRetry := insert(model.NotifCategoryTest, model.NotifStatusRetry, "retry subject", now-100, 0, 1, "temporary")

	rec = f.request(http.MethodGet, "/api/v1/notifications", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET notifications = %d, want 200", rec.Code)
	}
	list := decodeBody[notificationsResponse](t, rec)
	if len(list.Notifications) != 4 {
		t.Fatalf("notifications length = %d, want 4", len(list.Notifications))
	}
	order := []int64{idRetry, idUncertain, idFailed, idAccepted}
	for i, want := range order {
		if list.Notifications[i].ID != want {
			t.Fatalf("notification order[%d] = %d, want %d", i, list.Notifications[i].ID, want)
		}
	}
	byID := make(map[int64]notificationDTO, len(list.Notifications))
	for _, n := range list.Notifications {
		byID[n.ID] = n
	}
	if n := byID[idFailed]; !n.CanRetry || n.LastError != "SMTP 535 认证失败" || n.AcceptedAt != nil || n.Attempts != 1 || n.Category != "stock" {
		t.Fatalf("failed notification = %+v", n)
	}
	if n := byID[idUncertain]; !n.CanRetry || n.Category != "alert" {
		t.Fatalf("uncertain notification = %+v", n)
	}
	if n := byID[idAccepted]; n.CanRetry || n.AcceptedAt == nil || *n.AcceptedAt != model.FormatRFC3339Ms(now-1500) {
		t.Fatalf("accepted notification = %+v", n)
	}
	if n := byID[idRetry]; n.CanRetry {
		t.Fatalf("retry notification = %+v", n)
	}
	if _, err := time.Parse(time.RFC3339, byID[idFailed].CreatedAt); err != nil {
		t.Errorf("created_at %q is not RFC3339: %v", byID[idFailed].CreatedAt, err)
	}
	var raw struct {
		Notifications []map[string]json.RawMessage `json:"notifications"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "category", "subject", "recipients_masked", "status", "attempts", "last_error", "created_at", "accepted_at", "can_retry"} {
		if _, ok := raw.Notifications[0][k]; !ok {
			t.Errorf("notification JSON missing key %q", k)
		}
	}

	// Filters and limit.
	rec = f.request(http.MethodGet, "/api/v1/notifications?category=stock", nil)
	if filtered := decodeBody[notificationsResponse](t, rec); len(filtered.Notifications) != 2 {
		t.Fatalf("category=stock count = %d, want 2", len(filtered.Notifications))
	}
	rec = f.request(http.MethodGet, "/api/v1/notifications?status=failed", nil)
	if filtered := decodeBody[notificationsResponse](t, rec); len(filtered.Notifications) != 1 || filtered.Notifications[0].ID != idFailed {
		t.Fatalf("status=failed = %+v", filtered.Notifications)
	}
	rec = f.request(http.MethodGet, "/api/v1/notifications?limit=2", nil)
	if filtered := decodeBody[notificationsResponse](t, rec); len(filtered.Notifications) != 2 {
		t.Fatalf("limit=2 count = %d, want 2", len(filtered.Notifications))
	}
	if rec = f.request(http.MethodGet, "/api/v1/notifications?limit=bad", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("limit=bad = %d, want 400", rec.Code)
	}

	// Retry a failed notification.
	rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/notifications/%d/retry", idFailed), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST retry failed = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	retried := decodeBody[notificationResponse](t, rec)
	if retried.Notification.ID != idFailed || retried.Notification.Status != model.NotifStatusRetry ||
		retried.Notification.Attempts != 0 || retried.Notification.LastError != "" || retried.Notification.CanRetry {
		t.Fatalf("retried notification = %+v", retried.Notification)
	}
	var nextTry sql.NullInt64
	if err := f.st.DB().QueryRowContext(t.Context(), `SELECT next_try_at FROM notification_logs WHERE id=?`, idFailed).Scan(&nextTry); err != nil || !nextTry.Valid || nextTry.Int64 != now {
		t.Fatalf("next_try_at = %+v err=%v, want %d", nextTry, err, now)
	}

	// Retry a delivery_uncertain notification.
	if rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/notifications/%d/retry", idUncertain), nil); rec.Code != http.StatusOK {
		t.Fatalf("POST retry uncertain = %d, want 200", rec.Code)
	}

	// Non-retryable or already retried records return 409.
	for _, id := range []int64{idAccepted, idFailed} {
		rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/notifications/%d/retry", id), nil)
		if rec.Code != http.StatusConflict {
			t.Errorf("retry notification %d = %d, want 409", id, rec.Code)
		}
	}
	if rec = f.request(http.MethodPost, "/api/v1/notifications/999999/retry", nil); rec.Code != http.StatusNotFound {
		t.Errorf("retry missing notification = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodPost, "/api/v1/notifications/abc/retry", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("retry invalid id = %d, want 400", rec.Code)
	}
}

func TestJSONEscapesMaliciousProductName(t *testing.T) {
	f := newWebFixture(t)
	const evil = `<script>alert(1)</script>`
	if _, err := f.st.DB().ExecContext(t.Context(), `UPDATE products SET name=? WHERE external_id='2623'`, evil); err != nil {
		t.Fatal(err)
	}
	rec := f.request(http.MethodGet, "/api/v1/products", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET products = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, evil) {
		t.Fatal("raw <script> tag present in JSON response")
	}
	if !strings.Contains(raw, "\\u003cscript\\u003ealert(1)\\u003c/script\\u003e") {
		t.Fatalf("expected Go JSON HTML escaping, got: %s", raw)
	}
	payload := decodeBody[productsResponse](t, rec)
	found := false
	for _, p := range payload.Products {
		if p.ExternalID == "2623" {
			found = true
			if p.Name != evil {
				t.Fatalf("decoded name = %q, want %q", p.Name, evil)
			}
		}
	}
	if !found {
		t.Fatal("product 2623 missing")
	}
	assertSecurityHeaders(t, rec)
}

func TestFetchRunEndpoint(t *testing.T) {
	f := newWebFixture(t)
	rec := f.request(http.MethodPost, "/api/v1/sources/1/refresh", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST refresh = %d, want 202 (%s)", rec.Code, rec.Body.String())
	}
	accepted := decodeBody[refreshResponse](t, rec)
	if accepted.RunID == "" || accepted.Status != "running" {
		t.Fatalf("refresh response = %+v", accepted)
	}

	waitFor(t, 2*time.Second, func() bool {
		run, err := f.st.GetFetchRun(context.Background(), 1, accepted.RunID)
		return err == nil && run.Outcome != "running" && run.FinishedAt != nil
	})

	rec = f.request(http.MethodGet, "/api/v1/sources/1/runs/"+accepted.RunID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET run = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	body := decodeBody[fetchRunResponse](t, rec)
	run := body.Run
	if run.ID != accepted.RunID || run.SourceID != 1 || run.Trigger != "manual" || run.Outcome != "not_modified" ||
		run.FinishedAt == nil || run.HTTPStatus == nil || *run.HTTPStatus != http.StatusNotModified || run.ErrorText != "" {
		t.Fatalf("fetch run DTO = %+v", run)
	}
	if _, err := time.Parse(time.RFC3339, run.StartedAt); err != nil {
		t.Errorf("started_at %q is not RFC3339: %v", run.StartedAt, err)
	}
	if _, err := time.Parse(time.RFC3339, *run.FinishedAt); err != nil {
		t.Errorf("finished_at %q is not RFC3339: %v", *run.FinishedAt, err)
	}

	var raw struct {
		Run map[string]json.RawMessage `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "source_id", "trigger", "started_at", "finished_at", "http_status", "outcome", "parsed_count", "error_text"} {
		if _, ok := raw.Run[k]; !ok {
			t.Errorf("run JSON missing key %q", k)
		}
	}

	// A running row has null finished_at/http_status.
	if _, err := f.st.DB().ExecContext(t.Context(), `INSERT INTO fetch_runs(id,source_id,trigger,started_at,outcome) VALUES('pending-run',1,'manual',1700000000000,'running')`); err != nil {
		t.Fatal(err)
	}
	rec = f.request(http.MethodGet, "/api/v1/sources/1/runs/pending-run", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET running run = %d", rec.Code)
	}
	var rawRunning struct {
		Run map[string]json.RawMessage `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawRunning); err != nil {
		t.Fatal(err)
	}
	if string(rawRunning.Run["finished_at"]) != "null" || string(rawRunning.Run["http_status"]) != "null" || string(rawRunning.Run["error_text"]) != `""` {
		t.Fatalf("running run nulls = %s / %s / %s", rawRunning.Run["finished_at"], rawRunning.Run["http_status"], rawRunning.Run["error_text"])
	}

	if rec = f.request(http.MethodGet, "/api/v1/sources/1/runs/does-not-exist", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown run = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodGet, "/api/v1/sources/999/runs/"+accepted.RunID, nil); rec.Code != http.StatusNotFound {
		t.Errorf("wrong source run = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodGet, "/api/v1/sources/abc/runs/"+accepted.RunID, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid source id run = %d, want 400", rec.Code)
	}
}

func TestProxyCRUDAndPolicy(t *testing.T) {
	f := newWebFixture(t)

	// Empty list serializes as [] and defaults policy to direct.
	rec := f.request(http.MethodGet, "/api/v1/proxies", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET proxies = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"proxies":[]`) {
		t.Fatalf("empty proxies payload = %s", rec.Body.String())
	}
	empty := decodeBody[proxiesResponse](t, rec)
	if len(empty.Proxies) != 0 || empty.Policy.SMTPUseProxy || empty.ActiveCount != 0 {
		t.Fatalf("empty proxies response = %+v", empty)
	}

	// POST omitting enabled defaults to true and never echoes the password.
	const secret = "proxy-secret-pass-1"
	rec = f.request(http.MethodPost, "/api/v1/proxies", map[string]any{
		"name": "Primary", "scheme": "http", "host": "proxy.local", "port": 8080,
		"username": "alice", "password": secret,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST proxy = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), "password_enc") {
		t.Fatalf("POST proxy leaked password: %s", rec.Body.String())
	}
	var rawCreate struct {
		Proxy map[string]json.RawMessage `json:"proxy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawCreate); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "name", "scheme", "host", "port", "username", "password_set", "enabled", "last_test_status",
		"last_test_http", "last_test_ms", "last_test_error", "last_test_at",
		"last_exit_ip", "last_exit_country", "last_exit_country_code", "last_exit_region", "last_exit_city", "last_test_stage",
		"created_at", "updated_at"} {
		if _, ok := rawCreate.Proxy[k]; !ok {
			t.Errorf("proxy JSON missing key %q", k)
		}
	}
	for _, k := range []string{"last_exit_ip", "last_exit_country", "last_exit_country_code", "last_exit_region", "last_exit_city"} {
		if got := string(rawCreate.Proxy[k]); got != "null" {
			t.Errorf("proxy JSON %q = %s, want null", k, got)
		}
	}
	if got := string(rawCreate.Proxy["last_test_stage"]); got != `""` {
		t.Errorf("proxy JSON last_test_stage = %s, want empty string", got)
	}
	for _, k := range []string{"password", "password_enc"} {
		if _, ok := rawCreate.Proxy[k]; ok {
			t.Errorf("proxy JSON exposes key %q", k)
		}
	}
	created := decodeBody[proxyResponse](t, rec)
	p1 := created.Proxy
	if p1.ID <= 0 || p1.Name != "Primary" || p1.Scheme != "http" || p1.Host != "proxy.local" || p1.Port != 8080 ||
		p1.Username != "alice" || !p1.PasswordSet || !p1.Enabled || p1.LastTestStatus != "" || p1.LastTestHTTP != nil ||
		p1.LastTestMS != nil || p1.LastTestAt != nil || p1.LastExitIP != nil || p1.LastExitCountry != nil ||
		p1.LastExitCountryCode != nil || p1.LastExitRegion != nil || p1.LastExitCity != nil || p1.LastTestStage != "" ||
		created.ActiveCount != 1 {
		t.Fatalf("created proxy = %+v active=%d", p1, created.ActiveCount)
	}
	if _, err := time.Parse(time.RFC3339, p1.CreatedAt); err != nil {
		t.Errorf("created_at %q is not RFC3339: %v", p1.CreatedAt, err)
	}
	if _, err := time.Parse(time.RFC3339, p1.UpdatedAt); err != nil {
		t.Errorf("updated_at %q is not RFC3339: %v", p1.UpdatedAt, err)
	}
	var encBefore string
	if err := f.st.DB().QueryRowContext(t.Context(), `SELECT password_enc FROM proxies WHERE id=?`, p1.ID).Scan(&encBefore); err != nil {
		t.Fatal(err)
	}
	if encBefore == "" || encBefore == secret || strings.Contains(encBefore, secret) {
		t.Fatal("proxy password not encrypted at rest")
	}

	// Explicit enabled:false is honored.
	rec = f.request(http.MethodPost, "/api/v1/proxies", map[string]any{
		"name": "Disabled", "scheme": "socks5", "host": "socks.local", "port": 1080, "enabled": false,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST disabled proxy = %d (%s)", rec.Code, rec.Body.String())
	}
	second := decodeBody[proxyResponse](t, rec)
	p2 := second.Proxy
	if p2.Enabled || p2.PasswordSet || second.ActiveCount != 1 {
		t.Fatalf("disabled proxy = %+v active=%d", p2, second.ActiveCount)
	}

	// Validation failures.
	for _, body := range []any{
		map[string]any{"scheme": "ftp", "host": "proxy.local", "port": 21},
		map[string]any{"scheme": "http", "host": "bad host", "port": 8080},
		map[string]any{"scheme": "http", "host": "proxy.local", "port": 0},
		map[string]any{"scheme": "http", "host": "proxy.local", "port": 70000},
		map[string]any{"scheme": "http", "host": "proxy.local", "port": 8080, "bogus": true},
		`{"scheme":`,
	} {
		rec := f.request(http.MethodPost, "/api/v1/proxies", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST proxy %v = %d, want 400", body, rec.Code)
		}
	}

	// GET list returns both entries with masked secrets.
	rec = f.request(http.MethodGet, "/api/v1/proxies", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), encBefore) {
		t.Fatalf("GET proxies = %d body=%s", rec.Code, rec.Body.String())
	}
	list := decodeBody[proxiesResponse](t, rec)
	if len(list.Proxies) != 2 || list.ActiveCount != 1 || list.Policy.SMTPUseProxy {
		t.Fatalf("proxy list = %+v", list)
	}
	if list.Proxies[0].ID != p1.ID || !list.Proxies[0].PasswordSet || list.Proxies[1].ID != p2.ID || list.Proxies[1].Enabled {
		t.Fatalf("proxy list entries = %+v", list.Proxies)
	}

	// PUT with an empty password preserves the stored ciphertext when the
	// endpoint and username are unchanged.
	rec = f.request(http.MethodPut, fmt.Sprintf("/api/v1/proxies/%d", p1.ID), map[string]any{
		"name": "Primary Updated", "scheme": "http", "host": "proxy.local", "port": 8080,
		"username": "alice", "password": "", "enabled": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT proxy = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	updated := decodeBody[proxyResponse](t, rec)
	if updated.Proxy.Name != "Primary Updated" || updated.Proxy.Host != "proxy.local" || updated.Proxy.Port != 8080 ||
		updated.Proxy.Username != "alice" || !updated.Proxy.PasswordSet || !updated.Proxy.Enabled || updated.ActiveCount != 1 {
		t.Fatalf("updated proxy = %+v active=%d", updated.Proxy, updated.ActiveCount)
	}
	var encAfter string
	if err := f.st.DB().QueryRowContext(t.Context(), `SELECT password_enc FROM proxies WHERE id=?`, p1.ID).Scan(&encAfter); err != nil {
		t.Fatal(err)
	}
	if encAfter != encBefore {
		t.Fatal("empty password update changed stored ciphertext")
	}

	// Reusing saved credentials against a changed endpoint or username without
	// retyping the password is rejected.
	for _, change := range []map[string]any{
		{"name": "Primary Updated", "scheme": "http", "host": "proxy2.local", "port": 8080, "username": "alice", "password": "", "enabled": true},
		{"name": "Primary Updated", "scheme": "http", "host": "proxy.local", "port": 8080, "username": "bob", "password": "", "enabled": true},
	} {
		if rec = f.request(http.MethodPut, fmt.Sprintf("/api/v1/proxies/%d", p1.ID), change); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT changed credentials with empty password = %d, want 400 (%s)", rec.Code, rec.Body.String())
		}
	}

	// PUT omitting enabled preserves the current value (p2 is disabled).
	rec = f.request(http.MethodPut, fmt.Sprintf("/api/v1/proxies/%d", p2.ID), map[string]any{
		"name": "Disabled Renamed", "scheme": "socks5h", "host": "socks.local", "port": 1081,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT omitted enabled = %d (%s)", rec.Code, rec.Body.String())
	}
	if kept := decodeBody[proxyResponse](t, rec); kept.Proxy.Enabled || kept.Proxy.Name != "Disabled Renamed" || kept.ActiveCount != 1 {
		t.Fatalf("omitted enabled proxy = %+v active=%d", kept.Proxy, kept.ActiveCount)
	}

	// clear_password removes stored credentials.
	rec = f.request(http.MethodPut, fmt.Sprintf("/api/v1/proxies/%d", p1.ID), map[string]any{
		"name": "Primary Updated", "scheme": "http", "host": "proxy2.local", "port": 8081,
		"username": "bob", "password": "", "clear_password": true, "enabled": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT clear password = %d (%s)", rec.Code, rec.Body.String())
	}
	cleared := decodeBody[proxyResponse](t, rec)
	if cleared.Proxy.PasswordSet || cleared.ActiveCount != 1 {
		t.Fatalf("cleared proxy = %+v active=%d", cleared.Proxy, cleared.ActiveCount)
	}

	// PUT errors.
	if rec = f.request(http.MethodPut, "/api/v1/proxies/999999", map[string]any{
		"scheme": "http", "host": "proxy.local", "port": 8080,
	}); rec.Code != http.StatusNotFound {
		t.Errorf("PUT unknown proxy = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodPut, fmt.Sprintf("/api/v1/proxies/%d", p1.ID), map[string]any{
		"scheme": "ftp", "host": "proxy.local", "port": 8080,
	}); rec.Code != http.StatusBadRequest {
		t.Errorf("PUT invalid proxy = %d, want 400", rec.Code)
	}
	if rec = f.request(http.MethodPut, "/api/v1/proxies/abc", map[string]any{
		"scheme": "http", "host": "proxy.local", "port": 8080,
	}); rec.Code != http.StatusBadRequest {
		t.Errorf("PUT invalid id = %d, want 400", rec.Code)
	}

	// PATCH /enabled toggles availability and active count.
	rec = f.request(http.MethodPatch, fmt.Sprintf("/api/v1/proxies/%d/enabled", p2.ID), map[string]any{"enabled": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH enabled true = %d (%s)", rec.Code, rec.Body.String())
	}
	enabled := decodeBody[proxyResponse](t, rec)
	if !enabled.Proxy.Enabled || enabled.ActiveCount != 2 {
		t.Fatalf("enabled proxy = %+v active=%d", enabled.Proxy, enabled.ActiveCount)
	}
	rec = f.request(http.MethodPatch, fmt.Sprintf("/api/v1/proxies/%d/enabled", p2.ID), map[string]any{"enabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH enabled false = %d", rec.Code)
	}
	disabled := decodeBody[proxyResponse](t, rec)
	if disabled.Proxy.Enabled || disabled.ActiveCount != 1 {
		t.Fatalf("disabled proxy = %+v active=%d", disabled.Proxy, disabled.ActiveCount)
	}
	for _, body := range []any{map[string]any{}, map[string]any{"enabled": nil}, map[string]any{"enabled": "yes"}, `{"enabled":`} {
		rec := f.request(http.MethodPatch, fmt.Sprintf("/api/v1/proxies/%d/enabled", p2.ID), body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("PATCH enabled body %v = %d, want 400", body, rec.Code)
		}
	}
	if rec = f.request(http.MethodPatch, "/api/v1/proxies/999999/enabled", map[string]any{"enabled": true}); rec.Code != http.StatusNotFound {
		t.Errorf("PATCH unknown proxy = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodPatch, "/api/v1/proxies/abc/enabled", map[string]any{"enabled": true}); rec.Code != http.StatusBadRequest {
		t.Errorf("PATCH invalid id = %d, want 400", rec.Code)
	}

	// Proxy policy.
	rec = f.request(http.MethodPut, "/api/v1/settings/proxy-policy", map[string]any{"smtp_use_proxy": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT proxy-policy = %d (%s)", rec.Code, rec.Body.String())
	}
	if policy := decodeBody[proxyPolicyResponse](t, rec); !policy.Policy.SMTPUseProxy {
		t.Fatalf("proxy policy = %+v", policy)
	}
	rec = f.request(http.MethodGet, "/api/v1/proxies", nil)
	if got := decodeBody[proxiesResponse](t, rec); !got.Policy.SMTPUseProxy || got.ActiveCount != 1 {
		t.Fatalf("GET proxies policy = %+v", got)
	}
	for _, body := range []any{map[string]any{}, map[string]any{"smtp_use_proxy": nil}, map[string]any{"smtp_use_proxy": "yes"}, `{"smtp_use_proxy":`} {
		rec := f.request(http.MethodPut, "/api/v1/settings/proxy-policy", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("PUT proxy-policy body %v = %d, want 400", body, rec.Code)
		}
	}

	// CSRF enforcement on the new mutating endpoints.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/v1/proxies", map[string]any{"scheme": "http", "host": "proxy.local", "port": 8080}},
		{http.MethodPut, fmt.Sprintf("/api/v1/proxies/%d", p1.ID), map[string]any{"scheme": "http", "host": "proxy.local", "port": 8080}},
		{http.MethodPatch, fmt.Sprintf("/api/v1/proxies/%d/enabled", p1.ID), map[string]any{"enabled": false}},
		{http.MethodDelete, fmt.Sprintf("/api/v1/proxies/%d", p1.ID), nil},
		{http.MethodPut, "/api/v1/settings/proxy-policy", map[string]any{"smtp_use_proxy": false}},
		{http.MethodPost, "/api/v1/proxies/test", map[string]any{"scheme": "http", "host": "proxy.local", "port": 8080}},
		{http.MethodPost, fmt.Sprintf("/api/v1/proxies/%d/test", p1.ID), nil},
	} {
		rec := f.request(tc.method, tc.path, tc.body, withHeader("Origin", "https://evil.example"))
		if rec.Code != http.StatusForbidden {
			t.Errorf("cross-origin %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// DELETE removes the proxy and updates active_count.
	rec = f.request(http.MethodDelete, fmt.Sprintf("/api/v1/proxies/%d", p2.ID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE proxy = %d (%s)", rec.Code, rec.Body.String())
	}
	deleted := decodeBody[proxyDeleteResponse](t, rec)
	if !deleted.Deleted || deleted.ActiveCount != 1 {
		t.Fatalf("delete response = %+v", deleted)
	}
	if rec = f.request(http.MethodDelete, fmt.Sprintf("/api/v1/proxies/%d", p2.ID), nil); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE again = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodDelete, "/api/v1/proxies/abc", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("DELETE invalid id = %d, want 400", rec.Code)
	}

	// Endpoints return 503 when no proxy pool was wired.
	orig := f.handler
	f.handler = NewHandler(f.st, f.eng, f.col, f.mailer, f.cfg, WithClock(f.clock.Now))
	defer func() { f.handler = orig }()
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/proxies", nil},
		{http.MethodPost, "/api/v1/proxies", map[string]any{"scheme": "http", "host": "proxy.local", "port": 8080}},
		{http.MethodPost, "/api/v1/proxies/test", map[string]any{"scheme": "http", "host": "proxy.local", "port": 8080}},
		{http.MethodPut, "/api/v1/settings/proxy-policy", map[string]any{"smtp_use_proxy": true}},
	} {
		if rec := f.request(tc.method, tc.path, tc.body); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("no-pool %s %s = %d, want 503", tc.method, tc.path, rec.Code)
		}
	}
}

func startProxyTestOrigin(t *testing.T, hits *atomic.Int32) (string, *x509.CertPool) {
	t.Helper()
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/list":
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		case "/geo":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = io.WriteString(w, `{"success":true,"ip":"8.8.8.8","country_code":"JP","region":"Tokyo","city":"Tokyo"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	origin.EnableHTTP2 = true
	origin.StartTLS()
	t.Cleanup(origin.Close)
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	return origin.URL, roots
}

func startConnectProxy(t *testing.T) (string, int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		up, err := net.Dial("tcp", r.Host)
		if err != nil {
			_ = conn.Close()
			return
		}
		if _, err := fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			_ = conn.Close()
			_ = up.Close()
			return
		}
		go func() {
			defer conn.Close()
			defer up.Close()
			_, _ = io.Copy(up, conn)
		}()
		go func() {
			defer conn.Close()
			defer up.Close()
			_, _ = io.Copy(conn, up)
		}()
	}))
	t.Cleanup(srv.Close)
	host, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func TestProxyConnectivityAPI(t *testing.T) {
	var hits atomic.Int32
	originURL, roots := startProxyTestOrigin(t, &hits)
	proxyHost, proxyPort := startConnectProxy(t)
	f := newWebFixture(t, withPoolOptions(
		proxypool.WithTestTargetURL(originURL+"/list"),
		proxypool.WithTestTransportTLS(&tls.Config{RootCAs: roots}),
		proxypool.WithAllowPrivateTarget(true),
	))

	// Unsaved connectivity test succeeds and reports proxy: null.
	rec := f.request(http.MethodPost, "/api/v1/proxies/test", map[string]any{
		"scheme": "http", "host": proxyHost, "port": proxyPort,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST proxies/test = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"proxy":null`) {
		t.Fatalf("test input response = %s, want proxy null", rec.Body.String())
	}
	res := decodeBody[proxyTestResponse](t, rec)
	if !res.OK || res.HTTPStatus == nil || *res.HTTPStatus != http.StatusOK || res.Error != "" || res.Proxy != nil || res.ElapsedMS < 0 ||
		res.Stage != "complete" || res.ErrorCode != "" || res.Hint != "" || res.SaveStatus != "preview" || res.GeoStatus != "skipped" {
		t.Fatalf("test input response = %+v", res)
	}
	var rawTest map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rawTest); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"ok", "http_status", "elapsed_ms", "error", "stage", "error_code", "hint", "dial_ms",
		"exit_ip", "exit_country", "exit_country_code", "exit_region", "exit_city", "geo_status", "geo_elapsed_ms", "save_status", "proxy"} {
		if _, ok := rawTest[k]; !ok {
			t.Errorf("proxy test JSON missing key %q", k)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("origin hits = %d, want 1", hits.Load())
	}

	// Immediate retest is rate limited with retry_after_seconds.
	rec = f.request(http.MethodPost, "/api/v1/proxies/test", map[string]any{
		"scheme": "http", "host": proxyHost, "port": proxyPort,
	})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("immediate proxy test = %d, want 429 (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "3" {
		t.Errorf("Retry-After = %q, want 3", got)
	}
	limited := decodeBody[proxyTestRateLimitResponse](t, rec)
	if limited.Error == "" || limited.RetryAfterSeconds != 3 {
		t.Fatalf("proxy test rate limit body = %+v", limited)
	}
	f.clock.Advance(3 * time.Second)

	// Save a proxy and test it; the saved result is persisted and masked.
	const secret = "saved-proxy-secret"
	rec = f.request(http.MethodPost, "/api/v1/proxies", map[string]any{
		"name": "Local", "scheme": "http", "host": proxyHost, "port": proxyPort,
		"username": "u", "password": secret,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create proxy = %d (%s)", rec.Code, rec.Body.String())
	}
	created := decodeBody[proxyResponse](t, rec)
	savedID := created.Proxy.ID

	rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/proxies/%d/test", savedID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST saved proxy test = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), "password_enc") {
		t.Fatalf("saved proxy test leaked password: %s", rec.Body.String())
	}
	savedRes := decodeBody[proxyTestResponse](t, rec)
	if !savedRes.OK || savedRes.HTTPStatus == nil || *savedRes.HTTPStatus != http.StatusOK || savedRes.Error != "" ||
		savedRes.Stage != "complete" || savedRes.SaveStatus != "saved" || savedRes.GeoStatus != "skipped" ||
		savedRes.Proxy == nil || savedRes.Proxy.LastTestStatus != "ok" || savedRes.Proxy.LastTestHTTP == nil ||
		*savedRes.Proxy.LastTestHTTP != http.StatusOK || savedRes.Proxy.LastTestMS == nil || savedRes.Proxy.LastTestAt == nil ||
		savedRes.Proxy.LastTestError != "" || savedRes.Proxy.LastTestStage != "complete" || !savedRes.Proxy.PasswordSet {
		t.Fatalf("saved proxy test response = %+v proxy=%+v", savedRes, savedRes.Proxy)
	}
	if _, err := time.Parse(time.RFC3339, *savedRes.Proxy.LastTestAt); err != nil {
		t.Errorf("last_test_at %q is not RFC3339: %v", *savedRes.Proxy.LastTestAt, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("origin hits = %d, want 2", hits.Load())
	}
	f.clock.Advance(3 * time.Second)

	// Testing an existing id with an empty password reuses the stored secret
	// only when scheme, host, port and username still match the saved proxy.
	for _, change := range []map[string]any{
		{"id": savedID, "scheme": "http", "host": proxyHost, "port": proxyPort, "username": "other"},
		{"id": savedID, "scheme": "http", "host": "127.0.0.2", "port": proxyPort, "username": "u"},
	} {
		rec = f.request(http.MethodPost, "/api/v1/proxies/test", change)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST proxies/test changed credentials = %d, want 400 (%s)", rec.Code, rec.Body.String())
		}
	}
	rec = f.request(http.MethodPost, "/api/v1/proxies/test", map[string]any{
		"id": savedID, "scheme": "http", "host": proxyHost, "port": proxyPort, "username": "u",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST proxies/test by id = %d (%s)", rec.Code, rec.Body.String())
	}
	if byID := decodeBody[proxyTestResponse](t, rec); !byID.OK || byID.Proxy != nil || byID.SaveStatus != "preview" {
		t.Fatalf("test by id response = %+v", byID)
	}
	f.clock.Advance(3 * time.Second)

	// A failed connectivity test still returns 200 with ok:false and persists error state.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()
	closedHost, closedPortStr, err := net.SplitHostPort(closedAddr)
	if err != nil {
		t.Fatal(err)
	}
	closedPort, err := strconv.Atoi(closedPortStr)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.request(http.MethodPost, "/api/v1/proxies", map[string]any{
		"name": "Dead", "scheme": "http", "host": closedHost, "port": closedPort,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create dead proxy = %d", rec.Code)
	}
	deadID := decodeBody[proxyResponse](t, rec).Proxy.ID
	rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/proxies/%d/test", deadID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST dead proxy test = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	deadRes := decodeBody[proxyTestResponse](t, rec)
	if deadRes.OK || deadRes.HTTPStatus != nil || deadRes.Error == "" || deadRes.Stage == "" || deadRes.ErrorCode == "" || deadRes.Hint == "" ||
		deadRes.SaveStatus != "saved" || deadRes.Proxy == nil || deadRes.Proxy.LastTestStatus != "error" || deadRes.Proxy.LastTestHTTP != nil ||
		deadRes.Proxy.LastTestError == "" || deadRes.Proxy.LastTestStage != deadRes.Stage {
		t.Fatalf("dead proxy test response = %+v proxy=%+v", deadRes, deadRes.Proxy)
	}
	f.clock.Advance(3 * time.Second)

	// Unknown ids and invalid input.
	if rec = f.request(http.MethodPost, "/api/v1/proxies/999999/test", nil); rec.Code != http.StatusNotFound {
		t.Errorf("POST unknown proxy test = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodPost, "/api/v1/proxies/test", map[string]any{
		"id": 999999, "scheme": "http", "host": proxyHost, "port": proxyPort,
	}); rec.Code != http.StatusNotFound {
		t.Errorf("POST proxies/test unknown id = %d, want 404", rec.Code)
	}
	if rec = f.request(http.MethodPost, "/api/v1/proxies/test", map[string]any{
		"scheme": "ftp", "host": proxyHost, "port": proxyPort,
	}); rec.Code != http.StatusBadRequest {
		t.Errorf("POST proxies/test invalid input = %d, want 400", rec.Code)
	}
	if rec = f.request(http.MethodPost, "/api/v1/proxies/abc/test", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("POST invalid proxy id test = %d, want 400", rec.Code)
	}

	// Saved tests write proxy module system logs without credentials.
	logs, _, err := f.st.ListSystemLogs(t.Context(), store.SystemLogFilter{Module: model.LogModProxy, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) == 0 {
		t.Fatal("proxy tests wrote no system logs")
	}
	for _, l := range logs {
		if strings.Contains(l.DetailJSON, secret) || strings.Contains(l.Message, secret) {
			t.Fatal("proxy log leaked credentials")
		}
	}
}

func TestSystemLogsEndpoint(t *testing.T) {
	f := newWebFixture(t)
	base := f.clock.Now().UnixMilli()
	insert := func(created int64, level, module, message, detail string) int64 {
		t.Helper()
		var id int64
		err := f.st.DB().QueryRowContext(t.Context(),
			`INSERT INTO system_logs(created_at,level,module,message,detail_json) VALUES(?,?,?,?,?) RETURNING id`,
			created, level, module, message, detail).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id1 := insert(base-5000, model.LogLevelInfo, model.LogModSystem, "Monitor server started", `{"listen_addr":":8080"}`)
	id2 := insert(base-4000, model.LogLevelWarn, model.LogModCollector, "Fetch failed", `{"source_id":1}`)
	id3 := insert(base-3000, model.LogLevelError, model.LogModProxy, "All proxy attempts failed", ``)
	id4 := insert(base-2000, model.LogLevelWarn, model.LogModAuth, "Authentication failed", `{"remote_ip":"203.0.113.5","locked":false}`)
	id5 := insert(base-1000, model.LogLevelError, model.LogModSystem, "Daily cleanup failed", `{not-json`)

	rec := f.request(http.MethodGet, "/api/v1/logs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET logs = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	page := decodeBody[logsResponse](t, rec)
	if len(page.Logs) != 5 || page.HasMore || page.NextBeforeID != 0 {
		t.Fatalf("logs page = len %d has_more %v next %d", len(page.Logs), page.HasMore, page.NextBeforeID)
	}
	if page.Logs[0].ID != id5 || page.Logs[4].ID != id1 {
		t.Fatalf("logs order = %d..%d, want %d..%d", page.Logs[0].ID, page.Logs[4].ID, id5, id1)
	}
	if _, err := time.Parse(time.RFC3339, page.Logs[0].CreatedAt); err != nil {
		t.Errorf("created_at %q is not RFC3339: %v", page.Logs[0].CreatedAt, err)
	}
	for _, l := range page.Logs {
		var detail map[string]any
		if err := json.Unmarshal(l.Detail, &detail); err != nil || detail == nil {
			t.Errorf("log %d detail = %s, want JSON object", l.ID, l.Detail)
		}
		switch l.ID {
		case id1, id3, id5:
			if string(l.Detail) != "{}" {
				t.Errorf("log %d detail = %s, want {}", l.ID, l.Detail)
			}
		case id2:
			ctxMap, _ := detail["context"].(map[string]any)
			if ctxMap["source_id"] != float64(1) {
				t.Errorf("log 2 detail = %s, want context.source_id=1", l.Detail)
			}
			if _, ok := detail["source_id"]; ok {
				t.Errorf("log 2 detail kept legacy top-level key: %s", l.Detail)
			}
		case id4:
			ctxMap, _ := detail["context"].(map[string]any)
			if ctxMap["remote_ip"] != "203.0.113.5" {
				t.Errorf("log 4 detail = %s, want context.remote_ip=203.0.113.5", l.Detail)
			}
			if _, ok := ctxMap["locked"]; ok {
				t.Errorf("log 4 detail kept unknown key locked: %s", l.Detail)
			}
		}
	}
	var raw struct {
		Logs []map[string]json.RawMessage `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "created_at", "level", "module", "message", "detail"} {
		if _, ok := raw.Logs[0][k]; !ok {
			t.Errorf("log JSON missing key %q", k)
		}
	}

	// Filters.
	for _, tc := range []struct {
		query string
		want  []int64
	}{
		{"module=proxy", []int64{id3}},
		{"level=warn", []int64{id4, id2}},
		{"level=INFO", []int64{id1}},
		{"q=cleanup", []int64{id5}},
		{"q=%20%20started%20%20", []int64{id1}},
		{"module=system&level=ERROR", []int64{id5}},
		{"module=auth&q=203.0.113.5", []int64{id4}},
		{"module=watch", []int64{}},
	} {
		rec := f.request(http.MethodGet, "/api/v1/logs?"+tc.query, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET logs?%s = %d, want 200 (%s)", tc.query, rec.Code, rec.Body.String())
			continue
		}
		got := decodeBody[logsResponse](t, rec)
		if len(got.Logs) != len(tc.want) {
			t.Errorf("logs?%s len = %d, want %d", tc.query, len(got.Logs), len(tc.want))
			continue
		}
		for i, id := range tc.want {
			if got.Logs[i].ID != id {
				t.Errorf("logs?%s[%d] = %d, want %d", tc.query, i, got.Logs[i].ID, id)
			}
		}
		if len(tc.want) == 0 && (!strings.Contains(rec.Body.String(), `"logs":[]`) || got.HasMore || got.NextBeforeID != 0) {
			t.Errorf("empty logs payload = %s", rec.Body.String())
		}
	}

	// before_id filtering.
	rec = f.request(http.MethodGet, fmt.Sprintf("/api/v1/logs?before_id=%d", id4), nil)
	before := decodeBody[logsResponse](t, rec)
	if len(before.Logs) != 3 || before.Logs[0].ID != id3 || before.Logs[2].ID != id1 || before.HasMore {
		t.Fatalf("before_id page = %+v", before)
	}

	// Cursor pagination.
	rec = f.request(http.MethodGet, "/api/v1/logs?limit=2", nil)
	first := decodeBody[logsResponse](t, rec)
	if len(first.Logs) != 2 || first.Logs[0].ID != id5 || first.Logs[1].ID != id4 || !first.HasMore || first.NextBeforeID != id4 {
		t.Fatalf("first page = %+v", first)
	}
	rec = f.request(http.MethodGet, fmt.Sprintf("/api/v1/logs?limit=2&before_id=%d", first.NextBeforeID), nil)
	second := decodeBody[logsResponse](t, rec)
	if len(second.Logs) != 2 || second.Logs[0].ID != id3 || second.Logs[1].ID != id2 || !second.HasMore || second.NextBeforeID != id2 {
		t.Fatalf("second page = %+v", second)
	}
	rec = f.request(http.MethodGet, fmt.Sprintf("/api/v1/logs?limit=2&before_id=%d", second.NextBeforeID), nil)
	third := decodeBody[logsResponse](t, rec)
	if len(third.Logs) != 1 || third.Logs[0].ID != id1 || third.HasMore || third.NextBeforeID != 0 {
		t.Fatalf("third page = %+v", third)
	}

	if rec = f.request(http.MethodGet, "/api/v1/logs?limit=200", nil); rec.Code != http.StatusOK {
		t.Errorf("logs?limit=200 = %d, want 200", rec.Code)
	}
	if rec = f.request(http.MethodGet, "/api/v1/logs?q="+strings.Repeat("a", 128), nil); rec.Code != http.StatusOK {
		t.Errorf("logs?q=128 chars = %d, want 200", rec.Code)
	}
	for _, qs := range []string{
		"module=bogus", "level=debug", "q=" + strings.Repeat("a", 129),
		"before_id=0", "before_id=-1", "before_id=abc",
		"limit=0", "limit=201", "limit=abc",
	} {
		rec := f.request(http.MethodGet, "/api/v1/logs?"+qs, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("logs?%s = %d, want 400", qs, rec.Code)
		}
	}
}

func TestAuthFailureLogsWithoutCredentials(t *testing.T) {
	f := newWebFixture(t)
	const (
		ip      = "203.0.113.50"
		badPass = "wrong-secret-password-xyz"
		badUser = "intruder-account"
	)
	for i := 1; i <= 4; i++ {
		rec := f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip+":5555"), withBasicAuth(badUser, badPass))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, rec.Code)
		}
	}
	rec := f.request(http.MethodGet, "/api/v1/products", nil, fromIP(ip+":5555"), withBasicAuth(badUser, badPass))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("5th attempt = %d, want 429", rec.Code)
	}

	rows, err := f.st.DB().QueryContext(t.Context(), `SELECT level,module,message,detail_json FROM system_logs WHERE module='auth' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var details []map[string]any
	for rows.Next() {
		var level, module, message, detail string
		if err := rows.Scan(&level, &module, &message, &detail); err != nil {
			t.Fatal(err)
		}
		if level != model.LogLevelWarn || module != model.LogModAuth {
			t.Errorf("auth log level/module = %q/%q", level, module)
		}
		for _, leaked := range []string{badPass, badUser, "Authorization", "Basic "} {
			if strings.Contains(message, leaked) || strings.Contains(detail, leaked) {
				t.Fatalf("auth log leaked %q: message=%q detail=%q", leaked, message, detail)
			}
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(detail), &m); err != nil {
			t.Fatalf("auth log detail %q: %v", detail, err)
		}
		details = append(details, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(details) != 5 {
		t.Fatalf("auth log count = %d, want 5", len(details))
	}
	for i, m := range details {
		wantLocked := i == len(details)-1
		wantEvent := "auth.failed"
		wantStatus := float64(http.StatusUnauthorized)
		if wantLocked {
			wantEvent = "auth.locked"
			wantStatus = float64(http.StatusTooManyRequests)
		}
		if m["v"] != float64(1) || m["event"] != wantEvent || m["stage"] != "auth" || m["cause"] == "" || m["hint"] == "" {
			t.Errorf("auth log[%d] = %+v, want DetailV1 %s", i, m, wantEvent)
		}
		ctxMap, _ := m["context"].(map[string]any)
		if ctxMap["remote_ip"] != ip || ctxMap["http_status"] != wantStatus || ctxMap["attempt"] != float64(i+1) {
			t.Errorf("auth log[%d] context = %+v, want remote_ip=%s http_status=%v attempt=%d", i, ctxMap, ip, wantStatus, i+1)
		}
		for _, k := range []string{"username", "password", "authorization", "path"} {
			if _, ok := m[k]; ok {
				t.Errorf("auth log[%d] contains key %q", i, k)
			}
			if _, ok := ctxMap[k]; ok {
				t.Errorf("auth log[%d] context contains key %q", i, k)
			}
		}
	}
}

func TestTestAllProxiesAPI(t *testing.T) {
	var hits atomic.Int32
	originURL, roots := startProxyTestOrigin(t, &hits)
	proxyHost, proxyPort := startConnectProxy(t)
	f := newWebFixture(t, withPoolOptions(
		proxypool.WithTestTargetURL(originURL+"/list"),
		proxypool.WithTestTransportTLS(&tls.Config{RootCAs: roots}),
		proxypool.WithAllowPrivateTarget(true),
		proxypool.WithGeoEndpoints(originURL+"/geo"),
	))

	// Empty pool: empty body and {} are accepted, results is always [].
	for _, body := range []any{nil, "{}", "  {}  "} {
		rec := f.request(http.MethodPost, "/api/v1/proxies/test-all", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("empty batch test-all body %v = %d, want 200 (%s)", body, rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("empty batch Cache-Control = %q, want no-store", cc)
		}
		if rec.Header().Get("X-Proxy-Batch-ID") == "" {
			t.Error("empty batch response missing X-Proxy-Batch-ID")
		}
		if !strings.Contains(rec.Body.String(), `"results":[]`) {
			t.Errorf("empty batch body = %s, want results:[]", rec.Body.String())
		}
		batch := decodeBody[batchProxyResponse](t, rec)
		if batch.Total != 0 || batch.OKCount != 0 || batch.FailCount != 0 || batch.ElapsedMS != 0 || len(batch.Results) != 0 {
			t.Fatalf("empty batch response = %+v", batch)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("empty batch triggered %d external requests", hits.Load())
	}

	// Query parameters, extra fields and invalid JSON are rejected.
	for _, tc := range []struct {
		path string
		body any
	}{
		{"/api/v1/proxies/test-all?limit=1", nil},
		{"/api/v1/proxies/test-all", `{"limit":1}`},
		{"/api/v1/proxies/test-all", `{"timeout":1}`},
		{"/api/v1/proxies/test-all", `{`},
		{"/api/v1/proxies/test-all", `null`},
		{"/api/v1/proxies/test-all", `[]`},
		{"/api/v1/proxies/test-all", `{}{}`},
	} {
		rec := f.request(http.MethodPost, tc.path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s body %v = %d, want 400 (%s)", tc.path, tc.body, rec.Code, rec.Body.String())
		}
	}

	// CSRF protections still apply.
	if rec := f.request(http.MethodPost, "/api/v1/proxies/test-all", nil, withoutOrigin); rec.Code != http.StatusForbidden {
		t.Errorf("test-all without Origin = %d, want 403", rec.Code)
	}
	if rec := f.request(http.MethodPost, "/api/v1/proxies/test-all", nil, withHeader("Origin", "https://evil.example")); rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin test-all = %d, want 403", rec.Code)
	}

	// Two saved proxies, one disabled, are both included in the batch.
	const secret = "{{SECRET_batch9f3k2m}}"
	createProxy := func(name string, enabled bool) proxyDTO {
		t.Helper()
		rec := f.request(http.MethodPost, "/api/v1/proxies", map[string]any{
			"name": name, "scheme": "http", "host": proxyHost, "port": proxyPort,
			"username": "u", "password": secret, "enabled": enabled,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create proxy %q = %d (%s)", name, rec.Code, rec.Body.String())
		}
		return decodeBody[proxyResponse](t, rec).Proxy
	}
	p1 := createProxy("Batch A", true)
	p2 := createProxy("Batch B", false)

	rec := f.request(http.MethodPost, "/api/v1/proxies/test-all", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST test-all = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatal("batch response leaked proxy password")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("batch Cache-Control = %q, want no-store", cc)
	}
	batchID := rec.Header().Get("X-Proxy-Batch-ID")
	if batchID == "" {
		t.Fatal("batch response missing X-Proxy-Batch-ID")
	}
	batch := decodeBody[batchProxyResponse](t, rec)
	if batch.Total != 2 || batch.OKCount != 2 || batch.FailCount != 0 || len(batch.Results) != 2 {
		t.Fatalf("batch response = %+v", batch)
	}
	wantIDs := []int64{p1.ID, p2.ID}
	for i, item := range batch.Results {
		if item.ProxyID != wantIDs[i] {
			t.Errorf("batch result[%d].proxy_id = %d, want %d", i, item.ProxyID, wantIDs[i])
		}
		r := item.Result
		if !r.OK || r.HTTPStatus == nil || *r.HTTPStatus != http.StatusOK || r.Stage != "complete" || r.Error != "" ||
			r.ErrorCode != "" || r.Hint != "" || r.SaveStatus != "saved" || r.GeoStatus != "ok" || r.DialMS == nil ||
			r.ExitIP == nil || *r.ExitIP != "8.8.8.8" || r.ExitCountry == nil || *r.ExitCountry != "日本" ||
			r.ExitCountryCode == nil || *r.ExitCountryCode != "JP" || r.ExitRegion == nil || *r.ExitRegion != "Tokyo" ||
			r.ExitCity == nil || *r.ExitCity != "Tokyo" {
			t.Fatalf("batch result[%d] = %+v", i, r)
		}
		if item.Proxy == nil || item.Proxy.ID != wantIDs[i] || item.Proxy.LastTestStatus != "ok" ||
			item.Proxy.LastTestStage != "complete" || item.Proxy.LastExitIP == nil || *item.Proxy.LastExitIP != "8.8.8.8" ||
			item.Proxy.LastExitCountry == nil || *item.Proxy.LastExitCountry != "日本" ||
			item.Proxy.LastExitCountryCode == nil || *item.Proxy.LastExitCountryCode != "JP" ||
			item.Proxy.LastExitRegion == nil || *item.Proxy.LastExitRegion != "Tokyo" ||
			item.Proxy.LastExitCity == nil || *item.Proxy.LastExitCity != "Tokyo" {
			t.Fatalf("batch result[%d] proxy = %+v", i, item.Proxy)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("batch origin hits = %d, want 2", hits.Load())
	}

	// GET /api/v1/proxies exposes the same persisted exit location fields.
	rec = f.request(http.MethodGet, "/api/v1/proxies", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET proxies = %d", rec.Code)
	}
	list := decodeBody[proxiesResponse](t, rec)
	if len(list.Proxies) != 2 {
		t.Fatalf("GET proxies len = %d, want 2", len(list.Proxies))
	}
	for _, p := range list.Proxies {
		if p.LastExitIP == nil || *p.LastExitIP != "8.8.8.8" || p.LastExitCountry == nil || *p.LastExitCountry != "日本" ||
			p.LastExitCountryCode == nil || *p.LastExitCountryCode != "JP" || p.LastExitRegion == nil || *p.LastExitRegion != "Tokyo" ||
			p.LastExitCity == nil || *p.LastExitCity != "Tokyo" || p.LastTestStage != "complete" {
			t.Errorf("GET proxy exit fields = %+v", p)
		}
	}

	// A second batch immediately hits the independent 10s batch cooldown.
	rec = f.request(http.MethodPost, "/api/v1/proxies/test-all", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("immediate second batch = %d, want 429 (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "10" {
		t.Errorf("batch Retry-After = %q, want 10", got)
	}
	limited := decodeBody[proxyTestRateLimitResponse](t, rec)
	if limited.Error != "批量测试冷却中或另一批测试正在进行，请稍后再试" || limited.RetryAfterSeconds != 10 {
		t.Fatalf("batch rate limit body = %+v", limited)
	}

	// The batch cooldown does not block single proxy tests.
	rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/proxies/%d/test", p1.ID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("single test during batch cooldown = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/proxies/%d/test", p1.ID), nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("immediate single retest = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "3" {
		t.Errorf("single Retry-After = %q, want 3", got)
	}
	if limited := decodeBody[proxyTestRateLimitResponse](t, rec); limited.RetryAfterSeconds != 3 {
		t.Fatalf("single rate limit body = %+v", limited)
	}

	// Single-test cooldown expiry does not clear the batch cooldown.
	f.clock.Advance(3 * time.Second)
	if rec = f.request(http.MethodPost, fmt.Sprintf("/api/v1/proxies/%d/test", p1.ID), nil); rec.Code != http.StatusOK {
		t.Fatalf("single test after 3s = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	rec = f.request(http.MethodPost, "/api/v1/proxies/test-all", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("batch at 3s = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Errorf("batch Retry-After at 3s = %q, want 7", got)
	}

	// After the full 10s batch window, an empty JSON object is accepted.
	f.clock.Advance(7 * time.Second)
	rec = f.request(http.MethodPost, "/api/v1/proxies/test-all", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("batch after cooldown = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if batch := decodeBody[batchProxyResponse](t, rec); batch.Total != 2 || batch.OKCount != 2 {
		t.Fatalf("batch after cooldown response = %+v", batch)
	}
}

func TestTestAllExtendsWriteDeadline(t *testing.T) {
	var hits atomic.Int32
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/slow" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hits.Add(1)
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	origin.EnableHTTP2 = true
	origin.StartTLS()
	t.Cleanup(origin.Close)
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	proxyHost, proxyPort := startConnectProxy(t)
	f := newWebFixture(t, withPoolOptions(
		proxypool.WithTestTargetURL(origin.URL+"/slow"),
		proxypool.WithTestTransportTLS(&tls.Config{RootCAs: roots}),
		proxypool.WithAllowPrivateTarget(true),
	))
	if _, err := f.pool.Create(t.Context(), proxypool.Input{
		Name: "Slow", Scheme: "http", Host: proxyHost, Port: proxyPort, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewUnstartedServer(f.handler)
	srv.Config.WriteTimeout = 150 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	client := srv.Client()
	client.Timeout = 5 * time.Second
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/proxies/test-all", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(f.cfg.AdminUsername, f.cfg.AdminPassword)
	req.Header.Set("Origin", srv.URL)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("batch request through real http.Server: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read batch response: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Fatalf("batch returned after %v, want >250ms", elapsed)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch status = %d, want 200 (%s)", resp.StatusCode, body)
	}
	var batch batchProxyResponse
	if err := json.Unmarshal(body, &batch); err != nil {
		t.Fatalf("decode batch response %q: %v", body, err)
	}
	if batch.Total != 1 || batch.OKCount != 1 || len(batch.Results) != 1 || !batch.Results[0].Result.OK {
		t.Fatalf("batch response = %+v", batch)
	}
	if hits.Load() != 1 {
		t.Fatalf("origin hits = %d, want 1", hits.Load())
	}
}

func TestLogsDetailProjection(t *testing.T) {
	f := newWebFixture(t)
	base := f.clock.Now().UnixMilli()
	insert := func(created int64, level, module, message, detail string) int64 {
		t.Helper()
		var id int64
		err := f.st.DB().QueryRowContext(t.Context(),
			`INSERT INTO system_logs(created_at,level,module,message,detail_json) VALUES(?,?,?,?,?) RETURNING id`,
			created, level, module, message, detail).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	legacy := insert(base-4000, model.LogLevelInfo, model.LogModSystem, "Legacy flat log",
		`{"source_id":1,"trigger":"manual","http_status":200,"elapsed_ms":42,"route":"http://proxy.local:8080","proxy":"http://proxy.local:8080","product_name":"<script>bad</script>","location":"ok","unknown_key":"leak","__proto__":{"polluted":true},"constructor":"x","password":"leak"}`)
	v1 := insert(base-3000, model.LogLevelWarn, model.LogModProxy, "DetailV1 log",
		`{"v":1,"event":"proxy.test_failed","stage":"proxy_auth","error_code":"proxy_auth_failed","cause":"代理认证失败（用户名或密码错误）","hint":"重新填写用户名和密码","context":{"trigger":"single","proxy_id":7,"elapsed_ms":96,"http_status":null,"password":"leak","__proto__":{"x":1},"unknown":"drop"}}`)
	legacyError := insert(base-2000, model.LogLevelWarn, model.LogModProxy, "Legacy error log",
		`{"error":"HTTP connection or TLS error","route":"proxy","attempt":1,"secret":"leak"}`)
	broken := insert(base-1000, model.LogLevelError, model.LogModSystem, "Broken log", `not-json`)

	rec := f.request(http.MethodGet, "/api/v1/logs?limit=200", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET logs = %d (%s)", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	for _, leaked := range []string{"leak", "__proto__", "unknown_key", "constructor", "password", "secret"} {
		if strings.Contains(raw, leaked) {
			t.Errorf("logs payload leaked %q: %s", leaked, raw)
		}
	}
	page := decodeBody[logsResponse](t, rec)
	byID := make(map[int64]map[string]any, len(page.Logs))
	for _, l := range page.Logs {
		var detail map[string]any
		if err := json.Unmarshal(l.Detail, &detail); err != nil || detail == nil {
			t.Fatalf("log %d detail = %s, want JSON object", l.ID, l.Detail)
		}
		byID[l.ID] = detail
	}

	legacyCtx, _ := byID[legacy]["context"].(map[string]any)
	if legacyCtx["source_id"] != float64(1) || legacyCtx["trigger"] != "manual" || legacyCtx["http_status"] != float64(200) ||
		legacyCtx["elapsed_ms"] != float64(42) || legacyCtx["route"] != "proxy" || legacyCtx["proxy"] != "http://proxy.local:8080" ||
		legacyCtx["product_name"] != "已隐藏" || legacyCtx["location"] != "ok" {
		t.Errorf("legacy normalized context = %+v", legacyCtx)
	}
	for _, k := range []string{"unknown_key", "__proto__", "constructor", "password"} {
		if _, ok := legacyCtx[k]; ok {
			t.Errorf("legacy normalized context retained %q", k)
		}
	}
	if _, ok := byID[legacy]["source_id"]; ok {
		t.Errorf("legacy normalized detail retained top-level source_id: %+v", byID[legacy])
	}

	v1Detail := byID[v1]
	v1Ctx, _ := v1Detail["context"].(map[string]any)
	if v1Detail["v"] != float64(1) || v1Detail["event"] != "proxy.test_failed" || v1Detail["stage"] != "proxy_auth" ||
		v1Detail["error_code"] != "proxy_auth_failed" || v1Detail["cause"] == "" || v1Detail["hint"] == "" ||
		v1Ctx["trigger"] != "single" || v1Ctx["proxy_id"] != float64(7) || v1Ctx["elapsed_ms"] != float64(96) {
		t.Errorf("DetailV1 normalized = %+v", v1Detail)
	}
	if val, ok := v1Ctx["http_status"]; !ok || val != nil {
		t.Errorf("DetailV1 http_status = %v (present=%v), want explicit null", val, ok)
	}
	for _, k := range []string{"password", "__proto__", "unknown"} {
		if _, ok := v1Ctx[k]; ok {
			t.Errorf("DetailV1 context retained %q", k)
		}
	}

	if byID[legacyError]["cause"] != "网络连接或 TLS 握手失败" {
		t.Errorf("legacy error cause = %+v", byID[legacyError])
	}
	if errCtx, _ := byID[legacyError]["context"].(map[string]any); errCtx["route"] != "proxy" || errCtx["attempt"] != float64(1) {
		t.Errorf("legacy error context = %+v", errCtx)
	}
	if string(mustJSON(t, byID[broken])) != "{}" {
		t.Errorf("broken detail = %+v, want {}", byID[broken])
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSettingsMutationLogs(t *testing.T) {
	f := newWebFixture(t)
	const secret = "{{SECRET_smtp_settings_log}}"

	if rec := f.request(http.MethodPatch, "/api/v1/sources/1", map[string]any{"interval_s": 120, "enabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH source = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := f.request(http.MethodPost, "/api/v1/sources/1/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("POST resume = %d (%s)", rec.Code, rec.Body.String())
	}
	items, err := f.st.ListProductsWithWatch(t.Context(), 1)
	if err != nil || len(items) == 0 {
		t.Fatalf("list products: %v", err)
	}
	if rec := f.request(http.MethodPut, fmt.Sprintf("/api/v1/products/%d/watch", items[0].ID), map[string]any{
		"enabled": true, "min_qty": 1, "notify_current": true, "cooldown_s": 300,
	}); rec.Code != http.StatusOK {
		t.Fatalf("PUT watch = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := f.request(http.MethodPut, "/api/v1/settings/smtp", map[string]any{
		"host": "smtp.example.com", "port": 465, "tls_mode": "implicit_tls",
		"username": "smtpuser", "password": secret, "from": "a@example.org", "to": "b@example.net",
	}); rec.Code != http.StatusOK {
		t.Fatalf("PUT smtp = %d (%s)", rec.Code, rec.Body.String())
	}

	logs, _, err := f.st.ListSystemLogs(t.Context(), store.SystemLogFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"system.source_updated":    model.LogModSystem,
		"collector.source_resumed": model.LogModCollector,
		"watch.rule_updated":       model.LogModWatch,
		"notify.smtp_updated":      model.LogModNotify,
	}
	found := map[string]bool{}
	for _, l := range logs {
		if l.Level != model.LogLevelInfo {
			continue
		}
		if strings.Contains(l.Message, secret) || strings.Contains(l.DetailJSON, secret) {
			t.Fatalf("settings log leaked SMTP password: %+v", l)
		}
		var detail map[string]any
		if err := json.Unmarshal([]byte(l.DetailJSON), &detail); err != nil {
			continue
		}
		event, _ := detail["event"].(string)
		if mod, ok := want[event]; ok {
			if l.Module != mod || detail["v"] != float64(1) || detail["stage"] != "settings" {
				t.Errorf("settings log %s = level %s module %s detail %+v", event, l.Level, l.Module, detail)
			}
			found[event] = true
		}
	}
	for event := range want {
		if !found[event] {
			t.Errorf("missing settings mutation log %q", event)
		}
	}
}

func TestGeneralSettingsAPI(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	const path = "/api/v1/settings/general"
	defaults := model.GeneralSettings{SiteName: "GreenCloud", SiteTag: "监控", IconMode: "preset", IconPreset: "shield_pulse", RepoURL: "https://github.com/FelixWorkHub/greencloud-monitor", DefaultPageSize: 20, DefaultProductView: "list"}
	readSettings := func(rec *httptest.ResponseRecorder) model.GeneralSettings {
		t.Helper()
		body := decodeBody[struct {
			Settings   model.GeneralSettings `json:"settings"`
			AppVersion string                `json:"app_version"`
		}](t, rec)
		if body.AppVersion != version.Short() {
			t.Errorf("app_version = %q, want %q", body.AppVersion, version.Short())
		}
		return body.Settings
	}
	get := func() model.GeneralSettings {
		t.Helper()
		rec := f.request("GET", path, nil)
		if rec.Code != 200 {
			t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
		}
		return readSettings(rec)
	}
	if got := get(); got != defaults {
		t.Fatalf("GET defaults = %+v", got)
	}
	for _, method := range []string{"GET", "PUT"} {
		if rec := f.request(method, path, defaults, withoutAuth); rec.Code != 401 {
			t.Errorf("%s without auth = %d", method, rec.Code)
		}
	}
	for _, opt := range []reqOption{withoutOrigin, withHeader("Origin", "https://foreign.example.org"), withHeader("Sec-Fetch-Site", "cross-site")} {
		if rec := f.request("PUT", path, defaults, opt); rec.Code != 403 {
			t.Errorf("CSRF = %d", rec.Code)
		}
	}
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	in := model.GeneralSettings{SiteName: "  UniqueSite  ", SiteTag: " UniqueTag ", IconMode: "upload", IconPreset: "globe_ring", IconDataURL: "data:image/png;base64,iVBORw0KGgo=", RepoURL: "https://example.org/unique-path", DefaultPageSize: 300, DefaultProductView: "card"}
	rec := f.request("PUT", path, in, withoutOrigin, withHeader("Referer", "http://monitor.local/settings"))
	if rec.Code != 200 {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	in.SiteName, in.SiteTag = "UniqueSite", "UniqueTag"
	if readSettings(rec) != in || get() != in {
		t.Fatal("normalized PUT and GET differ")
	}
	logs, _, err := f.st.ListSystemLogs(t.Context(), store.SystemLogFilter{Module: "system"})
	if err != nil || len(logs) != 1 {
		t.Fatalf("audit entries = %v %v", logs, err)
	}
	entry := logs[0]
	var detail map[string]any
	if err := json.Unmarshal([]byte(entry.DetailJSON), &detail); err != nil {
		t.Fatal(err)
	}
	if entry.Message != "已更新通用设置" || entry.Level != "INFO" || detail["v"] != float64(1) || detail["event"] != "system.general_updated" || detail["stage"] != "settings" || len(detail) != 3 {
		t.Fatalf("unexpected audit = %+v", entry)
	}
	for _, sensitive := range []string{in.SiteName, in.SiteTag, "data:image", "iVBORw", "example.org", "unique-path", in.IconPreset, "site_name", "repo_url", "icon_data_url"} {
		if strings.Contains(entry.Message+entry.DetailJSON+output.String(), sensitive) {
			t.Errorf("audit leaked %s", sensitive)
		}
	}
	in.SiteTag, in.RepoURL, in.DefaultPageSize, in.IconDataURL = "", "", 0, ""
	rec = f.request("PUT", path, in)
	in.IconMode = "preset"
	if rec.Code != 200 || readSettings(rec) != in || get() != in {
		t.Fatal("explicit zero, empty strings or fallback lost")
	}
	if _, err := f.st.DB().Exec(`UPDATE settings SET value_json='broken-private-data' WHERE key='general_settings'`); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		rec := f.request(method, path, defaults)
		if rec.Code != 500 || strings.Contains(rec.Body.String(), "broken-private-data") {
			t.Errorf("%s corrupt row status = %d", method, rec.Code)
		}
	}
}

func TestGeneralSettingsRejectsInvalidRequests(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	const path = "/api/v1/settings/general"
	g := model.DefaultGeneralSettings()
	g.SiteName, g.SiteTag = strings.Repeat("云", 40), strings.Repeat("监", 16)
	if rec := f.request("PUT", path, g); rec.Code != 200 {
		t.Fatalf("seed = %d", rec.Code)
	}
	check := func(name string, body any, status int) {
		t.Helper()
		rec := f.request("PUT", path, body)
		if rec.Code != status || !strings.Contains(rec.Body.String(), `"error"`) || strings.Contains(rec.Body.String(), "private-marker") {
			t.Errorf("%s = %d, want %d with safe error", name, rec.Code, status)
		}
	}
	raw := string(mustJSON(t, g))
	for _, body := range []string{"null", "[]", "{}", raw + " {}", raw + " extra", `{"settings":` + raw + `}`} {
		check("object", body, 400)
	}
	check("oversize", `{"site_name":"`+strings.Repeat("x", 1<<20)+`"}`, 413)
	check("oversize malformed", strings.Repeat("x", 1<<20+1), 413)
	chunked := f.request("PUT", path, raw+strings.Repeat(" ", 1<<20), func(r *http.Request) { r.ContentLength = -1 })
	if chunked.Code != 413 {
		t.Errorf("oversize streaming body = %d", chunked.Code)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	for key, value := range fields {
		delete(fields, key)
		check("missing "+key, fields, 400)
		fields[key] = nil
		check("null "+key, fields, 400)
		fields[key] = value
	}
	large := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(append([]byte{255, 216, 255}, make([]byte, 65537-3)...))
	for key, invalid := range map[string][]any{
		"app_version": {"v9.9.9"}, "unknown": {"private-marker"}, "site_name": {"  ", "\tbad", strings.Repeat("云", 41), true}, "site_tag": {"a\n", strings.Repeat("云", 17)},
		"icon_mode": {"none"}, "icon_preset": {"none"}, "icon_data_url": {large, "data:image/svg+xml;base64,AAAA", "data:image/png;base64,/9j/", "data:image/png;base64,====", "data:image/jpeg;base64,/9j/\n", "javascript:private-marker"},
		"repo_url":          {"http://example.org", "https://private-marker@example.org", "https://localhost", "https://127.0.0.1", "https://10.0.0.2", "https://[::1]", "https://example.org:70000", "https://intranet"},
		"default_page_size": {"all", "20", 1, 20.5, -1, 301, true}, "default_product_view": {"grid"},
	} {
		for i, v := range invalid {
			if err := json.Unmarshal([]byte(raw), &fields); err != nil {
				t.Fatal(err)
			}
			fields[key] = v
			check(fmt.Sprintf("%s[%d]", key, i), fields, 400)
			delete(fields, key)
		}
	}
	if got := decodeBody[generalSettingsResponse](t, f.request("GET", path, nil)).Settings; got != g {
		t.Fatal("invalid PUT changed saved values")
	}
	logs, _, err := f.st.ListSystemLogs(t.Context(), store.SystemLogFilter{Module: "system"})
	if err != nil || len(logs) != 1 {
		t.Fatalf("invalid PUT generated audit: %v, %v", logs, err)
	}
}

func TestEventLocationAndSearch(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	_, err := f.st.DB().Exec(`INSERT INTO products(id,source_id,external_id,name,location_key,location_display,stock_state,first_seen_at,last_seen_at,changed_at) VALUES
        (1,1,'PID-A','Fast 50%','k1','Hong Kong','unknown',1,1,1),
        (2,1,'PID_B','Fast 50%','k2','Tokyo','unknown',1,1,1),
        (3,1,'C','Other','','','unknown',1,1,1);
        INSERT INTO stock_events(product_id,revision,kind,after_json,observed_at) VALUES
        (1,1,'discovered','{}',10),(2,1,'discovered','{}',10),(1,2,'sold_out','{}',11),(3,1,'discovered','{}',10)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "page_size=20&"} {
		for _, test := range []struct{ query, ids string }{
			{"location=k1", "31"}, {"location=Hong+Kong", ""}, {"q=++fAsT+", "321"}, {"q=pid-a", "31"}, {"q=oKYo", "2"},
			{"q=%25", "321"}, {"q=_", "2"}, {"q=+", "3421"}, {"q=" + url.QueryEscape("' OR 1=1 --"), ""},
			{"q=fast&location=k1&kind=discovered&product_id=1", "1"}, {"q=fast&location=k1&product_id=2", ""},
			{"kind=unknown", ""}, {"product_id=0&kind=sold_out", "3"}, {"q=" + url.QueryEscape(strings.Repeat("云", 100)), ""},
		} {
			rec := f.request("GET", "/api/v1/events?"+prefix+test.query, nil)
			if rec.Code != 200 {
				t.Fatalf("%s%s = %d", prefix, test.query, rec.Code)
			}
			got := decodeBody[eventsResponse](t, rec)
			var ids string
			for _, event := range got.Events {
				ids += strconv.FormatInt(event.ID, 10)
				if event.ProductID == 1 && (event.LocationKey != "k1" || event.LocationDisplay != "Hong Kong") {
					t.Errorf("event = %+v", event)
				}
			}
			if ids != test.ids || got.Events == nil || (prefix != "" && (got.PageInfo == nil || got.Total != len(test.ids))) {
				t.Fatalf("%s%s = %s, want IDs %s", prefix, test.query, rec.Body.String(), test.ids)
			}
		}
		for _, bad := range []string{"q=" + url.QueryEscape(strings.Repeat("云", 101)), "product_id=-1", "product_id=bad"} {
			if rec := f.request("GET", "/api/v1/events?"+prefix+bad, nil); rec.Code != 400 {
				t.Errorf("invalid filter = %d", rec.Code)
			}
		}
	}
	rec := f.request("GET", "/api/v1/events?product_id=3", nil)
	if !strings.Contains(rec.Body.String(), `"location_key":""`) || !strings.Contains(rec.Body.String(), `"location_display":""`) {
		t.Fatal("empty location fields omitted")
	}
	if _, err := f.st.DB().Exec(`UPDATE products SET location_key='moved',location_display='Paris' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	rec = f.request("GET", "/api/v1/events?location=moved&q=paris&limit=1&cursor=3", nil)
	got := decodeBody[eventsResponse](t, rec)
	if len(got.Events) != 1 || got.Events[0].ID != 1 || got.Events[0].LocationDisplay != "Paris" {
		t.Fatal("cursor did not use current product location")
	}
}

func TestListPageAndLegacyContracts(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	paths := []string{"events", "notifications", "logs"}
	type pageCase struct {
		query                    string
		total, page, size, pages int
		capped                   bool
		count, first             int
	}
	checkPage := func(name string, tc pageCase) {
		t.Helper()
		path := "/api/v1/" + name + "?" + tc.query
		rec := f.request("GET", path, nil)
		if rec.Code != 200 {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
		body := decodeBody[map[string]json.RawMessage](t, rec)
		fields := map[string]any{"total": tc.total, "page": tc.page, "page_size": tc.size, "total_pages": tc.pages, "capped": tc.capped}
		switch name {
		case "events":
			fields["next_cursor"] = ""
		case "logs":
			fields["has_more"] = false
			fields["next_before_id"] = 0
		}
		for key, value := range fields {
			if !bytes.Equal(body[key], mustJSON(t, value)) {
				t.Fatalf("%s %s = %s want %v", path, key, body[key], value)
			}
		}
		var items []struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(body[name], &items); err != nil || items == nil || len(items) != tc.count {
			t.Fatalf("%s got %d rows, want %d, err %v", path, len(items), tc.count, err)
		}
		for i, item := range items {
			if item.ID != int64(tc.first-i) {
				t.Fatalf("%s row %d id = %d want %d", path, i, item.ID, tc.first-i)
			}
		}
	}
	for _, name := range paths {
		checkPage(name, pageCase{"page=9", 0, 1, 20, 1, false, 0, 0})
		checkPage(name, pageCase{"page_size=all", 0, 1, 0, 1, false, 0, 0})
		for _, invalid := range []string{"page", "page=", "page=0", "page=-1", "page=x", "page=1.0", "page=%2B1", "page=9223372036854775808", "page_size=", "page_size=-1", "page_size=25", "page_size=020", "page_size=ALL", "page_size=9999999999999999999999"} {
			if rec := f.request("GET", "/api/v1/"+name+"?"+invalid, nil); rec.Code != 400 {
				t.Errorf("%s?%s = %d", name, invalid, rec.Code)
			}
		}
	}
	// Equal timestamps force the secondary ID ordering on every page boundary.
	_, err := f.st.DB().Exec(`INSERT INTO products(source_id,external_id,name,stock_state,first_seen_at,last_seen_at,changed_at) VALUES(1,'A','First','unknown',1,1,1);
        WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<1000)
        INSERT INTO stock_events(product_id,revision,kind,after_json,observed_at)
            SELECT 1,n,CASE WHEN n<=41 THEN 'discovered' ELSE 'sold_out' END,'{}',1 FROM seq;
        INSERT INTO notification_logs(category,dedupe_key,status,created_at,payload_json)
            SELECT CASE WHEN id<=42 THEN 'stock' ELSE 'test' END,id,CASE WHEN id=42 THEN 'accepted' ELSE 'failed' END,1,'{"raw":"private-marker"}' FROM stock_events ORDER BY id;
        INSERT INTO system_logs(created_at,level,module,message)
            SELECT 1,CASE WHEN id=43 THEN 'WARN' ELSE 'INFO' END,CASE WHEN id=42 THEN 'auth' ELSE 'system' END,CASE WHEN id<=43 THEN 'some_thing' ELSE 'other' END FROM stock_events ORDER BY id;`)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range paths {
		checkPage(name, pageCase{"page_size=0&page=20", 1000, 1, 0, 1, false, 1000, 1000})
	}
	_, err = f.st.DB().Exec(`INSERT INTO stock_events(product_id,revision,kind,after_json,observed_at) VALUES(1,1001,'sold_out','{}',1);
        INSERT INTO notification_logs(category,dedupe_key,status,created_at) VALUES('test','last','pending',1);
        INSERT INTO system_logs(created_at,level,module,message) VALUES(1,'INFO','system','other');`)
	if err != nil {
		t.Fatal(err)
	}
	filters := map[string]string{"events": "kind=discovered&product_id=1", "notifications": "category=stock&status=failed", "logs": "module=+system+&level=+info+&q=+SOME_+"}
	for _, name := range paths {
		for _, tc := range []pageCase{
			{"page=2", 1001, 2, 20, 51, false, 20, 981},
			{"page_size=30", 1001, 1, 30, 34, false, 30, 1001},
			{"page_size=50&page=21", 1001, 21, 50, 21, false, 1, 1},
			{"page_size=100&page=9223372036854775807", 1001, 11, 100, 11, false, 1, 1},
			{"page_size=300&page=2", 1001, 2, 300, 4, false, 300, 701},
			{"page_size=all&page=3", 1001, 1, 0, 1, true, 1000, 1001},
			{"page_size=0", 1001, 1, 0, 1, true, 1000, 1001},
			{"page=9&limit=x&cursor=-1&before_id=bad&" + filters[name], 41, 3, 20, 3, false, 1, 1},
		} {
			checkPage(name, tc)
		}
	}
	for _, tc := range []struct {
		name, query string
		count       int
		cursor      string
	}{
		{"events", "", 50, `"952"`}, {"events", "product_id=1&limit=5", 5, `"997"`}, {"events", "limit=250", 200, `"802"`},
		{"notifications", "", 50, ""}, {"notifications", "limit=250", 200, ""},
		{"logs", "", 100, "902"}, {"logs", "before_id=20&limit=5", 5, "15"},
	} {
		rec := f.request("GET", "/api/v1/"+tc.name+"?"+tc.query, nil)
		body := decodeBody[map[string]json.RawMessage](t, rec)
		var items []json.RawMessage
		if err := json.Unmarshal(body[tc.name], &items); err != nil || rec.Code != 200 || len(items) != tc.count {
			t.Fatalf("legacy %+v = %d rows, %v", tc, len(items), err)
		}
		for _, field := range []string{"page", "page_size", "total", "total_pages", "capped"} {
			if _, ok := body[field]; ok {
				t.Errorf("legacy %s includes %s", tc.name, field)
			}
		}
		switch tc.name {
		case "events":
			if len(body) != 2 || string(body["next_cursor"]) != tc.cursor {
				t.Errorf("legacy event cursor = %s", body["next_cursor"])
			}
		case "notifications":
			if len(body) != 1 || strings.Contains(rec.Body.String(), "private-marker") {
				t.Error("unexpected legacy notification data")
			}
		case "logs":
			if len(body) != 3 || string(body["next_before_id"]) != tc.cursor || string(body["has_more"]) != "true" {
				t.Errorf("legacy log cursor = %s", body["next_before_id"])
			}
		}
	}
	if rec := f.request("GET", "/api/v1/logs?limit=201", nil); rec.Code != 400 {
		t.Errorf("log limit 201 = %d", rec.Code)
	}
	if rec := f.request("GET", "/api/v1/logs?page=1&q="+strings.Repeat("x", 128), nil); rec.Code != 200 {
		t.Errorf("log q 128 = %d", rec.Code)
	}
	for _, invalid := range []string{"module=unknown", "level=debug", "q=" + strings.Repeat("x", 129)} {
		if rec := f.request("GET", "/api/v1/logs?page=1&"+invalid, nil); rec.Code != 400 {
			t.Errorf("invalid log filter = %d", rec.Code)
		}
	}
}

const watchBatchPath = "/api/v1/watches/batch"

func newBatchFixture(t *testing.T) *webFixture {
	t.Helper()
	f := newWebFixture(t, withoutFixture())
	var res model.ParseResult
	for _, id := range []string{"one", "two", "three", "four"} {
		res.Products = append(res.Products, model.ParsedProduct{ExternalID: id, Name: id, StockState: model.StockStateInStock, Qty: new(5)})
	}
	if _, err := f.eng.ApplySnapshot(t.Context(), 1, &res, f.clock.Now().UnixMilli(), watch.SnapshotMeta{}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestWatchBatchPut(t *testing.T) {
	f := newBatchFixture(t)
	put := func(raw string, wantUpdated, wantEnqueued int) []batchWatchDTO {
		t.Helper()
		rec := f.request(http.MethodPut, watchBatchPath, raw)
		if rec.Code != http.StatusOK {
			t.Fatalf("batch %d %s", rec.Code, rec.Body.String())
		}
		body := decodeBody[putWatchBatchResponse](t, rec)
		if body.UpdatedCount != wantUpdated || len(body.Watches) != wantUpdated || body.EnqueuedImmediateCount != wantEnqueued {
			t.Fatalf("batch response %+v", body)
		}
		for _, item := range body.Watches {
			if item.Watch.RuleID <= 0 {
				t.Fatalf("placeholder rule %+v", item)
			}
		}
		return body.Watches
	}
	const overwrite = `{"mode":"overwrite","product_ids":[2,1,2],"enabled":true,"min_qty":3,"notify_current":true,"notify_increase":true,"notify_sold_out":true,"notify_unmetered":true,"cooldown_s":0}`
	first := put(overwrite, 2, 2)
	for i, id := range []int64{2, 1} {
		want := watchDTO{RuleID: first[i].Watch.RuleID, Enabled: true, MinQty: 3, NotifyCurrent: true, NotifyIncrease: true, NotifySoldOut: true, NotifyUnmetered: true, CooldownS: 1800}
		if first[i].ProductID != id || first[i].Watch != want {
			t.Fatalf("overwrite item %d: %+v", i, first[i])
		}
	}
	logs, _, err := f.st.ListSystemLogs(t.Context(), store.SystemLogFilter{Module: model.LogModWatch})
	if err != nil || len(logs) != 1 || logs[0].Level != model.LogLevelInfo {
		t.Fatalf("expected one watch INFO, got %+v err=%v", logs, err)
	}
	rec := f.request(http.MethodGet, "/api/v1/logs?module=watch", nil)
	api := decodeBody[logsResponse](t, rec)
	if rec.Code != http.StatusOK || len(api.Logs) != 1 || api.Logs[0].ID != logs[0].ID {
		t.Fatalf("logs API: %s", rec.Body.String())
	}
	for _, raw := range []string{logs[0].DetailJSON, string(api.Logs[0].Detail)} {
		var detail struct {
			V            int
			Event, Stage string
			Context      map[string]any
		}
		if err := json.Unmarshal([]byte(raw), &detail); err != nil {
			t.Fatal(err)
		}
		c := detail.Context
		if detail.V != 1 || detail.Event != "watch.batch_updated" || detail.Stage != "settings" || len(c) != 5 || c["mode"] != "overwrite" || c["enabled"] != true || c["total_count"] != 2.0 || c["updated_count"] != 2.0 || c["enqueued_immediate_count"] != 2.0 {
			t.Fatalf("batch audit detail: %s", raw)
		}
	}
	retry := put(overwrite, 2, 0)
	if retry[0] != first[0] || retry[1] != first[1] {
		t.Fatalf("retry changed rules: %+v", retry)
	}
	// Explicit false and zero are valid for a disabled overwrite. Toggle must
	// preserve the custom values and ignore any decodable settings in its body.
	custom := put(`{"mode":"overwrite","product_ids":[1],"enabled":false,"min_qty":9,"notify_current":false,"notify_increase":false,"notify_sold_out":true,"notify_unmetered":true,"cooldown_s":0}`, 1, 0)
	want := watchDTO{RuleID: first[1].Watch.RuleID, MinQty: 9, NotifySoldOut: true, NotifyUnmetered: true}
	if custom[0].Watch != want {
		t.Fatalf("disabled overwrite: %+v", custom)
	}
	off := put(`{"mode":"toggle","product_ids":[2,3],"enabled":false,"min_qty":-2,"notify_current":false,"cooldown_s":-1}`, 2, 0)
	first[0].Watch.Enabled = false
	def := defaultWatchDTO()
	def.RuleID = off[1].Watch.RuleID
	if off[0] != first[0] || off[1] != (batchWatchDTO{ProductID: 3, Watch: def}) {
		t.Fatalf("toggle off: %+v", off)
	}
	on := put(`{"mode":"toggle","product_ids":[1,4,2],"enabled":true,"notify_current":true,"min_qty":1,"cooldown_s":5}`, 3, 1)
	want.Enabled = true
	def.Enabled = true
	def.RuleID = on[1].Watch.RuleID
	first[0].Watch.Enabled = true
	if on[0] != (batchWatchDTO{ProductID: 1, Watch: want}) || on[1] != (batchWatchDTO{ProductID: 4, Watch: def}) || on[2] != first[0] {
		t.Fatalf("toggle on: %+v", on)
	}
}

func TestWatchBatchValidationAndAtomicity(t *testing.T) {
	f := newBatchFixture(t)
	checkError := func(body any, status int) {
		t.Helper()
		rec := f.request(http.MethodPut, watchBatchPath, body)
		if rec.Code != status || decodeBody[map[string]string](t, rec)["error"] == "" {
			t.Fatalf("batch %.200v: got %d %s, want %d", body, rec.Code, rec.Body.String(), status)
		}
	}
	const toggle = `{"mode":"toggle","product_ids":[1,2],"enabled":true}`
	for _, raw := range []string{"", `null`, `[]`, `{}`, toggle + ` {}`, toggle + ` null`, toggle + ` trailing`,
		`{"product_ids":[1],"enabled":false}`, `{"mode":"toggle","enabled":true}`, `{"mode":"toggle","product_ids":[1]}`,
		strings.Replace(toggle, `toggle`, `partial`, 1), strings.Replace(toggle, `true`, `null`, 1), strings.Replace(toggle, `true`, `1`, 1),
		strings.Replace(toggle, `}`, `,"rule_id":1}`, 1), strings.Replace(toggle, `}`, `,"acknowledge_identity":false}`, 1),
		strings.Replace(toggle, `}`, `,"min_qty":"2"}`, 1), strings.Replace(toggle, `}`, `,"unknown":null}`, 1),
	} {
		checkError(raw, http.StatusBadRequest)
	}
	for _, ids := range []string{`null`, `[]`, `[1,0]`, `[-1]`, `[null]`, `["1"]`, `[1.5]`, `[9223372036854775808]`, `[2,1,99999]`, `[` + strings.Repeat("1,", 200) + `1]`} {
		checkError(strings.Replace(toggle, `[1,2]`, ids, 1), http.StatusBadRequest)
	}
	overwrite := map[string]any{"mode": "overwrite", "enabled": false, "product_ids": []int64{1, 2}, "min_qty": 1, "notify_current": false, "notify_increase": false, "notify_sold_out": false, "notify_unmetered": false, "cooldown_s": 0}
	for _, field := range []string{"enabled", "min_qty", "notify_current", "notify_increase", "notify_sold_out", "notify_unmetered", "cooldown_s"} {
		original := overwrite[field]
		delete(overwrite, field)
		checkError(overwrite, http.StatusBadRequest)
		overwrite[field] = nil
		checkError(overwrite, http.StatusBadRequest)
		overwrite[field] = original
	}
	overwrite["min_qty"] = 0
	checkError(overwrite, http.StatusBadRequest)
	overwrite["min_qty"], overwrite["cooldown_s"] = 1, -1
	checkError(overwrite, http.StatusBadRequest)
	checkError(toggle+strings.Repeat(" ", 1<<20), http.StatusRequestEntityTooLarge)
	f.handler = NewHandler(f.st, nil, nil, nil, f.cfg)
	checkError(toggle, http.StatusServiceUnavailable)
	f.handler = NewHandler(f.st, f.eng, nil, nil, f.cfg)
	_, err := f.st.DB().Exec(`CREATE TEMP TRIGGER reject_second BEFORE INSERT ON watch_rules WHEN NEW.product_id=2 BEGIN SELECT RAISE(ABORT, 'forced failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	// A missing ID must be rejected before even trying the first insert.
	checkError(`{"mode":"toggle","product_ids":[2,99999],"enabled":true}`, http.StatusBadRequest)
	checkError(toggle, http.StatusInternalServerError)
	var n int
	err = f.st.DB().QueryRow(`SELECT (SELECT count(*) FROM watch_rules)+(SELECT count(*) FROM rule_state)+(SELECT count(*) FROM notification_logs)+(SELECT count(*) FROM system_logs WHERE module='watch')`).Scan(&n)
	if err != nil || n != 0 {
		t.Fatalf("rejected batch left %d rows: %v", n, err)
	}
	rec := f.request(http.MethodPut, watchBatchPath, strings.Replace(toggle, `[1,2]`, `[`+strings.Repeat("1,", 199)+`1]`, 1))
	if rec.Code != http.StatusOK || decodeBody[putWatchBatchResponse](t, rec).UpdatedCount != 1 {
		t.Fatalf("raw 200: %d %s", rec.Code, rec.Body.String())
	}
}

func TestWatchBatchSecurity(t *testing.T) {
	f := newBatchFixture(t)
	check := func(want int, opts ...reqOption) {
		t.Helper()
		rec := f.request(http.MethodPut, watchBatchPath, `{"mode":"toggle","product_ids":[1],"enabled":true}`, opts...)
		if rec.Code != want {
			t.Fatalf("batch auth: got %d want %d (%s)", rec.Code, want, rec.Body.String())
		}
	}
	check(http.StatusUnauthorized, withoutAuth)
	check(http.StatusForbidden, withoutOrigin)
	check(http.StatusForbidden, withHeader("Origin", "https://example.org"))
	check(http.StatusForbidden, withoutOrigin, withHeader("Referer", "https://example.org/"))
	check(http.StatusForbidden, withHeader("Sec-Fetch-Site", "cross-site"))
	check(http.StatusOK, withoutOrigin, withHeader("Referer", "http://monitor.local/"))
	for range authMaxFailures - 1 {
		check(http.StatusUnauthorized, withBasicAuth("admin", "wrong"))
	}
	check(http.StatusTooManyRequests, withBasicAuth("admin", "wrong"))
	check(http.StatusTooManyRequests)
}

func TestProductsETagTracksOnlyNewErrors(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	const path = "/api/v1/products"
	rec := f.request("GET", path, nil)
	etag := rec.Header().Get("ETag")
	if rec.Code != 200 || etag == "" || !strings.Contains(rec.Body.String(), `"latest_error_log_id":0`) {
		t.Fatal(rec.Code, rec.Body)
	}
	for _, level := range []string{"INFO", "WARN", "ERROR", "INFO", "ERROR"} {
		if err := f.st.InsertSystemLog(t.Context(), model.SystemLog{Level: level, Module: "auth", Message: "test"}); err != nil {
			t.Fatal(err)
		}
		rec = f.request("GET", path, nil, withHeader("If-None-Match", etag))
		if level == "ERROR" {
			id, err := f.st.LatestErrorLogID(t.Context())
			if err != nil || rec.Code != 200 || decodeBody[productsResponse](t, rec).LatestErrorLogID != id || rec.Header().Get("ETag") == etag {
				t.Fatal(rec.Code, id, err)
			}
			etag = rec.Header().Get("ETag")
			rec = f.request("GET", path, nil, withHeader("If-None-Match", etag))
		}
		if rec.Code != 304 || rec.Body.Len() != 0 {
			t.Fatal(level, rec.Code)
		}
	}
}

const mailTemplatesPath = "/api/v1/settings/email-templates"
const previewPath = mailTemplatesPath + "/preview"
const smtpPath = "/api/v1/settings/smtp"
const smtpTestPath = smtpPath + "/test"

func TestMailEndpointGuards(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	for _, route := range []struct{ method, path string }{{"GET", mailTemplatesPath}, {"PUT", mailTemplatesPath}, {"POST", previewPath}, {"POST", smtpTestPath}, {"PUT", smtpPath}} {
		check := func(body any, want int, opts ...reqOption) {
			t.Helper()
			rec := f.request(route.method, route.path, body, opts...)
			if rec.Code != want {
				t.Fatalf("%s %s got %d want %d: %s", route.method, route.path, rec.Code, want, rec.Body)
			}
		}
		check(nil, 401, withoutAuth)
		if route.method == "GET" {
			continue
		}
		check(nil, 403, withoutOrigin)
		check(nil, 403, withHeader("Origin", "https://evil.example.org"))
		check(strings.Repeat(" ", 1<<20)+"{}", 413)
		for _, input := range []string{`null`, `[]`, `{} {}`, `{"unknown":1}`, `{"scenario":null}`} {
			check(input, 400)
		}
		if route.path != smtpTestPath {
			check(nil, 400)
		}
	}
	for _, body := range []string{`{"template":null}`, `{"template":""}`, `{"template":"restocked"}`, `{"template":"test","scenario":"test"}`, `{"template":{}}`} {
		if rec := f.request("POST", smtpTestPath, body); rec.Code != 400 || strings.Contains(rec.Body.String(), "elapsed_ms") {
			t.Fatal(body, rec.Code, rec.Body)
		}
	}
	for _, body := range []string{`{"templates":null}`, `{"templates":{}}`, `{"templates":{"test":null}}`} {
		if rec := f.request("PUT", mailTemplatesPath, body); rec.Code != 400 {
			t.Fatal(body, rec.Code)
		}
	}
	if rows, err := f.st.ListNotifications(t.Context(), "", "", 20); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	f.handler = NewHandler(f.st, f.eng, f.col, nil, f.cfg)
	for _, route := range []struct{ method, path string }{{"GET", mailTemplatesPath}, {"PUT", mailTemplatesPath}, {"POST", previewPath}, {"POST", smtpTestPath}} {
		if rec := f.request(route.method, route.path, nil); rec.Code != 503 {
			t.Fatal(route, rec.Code)
		}
	}
}

func TestTemplatePreviewContractAndAudit(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	ctx := t.Context()
	rec := f.request("GET", mailTemplatesPath, nil)
	settings := decodeBody[notify.TemplateSettings](t, rec)
	if rec.Code != 200 || len(settings.Defaults) != 4 || len(settings.Templates) != 4 || len(settings.Variables["test"]) != 4 || len(settings.Variables["stock"]) != 18 || len(settings.Variables["alert"]) != 6 || len(settings.Variables["recovery"]) != 5 || len(settings.Allowlist.Attributes) != 5 || len(settings.Allowlist.Attributes["th"]) != 8 || len(settings.Allowlist.DisplayValues) != 6 {
		t.Fatal("invalid template schema", rec.Body)
	}
	for _, tc := range []struct{ kind, scenario, want string }{{"stock", "restocked", "0 → 5"}, {"stock", "sold_out", "5 → 0"}, {"stock", "qty_increased", "2 → 5"}, {"alert", "alert", "fetch_error"}, {"recovery", "recovery", "fetch_error"}, {"test", "test", "测试邮件"}} {
		draft := settings.Defaults[tc.kind]
		draft.Subject = "草稿 {{site_name}}"
		rec = f.request("POST", previewPath, map[string]any{"kind": tc.kind, "scenario": tc.scenario, "template": draft})
		out := decodeBody[notify.Rendered](t, rec)
		if rec.Code != 200 || out.Subject != "草稿 GreenCloud" || !strings.Contains(out.Text, tc.want) || !strings.Contains(out.HTML, tc.want) || out.Warnings == nil || len(out.Warnings) != 0 {
			t.Fatal(tc, rec.Code, out)
		}
	}
	if _, ok, err := f.st.LoadNotificationTemplates(ctx); ok || err != nil {
		t.Fatal(ok, err)
	}
	if rows, err := f.st.ListNotifications(ctx, "", "", 20); err != nil || len(rows) != 0 || f.requests.Load() != 0 {
		t.Fatal(rows, err)
	}
	if rows, _, err := f.st.ListSystemLogs(ctx, store.SystemLogFilter{}); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	bundle := settings.Defaults
	draft := bundle["stock"]
	draft.Subject = "  confidential {{foo}}  "
	draft.Mode = "custom_html"
	draft.BodyText = ""
	draft.CustomHTML = `<script>bad()</script><p>private_body {{product_name}}</p><a href="{{order_url}}">购买</a>`
	bundle["stock"] = draft
	put := func() *httptest.ResponseRecorder {
		return f.request("PUT", mailTemplatesPath, map[string]any{"templates": bundle})
	}
	rec = put()
	saved := decodeBody[notify.SavedTemplates](t, rec)
	if rec.Code != 200 || len(saved.Warnings) != 4 || len(saved.Warnings["stock"]) != 2 || saved.Templates["stock"].Subject != "confidential {{foo}}" || strings.Contains(saved.Templates["stock"].CustomHTML, "script") || !strings.Contains(saved.Templates["stock"].CustomHTML, "{{order_url}}") {
		t.Fatal(rec.Code, rec.Body)
	}
	for kind, warnings := range saved.Warnings {
		if warnings == nil {
			t.Fatal(kind, "null warnings")
		}
	}
	bundle["extra"] = draft
	if rec = put(); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	delete(bundle, "extra")
	delete(bundle, "test")
	if rec = put(); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	bundle["stock"] = settings.Templates["stock"]
	bundle["test"] = model.NotificationTemplate{Mode: "invalid"}
	if rec = put(); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	got := decodeBody[notify.TemplateSettings](t, f.request("GET", mailTemplatesPath, nil))
	if got.Templates["stock"] != saved.Templates["stock"] || got.Defaults["stock"] != settings.Templates["stock"] {
		t.Fatal("partial write or mutated defaults")
	}
	rows, _, err := f.st.ListSystemLogs(ctx, store.SystemLogFilter{})
	if err != nil || len(rows) != 1 || rows[0].Level != "INFO" || rows[0].Module != "notify" || rows[0].Message != "已更新通知邮件模板" {
		t.Fatal(rows, err)
	}
	detail := rows[0].DetailJSON
	if !strings.Contains(detail, `"event":"notify.templates_updated"`) || !strings.Contains(detail, `"stage":"settings"`) || strings.Contains(detail, "confidential") || strings.Contains(detail, "private_body") || strings.Contains(detail, "foo") {
		t.Fatal(detail)
	}
	if _, err = f.st.DB().Exec(`UPDATE settings SET value_json='{}' WHERE key='notification_templates'`); err != nil {
		t.Fatal(err)
	}
	bundle = settings.Templates
	if f.request("GET", mailTemplatesPath, nil).Code != 500 || put().Code != 500 {
		t.Fatal("corrupt settings replaced")
	}
}

func TestMailTemplateInputBoundaries(t *testing.T) {
	f := newWebFixture(t, withoutFixture())
	base := map[string]any{"mode": "card", "accent_color": "#AAbb00", "subject": strings.Repeat("字", 200), "body_text": strings.Repeat("🙂", 8000), "custom_html": strings.Repeat("字", 10922) + "ab"}
	check := func(want int) {
		t.Helper()
		defaults := notify.DefaultTemplates()
		data := map[string]any{"stock": base, "alert": defaults["alert"], "test": defaults["test"], "recovery": defaults["recovery"]}
		for _, rec := range []*httptest.ResponseRecorder{f.request("POST", previewPath, map[string]any{"kind": "stock", "template": base}), f.request("PUT", mailTemplatesPath, map[string]any{"templates": data})} {
			if rec.Code != want {
				t.Fatalf("got %d, want %d", rec.Code, want)
			}
		}
	}
	check(200)
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"subject", strings.Repeat("字", 201)}, {"body_text", strings.Repeat("🙂", 8001)}, {"custom_html", strings.Repeat("字", 10923)},
		{"subject", "\rhello"}, {"subject", "hello\n"}, {"subject", "\t"}, {"subject", "a\u0000b"}, {"subject", " "}, {"subject", nil}, {"body_text", " "}, {"custom_html", nil},
		{"mode", "html"}, {"accent_color", "#abc"}, {"accent_color", "#1234gg"}, {"unexpected", true},
	} {
		old, existed := base[tc.key]
		base[tc.key] = tc.value
		check(400)
		if existed {
			base[tc.key] = old
		} else {
			delete(base, tc.key)
		}
	}
	base["mode"] = "custom_html"
	base["custom_html"] = " \n "
	check(400)
	for _, scenario := range []any{"alert", "", nil, "became_unmetered", 1} {
		rec := f.request("POST", previewPath, map[string]any{"kind": "stock", "template": notify.DefaultTemplates()["stock"], "scenario": scenario})
		if rec.Code != 400 {
			t.Fatal(scenario, rec.Code)
		}
	}
}

func TestSMTPDynamicCooldownAndSavedSelections(t *testing.T) {
	srv := startTestSMTPServer(t)
	f := newWebFixture(t, withoutFixture(), withMailerOptions(notify.WithTLSConfig(srv.tlsConfig)))
	host, portStr, err := net.SplitHostPort(srv.addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	in := map[string]any{"host": host, "port": port, "tls_mode": "implicit_tls", "from": "a@example.org", "to": "b@example.org"}
	for _, value := range []any{-1, 301, 0.1, "10", nil} {
		in["test_cooldown_seconds"] = value
		if rec := f.request("PUT", smtpPath, in); rec.Code != 400 {
			t.Fatal(value, rec.Code)
		}
	}
	for _, sec := range []int{300, 0, 17} {
		in["test_cooldown_seconds"] = sec
		for range 2 {
			rec := f.request("PUT", smtpPath, in)
			if rec.Code != 200 || decodeBody[model.SMTPSettingsDTO](t, rec).TestCooldownS != sec || decodeBody[model.SMTPSettingsDTO](t, f.request("GET", smtpPath, nil)).TestCooldownS != sec {
				t.Fatal(sec, rec.Body)
			}
			delete(in, "test_cooldown_seconds")
		}
	}
	bundle := notify.DefaultTemplates()
	for k, v := range bundle {
		v.Subject = "已保存 " + k
		bundle[k] = v
	}
	if rec := f.request("PUT", mailTemplatesPath, map[string]any{"templates": bundle}); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	start := f.clock.Now()
	for i, kind := range []string{"test", "test", "test", "stock", "alert", "recovery"} {
		var body any = map[string]string{"template": kind}
		if i == 0 {
			body = nil
		}
		if i == 1 {
			f.clock.Advance(15450 * time.Millisecond)
			rec := f.request("POST", smtpTestPath, `{"template":"stock"}`)
			if rec.Code != 429 || rec.Header().Get("Retry-After") != "2" || decodeBody[rateLimitResponse](t, rec).RetryAt != start.Add(17*time.Second).UTC().Format(time.RFC3339) {
				t.Fatal(rec.Code, rec.Body)
			}
			in["test_cooldown_seconds"] = 0
			if rec = f.request("PUT", smtpPath, in); rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			body = `{}`
		}
		rec := f.request("POST", smtpTestPath, body)
		if rec.Code != 200 || !decodeBody[testEmailResponse](t, rec).OK {
			t.Fatal(kind, rec.Code, rec.Body)
		}
		select {
		case <-srv.messages:
		case <-time.After(time.Second):
			t.Fatal("no SMTP message")
		}
		n, err := f.st.GetNotification(t.Context(), int64(i+1))
		want, trigger := "已保存 "+kind, kind
		if kind != "test" {
			want = "[测试] " + want
		}
		if kind == "stock" {
			trigger = "restocked"
		}
		if err != nil || n.Category != "test" || n.Subject != want || n.Status != "accepted" || !strings.Contains(n.PayloadJSON, `"trigger_type":"`+trigger+`"`) {
			t.Fatal(kind, n, err)
		}
	}
}
