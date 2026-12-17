package proxypool

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/crypto"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T, opts ...Option) *Pool {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db"), 60)
	check(t, err)
	t.Cleanup(func() { st.Close() })
	c, err := crypto.NewCipher(make([]byte, crypto.KeySize))
	check(t, err)
	return New(st, c, config.Config{}, opts...)
}

func input(addr net.Addr, scheme string) Input {
	a := addr.(*net.TCPAddr)
	return Input{Scheme: scheme, Host: a.IP.String(), Port: a.Port, Username: "private-user", Password: "{{PASSWORD_zsqo6pz1}}", Enabled: true}
}

func TestValidationPasswordAndRotation(t *testing.T) {
	p := setup(t)
	ctx := t.Context()
	base := Input{Scheme: "http", Host: "gateway.local", Port: 1080, Enabled: true, Password: "{{PASSWORD_zsqo6pz1}}", Name: "  test  "}
	for _, host := range []string{"", "a b", "a\nb", "user@host", "a/b", "a\\b", "host:90", "https://host", "a#b", "-gateway"} {
		invalid := base
		invalid.Host = host
		if _, err := p.Create(ctx, invalid); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("host %q", host)
		}
	}
	for _, bad := range []Input{{Scheme: "ftp", Host: "host", Port: 1}, {Scheme: "http", Host: "host", Port: 65536}, {Scheme: "https", Host: "host", Port: 0}, {Scheme: "http", Host: "host", Port: 1, Name: strings.Repeat("名", 65)}} {
		if _, err := p.Create(ctx, bad); !errors.Is(err, ErrInvalidInput) {
			t.Error("accepted invalid proxy")
		}
	}
	first, err := p.Create(ctx, base)
	check(t, err)
	saved, err := p.st.GetProxy(ctx, first.ID)
	check(t, err)
	if saved.Name != "test" || saved.PasswordEnc == "" || strings.Contains(saved.PasswordEnc, base.Password) {
		t.Fatal("password storage")
	}
	b, err := json.Marshal(base)
	check(t, err)
	if bytes.Contains(b, []byte(base.Password)) {
		t.Fatal("input password leak")
	}
	base.Password = ""
	edited, err := p.Update(ctx, first.ID, base)
	check(t, err)
	if saved.PasswordEnc != edited.PasswordEnc {
		t.Fatal("blank password changed ciphertext")
	}
	base.ClearPassword = true
	edited, err = p.Update(ctx, first.ID, base)
	check(t, err)
	if edited.PasswordEnc != "" {
		t.Fatal("clear failed")
	}
	base.Enabled = false
	disabled, err := p.Create(ctx, base)
	check(t, err)
	base.Enabled = true
	base.Host = "::1"
	second, err := p.Create(ctx, base)
	check(t, err)
	for _, want := range []int64{first.ID, second.ID, first.ID, second.ID} {
		order, err := p.SelectOrder(ctx)
		check(t, err)
		if len(order) != 2 || order[0].ID != want || order[1].ID == want || order[1].ID == disabled.ID {
			t.Fatal("rotation")
		}
		if want == second.ID && order[0].Label() != "test (http://[::1]:1080)" {
			t.Fatal("IPv6 label")
		}
	}
	check(t, p.SetEnabled(ctx, second.ID, false))
	check(t, p.Delete(ctx, first.ID))
	count, err := p.ActiveCount(ctx)
	check(t, err)
	if count != 0 {
		t.Fatal(count)
	}
	order, err := p.SelectOrder(ctx)
	check(t, err)
	if len(order) != 0 {
		t.Fatal("expected direct")
	}
}

func relay(client, up net.Conn) {
	defer client.Close()
	defer up.Close()
	// Propagate a client cancellation even if the upstream is waiting for EOF.
	go func() { defer up.Close(); io.Copy(up, client) }()
	io.Copy(client, up)
}

func TestConnectivityAndCooldown(t *testing.T) {
	var hits atomic.Int32
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/list" || r.ProtoMajor != 2 || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("invalid origin request")
		}
		hits.Add(1)
		w.WriteHeader(200)
	}))
	origin.EnableHTTP2 = true
	origin.StartTLS()
	defer origin.Close()
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "CONNECT" || r.Host != origin.Listener.Addr().String() {
					t.Error("invalid CONNECT")
					w.WriteHeader(400)
					return
				}
				if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("private-user:{{PASSWORD_zsqo6pz1}}")) {
					w.Header().Set("X-Error", "private-user:{{PASSWORD_zsqo6pz1}}")
					w.WriteHeader(407)
					return
				}
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				up, err := net.Dial("tcp", r.Host)
				if err != nil {
					conn.Close()
					t.Error(err)
					return
				}
				fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				relay(conn, up)
			}))
			roots := x509.NewCertPool()
			roots.AddCert(origin.Certificate())
			if scheme == "https" {
				proxy.StartTLS()
				roots.AddCert(proxy.Certificate())
			} else {
				proxy.Start()
			}
			defer proxy.Close()
			now := time.Unix(100, 0)
			ctx := t.Context()
			p := setup(t, WithTestTargetURL(origin.URL+"/list"), WithTestTransportTLS(&tls.Config{RootCAs: roots}), WithAllowPrivateTarget(true), WithClock(func() time.Time { return now }))
			in := input(proxy.Listener.Addr(), scheme)
			v, err := p.Create(ctx, in)
			check(t, err)
			res, saved, err := p.TestSaved(ctx, v.ID)
			check(t, err)
			if !res.OK || *res.HTTPStatus != 200 || saved.LastTestStatus != "ok" || *saved.LastTestAt != now.UnixMilli() || *saved.LastTestMS != res.ElapsedMS {
				t.Fatal(res)
			}
			in.Password = ""
			now = now.Add(time.Second)
			_, err = p.TestInput(ctx, v.ID, in)
			var limited *RateLimitError
			if !errors.Is(err, ErrTestRateLimited) || !errors.As(err, &limited) || limited.RetryAfter != 2*time.Second {
				t.Fatal(err)
			}
			now = now.Add(2 * time.Second)
			res, err = p.TestInput(ctx, v.ID, in)
			check(t, err)
			if !res.OK {
				t.Fatal(res)
			}
			now = now.Add(3 * time.Second)
			in.ClearPassword = true
			res, err = p.TestInput(ctx, v.ID, in)
			check(t, err)
			if res.OK || res.Error == "" {
				t.Fatal("missing auth accepted")
			}
			now = now.Add(3 * time.Second)
			_, err = p.Update(ctx, v.ID, in)
			check(t, err)
			failed, updated, err := p.TestSaved(ctx, v.ID)
			check(t, err)
			if failed.OK || updated.LastTestStatus != "error" || updated.LastTestHTTP != nil || updated.LastTestError == "" || updated.LastTestError != failed.Error {
				t.Fatal("missing failure result")
			}
			order, err := p.SelectOrder(ctx)
			check(t, err)
			logs, _, err := p.st.ListSystemLogs(ctx, store.SystemLogFilter{})
			check(t, err)
			b, err := json.Marshal([]any{order, logs, res})
			check(t, err)
			if strings.Contains(string(b), "private-") || strings.Contains(string(b), saved.PasswordEnc) {
				t.Fatal("leaked credentials")
			}
		})
	}
	if hits.Load() != 4 {
		t.Fatal(hits.Load())
	}
}

// Minimal RFC 1928 and username/password handshake, restricted to our origin.
func socksServer(t *testing.T, origin net.Addr) net.Listener {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		read := func(n int) []byte {
			data := make([]byte, n)
			if _, err := io.ReadFull(c, data); err != nil {
				t.Error(err)
			}
			return data
		}
		hello := read(2)
		if hello[0] != 5 || !bytes.Contains(read(int(hello[1])), []byte{2}) {
			t.Error("missing SOCKS5 auth method")
			return
		}
		c.Write([]byte{5, 2})
		auth := read(2)
		if auth[0] != 1 || string(read(int(auth[1]))) != "private-user" || string(read(int(read(1)[0]))) != "{{PASSWORD_zsqo6pz1}}" {
			t.Error("SOCKS auth")
			return
		}
		c.Write([]byte{1, 0})
		request := read(10)
		if !bytes.Equal(request[:4], []byte{5, 1, 0, 1}) || !net.IP(request[4:8]).Equal(origin.(*net.TCPAddr).IP) || int(binary.BigEndian.Uint16(request[8:])) != origin.(*net.TCPAddr).Port {
			t.Error("wrong SOCKS target")
			return
		}
		up, err := net.Dial("tcp", origin.String())
		if err != nil {
			t.Error(err)
			return
		}
		c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
		relay(c, up)
	}()
	return ln
}

func TestSOCKSFailoverTLS(t *testing.T) {
	origin := httptest.NewTLSServer(nil)
	defer origin.Close()
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	for _, scheme := range []string{"socks5", "socks5h"} {
		t.Run(scheme, func(t *testing.T) {
			ctx := t.Context()
			p := setup(t)
			ln := socksServer(t, origin.Listener.Addr())
			dead := httptest.NewServer(nil)
			dead.Close()
			_, err := p.Create(ctx, input(dead.Listener.Addr(), "http"))
			check(t, err)
			_, err = p.Create(ctx, input(ln.Addr(), scheme))
			check(t, err)
			target := origin.Listener.Addr().String()
			if _, _, err = p.DialSMTP(ctx, target, false); !errors.Is(err, netguard.ErrPrivate) {
				t.Fatal("direct guard bypassed")
			}
			check(t, p.SavePolicy(ctx, model.ProxyPolicy{SMTPUseProxy: true}))
			conn, used, err := p.DialSMTP(ctx, target, false)
			check(t, err)
			defer conn.Close()
			if used != scheme+"://"+ln.Addr().String() {
				t.Fatal("wrong proxy")
			}
			tc := tls.Client(conn, &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12})
			check(t, tc.HandshakeContext(ctx))
			tc.Close()
			logs, _, err := p.st.ListSystemLogs(ctx, store.SystemLogFilter{Level: "WARN", Module: "proxy"})
			check(t, err)
			if len(logs) != 1 {
				t.Fatal("missing failover")
			}
		})
	}
}

func TestCONNECTPreservesReadAhead(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\n\r\n220 hello\r\n")
	}))
	defer proxy.Close()
	p := setup(t)
	_, err := p.Create(t.Context(), input(proxy.Listener.Addr(), "http"))
	check(t, err)
	order, err := p.SelectOrder(t.Context())
	check(t, err)
	c, err := DialThroughProxy(t.Context(), order[0], "smtp.example:587")
	check(t, err)
	defer c.Close()
	greeting, err := io.ReadAll(c)
	check(t, err)
	if string(greeting) != "220 hello\r\n" {
		t.Fatal("lost greeting")
	}
}

func TestDiagnosticTaxonomy(t *testing.T) {
	for _, tc := range []struct {
		d                  *DiagnosticError
		code, stage, cause string
	}{
		{proxyFailure(&net.DNSError{Err: "credential"}, "proxy_dial", 8*time.Second), "dns_error", "proxy_dns", "代理域名 DNS 解析失败"},
		{proxyFailure(context.DeadlineExceeded, "proxy_dial", 8*time.Second), "dial_timeout", "proxy_dial", "代理服务器连接超时（8s）"},
		{proxyFailure(context.DeadlineExceeded, "proxy_dial", 2*time.Second), "dial_timeout", "proxy_dial", "代理服务器连接超时（2s）"},
		{proxyFailure(syscall.ECONNREFUSED, "proxy_dial", time.Second), "connection_refused", "proxy_dial", "代理服务器拒绝连接（端口未监听）"},
		{Diagnostic("proxy_auth_failed"), "proxy_auth_failed", "proxy_auth", "代理认证失败（用户名或密码错误）"},
		{proxyFailure(io.ErrUnexpectedEOF, "proxy_tunnel", time.Second), "tunnel_handshake_failed", "proxy_tunnel", "代理隧道握手失败（协议或端口不匹配）"},
		{proxyFailure(context.DeadlineExceeded, "proxy_tunnel", time.Second), "tunnel_timeout", "proxy_tunnel", "代理隧道握手超时"},
		{TargetDiagnostic(errors.New("credential"), "target_tls"), "tls_error", "target_tls", "目标网站 TLS 证书或握手失败"},
		{TargetDiagnostic(context.DeadlineExceeded, "target_body"), "target_timeout", "target_body", "目标网站响应超时"},
		{HTTPDiagnostic(429), "target_http_error", "target_http", "目标网站返回 HTTP 429"},
	} {
		if tc.d.ErrorCode != tc.code || tc.d.Stage != tc.stage || tc.d.Hint == "" || tc.d.Error() != tc.cause {
			t.Errorf("%s: %+v", tc.code, *tc.d)
		}
	}
}

func TestProxyHandshakeFailures(t *testing.T) {
	for _, status := range []int{407, 502} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Secret", "private-user")
			w.WriteHeader(status)
		}))
		in := input(srv.Listener.Addr(), "http")
		r := ResolvedProxy{Proxy: model.Proxy{Scheme: in.Scheme, Host: in.Host, Port: in.Port}}
		_, err := DialThroughProxy(t.Context(), r, "example.org:443")
		srv.Close()
		d, ok := errors.AsType[*DiagnosticError](err)
		want := "tunnel_handshake_failed"
		if status == 407 {
			want = "proxy_auth_failed"
		}
		if !ok || !errors.Is(err, errTunnel) || d.ErrorCode != want || d.HTTPStatus != nil || strings.Contains(d.Error(), "private-user") {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		method, auth, reply byte
		code                string
	}{{255, 0, 0, "proxy_auth_failed"}, {2, 1, 0, "proxy_auth_failed"}, {2, 0, 5, "tunnel_handshake_failed"}, {0, 0, 2, "tunnel_handshake_failed"}} {
		c, s := net.Pipe()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		go func() {
			defer s.Close()
			io.CopyN(io.Discard, s, 4)
			s.Write([]byte{5})
			s.Write([]byte{tc.method})
			if tc.method == 255 {
				return
			}
			if tc.method == 2 {
				io.CopyN(io.Discard, s, 5)
				s.Write([]byte{1, tc.auth})
				if tc.auth != 0 {
					return
				}
			}
			io.CopyN(io.Discard, s, 10)
			s.Write([]byte{5, tc.reply, 0, 1})
		}()
		err := socksConnect(c, ResolvedProxy{Proxy: model.Proxy{Username: "u"}, password: "p"}, "8.8.8.8", 443)
		c.Close()
		if err == nil || proxyFailure(err, "proxy_tunnel", time.Second).ErrorCode != tc.code {
			t.Fatal(err)
		}
	}
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()
	in := input(srv.Listener.Addr(), "https")
	r := ResolvedProxy{Proxy: model.Proxy{Scheme: in.Scheme, Host: in.Host, Port: in.Port}, tlsConfig: &tls.Config{RootCAs: x509.NewCertPool()}}
	_, err := DialThroughProxy(t.Context(), r, "example.org:443")
	if d, ok := errors.AsType[*DiagnosticError](err); !ok || d.ErrorCode != "proxy_tls_error" {
		t.Fatal(err)
	}
}

func TestCredentialBinding(t *testing.T) {
	p := setup(t)
	ctx := t.Context()
	base := Input{Scheme: "http", Host: "proxy.local", Port: 8080, Username: "alice", Password: "confidential"}
	v, err := p.Create(ctx, base)
	check(t, err)
	base.Password = ""
	for _, change := range []func(*Input){func(i *Input) { i.Host = "elsewhere" }, func(i *Input) { i.Port++ }, func(i *Input) { i.Scheme = "https" }, func(i *Input) { i.Username = "" }} {
		in := base
		change(&in)
		if _, err = p.Update(ctx, v.ID, in); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("saved credentials reused")
		}
		if _, err = p.TestInput(ctx, v.ID, in); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("preview credentials reused")
		}
	}
	base.Host = "elsewhere"
	base.ClearPassword = true
	updated, err := p.Update(ctx, v.ID, base)
	check(t, err)
	if updated.PasswordEnc != "" {
		t.Fatal("clear failed")
	}
}

func TestGeoValidation(t *testing.T) {
	if len(countries) != 249 || countries["HK"] != "中国香港" || countries["TW"] != "中国台湾" || countries["US"] != "美国" {
		t.Fatal("incomplete country table")
	}
	valid := `{"success":true,"ip":"8.8.8.8","country_code":"sg"}`
	exact := valid + strings.Repeat(" ", geoLimit-len(valid))
	if g, ok := parseGeo([]byte(exact), true); !ok || g.code != "SG" || g.city != nil {
		t.Fatal(g)
	}
	for _, bad := range []string{exact + " ", valid + "{}", valid + "x", "[]", strings.Replace(valid, "true", `"true"`, 1), strings.Replace(valid, "success", "Success", 1), strings.Replace(valid, "sg", "XX", 1), strings.Replace(valid, "sg", "ſ", 1), strings.Replace(valid, "8.8.8.8", "100.64.1.2", 1), strings.Replace(valid, "8.8.8.8", "127.0.0.1", 1), strings.Replace(valid, "8.8.8.8", "::ffff:10.1.2.3", 1), valid[:len(valid)-1] + `,"\u0069p":"8.8.8.8"}`, valid[:len(valid)-1] + `,"nested":{"x":1,"x":2}}`, valid[:len(valid)-1] + `,"x":[[[[[[[[0]]]]]]]]}`, valid + "\xff"} {
		if _, ok := parseGeo([]byte(bad), true); ok {
			t.Errorf("accepted %.100s", bad)
		}
	}
	for _, bad := range []string{`"\nabc"`, `"<script>"`, `"https://example.org"`, `"abc\u202e"`, `42`, `"` + strings.Repeat("字", 65) + `"`} {
		if _, ok := parseGeo([]byte(valid[:len(valid)-1]+`,"city":`+bad+`}`), true); ok {
			t.Fatal(bad)
		}
	}
	if _, ok := parseGeo([]byte(`{"error":null,"ip":"8.8.8.8","country_code":"US"}`), false); ok {
		t.Fatal("invalid fallback error flag")
	}
}

// A local CONNECT relay limits every tunnel to the single TLS fixture.
func localPool(t *testing.T, handler http.HandlerFunc) (*Pool, Input, *atomic.Int32) {
	t.Helper()
	origin := httptest.NewTLSServer(handler)
	t.Cleanup(origin.Close)
	var tunnels atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != origin.Listener.Addr().String() {
			t.Error("unexpected tunnel destination")
			w.WriteHeader(403)
			return
		}
		tunnels.Add(1)
		up, err := net.Dial("tcp", r.Host)
		if err != nil {
			t.Error(err)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			up.Close()
			t.Error(err)
			return
		}
		fmt.Fprint(conn, "HTTP/1.1 200 OK\r\n\r\n")
		relay(conn, up)
	}))
	t.Cleanup(proxy.Close)
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	now := time.Unix(1000, 0)
	p := setup(t, WithClock(func() time.Time { return now }), WithAllowPrivateTarget(true), WithTestTransportTLS(&tls.Config{RootCAs: roots}), WithTestTargetURL(origin.URL+"/main"), WithGeoEndpoints(origin.URL+"/first", origin.URL+"/second"))
	return p, input(proxy.Listener.Addr(), "http"), &tunnels
}

func TestGeoSourcesAndMainIsolation(t *testing.T) {
	for _, mode := range []string{"success", "429", "bad_json", "timeout", "redirect", "compressed", "oversized", "secret", "both_fail", "302", "204", "body", "bad_tls"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			p, in, tunnels := localPool(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if r.URL.Path == "/main" {
					if n != 1 {
						t.Error("wrong order")
					}
					switch mode {
					case "302":
						w.Header().Set("Location", "https://invalid.example")
						w.WriteHeader(302)
					case "204":
						w.WriteHeader(204)
					case "body":
						w.Header().Set("Content-Length", "30")
						fmt.Fprint(w, "short")
					default:
						w.WriteHeader(200)
					}
					return
				}
				if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Accept-Encoding") != "identity" {
					t.Error("unsafe headers")
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				if r.URL.Path == "/second" {
					if n != 3 {
						t.Error("fallback order")
					}
					if mode == "both_fail" {
						fmt.Fprint(w, `<html>private-user</html>`)
						return
					}
					fmt.Fprint(w, `{"ip":"2606:4700:4700::1111","country_code":"jp","region":null,"error":false}`)
					return
				}
				if n != 2 || r.URL.Path != "/first" {
					t.Error("wrong source")
				}
				switch mode {
				case "429", "both_fail":
					w.WriteHeader(429)
					return
				case "bad_json":
					fmt.Fprint(w, "{")
					return
				case "timeout":
					<-r.Context().Done()
					return
				case "redirect":
					w.Header().Set("Location", "https://invalid.example")
					w.WriteHeader(301)
					return
				case "compressed":
					w.Header().Set("Content-Encoding", "gzip")
				case "oversized":
					fmt.Fprint(w, strings.Repeat(" ", geoLimit))
				case "secret":
					fmt.Fprint(w, `{"success":true,"ip":"8.8.8.8","country_code":"SG","city":"private-user"}`)
					return
				}
				fmt.Fprint(w, `{"success":true,"ip":"8.8.8.8","country_code":"sg","city":"  Singapore "}`)
			})
			if mode == "bad_tls" {
				p.testTLS.RootCAs = x509.NewCertPool()
			}
			v, err := p.Create(t.Context(), in)
			check(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			r, saved, err := p.TestSaved(ctx, v.ID)
			check(t, err)
			if int(tunnels.Load()) != int(calls.Load()) && mode != "bad_tls" {
				t.Fatal("bypassed proxy")
			}
			switch mode {
			case "302", "204", "body", "bad_tls":
				if r.OK || r.GeoStatus != "skipped" || calls.Load() > 1 {
					t.Fatal(r)
				}
				if mode == "bad_tls" && r.ErrorCode != "tls_error" || mode == "body" && r.ErrorCode != "target_body_error" {
					t.Fatal(r)
				}
				return
			case "success":
				if calls.Load() != 2 || r.GeoStatus != "ok" || *r.ExitCountry != "新加坡" || *saved.LastExitCity != "Singapore" {
					t.Fatal(r)
				}
			case "both_fail":
				if r.GeoStatus != "unavailable" || saved.LastExitIP != nil || r.ExitCountry != nil {
					t.Fatal(r)
				}
			default:
				if calls.Load() != 3 || r.GeoStatus != "ok" || *r.ExitCountry != "日本" || *saved.LastExitIP != "2606:4700:4700::1111" {
					t.Fatal(r)
				}
			}
			if !r.OK || *r.HTTPStatus != 200 || r.GeoElapsedMS == nil || r.DialMS == nil || r.Stage != "complete" || r.SaveStatus != "saved" || r.Error != "" {
				t.Fatal(r)
			}
			if mode == "timeout" && r.ElapsedMS >= *r.GeoElapsedMS {
				t.Fatal("main included geo wait")
			}
		})
	}
}

func TestBatchSnapshotAndGates(t *testing.T) {
	var active, peak atomic.Int32
	ready := make(chan struct{}, 3)
	release := make(chan struct{})
	p, in, _ := localPool(t, func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		select {
		case ready <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.WriteHeader(200)
	})
	p.geoFixtures = nil
	ctx := t.Context()
	empty, err := p.TestAll(ctx)
	check(t, err)
	if empty.Total != 0 || empty.Results == nil || empty.ElapsedMS != 0 {
		t.Fatal(empty)
	}
	for i := range 13 {
		in.Enabled = i%2 == 0
		_, err := p.Create(ctx, in)
		check(t, err)
	}
	other := New(p.st, p.ciph, config.Config{})
	other.tests = p.tests
	other.now = p.now
	done := make(chan model.BatchProxyTestResult, 1)
	go func() {
		b, err := p.TestAll(ctx)
		if err != nil {
			t.Error(err)
		}
		done <- b
	}()
	for range 3 {
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("workers did not start")
		}
	}
	if _, err := other.TestAll(ctx); !errors.Is(err, ErrTestRateLimited) {
		t.Errorf("second batch %v", err)
	}
	if _, _, err := other.TestSaved(ctx, 13); !errors.Is(err, ErrProxyBusy) {
		t.Errorf("same ID %v", err)
	}
	if _, err := other.TestInput(ctx, 1, in); !errors.Is(err, ErrProxyBusy) {
		t.Errorf("preview %v", err)
	}
	if err := other.SetEnabled(ctx, 1, false); err != nil {
		t.Error(err)
	}
	if err := other.Delete(ctx, 2); err != nil {
		t.Error(err)
	}
	newRow, err := other.Create(ctx, in)
	if err != nil {
		t.Error(err)
	}
	close(release)
	b := <-done
	if peak.Load() != 3 || b.Total != 13 || b.OKCount != 13 || b.FailCount != 0 || b.BatchID == "" || len(b.Results) != 13 || p.cursor.Load() != 0 {
		t.Fatal(peak.Load(), b)
	}
	for i, item := range b.Results {
		if item.ProxyID != int64(i+1) {
			t.Fatal("order")
		}
		switch i {
		case 0:
			if item.Result.SaveStatus != "changed" || item.Proxy == nil || item.Proxy.LastTestAt != nil {
				t.Fatal(item)
			}
		case 1:
			if item.Result.SaveStatus != "deleted" || item.Proxy != nil {
				t.Fatal(item)
			}
		default:
			if item.Result.SaveStatus != "saved" || item.Proxy.Enabled != (i%2 == 0) {
				t.Fatal(item)
			}
		}
	}
	if _, err = p.TestAll(ctx); !errors.Is(err, ErrTestRateLimited) {
		t.Fatal("batch cooldown")
	}
	if r, _, err := p.TestSaved(ctx, newRow.ID); err != nil || !r.OK {
		t.Fatal("single cooldown consumed", err)
	}
	logs, _, err := p.st.ListSystemLogs(ctx, store.SystemLogFilter{Module: "proxy", Query: b.BatchID})
	check(t, err)
	if len(logs) != 1 || !strings.Contains(logs[0].DetailJSON, `"unsaved_count":2`) || !strings.Contains(logs[0].DetailJSON, `"event":"proxy.test_all"`) {
		t.Fatal(logs)
	}
}

func TestBatchTimeoutPreservesMeasurements(t *testing.T) {
	p, in, _ := localPool(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx := t.Context()
	for range 4 {
		v, err := p.Create(ctx, in)
		check(t, err)
		check(t, p.st.UpdateProxyTestResult(ctx, v.ID, "ok", new(200), new(int64(10)), "", 333))
	}
	limit, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	b, err := p.TestAll(limit)
	check(t, err)
	if b.Total != 4 || b.FailCount != 4 || b.OKCount != 0 || b.ElapsedMS > 900 {
		t.Fatal(b)
	}
	for _, item := range b.Results {
		r := item.Result
		if r.Stage != "batch" || r.ErrorCode != "batch_timeout" || r.SaveStatus != "skipped" || item.Proxy != nil {
			t.Fatal(r)
		}
		v, err := p.st.GetProxy(ctx, item.ProxyID)
		check(t, err)
		if *v.LastTestAt != 333 {
			t.Fatal(v)
		}
	}
}

func TestBatchWhileSingleAndCAS(t *testing.T) {
	started, release := make(chan struct{}, 2), make(chan struct{})
	p, in, _ := localPool(t, func(w http.ResponseWriter, r *http.Request) { started <- struct{}{}; <-release; w.WriteHeader(200) })
	p.geoFixtures = nil
	ctx := t.Context()
	v, err := p.Create(ctx, in)
	check(t, err)
	done := make(chan error, 1)
	go func() { _, _, err := p.TestSaved(ctx, v.ID); done <- err }()
	<-started
	if _, err = p.TestAll(ctx); !errors.Is(err, ErrProxyBusy) {
		t.Errorf("batch should reject %v", err)
	}
	if err = p.SetEnabled(ctx, v.ID, false); err != nil {
		t.Error(err)
	}
	close(release)
	if err = <-done; !errors.Is(err, ErrProxyConflict) {
		t.Fatal(err)
	}
	b, err := p.TestAll(ctx)
	check(t, err)
	if b.OKCount != 1 || b.Results[0].Proxy.Enabled {
		t.Fatal(b)
	}
}

func TestBatchCancelAndWriteFailure(t *testing.T) {
	for _, cancelRequest := range []bool{true, false} {
		started, release := make(chan struct{}), make(chan struct{})
		p, in, _ := localPool(t, func(w http.ResponseWriter, r *http.Request) {
			close(started)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		p.geoFixtures = nil
		v, err := p.Create(t.Context(), in)
		check(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan model.BatchProxyTestResult, 1)
		go func() {
			b, err := p.TestAll(ctx)
			if cancelRequest && !errors.Is(err, context.Canceled) || !cancelRequest && err != nil {
				t.Error(err)
			}
			done <- b
		}()
		<-started
		var conn *sql.Conn
		if cancelRequest {
			cancel()
		} else {
			conn, err = p.st.DB().Conn(ctx)
			check(t, err)
			close(release)
			time.AfterFunc(650*time.Millisecond, func() { conn.Close() })
		}
		select {
		case b := <-done:
			if len(b.Results) != 1 {
				t.Fatal(b)
			}
			r := b.Results[0].Result
			if cancelRequest && r.ErrorCode != "canceled" || !cancelRequest && (r.SaveStatus != "write_failed" || !r.OK) {
				t.Fatal(r)
			}
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("batch still running")
		}
		cancel()
		saved, err := p.st.GetProxy(t.Context(), v.ID)
		check(t, err)
		if saved.LastTestAt != nil {
			t.Fatal(saved)
		}
	}
}

func TestCancellationClosesTargetHandshake(t *testing.T) {
	waiting, closed := make(chan struct{}), make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\n\r\n")
		if _, err = io.CopyN(io.Discard, c, 1); err != nil {
			return
		}
		close(waiting)
		io.Copy(io.Discard, c)
		close(closed)
	}))
	defer proxy.Close()
	p := setup(t, WithClock(time.Now))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan model.ProxyTestResult, 1)
	go func() { r, _ := p.TestInput(ctx, 0, input(proxy.Listener.Addr(), "http")); done <- r }()
	select {
	case <-waiting:
	case <-time.After(2 * time.Second):
		t.Fatal("TLS handshake did not start")
	}
	cancel()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("canceled TLS connection is still open")
	}
	if result := <-done; result.ErrorCode != "canceled" {
		t.Fatal(result)
	}
}
