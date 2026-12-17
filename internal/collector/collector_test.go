package collector

import (
	"bytes"
	"compress/gzip"
	"errors"
	"greencloud-monitor/internal/syslog"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/watch"
)

type mock func(*http.Request) *http.Response

func (f mock) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func reply(code int, body string, fields ...string) *http.Response {
	h := http.Header{}
	h.Set("Content-Type", "text/html")
	for i := 0; i < len(fields); i += 2 {
		h.Set(fields[i], fields[i+1])
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

type fixture struct {
	t   *testing.T
	c   *Collector
	st  *store.Store
	now time.Time
}

func setup(t *testing.T, respond mock) *fixture {
	st, err := store.Open(filepath.Join(t.TempDir(), "monitor.db"), 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{t: t, st: st, now: time.Unix(1700000000, 0)}
	f.c = New(st, watch.New(st), config.Config{HTTPUserAgent: "local-test"}, WithClock(func() time.Time { return f.now }), WithJitter(func(d time.Duration) time.Duration { return d }), WithHTTPClient(&http.Client{Transport: respond}))
	return f
}

func (f *fixture) wait() model.Source {
	f.t.Helper()
	until := time.Now().Add(5 * time.Second)
	for {
		f.c.mu.Lock()
		n := len(f.c.runs)
		f.c.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(until) {
			f.t.Fatal("stuck run")
		}
		time.Sleep(time.Millisecond)
	}
	s, err := f.st.GetSource(f.t.Context(), 1)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) poll() model.Source {
	f.t.Helper()
	if _, _, err := f.c.TriggerManualRefresh(f.t.Context(), 1); err != nil {
		f.t.Fatal(err)
	}
	return f.wait()
}

func (f *fixture) logs(cat string, n int) {
	f.t.Helper()
	logs, err := f.st.ListNotifications(f.t.Context(), cat, "", 100)
	if err != nil || len(logs) != n {
		f.t.Fatalf("got %d %s, want %d, err=%v", len(logs), cat, n, err)
	}
}

func TestConditionalAndAge(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/budget_kvm_42.html")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	f := setup(t, func(req *http.Request) *http.Response {
		n++
		if req.URL.String() != model.DefaultSourceURL || req.UserAgent() != "local-test" || req.Header.Get("Accept-Encoding") != "gzip, br" {
			t.Errorf("unexpected request %s", req.URL)
		}
		if n == 1 || n == 10 {
			if req.Header.Get("If-None-Match") != "" || req.Header.Get("If-Modified-Since") != "" {
				t.Error("expected unconditional request")
			}
			var buf bytes.Buffer
			enc := "gzip"
			var w io.WriteCloser = gzip.NewWriter(&buf)
			if n == 10 {
				enc = "br"
				w = brotli.NewWriter(&buf)
			}
			w.Write(raw)
			w.Close()
			return reply(200, buf.String(), "ETag", "abc", "Last-Modified", "then", "Content-Encoding", enc)
		}
		if req.Header.Get("If-None-Match") != "abc" || req.Header.Get("If-Modified-Since") != "then" {
			t.Error("missing validators")
		}
		if n == 11 {
			return reply(304, "", "Age", "121")
		}
		return reply(304, "")
	})
	first := f.poll()
	if first.LastValidCount == nil {
		t.Fatal(first)
	}
	for i := 2; i <= 10; i++ {
		f.now = f.now.Add(time.Minute)
		s := f.poll()
		if *s.LastValidatedAt != f.now.UnixMilli() || i < 10 && *s.LastBodyAt != *first.LastBodyAt {
			t.Fatal(s)
		}
	}
	f.now = f.now.Add(time.Minute)
	s := f.poll()
	if s.ConsecutiveFailures != 1 || *s.LastValidatedAt == f.now.UnixMilli() || s.LastError != errAge.Error() {
		t.Fatal(s)
	}
	events, err := f.st.ListEvents(t.Context(), 0, "", 0, 500)
	if err != nil || len(events) != *first.LastValidCount {
		t.Fatal(len(events), err)
	}
}

func TestRateLimit(t *testing.T) {
	f := setup(t, func(*http.Request) *http.Response { return reply(429, "", "Retry-After", "1200") })
	for i, delay := range []time.Duration{20 * time.Minute, 30 * time.Minute, time.Hour} {
		s := f.poll()
		h, err := f.st.GetHostLimit(t.Context(), s.Host)
		if err != nil || h.RateLimitCount != i+1 || h.NotBefore != s.NextDueAt || s.NextDueAt != f.now.Add(delay).UnixMilli() {
			t.Fatal(h, s, err)
		}
		if i == 2 && (s.PausedReason != "rate_limited_3x" || h.PausedReason != s.PausedReason) {
			t.Fatal(s, h)
		}
		f.now = f.now.Add(delay)
	}
	f.logs("alert", 2)
	if _, _, err := f.c.TriggerManualRefresh(t.Context(), 1); !errors.Is(err, ErrSourcePaused) {
		t.Fatal(err)
	}
	if retryAfter(f.now.UTC().Format(http.TimeFormat), f.now) != f.now.UnixMilli() {
		t.Fatal("HTTP date")
	}
}

func TestPauseDedupAndRecovery(t *testing.T) {
	for _, resp := range []mock{func(*http.Request) *http.Response { return reply(403, "") }, func(*http.Request) *http.Response { return reply(200, "", "cf-mitigated", "challenge") }, func(*http.Request) *http.Response { return reply(200, `<form id="challenge-form"></form>`) }, func(*http.Request) *http.Response { return reply(302, "", "Location", "/login") }} {
		healthy := false
		f := setup(t, func(req *http.Request) *http.Response {
			if healthy {
				return reply(304, "")
			}
			return resp(req)
		})
		for range 2 {
			s := f.poll()
			if s.PausedReason == "" {
				t.Fatal(s)
			}
			f.logs("alert", 1)
			f.now = f.now.Add(time.Minute)
			if _, err := f.c.ResumeSource(t.Context(), 1); err != nil {
				t.Fatal(err)
			}
		}
		healthy = true
		f.poll()
		f.logs("recovery", 0)
		f.now = f.now.Add(time.Minute)
		f.poll()
		f.logs("recovery", 1)
		f.now = f.now.Add(time.Minute)
		f.poll()
		f.logs("recovery", 1)
	}
}

func TestManualSingleflight(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var total atomic.Int32
	f := setup(t, func(*http.Request) *http.Response {
		if total.Add(1) == 1 {
			close(started)
		}
		<-release
		return reply(304, "")
	})
	ctx := t.Context()
	run, _, err := f.c.admit(ctx, 1, "scheduled")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			id, retry, err := f.c.TriggerManualRefresh(ctx, 1)
			if err != nil || retry != nil || id != run {
				t.Error(id, retry, err)
			}
		})
	}
	wg.Wait()
	close(release)
	f.wait()
	for range 10 {
		_, retry, err := f.c.TriggerManualRefresh(ctx, 1)
		if !errors.Is(err, ErrRateLimited) || retry == nil || !retry.Equal(f.now.Add(30*time.Second)) {
			t.Fatal(retry, err)
		}
	}
	if total.Load() != 1 {
		t.Fatal(total.Load())
	}
}

func TestPrivateAndSize(t *testing.T) {
	c := New(nil, nil, config.Config{}, WithAllowedHosts([]string{"127.0.0.1"}))
	s := model.Source{Host: "127.0.0.1", URL: "https://127.0.0.1/"}
	if r := c.fetch(t.Context(), s, false); !errors.Is(r.err, netguard.ErrPrivate) {
		t.Fatal(r.err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write(make([]byte, bodyLimit+1))
	gz.Close()
	f := setup(t, func(*http.Request) *http.Response { return reply(200, buf.String(), "Content-Encoding", "gzip") })
	if s := f.poll(); s.LastError != errBody.Error() {
		t.Fatal(s)
	}
}

func TestBackoff(t *testing.T) {
	f := setup(t, func(*http.Request) *http.Response { return reply(503, "") })
	for i := range 4 {
		s := f.poll()
		if s.NextDueAt != f.now.Add(time.Minute<<i).UnixMilli() {
			t.Fatal(s)
		}
		if i < 2 {
			f.logs("alert", 0)
		} else {
			f.logs("alert", 1)
		}
		f.now = time.UnixMilli(s.NextDueAt)
	}
	g := setup(t, func(*http.Request) *http.Response { return reply(200, "<html></html>") })
	g.poll()
	g.logs("alert", 1)
}

func TestRedirectFloor(t *testing.T) {
	var f *fixture
	requests := 0
	f = setup(t, func(req *http.Request) *http.Response {
		requests++
		if requests == 1 {
			// Simulate a clock advance during the first exchange to skip real waiting.
			f.now = f.now.Add(floor)
			resp := reply(301, "", "Location", model.DefaultSourceURL+"/")
			resp.Request = req
			return resp
		}
		h, err := f.st.GetHostLimit(t.Context(), model.DefaultSourceHost)
		if err != nil || h.NotBefore != f.now.Add(floor).UnixMilli() {
			t.Errorf("missing redirect reservation %v %v", h, err)
		}
		return reply(304, "")
	})
	if s := f.poll(); requests != 2 || s.LastHTTP == nil || *s.LastHTTP != 304 {
		t.Fatal(s, requests)
	}
	if _, retry, err := f.c.TriggerManualRefresh(t.Context(), 1); !errors.Is(err, ErrRateLimited) || retry == nil || !retry.Equal(f.now.Add(floor)) {
		t.Fatal(err, retry)
	}
	for _, target := range []string{model.DefaultSourceURL + "/product-order", "https://other.example/", "http://greencloudvps.com/"} {
		g := setup(t, func(req *http.Request) *http.Response { return reply(302, "", "Location", target) })
		if s := g.poll(); s.LastError != errTarget.Error() {
			t.Fatal(s)
		}
	}
}

func TestScheduler(t *testing.T) {
	started := make(chan struct{}, 1)
	f := setup(t, func(*http.Request) *http.Response { started <- struct{}{}; return reply(304, "") })
	if f.c.IsHealthy(time.Minute) {
		t.Fatal("healthy before start")
	}
	f.c.Start(t.Context())
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("missing scheduled fetch")
	}
	if !f.c.IsHealthy(time.Minute) || !f.c.LastHeartbeat().Equal(f.now) {
		t.Fatal("scheduler heartbeat")
	}
	if s := f.wait(); s.LastValidatedAt == nil {
		t.Fatal(s)
	}
}

func TestManualRefreshHostFloorAndScheduledBackoff(t *testing.T) {
	ctx := t.Context()
	f := setup(t, func(*http.Request) *http.Response { return reply(429, "") })
	if err := f.st.UpdateSourceConfig(ctx, 1, true, 900); err != nil {
		t.Fatal(err)
	}
	transport := f.c.client.Transport
	f.c.client.Transport = failingTransport{err: errors.New("network unavailable")}
	start := f.now
	s := f.poll()
	if s.NextDueAt != start.Add(15*time.Minute).UnixMilli() || s.ConsecutiveFailures != 1 {
		t.Fatal(s)
	}
	f.now = start.Add(29 * time.Second)
	if _, retry, err := f.c.TriggerManualRefresh(ctx, 1); !errors.Is(err, ErrRateLimited) || retry == nil || !retry.Equal(start.Add(floor)) {
		t.Fatal(retry, err)
	}
	f.now = start.Add(floor)
	if _, retry, err := f.c.admit(ctx, 1, "scheduled"); !errors.Is(err, ErrRateLimited) || retry == nil || retry.UnixMilli() != s.NextDueAt {
		t.Fatal(retry, err)
	}
	f.c.client.Transport = transport
	s = f.poll()
	if s.LastHTTP == nil || *s.LastHTTP != 429 || s.NextDueAt != f.now.Add(15*time.Minute).UnixMilli() {
		t.Fatal(s)
	}
	f.now = f.now.Add(floor)
	if _, retry, err := f.c.TriggerManualRefresh(ctx, 1); !errors.Is(err, ErrRateLimited) || retry == nil || retry.UnixMilli() != s.NextDueAt {
		t.Fatal(retry, err)
	}
}

func TestRunEvidenceMatchesPersistedDiagnosis(t *testing.T) {
	f := setup(t, func(*http.Request) *http.Response { return reply(429, "private upstream") })
	WithLogger(syslog.New(f.st))(f.c)
	id, _, err := f.c.TriggerManualRefresh(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	s := f.wait()
	run, err := f.st.GetFetchRun(t.Context(), 1, id)
	if err != nil || s.LastError != "目标网站返回 HTTP 429" || run.ErrorText != s.LastError {
		t.Fatal(err, run.ErrorText, s.LastError)
	}
	rows, _, err := f.st.ListSystemLogs(t.Context(), store.SystemLogFilter{Module: "collector", Query: id})
	if err != nil || len(rows) != 2 {
		t.Fatal(err, len(rows))
	}
	for _, key := range []string{`"event":"collector.fetch_failed"`, `"route":"direct"`, `"error_code":"target_http_error"`, `"http_status":429`, `"attempts":1`, `"not_before":`, `"next_due_at":`, s.LastError} {
		if !strings.Contains(rows[0].DetailJSON, key) {
			t.Fatal(key, rows[0])
		}
	}
}
