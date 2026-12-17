// Package collector schedules and fetches source list pages. No order link is requested.
package collector

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	randv2 "math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/parser"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/watch"
)

var (
	ErrSourceNotFound = errors.New("source not found")
	ErrSourcePaused   = errors.New("source or host paused")
	ErrRateLimited    = errors.New("refresh rate limited")
)

const floor = 30 * time.Second

type Collector struct {
	pool         *proxypool.Pool
	log          *syslog.Logger
	st           *store.Store
	eng          *watch.Engine
	now          func() time.Time
	client       *http.Client
	ua           string
	allowedHosts []string
	allowPrivate bool
	jitter       func(time.Duration) time.Duration
	onEnqueue    func()
	heartbeat    atomic.Pointer[time.Time]
	wake         chan struct{}
	once         sync.Once
	// mu protects admission only. Updates for separate hosts can run concurrently.
	mu       sync.Mutex
	lifetime context.Context
	runs     map[int64]string
	hosts    map[string]bool
}

type Option func(*Collector)

func WithProxyPool(p *proxypool.Pool) Option { return func(c *Collector) { c.pool = p } }
func WithLogger(l *syslog.Logger) Option     { return func(c *Collector) { c.log = l } }

func WithClock(f func() time.Time) Option  { return func(c *Collector) { c.now = f } }
func WithHTTPClient(v *http.Client) Option { return func(c *Collector) { c.client = v } }
func WithAllowPrivateNet(v bool) Option    { return func(c *Collector) { c.allowPrivate = v } }
func WithAllowedHosts(v []string) Option   { return func(c *Collector) { c.allowedHosts = v } }
func WithJitter(f func(time.Duration) time.Duration) Option {
	return func(c *Collector) { c.jitter = f }
}

func WithOnEnqueue(f func()) Option { return func(c *Collector) { c.onEnqueue = f } }

func New(st *store.Store, eng *watch.Engine, cfg config.Config, opts ...Option) *Collector {
	c := &Collector{
		st: st, eng: eng, ua: cfg.HTTPUserAgent, now: time.Now, allowedHosts: []string{model.DefaultSourceHost},
		lifetime: context.Background(), runs: map[int64]string{}, hosts: map[string]bool{},
		wake: make(chan struct{}, 1),
	}
	if c.ua == "" {
		c.ua = config.DefaultUserAgent
	}
	for _, o := range opts {
		o(c)
	}
	c.client = c.makeClient()
	return c
}

func (c *Collector) LastHeartbeat() time.Time {
	if p := c.heartbeat.Load(); p != nil {
		return *p
	}
	return time.Time{}
}

func (c *Collector) IsHealthy(maxAge time.Duration) bool {
	t := c.LastHeartbeat()
	return !t.IsZero() && c.now().Sub(t) <= maxAge
}

func (c *Collector) Start(ctx context.Context) {
	c.once.Do(func() {
		c.mu.Lock()
		c.lifetime = ctx
		c.mu.Unlock()
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			defer c.client.CloseIdleConnections()
			for ctx.Err() == nil {
				now := c.now()
				c.heartbeat.Store(&now)
				sources, err := c.st.ListSources(ctx)
				if err != nil && ctx.Err() == nil {
					slog.Error("cannot read collector schedule")
				}
				for _, s := range sources {
					if s.Enabled && s.PausedReason == "" && s.NextDueAt <= now.UnixMilli() {
						_, _, err = c.admit(ctx, s.ID, "scheduled")
						if err != nil && !errors.Is(err, ErrSourcePaused) && !errors.Is(err, ErrRateLimited) && ctx.Err() == nil {
							slog.Error("cannot schedule source", "source", s.ID)
						}
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				case <-c.wake:
				}
			}
		}()
	})
}

func (c *Collector) ResumeSource(ctx context.Context, id int64) (model.Source, error) {
	if err := c.st.ResumeSource(ctx, id, c.now().UnixMilli()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrSourceNotFound
		}
		return model.Source{}, err
	}
	s, err := c.st.GetSource(ctx, id)
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return s, err
}

func (c *Collector) TriggerManualRefresh(ctx context.Context, id int64) (string, *time.Time, error) {
	return c.admit(ctx, id, "manual")
}

func (c *Collector) admit(ctx context.Context, id int64, trigger string) (string, *time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if run, ok := c.runs[id]; ok {
		return run, nil, nil
	}
	s, err := c.st.GetSource(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrSourceNotFound
	}
	if err != nil {
		return "", nil, err
	}
	h, err := c.st.GetHostLimit(ctx, s.Host)
	if err != nil {
		return "", nil, err
	}
	if !s.Enabled || s.PausedReason != "" || h.PausedReason != "" {
		return "", nil, ErrSourcePaused
	}
	now := c.now()
	until := h.NotBefore
	// Manual requests still honor the host floor and any HTTP 429 deadline.
	if trigger == "scheduled" {
		until = max(until, s.NextDueAt)
	}
	if c.hosts[s.Host] {
		until = max(until, now.Add(time.Second).UnixMilli())
	}
	if now.UnixMilli() < until {
		retry := time.UnixMilli(until)
		return "", &retry, ErrRateLimited
	}
	h.NotBefore = now.Add(floor).UnixMilli()
	r := model.FetchRun{ID: rand.Text(), SourceID: id, Trigger: trigger, StartedAt: now.UnixMilli(), Outcome: "running"}
	var nth int
	// Reserve the floor durably before any network I/O, even on process death.
	err = c.st.WithTx(ctx, func(tx *sql.Tx) error {
		if err := store.UpsertHostLimit(ctx, tx, h); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO fetch_runs(id,source_id,trigger,started_at,outcome) VALUES(?,?,?,?,'running')`, r.ID, id, trigger, r.StartedAt); err != nil {
			return err
		}
		// The audit history is pruned daily, so maintain the request cadence
		// independently of its row count.
		return tx.QueryRowContext(ctx, `INSERT INTO settings(key,value_json,updated_at) VALUES(?,1,?)
            ON CONFLICT(key) DO UPDATE SET value_json=(value_json+1)%10,updated_at=excluded.updated_at
            RETURNING value_json`, fmt.Sprintf("collector:poll:%d", id), r.StartedAt).Scan(&nth)
	})
	if err != nil {
		return "", nil, err
	}
	c.runs[id] = r.ID
	c.hosts[s.Host] = true
	// A manual request returns 202. Its HTTP request context ends before the fetch.
	go c.run(c.lifetime, s, h, r, nth%10 == 0)
	return r.ID, nil, nil
}

func (c *Collector) run(ctx context.Context, s model.Source, h model.HostLimit, r model.FetchRun, force bool) {
	defer func() { c.mu.Lock(); delete(c.runs, s.ID); delete(c.hosts, s.Host); c.mu.Unlock() }()
	res := c.fetchRun(ctx, s, force, r)
	// A canonical redirect may have reserved a later slot.
	if latest, err := c.st.GetHostLimit(ctx, s.Host); err == nil {
		h = latest
	}
	if err := c.finish(ctx, s, h, r, res); err != nil && ctx.Err() == nil {
		d := proxypool.Diagnostic("commit_failed")
		c.log.Error(ctx, model.LogModCollector, d.Cause, syslog.BuildDetailV1("collector.commit_failed", d.Stage, d.ErrorCode, d.Cause, d.Hint, map[string]any{"source_id": s.ID, "run_id": r.ID}))
		slog.Error("cannot commit fetch result", "source", s.ID, "run", r.ID)
		r.Outcome = "error"
		r.ErrorText = d.Cause
		r.FinishedAt = new(c.now().UnixMilli())
		r.HTTPStatus = res.status
		if c.st.FinishFetchRun(ctx, r) != nil {
			slog.Error("cannot close fetch run", "run", r.ID)
		}
	}
}

func (c *Collector) delay(base time.Duration, fail bool) time.Duration {
	if c.jitter != nil {
		return max(floor, c.jitter(base))
	}
	span := base / 10
	if fail {
		return base + randv2.N(span+1)
	}
	return max(floor, base-span+randv2.N(2*span+1))
}

func retryAfter(header string, now time.Time) int64 {
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil && seconds >= 0 {
		return now.UnixMilli() + min(seconds, int64(1<<52))*1000
	}
	if t, err := http.ParseTime(header); err == nil {
		return t.UnixMilli()
	}
	return 0
}

func (c *Collector) finish(ctx context.Context, s model.Source, h model.HostLimit, r model.FetchRun, res response) error {
	now := c.now()
	ms := now.UnixMilli()
	interval := time.Duration(s.IntervalS) * time.Second
	status := 0
	if res.status != nil {
		status = *res.status
	}
	fields := map[string]any{"source_id": s.ID, "run_id": r.ID, "trigger": r.Trigger, "route": res.route, "http_status": res.status, "attempts": res.attempts, "dial_ms": res.dialMS, "elapsed_ms": res.elapsedMS}
	if res.proxyID > 0 {
		fields["route"] = "proxy"
		fields["proxy"] = res.route
		fields["proxy_id"] = res.proxyID
	}
	record := func(event, msg, level string, d *proxypool.DiagnosticError) {
		fields["next_due_at"] = s.NextDueAt
		fields["not_before"] = h.NotBefore
		if d == nil {
			d = &proxypool.DiagnosticError{Stage: "complete"}
		}
		detail := syslog.BuildDetailV1("collector."+event, d.Stage, d.ErrorCode, d.Cause, d.Hint, fields)
		if len(res.chain) > 0 {
			detail["chain"] = res.chain
		}
		c.log.Log(ctx, level, model.LogModCollector, msg, detail)
	}
	r.HTTPStatus = res.status
	r.FinishedAt = &ms
	if res.parsed != nil {
		s.NextDueAt = now.Add(c.delay(interval, false)).UnixMilli()
		result, err := c.eng.ApplySnapshot(ctx, s.ID, res.parsed, ms, watch.SnapshotMeta{Run: &r, NextDueAt: s.NextDueAt, ETag: res.header.Get("ETag"), LastModified: res.header.Get("Last-Modified")})
		if err == nil {
			fields["parsed_count"] = len(res.parsed.Products)
			if result.ShrinkPending {
				record("shrink_pending", "采集机型数量骤减，等待复核", model.LogLevelWarn, proxypool.Diagnostic("shrink_pending"))
			} else {
				record("fetch_ok", fmt.Sprintf("采集成功：解析 %d 款机型", len(res.parsed.Products)), model.LogLevelInfo, nil)
			}
		}
		if err == nil && result.Enqueued > 0 && c.onEnqueue != nil {
			c.onEnqueue()
		}
		return err
	}
	s.LastAttemptAt = &ms
	s.LastHTTP = res.status
	healthy := status == 304 && res.err == nil
	code := ""
	if healthy {
		r.Outcome = "not_modified"
		h.RateLimitCount = 0
		s.LastValidatedAt = &ms
		s.NextDueAt = now.Add(c.delay(interval, false)).UnixMilli()
	} else {
		s.CandidateShrinkHash = ""
		s.RecoveryStreak = 0
		s.ConsecutiveFailures++
		r.Outcome = "error"
		s.LastError = res.diagnostic().Cause
		r.ErrorText = s.LastError
		switch {
		case errors.Is(res.err, ErrChallengeOrAuth) || errors.Is(res.err, parser.ErrChallengeDetected):
			s.PausedReason = "cloudflare_challenge"
			code = s.PausedReason
		case status == 401 || status == 403:
			s.PausedReason = fmt.Sprintf("http_%d", status)
			code = s.PausedReason
		case status == 429:
			h.RateLimitCount++
			delay := min(6*time.Hour, 15*time.Minute<<min(h.RateLimitCount-1, 5))
			h.NotBefore = max(h.NotBefore, now.Add(delay).UnixMilli(), retryAfter(res.header.Get("Retry-After"), now))
			s.NextDueAt = h.NotBefore
			if h.RateLimitCount == 1 {
				code = "http_429"
			}
			if h.RateLimitCount >= 3 {
				h.PausedReason = "rate_limited_3x"
				s.PausedReason = h.PausedReason
				code = h.PausedReason
			}
		default:
			base := min(1800*time.Second, interval<<min(s.ConsecutiveFailures-1, 6))
			s.NextDueAt = now.Add(c.delay(base, true)).UnixMilli()
			if res.structural {
				code = "invalid_structure"
			} else if s.ConsecutiveFailures >= 3 {
				code = "fetch_error"
			}
		}
		if status != 429 {
			h.RateLimitCount = 0
		}
		if s.PausedReason != "" {
			r.Outcome = "paused"
		}
	}
	var added bool
	err := c.st.WithTx(ctx, func(tx *sql.Tx) error {
		var err error
		if healthy {
			added, err = c.eng.HandleSourceHealthy(ctx, tx, &s, ms)
		} else if code != "" {
			added, err = c.eng.EnqueueSourceAlert(ctx, tx, &s, code, s.LastError, ms)
		}
		if err != nil {
			return err
		}
		if err = store.UpsertHostLimit(ctx, tx, h); err != nil {
			return err
		}
		if err = store.UpdateSourceFetchState(ctx, tx, s); err != nil {
			return err
		}
		return store.FinishFetchRun(ctx, tx, r)
	})
	if err == nil {
		if healthy {
			record("not_modified", "机型列表未变化（HTTP 304）", model.LogLevelInfo, nil)
		} else {
			d := res.diagnostic()
			if s.PausedReason != "" {
				fields["reason"] = s.PausedReason
				record("paused", "采集已暂停："+d.Cause, model.LogLevelError, d)
			} else {
				record("fetch_failed", "采集失败："+d.Cause, model.LogLevelWarn, d)
			}
		}
	}
	if err == nil && added && c.onEnqueue != nil {
		c.onEnqueue()
	}
	return err
}
