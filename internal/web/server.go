// Package web serves the embedded dashboard and the REST API.
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"greencloud-monitor/internal/collector"
	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/notify"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/watch"
)

const (
	maxBodyBytes = 1 << 20 // 1 MiB for JSON write endpoints

	maxAuthLimiterEntries = 4096
	authMaxFailures       = 5
	authFailureWindow     = time.Minute
	authLockDuration      = 5 * time.Minute
	authRealm             = `Basic realm="GreenCloud Monitor"`

	contentSecurityPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'"
)

//go:embed static/*
var staticFiles embed.FS

// Server implements the dashboard HTTP handler.
type Server struct {
	st     *store.Store
	eng    *watch.Engine
	col    *collector.Collector
	mailer *notify.Mailer
	pool   *proxypool.Pool
	log    *syslog.Logger
	cfg    config.Config
	now    func() time.Time

	limiter *authLimiter
	mux     *http.ServeMux
	handler http.Handler
}

// Option configures a Server.
type Option func(*Server)

// WithClock overrides the clock used for timestamps, staleness and rate limits.
func WithClock(f func() time.Time) Option {
	return func(s *Server) {
		if f != nil {
			s.now = f
		}
	}
}

// WithProxyPool wires the optional outbound proxy pool into the API.
func WithProxyPool(p *proxypool.Pool) Option {
	return func(s *Server) { s.pool = p }
}

// WithLogger overrides the system logger used for audit and auth events.
func WithLogger(l *syslog.Logger) Option {
	return func(s *Server) {
		if l != nil {
			s.log = l
		}
	}
}

// NewHandler wires the REST API, security middleware and embedded static assets.
func NewHandler(st *store.Store, eng *watch.Engine, col *collector.Collector, mailer *notify.Mailer, cfg config.Config, opts ...Option) http.Handler {
	s := &Server{
		st: st, eng: eng, col: col, mailer: mailer, cfg: cfg, now: time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	if s.log == nil && st != nil {
		s.log = syslog.New(st)
	}
	s.limiter = newAuthLimiter(s.now)
	s.mux = http.NewServeMux()
	s.routes()

	var h http.Handler = s.mux
	h = s.csrfMiddleware(h)
	h = s.authMiddleware(h)
	h = securityHeaders(h)
	s.handler = h
	return s
}

// ServeHTTP dispatches to the middleware chain.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /{$}", serveStatic("index.html", "text/html; charset=utf-8"))
	s.mux.HandleFunc("GET /app.css", serveStatic("app.css", "text/css; charset=utf-8"))
	s.mux.HandleFunc("GET /app.js", serveStatic("app.js", "application/javascript; charset=utf-8"))

	s.mux.HandleFunc("GET /healthz", s.handleHealthz)

	s.mux.HandleFunc("GET /api/v1/sources", s.handleListSources)
	s.mux.HandleFunc("PATCH /api/v1/sources/{id}", s.handlePatchSource)
	s.mux.HandleFunc("POST /api/v1/sources/{id}/refresh", s.handleRefreshSource)
	s.mux.HandleFunc("POST /api/v1/sources/{id}/resume", s.handleResumeSource)
	s.mux.HandleFunc("GET /api/v1/sources/{id}/runs/{run_id}", s.handleGetFetchRun)

	s.mux.HandleFunc("GET /api/v1/products", s.handleListProducts)
	s.mux.HandleFunc("PUT /api/v1/products/{id}/watch", s.handlePutWatch)
	s.mux.HandleFunc("PUT /api/v1/watches/batch", s.handlePutWatchBatch)

	s.mux.HandleFunc("GET /api/v1/events", s.handleListEvents)

	s.mux.HandleFunc("GET /api/v1/settings/general", s.handleGetGeneral)
	s.mux.HandleFunc("PUT /api/v1/settings/general", s.handlePutGeneral)
	s.mux.HandleFunc("GET /api/v1/settings/email-templates", s.handleGetTemplates)
	s.mux.HandleFunc("PUT /api/v1/settings/email-templates", s.handlePutTemplates)
	s.mux.HandleFunc("POST /api/v1/settings/email-templates/preview", s.handlePreviewTemplate)
	s.mux.HandleFunc("GET /api/v1/settings/smtp", s.handleGetSMTP)
	s.mux.HandleFunc("PUT /api/v1/settings/smtp", s.handlePutSMTP)
	s.mux.HandleFunc("POST /api/v1/settings/smtp/test", s.handleTestSMTP)

	s.mux.HandleFunc("GET /api/v1/notifications", s.handleListNotifications)
	s.mux.HandleFunc("POST /api/v1/notifications/{id}/retry", s.handleRetryNotification)

	s.mux.HandleFunc("GET /api/v1/proxies", s.handleListProxies)
	s.mux.HandleFunc("POST /api/v1/proxies", s.handleCreateProxy)
	s.mux.HandleFunc("POST /api/v1/proxies/test", s.handleTestProxyInput)
	s.mux.HandleFunc("POST /api/v1/proxies/test-all", s.handleTestAllProxies)
	s.mux.HandleFunc("PUT /api/v1/proxies/{id}", s.handleUpdateProxy)
	s.mux.HandleFunc("PATCH /api/v1/proxies/{id}/enabled", s.handleToggleProxy)
	s.mux.HandleFunc("DELETE /api/v1/proxies/{id}", s.handleDeleteProxy)
	s.mux.HandleFunc("POST /api/v1/proxies/{id}/test", s.handleTestSavedProxy)
	s.mux.HandleFunc("PUT /api/v1/settings/proxy-policy", s.handlePutProxyPolicy)

	s.mux.HandleFunc("GET /api/v1/logs", s.handleListLogs)
}

func serveStatic(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFiles.ReadFile("static/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.AuthEnabled {
			next.ServeHTTP(w, r)
			return
		}
		// The Docker health probe must stay unauthenticated.
		if r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}

		ip := clientIP(r)
		if locked, until := s.limiter.check(ip); locked {
			s.logAuthLocked(r, ip, 0)
			writeRateLimited(w, s.now(), until, "too many failed login attempts")
			return
		}

		if r.Header.Get("Authorization") == "" {
			// Prompt for credentials without burning a failure attempt.
			w.Header().Set("WWW-Authenticate", authRealm)
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}

		user, pass, ok := r.BasicAuth()
		valid := false
		if ok {
			userOK := subtle.ConstantTimeCompare([]byte(user), []byte(s.cfg.AdminUsername)) == 1
			passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(s.cfg.AdminPassword)) == 1
			valid = userOK && passOK
		}
		if !valid {
			if locked, until, attempts := s.limiter.recordFailure(ip); locked {
				s.logAuthLocked(r, ip, attempts)
				writeRateLimited(w, s.now(), until, "too many failed login attempts")
				return
			} else {
				s.logAuthFailure(r, ip, attempts)
				w.Header().Set("WWW-Authenticate", authRealm)
				writeError(w, http.StatusUnauthorized, "invalid credentials")
				return
			}
		}

		s.limiter.reset(ip)
		next.ServeHTTP(w, r)
	})
}

// logAuthFailure records a sanitized authentication failure without credentials.
func (s *Server) logAuthFailure(r *http.Request, ip string, attempts int) {
	if s.log == nil {
		return
	}
	fields := map[string]any{"remote_ip": ip, "http_status": http.StatusUnauthorized}
	if attempts > 0 {
		fields["attempt"] = attempts
	}
	s.log.Warn(r.Context(), model.LogModAuth, "管理员登录失败：用户名或密码错误", syslog.BuildDetailV1(
		"auth.failed", "auth", "",
		"管理员登录凭据校验失败",
		"请核对管理员用户名与密码；同一来源 IP 在 1 分钟内连续失败 5 次将临时锁定 5 分钟",
		fields,
	))
}

// logAuthLocked records a login lockout or a request rejected while locked.
func (s *Server) logAuthLocked(r *http.Request, ip string, attempts int) {
	if s.log == nil {
		return
	}
	fields := map[string]any{"remote_ip": ip, "http_status": http.StatusTooManyRequests}
	msg := "来源 IP 处于登录锁定状态，已拒绝请求"
	cause := "该来源 IP 当前处于临时登录锁定期间"
	hint := "请等待 5 分钟锁定结束后重试，并核对管理员凭据配置"
	if attempts > 0 {
		fields["attempt"] = attempts
		msg = "连续登录失败次数过多，已临时锁定来源 IP"
		cause = "同一来源 IP 在 1 分钟内连续登录失败达到 5 次"
	}
	s.log.Warn(r.Context(), model.LogModAuth, msg, syslog.BuildDetailV1("auth.locked", "auth", "", cause, hint, fields))
}

func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && strings.EqualFold(site, "cross-site") {
				writeError(w, http.StatusForbidden, "cross-origin request forbidden")
				return
			}
			origin := r.Header.Get("Origin")
			referer := r.Header.Get("Referer")
			switch {
			case origin != "":
				if !sameOrigin(origin, r) {
					writeError(w, http.StatusForbidden, "cross-origin request forbidden")
					return
				}
			case referer != "":
				if !sameOrigin(referer, r) {
					writeError(w, http.StatusForbidden, "cross-origin request forbidden")
					return
				}
			default:
				writeError(w, http.StatusForbidden, "missing origin or referer header")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func sameOrigin(raw string, r *http.Request) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if r.TLS != nil {
		// Never accept an HTTP (or non-HTTP) origin on a TLS connection.
		if scheme != "https" {
			return false
		}
	} else if scheme != "http" && scheme != "https" {
		// Direct local HTTP or HTTPS terminated by a reverse proxy are both valid.
		return false
	}
	originHost := normalizeOriginHost(u.Host, scheme)
	if r.TLS != nil {
		return strings.EqualFold(originHost, normalizeOriginHost(r.Host, "https"))
	}
	return strings.EqualFold(originHost, normalizeOriginHost(r.Host, "http")) ||
		strings.EqualFold(originHost, normalizeOriginHost(r.Host, "https"))
}

// normalizeOriginHost strips the scheme's default port and lowercases the host.
func normalizeOriginHost(hostport, scheme string) string {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		// No port: strip IPv6 brackets so "[::1]" matches a default-port form.
		return strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(hostport), "["), "]")
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return strings.ToLower(host)
	}
	return strings.ToLower(net.JoinHostPort(host, port))
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

// authLimiter tracks failed Basic Auth attempts per client IP.
type authLimiter struct {
	mu         sync.Mutex
	entries    map[string]*authEntry
	maxEntries int
	now        func() time.Time
	lastSweep  time.Time
}

type authEntry struct {
	failures    []time.Time
	lockedUntil time.Time
	lastSeen    time.Time
}

func newAuthLimiter(now func() time.Time) *authLimiter {
	return &authLimiter{entries: make(map[string]*authEntry), maxEntries: maxAuthLimiterEntries, now: now}
}

// sweepLocked drops stale entries under l.mu. A new IP at capacity forces
// a full sweep and only displaces a live entry if expiry freed no space.
func (l *authLimiter) sweepLocked(now time.Time, makeRoom bool) {
	if !makeRoom && !l.lastSweep.IsZero() && now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	var oldestIP, earliestLockIP string
	var oldest, earliestLock *authEntry
	for ip, e := range l.entries {
		if now.Before(e.lockedUntil) {
			if makeRoom && (earliestLock == nil || e.lockedUntil.Before(earliestLock.lockedUntil) ||
				(e.lockedUntil.Equal(earliestLock.lockedUntil) && e.lastSeen.Before(earliestLock.lastSeen))) {
				earliestLockIP, earliestLock = ip, e
			}
			continue
		}
		fresh := e.failures[:0]
		for _, t := range e.failures {
			if now.Sub(t) < authFailureWindow {
				fresh = append(fresh, t)
			}
		}
		if len(fresh) == 0 {
			delete(l.entries, ip)
			continue
		}
		e.failures = fresh
		if makeRoom && (oldest == nil || e.lastSeen.Before(oldest.lastSeen)) {
			oldestIP, oldest = ip, e
		}
	}
	// Never let single-failure traffic displace an active lockout.
	if makeRoom && len(l.entries) >= l.maxEntries {
		if oldest != nil {
			delete(l.entries, oldestIP)
		} else {
			delete(l.entries, earliestLockIP)
		}
	}
}

func (l *authLimiter) check(ip string) (bool, time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now, false)
	e := l.entries[ip]
	if e == nil {
		return false, time.Time{}
	}
	e.lastSeen = now
	if !e.lockedUntil.IsZero() {
		if now.Before(e.lockedUntil) {
			return true, e.lockedUntil
		}
		delete(l.entries, ip)
	}
	return false, time.Time{}
}

func (l *authLimiter) recordFailure(ip string) (bool, time.Time, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now, len(l.entries) >= l.maxEntries && l.entries[ip] == nil)
	e := l.entries[ip]
	if e == nil {
		e = &authEntry{}
		l.entries[ip] = e
	}
	e.lastSeen = now
	fresh := e.failures[:0]
	for _, t := range e.failures {
		if now.Sub(t) < authFailureWindow {
			fresh = append(fresh, t)
		}
	}
	fresh = append(fresh, now)
	e.failures = fresh
	if len(e.failures) >= authMaxFailures {
		attempts := len(e.failures)
		e.lockedUntil = now.Add(authLockDuration)
		e.failures = nil
		return true, e.lockedUntil, attempts
	}
	return false, time.Time{}, len(e.failures)
}

func (l *authLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, ip)
}

func writeRateLimited(w http.ResponseWriter, now, until time.Time, msg string) {
	secs := int(math.Ceil(until.Sub(now).Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, rateLimitResponse{
		Error:   msg,
		RetryAt: until.UTC().Format(time.RFC3339),
	})
}

type errorResponse struct {
	Error string `json:"error"`
}

type rateLimitResponse struct {
	Error   string `json:"error"`
	RetryAt string `json:"retry_at"`
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func writeDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid request body")
}

func parseID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (s *Server) checkDB(ctx context.Context) bool {
	if s.st == nil {
		return false
	}
	if err := s.st.Ping(ctx); err != nil {
		return false
	}
	var one int
	return s.st.DB().QueryRowContext(ctx, "SELECT 1").Scan(&one) == nil
}

type healthResponse struct {
	Status         string `json:"status"`
	DB             string `json:"db"`
	SchedulerAlive bool   `json:"scheduler_alive"`
	Time           string `json:"time"`
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	dbOK := s.checkDB(ctx)
	schedOK := s.col != nil && s.col.IsHealthy(30*time.Second)
	nowStr := s.now().UTC().Format(time.RFC3339)
	if dbOK && schedOK {
		writeJSON(w, http.StatusOK, healthResponse{Status: "ok", DB: "ok", SchedulerAlive: true, Time: nowStr})
		return
	}
	dbStatus := "ok"
	if !dbOK {
		dbStatus = "error"
	}
	writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "degraded", DB: dbStatus, SchedulerAlive: schedOK, Time: nowStr})
}
