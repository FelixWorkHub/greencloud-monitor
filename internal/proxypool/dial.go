package proxypool

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/syslog"
)

var errTunnel = errors.New("proxy connection or handshake failed")

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.reader.Read(b) }

// DialThroughProxy opens a tunnel only. The caller still authenticates the
// destination with TLS. Never return arbitrary proxy status lines or headers.
func DialThroughProxy(ctx context.Context, p ResolvedProxy, targetAddr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(targetAddr)
	n, portErr := strconv.Atoi(port)
	if err != nil || !validHost(host) || portErr != nil || n < 1 || n > 65535 {
		return nil, Diagnostic("tunnel_handshake_failed")
	}
	start := time.Now()
	ctx, cancel := context.WithDeadline(ctx, start.Add(8*time.Second))
	defer cancel()
	deadline, _ := ctx.Deadline()
	budget := max(0, deadline.Sub(start))
	addr := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	var d net.Dialer
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, proxyFailure(err, "proxy_dial", budget)
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	ok := false
	defer func() {
		if !ok {
			stop()
			raw.Close()
		}
	}()

	if err = raw.SetDeadline(deadline); err != nil {
		return nil, proxyFailure(err, "proxy_dial", budget)
	}
	conn := raw
	if p.Scheme == model.ProxySchemeHTTPS {
		tc := &tls.Config{}
		if p.tlsConfig != nil {
			tc = p.tlsConfig.Clone()
		}
		tc.ServerName = p.Host
		tc.MinVersion = max(tc.MinVersion, tls.VersionTLS12)
		tc.NextProtos = []string{"http/1.1"}
		secure := tls.Client(raw, tc)
		if err = secure.HandshakeContext(ctx); err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			return nil, proxyFailure(err, "proxy_tls", budget)
		}
		conn = secure
	}
	switch p.Scheme {
	case model.ProxySchemeHTTP, model.ProxySchemeHTTPS:
		conn, err = connect(conn, p, targetAddr)
	case model.ProxySchemeSOCKS5, model.ProxySchemeSOCKS5H:
		err = socksConnect(conn, p, host, uint16(n))
	default:
		return nil, Diagnostic("config_error")
	}
	if !stop() || ctx.Err() != nil {
		return nil, proxyFailure(ctx.Err(), "proxy_tunnel", budget)
	}
	if err != nil {
		return nil, proxyFailure(err, "proxy_tunnel", budget)
	}
	if err = raw.SetDeadline(time.Time{}); err != nil {
		return nil, proxyFailure(err, "proxy_tunnel", budget)
	}
	ok = true
	return conn, nil
}

func connect(conn net.Conn, p ResolvedProxy, target string) (net.Conn, error) {
	auth := ""
	if p.Username != "" || p.password != "" {
		auth = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(p.Username+":"+p.password)) + "\r\n"
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", target, target, auth); err != nil {
		return nil, err
	}
	limited := &io.LimitedReader{R: conn, N: 64 << 10}
	br := bufio.NewReader(limited)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 407 {
		return nil, Diagnostic("proxy_auth_failed")
	}
	if resp.StatusCode/100 != 2 {
		return nil, errTunnel
	}
	// The header read can include the start of an SMTP greeting. Release the
	// header limit but keep reading through the same buffer for the tunnel.
	limited.N = 1<<63 - 1
	return &bufferedConn{conn, br}, nil
}

// RFC 1928 method selection and CONNECT, with RFC 1929 authentication.
// All frames have byte-sized lengths and share the connection deadline.
func socksConnect(c net.Conn, p ResolvedProxy, host string, port uint16) error {
	if len(p.Username) > 255 || len(p.password) > 255 || len(host) > 255 {
		return Diagnostic("config_error")
	}
	methods := []byte{5, 1, 0}
	auth := p.Username != "" || p.password != ""
	if auth {
		methods = []byte{5, 2, 0, 2}
	}
	exchange := func(frame, reply []byte) error {
		if n, err := c.Write(frame); err != nil {
			return err
		} else if n != len(frame) {
			return io.ErrShortWrite
		}
		_, err := io.ReadFull(c, reply)
		return err
	}
	var resp [4]byte
	if err := exchange(methods, resp[:2]); err != nil {
		return err
	}
	if resp[0] != 5 {
		return errTunnel
	}
	switch resp[1] {
	case 0:
	case 2:
		if !auth {
			return Diagnostic("proxy_auth_failed")
		}
		frame := append([]byte{1, byte(len(p.Username))}, p.Username...)
		frame = append(frame, byte(len(p.password)))
		frame = append(frame, p.password...)
		if err := exchange(frame, resp[:2]); err != nil {
			return err
		}
		if resp[0] != 1 {
			return errTunnel
		}
		if resp[1] != 0 {
			return Diagnostic("proxy_auth_failed")
		}
	case 255:
		return Diagnostic("proxy_auth_failed")
	default:
		return errTunnel
	}
	frame := []byte{5, 1, 0}
	ip := net.ParseIP(host)
	switch {
	case ip == nil:
		frame = append(frame, 3, byte(len(host)))
		frame = append(frame, host...)
	case ip.To4() != nil:
		frame = append(frame, 1)
		frame = append(frame, ip.To4()...)
	default:
		frame = append(frame, 4)
		frame = append(frame, ip...)
	}
	if err := exchange(binary.BigEndian.AppendUint16(frame, port), resp[:]); err != nil {
		return err
	}
	if resp[0] != 5 || resp[1] != 0 || resp[2] != 0 {
		return errTunnel
	}
	var n int
	switch resp[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		if _, err := io.ReadFull(c, resp[:1]); err != nil {
			return err
		}
		n = int(resp[0])
		if n == 0 {
			return errTunnel
		}
	default:
		return errTunnel
	}
	_, err := io.ReadFull(c, make([]byte, n+2))
	return err
}

func (p *Pool) DialSMTP(ctx context.Context, targetAddr string, allowPrivateDirect bool) (net.Conn, string, error) {
	policy, err := p.Policy(ctx)
	if err != nil {
		return nil, "", err
	}
	var order []ResolvedProxy
	if policy.SMTPUseProxy {
		order, err = p.SelectOrder(ctx)
		if err != nil {
			return nil, "", err
		}
	}
	if len(order) == 0 {
		conn, err := netguard.Dial(ctx, "tcp", targetAddr, allowPrivateDirect)
		return conn, "", err
	}
	var last *DiagnosticError
	for i, v := range order {
		start := time.Now()
		conn, err := DialThroughProxy(ctx, v, targetAddr)
		fields := map[string]any{"proxy": v.DisplayAddr(), "route": "proxy", "proxy_id": v.ID, "attempt": i + 1, "dial_ms": time.Since(start).Milliseconds()}
		if err == nil {
			p.log.Info(ctx, model.LogModProxy, "已建立发信代理隧道", syslog.BuildDetailV1("proxy.smtp_connected", "complete", "", "", "", fields))
			return conn, v.DisplayAddr(), nil
		}
		last = proxyFailure(err, "proxy_tunnel", 8*time.Second)
		if ctx.Err() != nil {
			return nil, v.DisplayAddr(), last
		}
		level := model.LogLevelWarn
		if i == len(order)-1 {
			level = model.LogLevelError
			fields["attempts"] = len(order)
		}
		p.log.Log(ctx, level, model.LogModProxy, "发信代理连接失败："+last.Cause, syslog.BuildDetailV1("proxy.smtp_failed", last.Stage, last.ErrorCode, last.Cause, last.Hint, fields))
	}
	return nil, order[len(order)-1].DisplayAddr(), last
}
