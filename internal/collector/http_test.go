package collector

import (
	"bytes"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
)

func TestCollectorNegotiatesHTTP(t *testing.T) {
	for _, proto := range []string{"HTTP/2.0", "HTTP/1.1"} {
		t.Run(proto, func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Proto != proto {
					t.Errorf("got %s, want %s", req.Proto, proto)
				}
				w.WriteHeader(http.StatusNotModified)
			}))
			srv.EnableHTTP2 = proto == "HTTP/2.0"
			srv.StartTLS()
			defer srv.Close()

			host := srv.Listener.Addr().String()
			c := New(nil, nil, config.Config{}, WithAllowedHosts([]string{host}), WithAllowPrivateNet(true))
			defer c.client.CloseIdleConnections()
			// Keep the production transport and dialer. Trust only the local test server.
			roots := x509.NewCertPool()
			roots.AddCert(srv.Certificate())
			c.client.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
			r := c.fetch(t.Context(), model.Source{Host: host, URL: srv.URL + "/list"}, false)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if r.status == nil || *r.status != http.StatusNotModified {
				t.Fatalf("fetch failed: %+v", r)
			}
		})
	}
}

type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

func TestFetchLogsOnlySafeErrorClass(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(previous)

	malformed := errors.New(`malformed HTTP response "Set-Cookie: secret-cookie"`)
	tr := failingTransport{fmt.Errorf("net/http: HTTP/1.x transport connection broken: %w", malformed)}
	c := New(nil, nil, config.Config{}, WithHTTPClient(&http.Client{Transport: tr}))
	s := model.Source{ID: 42, Host: model.DefaultSourceHost, URL: model.DefaultSourceURL + "?token=secret-query"}
	r := c.fetch(t.Context(), s, false)
	if r.err == nil || r.err.Error() != proxypool.Diagnostic("transport_error").Cause {
		t.Fatalf("unexpected persisted error: %v", r.err)
	}
	log := buf.String()
	if !strings.Contains(log, "collector fetch failed") || !strings.Contains(log, "source=42") ||
		!strings.Contains(log, "class=transport_error") || strings.Contains(log, "secret") {
		t.Fatalf("unexpected diagnostic: %q", log)
	}
}

func TestCollectorCONNECTFailoverAndStopAtResponse(t *testing.T) {
	f := setup(t, nil)
	ctx := t.Context()
	l := syslog.New(f.st)
	var status, hits atomic.Int32
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.URL.Path != "/list" {
			t.Error("unexpected protocol or path")
		}
		hits.Add(1)
		w.WriteHeader(int(status.Load()))
	}))
	origin.EnableHTTP2 = true
	origin.StartTLS()
	defer origin.Close()
	host := origin.Listener.Addr().String()
	via := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != host {
			t.Error("invalid CONNECT")
			w.WriteHeader(400)
			return
		}
		up, err := net.Dial("tcp", host)
		if err != nil {
			t.Error(err)
			return
		}
		defer up.Close()
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\n\r\n")
		go io.Copy(up, c)
		io.Copy(c, up)
	}))
	defer via.Close()
	dead := httptest.NewServer(nil)
	dead.Close()
	p := proxypool.New(f.st, nil, config.Config{}, proxypool.WithLogger(l))
	for _, proxy := range []*httptest.Server{dead, via, via} {
		a := proxy.Listener.Addr().(*net.TCPAddr)
		if _, err := p.Create(ctx, proxypool.Input{Scheme: "http", Host: a.IP.String(), Port: a.Port, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	c := New(f.st, nil, config.Config{}, WithHTTPClient(origin.Client()), WithAllowedHosts([]string{host}), WithProxyPool(p), WithLogger(l))
	defer c.client.CloseIdleConnections()
	for i, code := range []int32{304, 429, 403, 503} {
		status.Store(code)
		r := c.fetchRun(ctx, model.Source{Host: host, URL: origin.URL + "/list"}, false, model.FetchRun{ID: "run_12", Trigger: "manual"})
		if i == 0 && (r.attempts != 2 || len(r.chain) != 2 || r.chain[0]["ok"] != false || r.chain[1]["ok"] != true || r.dialMS == nil) {
			t.Fatal(r.chain)
		}
		if r.err != nil || r.status == nil || *r.status != int(code) || hits.Load() != int32(i+1) || r.route != via.URL {
			t.Fatal(r.err, r.status, r.route, hits.Load())
		}
	}
	logs, _, err := f.st.ListSystemLogs(ctx, store.SystemLogFilter{Level: "WARN", Module: "proxy"})
	if err != nil || len(logs) != 2 || !strings.Contains(logs[0].DetailJSON, `"run_id":"run_12"`) {
		t.Fatal(err, len(logs))
	}
}

func TestPoolFailureAndEmptyPoolGuard(t *testing.T) {
	f := setup(t, nil)
	ctx := t.Context()
	pool := proxypool.New(f.st, nil, config.Config{})
	logger := syslog.New(f.st)
	origin := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected direct request") }))
	defer origin.Close()
	host := origin.Listener.Addr().String()
	src := model.Source{Host: host, URL: origin.URL + "/list"}
	c := New(f.st, nil, config.Config{}, WithHTTPClient(origin.Client()), WithProxyPool(pool), WithAllowedHosts([]string{host}), WithLogger(logger))
	defer c.client.CloseIdleConnections()
	if r := c.fetch(ctx, src, false); !errors.Is(r.err, netguard.ErrPrivate) {
		t.Fatalf("empty pool did not use netguard: %v", r.err)
	}
	var calls atomic.Int32
	rejecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(407) }))
	defer rejecting.Close()
	a := rejecting.Listener.Addr().(*net.TCPAddr)
	for range 2 {
		if _, err := pool.Create(ctx, proxypool.Input{Scheme: "http", Host: a.IP.String(), Port: a.Port, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if r := c.fetch(ctx, src, false); r.err == nil || errors.Is(r.err, netguard.ErrPrivate) || calls.Load() != 2 {
		t.Fatal(r.err, calls.Load())
	}
	logs, _, err := f.st.ListSystemLogs(ctx, store.SystemLogFilter{Module: "proxy", Level: "ERROR"})
	if err != nil || len(logs) != 1 {
		t.Fatal(err, len(logs))
	}
}
