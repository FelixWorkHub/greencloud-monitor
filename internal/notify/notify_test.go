package notify

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/crypto"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/watch"
)

// Real SMTP dialogue over loopback. Reuse Go's test-only signed localhost
// certificate and explicitly trust it, including in the STARTTLS test.
type server struct {
	listener net.Listener
	tc       *tls.Config
	messages chan []byte
	mode     string
	code     int
}

func newServer(t *testing.T, mode string, code int) (*server, *tls.Config) {
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{listener: ln, tc: &tls.Config{Certificates: cert.TLS.Certificates, MinVersion: tls.VersionTLS12}, messages: make(chan []byte, 16), mode: mode, code: code}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return s, &tls.Config{RootCAs: roots}
}

func (s *server) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	secure := s.mode == model.SMTPTLSImplicit
	if secure {
		c = tls.Server(c, s.tc)
	}
	r := textproto.NewReader(bufio.NewReader(c))
	fmt.Fprint(c, "220 localhost test\r\n")
	for {
		line, err := r.ReadLine()
		if err != nil {
			return
		}
		cmd, _, _ := strings.Cut(line, " ")
		switch cmd {
		case "EHLO":
			ext := "STARTTLS"
			if secure {
				ext = "AUTH PLAIN LOGIN"
				if s.mode == model.SMTPTLSStartTLS {
					ext = "AUTH LOGIN"
				}
			}
			fmt.Fprintf(c, "250-localhost\r\n250 %s\r\n", ext)
		case "STARTTLS":
			fmt.Fprint(c, "220 begin\r\n")
			c = tls.Server(c, s.tc)
			secure = true
			r = textproto.NewReader(bufio.NewReader(c))
		case "AUTH":
			if !secure {
				return
			}
			if s.code == 535 {
				fmt.Fprint(c, "535 invalid-secret-redacted\r\n")
				continue
			}
			if strings.HasPrefix(line, "AUTH LOGIN") {
				fmt.Fprint(c, "334 UGFzc3dvcmQ6\r\n")
				if _, err := r.ReadLine(); err != nil {
					return
				}
			}
			fmt.Fprint(c, "235 valid\r\n")
		case "*":
			fmt.Fprint(c, "501 canceled\r\n")
		case "MAIL", "RCPT":
			fmt.Fprint(c, "250 ok\r\n")
		case "DATA":
			fmt.Fprint(c, "354 go\r\n")
			body, err := r.ReadDotBytes()
			if err != nil {
				return
			}
			s.messages <- body
			if s.code == 0 {
				return
			}
			fmt.Fprintf(c, "%d submission\r\n", s.code)
		case "QUIT":
			fmt.Fprint(c, "221 bye\r\n")
			return
		default:
			return
		}
	}
}

type fixture struct {
	t     *testing.T
	ctx   context.Context
	now   time.Time
	st    *store.Store
	m     *Mailer
	s     *server
	input SaveSMTPInput
	eng   *watch.Engine
}

func setup(t *testing.T, mode string, code int) *fixture {
	s, tc := newServer(t, mode, code)
	st, err := store.Open(filepath.Join(t.TempDir(), "smtp.db"), 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: t.Context(), now: time.Unix(1700000000, 0), st: st, s: s}
	clock := func() time.Time { return f.now }
	f.m = New(st, c, config.Config{TZ: "Asia/Shanghai"}, WithClock(clock), WithTLSConfig(tc), WithAllowPrivateNet(true))
	f.eng = watch.New(st, watch.WithClock(clock))
	f.input = SaveSMTPInput{Host: "127.0.0.1", Port: s.listener.Addr().(*net.TCPAddr).Port, TLSMode: mode, Username: "user", Password: "sample-secret", From: "sender@example.org", To: "user@example.net"}
	if _, err := f.m.SaveSMTPSettings(t.Context(), f.input); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) snapshot(q int) {
	state := model.StockStateInStock
	if q == 0 {
		state = model.StockStateOutOfStock
	}
	p := model.ParsedProduct{
		ExternalID: "7", Name: "<script>Sample</script>", StockState: state, Qty: &q,
		OrderURL: model.DefaultSourceURL + "/sample", LocationDisplay: "Tokyo", Notes: []string{"No refund"},
		Features: []model.Feature{{Label: "Bandwidth", Value: "4TB"}},
	}
	if _, err := f.eng.ApplySnapshot(f.ctx, 1, &model.ParseResult{Products: []model.ParsedProduct{p}}, f.now.UnixMilli(), watch.SnapshotMeta{}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) queue() {
	f.snapshot(0)
	if _, _, err := f.eng.UpsertDirectWatch(f.ctx, 1, watch.DirectWatchInput{Enabled: true, MinQty: 1}); err != nil {
		f.t.Fatal(err)
	}
	f.snapshot(3)
}

func (f *fixture) drain(want string) model.NotificationLog {
	f.t.Helper()
	if err := f.m.drain(f.ctx); err != nil {
		f.t.Fatal(err)
	}
	n, err := f.st.GetNotification(f.ctx, 1)
	if err != nil || n.Status != want || n.LeaseUntil != nil {
		f.t.Fatalf("want %s, got %+v err=%v", want, n, err)
	}
	return n
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.st.DB().Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) message() *mail.Message {
	f.t.Helper()
	select {
	case b := <-f.s.messages:
		msg, err := mail.ReadMessage(bytes.NewReader(b))
		if err != nil {
			f.t.Fatal(err)
		}
		return msg
	case <-time.After(time.Second):
		f.t.Fatal("missing message")
	}
	return nil
}

func TestAcceptedAndMIME(t *testing.T) {
	for _, mode := range []string{model.SMTPTLSImplicit, model.SMTPTLSStartTLS} {
		f := setup(t, mode, 250)
		f.queue()
		n := f.drain("accepted")
		if n.AcceptedAt == nil || n.RecipientsMasked != "u***@example.net" || n.MessageID == "" {
			t.Fatal(n)
		}
		msg := f.message()
		typ, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		if err != nil || typ != "multipart/alternative" {
			t.Fatal(typ, err)
		}
		r := multipart.NewReader(msg.Body, params["boundary"])
		for i := range 2 {
			part, err := r.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(part)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"PID 7", "Tokyo", "4TB", "No refund", "Asia/Shanghai", "0 → 3", model.DefaultSourceURL + "/sample"} {
				if !strings.Contains(string(data), want) {
					t.Errorf("missing %s", want)
				}
			}
			if i == 1 && bytes.Contains(data, []byte("<script>")) {
				t.Fatal("HTML injection")
			}
		}
		f.drain("accepted")
		if len(f.s.messages) != 0 {
			t.Fatal("resent")
		}
	}
}

func TestTransient(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 451)
	f.queue()
	for i, seconds := range []int{15, 60, 180} {
		n := f.drain("retry")
		if n.Attempts != i+1 || n.NextTryAt == nil || *n.NextTryAt != f.now.UnixMilli()+int64(seconds)*1000 {
			t.Fatal(n)
		}
		f.drain("retry")
		f.now = time.UnixMilli(*n.NextTryAt)
	}
	n := f.drain("failed")
	if n.Attempts != 4 || len(f.s.messages) != 4 {
		t.Fatal(n)
	}
}

func TestPermanent(t *testing.T) {
	for _, code := range []int{535, 550} {
		f := setup(t, model.SMTPTLSImplicit, code)
		f.queue()
		n := f.drain("failed")
		if n.Attempts != 1 || code == 535 && !strings.Contains(n.LastError, "授权码") || strings.Contains(n.LastError, "secret") {
			t.Fatal(n)
		}
	}
}

func TestUncertain(t *testing.T) {
	for _, sold := range []bool{false, true} {
		f := setup(t, model.SMTPTLSImplicit, 0)
		f.queue()
		n := f.drain("retry")
		if !n.UncertainCompensated || !strings.HasPrefix(n.Subject, compensation) || *n.NextTryAt != f.now.Add(15*time.Second).UnixMilli() {
			t.Fatal(n)
		}
		f.message()
		f.now = f.now.Add(15 * time.Second)
		if sold {
			f.snapshot(0)
			f.drain("canceled")
			if len(f.s.messages) > 0 {
				t.Fatal("resent sold-out alert")
			}
			continue
		}
		f.drain("delivery_uncertain")
		msg := f.message()
		subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
		if err != nil || subject != n.Subject {
			t.Fatal(subject, err)
		}
		f.now = f.now.Add(time.Minute)
		f.drain("delivery_uncertain")
		if len(f.s.messages) > 0 {
			t.Fatal("sent third copy")
		}
	}
}

func TestLeaseRecovery(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 250)
	f.queue()
	for i, want := range []string{"retry", "delivery_uncertain"} {
		f.exec(`UPDATE notification_logs SET status='sending',lease_until=?`, f.now.UnixMilli()-1)
		n := f.drain(want)
		if !n.UncertainCompensated || strings.Count(n.Subject, compensation) != 1 || i == 0 && *n.NextTryAt != f.now.Add(15*time.Second).UnixMilli() {
			t.Fatal(n)
		}
	}
}

func TestPreflight(t *testing.T) {
	for _, kind := range []string{"expired", "sold", "disabled", "episode"} {
		f := setup(t, model.SMTPTLSImplicit, 250)
		f.queue()
		want := "canceled"
		switch kind {
		case "expired":
			f.now = f.now.Add(16 * time.Minute)
			want = "expired"
		case "sold":
			f.snapshot(0)
		case "disabled":
			f.exec("UPDATE watch_rules SET enabled=0")
		case "episode":
			f.exec("UPDATE rule_state SET last_episode_id='another'")
		}
		f.drain(want)
		if len(f.s.messages) != 0 {
			t.Fatal("unexpected delivery")
		}
	}
}

func TestSettingsAndTestMail(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 250)
	ctx := t.Context()
	_, ct, nonce, _, err := f.st.LoadSMTPSettings(ctx)
	if err != nil || len(ct) == 0 || bytes.Contains(ct, []byte(f.input.Password)) {
		t.Fatal("ciphertext invalid", err)
	}
	in := f.input
	in.Password = ""
	dto, err := f.m.SaveSMTPSettings(ctx, in)
	if err != nil || !dto.PasswordSet || !dto.Configured {
		t.Fatal(dto, err)
	}
	data, _ := json.Marshal(dto)
	if bytes.Contains(data, []byte(f.input.Password)) {
		t.Fatal("password disclosed")
	}
	_, ct2, nonce2, _, _ := f.st.LoadSMTPSettings(ctx)
	s, _, err := f.m.resolve(ctx)
	if err != nil || !bytes.Equal(ct, ct2) || !bytes.Equal(nonce, nonce2) || s.Password != f.input.Password {
		t.Fatal("password not preserved")
	}
	if _, _, err := f.m.SendTestEmail(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if _, retry, err := f.m.SendTestEmail(ctx, "test"); !errors.Is(err, ErrTestRateLimited) || retry == nil || !retry.Equal(f.now.Add(10*time.Second)) {
		t.Fatal(err, retry)
	}
	f.drain("accepted")
	f.now = f.now.Add(time.Minute)
	f.m.allowPrivate = false
	if _, _, err := f.m.SendTestEmail(ctx, "test"); err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	in.ClearPassword = true
	dto, err = f.m.SaveSMTPSettings(ctx, in)
	if err != nil || dto.PasswordSet {
		t.Fatal(dto, err)
	}
}

func TestSettingsValidationAndOverrides(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 250)
	for _, mutate := range []func(*SaveSMTPInput){func(s *SaveSMTPInput) { s.Host = "https://x.test" }, func(s *SaveSMTPInput) { s.Port = 65536 }, func(s *SaveSMTPInput) { s.TLSMode = "plaintext" }, func(s *SaveSMTPInput) { s.From = "alice" }, func(s *SaveSMTPInput) { s.To = "a@x,b@x,c@x,d@x" }} {
		in := f.input
		mutate(&in)
		if _, err := f.m.SaveSMTPSettings(t.Context(), in); err == nil {
			t.Fatal("invalid settings accepted")
		}
	}
	f.m.cfg.SMTPOverrides = config.SMTPEnvOverrides{UsernameSet: true, Username: "env", PasswordSet: true, Password: "{{PASSWORD_QGcGKcmB}}"}
	dto, err := f.m.GetSMTPSettingsDTO(t.Context())
	if err != nil || !dto.EnvLocked["username"] || !dto.EnvLocked["password"] || dto.Username != "env" || !dto.PasswordSet {
		t.Fatal(dto, err)
	}
	b, _ := json.Marshal(dto)
	if bytes.Contains(b, []byte(f.m.cfg.SMTPOverrides.Password)) {
		t.Fatal("env password leaked")
	}
}

func TestSMTPProxyPolicy(t *testing.T) {
	for _, mode := range []string{model.SMTPTLSImplicit, model.SMTPTLSStartTLS} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t, mode, 250)
			ctx := f.ctx
			var hits atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "CONNECT" || r.Host != f.s.listener.Addr().String() {
					t.Error("unexpected CONNECT")
					w.WriteHeader(400)
					return
				}
				hits.Add(1)
				up, err := net.Dial("tcp", r.Host)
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
			defer proxy.Close()
			l := syslog.New(f.st)
			p := proxypool.New(f.st, f.m.ciph, config.Config{}, proxypool.WithLogger(l))
			WithProxyPool(p)(f.m)
			WithLogger(l)(f.m)
			addr := proxy.Listener.Addr().(*net.TCPAddr)
			if _, err := p.Create(ctx, proxypool.Input{Scheme: "http", Host: addr.IP.String(), Port: addr.Port, Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.m.SendTestEmail(ctx, "test"); err != nil || hits.Load() != 0 {
				t.Fatal("direct", err, hits.Load())
			}
			if err := p.SavePolicy(ctx, model.ProxyPolicy{SMTPUseProxy: true}); err != nil {
				t.Fatal(err)
			}
			f.now = f.now.Add(time.Minute)
			f.m.allowPrivate = false
			if _, _, err := f.m.SendTestEmail(ctx, "test"); err != nil || hits.Load() != 1 {
				t.Fatal("tunnel", err, hits.Load())
			}
			f.m.tlsConfig.RootCAs = x509.NewCertPool()
			f.now = f.now.Add(time.Minute)
			if _, _, err := f.m.SendTestEmail(ctx, "test"); err == nil || hits.Load() != 2 {
				t.Fatal("untrusted certificate accepted", err)
			}
			logs, _, err := f.st.ListSystemLogs(ctx, store.SystemLogFilter{Module: "notify"})
			if err != nil || len(logs) != 6 {
				t.Fatal(err, len(logs))
			}
			for _, r := range logs {
				if strings.Contains(r.DetailJSON+r.Message, f.input.Password) {
					t.Fatal("SMTP password leak")
				}
			}
		})
	}
}

func TestSMTPDiagnosticEvidence(t *testing.T) {
	for _, tc := range []struct {
		code        int
		event, hint string
	}{{535, "failed", "QQ / 163"}, {0, "uncertain", "重复送达"}, {451, "retry", "重试"}, {250, "accepted", ""}} {
		f := setup(t, model.SMTPTLSImplicit, tc.code)
		WithLogger(syslog.New(f.st))(f.m)
		f.queue()
		if err := f.m.drain(t.Context()); err != nil {
			t.Fatal(err)
		}
		logs, _, err := f.st.ListSystemLogs(t.Context(), store.SystemLogFilter{Module: "notify", Query: "notify." + tc.event})
		if err != nil || len(logs) != 1 {
			t.Errorf("%d: %v, %v", tc.code, err, logs)
			continue
		}
		raw := logs[0].DetailJSON
		for _, field := range []string{tc.hint, `"notification_id":`, `"attempts":1`, `"route":"direct"`, `"category":`} {
			if !strings.Contains(raw, field) {
				t.Errorf("missing %s in %s", field, raw)
			}
		}
		if strings.Contains(raw, "@") || strings.Contains(raw, f.input.Password) {
			t.Error("unsafe SMTP details")
		}
	}
}
