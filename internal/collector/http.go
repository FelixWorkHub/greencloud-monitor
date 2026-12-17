package collector

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andybalholm/brotli"
	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/parser"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/syslog"
)

const bodyLimit = 2 * 1024 * 1024

var (
	ErrChallengeOrAuth = errors.New("challenge or authentication required")
	errTarget          = proxypool.Diagnostic("target_blocked")
	errAge             = proxypool.Diagnostic("stale_cache")
	errBody            = proxypool.Diagnostic("target_body_error")
)

func (c *Collector) allowed(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && slices.ContainsFunc(c.allowedHosts, func(h string) bool { return strings.EqualFold(h, u.Hostname()) || strings.EqualFold(h, u.Host) })
}

func (c *Collector) makeClient() *http.Client {
	var client http.Client
	if c.client != nil {
		client = *c.client
	}
	client.Jar = nil
	if client.Timeout <= 0 || client.Timeout > 15*time.Second {
		client.Timeout = 15 * time.Second
	}
	if client.Transport == nil {
		client.Transport = &http.Transport{}
	}
	if base, ok := client.Transport.(*http.Transport); ok {
		tr := base.Clone()
		tr.Proxy = nil
		// Clone can retain h2 in TLS ALPN. Keep the matching HTTP/2 handler
		// enabled even though we install a custom dialer and TLS config.
		tr.ForceAttemptHTTP2 = true
		tr.DialTLSContext = nil
		tr.DialTLS = nil
		tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			return netguard.Dial(ctx, network, address, c.allowPrivate)
		}
		tr.ResponseHeaderTimeout = 10 * time.Second
		tr.TLSHandshakeTimeout = 5 * time.Second
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{}
		}
		tr.TLSClientConfig.MinVersion = max(tr.TLSClientConfig.MinVersion, tls.VersionTLS12)
		client.Transport = tr
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		target := strings.ToLower(req.URL.Path)
		for _, fragment := range []string{"/login", "/clientarea", "/cdn-cgi/challenge"} {
			if strings.Contains(target, fragment) {
				return ErrChallengeOrAuth
			}
		}
		// Only canonicalizations of the list itself may be followed. A child
		// path could be a product order URL, even on the same host.
		original := via[0].URL
		if !c.allowed(req.URL) || !strings.EqualFold(req.URL.Host, original.Host) ||
			path.Clean(req.URL.Path) != path.Clean(original.Path) || req.URL.RawQuery != original.RawQuery {
			return errTarget
		}
		return http.ErrUseLastResponse
	}
	return &client
}

type response struct {
	route      string
	status     *int
	header     http.Header
	parsed     *model.ParseResult
	err        error
	structural bool
	dialMS     *int64
	elapsedMS  int64
	attempts   int
	chain      []map[string]any
	runID      string
	proxyID    int64
}

func (r response) diagnostic() *proxypool.DiagnosticError {
	if r.status != nil && *r.status != 200 && *r.status != 304 {
		return proxypool.HTTPDiagnostic(*r.status)
	}
	switch {
	case errors.Is(r.err, ErrChallengeOrAuth) || errors.Is(r.err, parser.ErrChallengeDetected):
		return proxypool.Diagnostic("challenge_detected")
	case errors.Is(r.err, netguard.ErrPrivate) || errors.Is(r.err, errTarget):
		return proxypool.Diagnostic("target_blocked")
	case r.structural:
		return proxypool.Diagnostic("invalid_structure")
	default:
		return proxypool.TargetDiagnostic(r.err, "target_http")
	}
}

func (c *Collector) fetch(ctx context.Context, s model.Source, force bool) response {
	return c.fetchRun(ctx, s, force, model.FetchRun{})
}

func (c *Collector) fetchRun(ctx context.Context, s model.Source, force bool, run model.FetchRun) (r response) {
	start := time.Now()
	defer func() { r.elapsedMS = time.Since(start).Milliseconds() }()
	r.runID = run.ID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil || !c.allowed(req.URL) || (!strings.EqualFold(s.Host, req.URL.Hostname()) && !strings.EqualFold(s.Host, req.URL.Host)) {
		return response{err: errTarget}
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept-Encoding", "gzip, br")
	if !force && s.CandidateShrinkHash == "" {
		if s.ETag != "" {
			req.Header.Set("If-None-Match", s.ETag)
		}
		if s.LastModified != "" {
			req.Header.Set("If-Modified-Since", s.LastModified)
		}
	}
	var order []proxypool.ResolvedProxy
	if c.pool != nil {
		order, err = c.pool.SelectOrder(ctx)
		if err != nil {
			r.route = "proxy"
			r.err = proxypool.Diagnostic("config_error")
			return r
		}
	}
	r.route = "direct"
	if len(order) > 0 {
		r.route = "proxy"
	}
	if run.ID != "" {
		c.log.Info(ctx, model.LogModCollector, "开始采集机型列表", syslog.BuildDetailV1("collector.fetch_started", "schedule", "", "", "", map[string]any{"run_id": run.ID, "source_id": s.ID, "trigger": run.Trigger, "route": r.route}))
	}
	var resp *http.Response
	stage := "target_http"
	if len(order) == 0 {
		var trace proxypool.RequestTrace
		r.attempts = 1
		resp, err = c.request(req.Clone(trace.Context(ctx)), s.Host, *c.client)
		stage, r.dialMS = trace.Measurement()
	} else {
		var selected *proxyTransport
		resp, selected, err = c.requestViaPool(req, s.Host, order, &r)
		if selected != nil {
			defer selected.CloseIdleConnections()
			r.route = selected.route
		}
	}
	if err != nil {
		d := proxypool.TargetDiagnostic(err, stage)
		r.err = d
		for _, known := range []error{ErrChallengeOrAuth, errTarget, netguard.ErrPrivate} {
			if errors.Is(err, known) {
				r.err = known
				break
			}
		}
		slog.Warn("collector fetch failed", "source", s.ID, "class", r.diagnostic().ErrorCode)
		return r
	}
	defer resp.Body.Close()
	r.status = &resp.StatusCode
	r.header = resp.Header
	if strings.EqualFold(resp.Header.Get("cf-mitigated"), "challenge") {
		r.err = ErrChallengeOrAuth
		return r
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotModified {
		return r
	}
	if age, _ := strconv.ParseInt(resp.Header.Get("Age"), 10, 64); age > int64(2*s.IntervalS) {
		r.err = errAge
		return r
	}
	if resp.StatusCode == http.StatusNotModified {
		return r
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if typ != "text/html" && typ != "application/xhtml+xml" {
		r.err = parser.ErrInvalidStructure
		r.structural = true
		return r
	}
	var reader io.Reader = resp.Body
	switch strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))) {
	case "gzip":
		gz, err := gzip.NewReader(resp.Body)
		if err != nil {
			r.err = proxypool.TargetDiagnostic(err, "target_body")
			return r
		}
		defer gz.Close()
		reader = gz
	case "br":
		reader = brotli.NewReader(resp.Body)
	case "", "identity":
	default:
		r.err = errBody
		return r
	}
	b, err := io.ReadAll(io.LimitReader(reader, bodyLimit+1))
	if err != nil {
		r.err = proxypool.TargetDiagnostic(err, "target_body")
		return r
	}
	if len(b) > bodyLimit {
		r.err = errBody
		return r
	}
	r.parsed, r.err = parser.ParseWHMCS(s.URL, b)
	r.structural = r.err != nil
	return r
}

// Each HTTP exchange is bounded by client.Timeout. Time spent waiting for the
// next host slot is outside that timeout, with no socket or transaction held.
func (c *Collector) request(req *http.Request, host string, client http.Client) (*http.Response, error) {
	for redirects := 0; ; redirects++ {
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
		default:
			return resp, nil
		}
		if strings.EqualFold(resp.Header.Get("cf-mitigated"), "challenge") {
			return resp, nil
		}
		resp.Body.Close()
		client.Timeout -= time.Since(start)
		if client.Timeout <= 0 {
			return nil, context.DeadlineExceeded
		}
		target, err := req.URL.Parse(resp.Header.Get("Location"))
		if err != nil || redirects >= 2 || resp.Header.Get("Location") == "" {
			return nil, errTarget
		}
		ctx := req.Context()
		h, err := c.st.GetHostLimit(ctx, host)
		if err != nil {
			return nil, err
		}
		if wait := time.UnixMilli(h.NotBefore).Sub(c.now()); wait > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
		h.NotBefore = c.now().Add(floor).UnixMilli()
		if err := c.st.UpsertHostLimit(ctx, h); err != nil {
			return nil, err
		}
		req = req.Clone(ctx)
		req.URL = target
		req.Host = target.Host
	}
}

// Record the first response before http.Client parses Location or applies the
// redirect policy. Even an invalid redirect must stop proxy failover.
type proxyTransport struct {
	*http.Transport
	route    string
	received bool
}

func (tr *proxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := tr.Transport.RoundTrip(req)
	if resp != nil {
		tr.received = true
	}
	return resp, err
}

func (c *Collector) requestViaPool(req *http.Request, host string, order []proxypool.ResolvedProxy, r *response) (*http.Response, *proxyTransport, error) {
	base, ok := c.client.Transport.(*http.Transport)
	if !ok {
		return nil, nil, proxypool.Diagnostic("config_error")
	}
	ctx := req.Context()
	for i, v := range order {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		start := time.Now()
		client := *c.client
		tr := &proxyTransport{Transport: base.Clone(), route: v.DisplayAddr()}
		tr.DialContext = func(dialCtx context.Context, network, address string) (net.Conn, error) {
			bound, cancel := context.WithCancel(dialCtx)
			defer cancel()
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
			return proxypool.DialThroughProxy(bound, v, address)
		}
		client.Transport = tr
		var trace proxypool.RequestTrace
		resp, err := c.request(req.Clone(trace.Context(ctx)), host, client)
		stage, dial := trace.Measurement()
		r.attempts = i + 1
		r.dialMS = dial
		r.proxyID = v.ID
		r.route = tr.route
		elapsed := time.Since(start).Milliseconds()
		node := map[string]any{"attempt": i + 1, "proxy_id": v.ID, "proxy": tr.route, "stage": "complete", "ok": tr.received, "elapsed_ms": elapsed}
		r.chain = append(r.chain, node)
		// Any target response, including malformed redirects or rate limits,
		// irrevocably selects this route. Never retry these via another proxy.
		if tr.received {
			return resp, tr, err
		}
		tr.CloseIdleConnections()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		d := proxypool.TargetDiagnostic(err, stage)
		node["stage"] = d.Stage
		node["error_code"] = d.ErrorCode
		fields := map[string]any{"run_id": r.runID, "route": "proxy", "proxy_id": v.ID, "proxy": tr.route, "attempt": i + 1, "dial_ms": dial, "elapsed_ms": elapsed}
		c.log.Warn(ctx, model.LogModProxy, "采集代理连接失败："+d.Cause, syslog.BuildDetailV1("proxy.attempt_failed", d.Stage, d.ErrorCode, d.Cause, d.Hint, fields))
	}
	d := proxypool.Diagnostic("pool_exhausted")
	detail := syslog.BuildDetailV1("proxy.pool_exhausted", d.Stage, d.ErrorCode, d.Cause, d.Hint, map[string]any{"run_id": r.runID, "route": "proxy", "attempts": len(order)})
	detail["chain"] = r.chain
	c.log.Error(ctx, model.LogModProxy, d.Cause, detail)
	return nil, nil, d
}
