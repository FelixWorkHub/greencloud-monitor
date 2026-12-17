package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strconv"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/proxypool"
)

type DeliveryUncertainError struct{ Err error }

func (e *DeliveryUncertainError) Error() string {
	return "邮件正文已发送，未收到 SMTP 最终回执"
}

func (e *DeliveryUncertainError) Unwrap() error { return e.Err }

var errAuth = errors.New("SMTP 不支持 PLAIN 或 LOGIN 认证")

// Dial directly or through a tunnel, retaining the configured hostname for SNI
// and certificate verification on both implicit TLS and STARTTLS connections.
func (m *Mailer) send(ctx context.Context, s model.SMTPSettings, message []byte, fields map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	target := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	var conn net.Conn
	var err error
	fields["route"] = "direct"
	if m.pool != nil {
		var proxy string
		conn, proxy, err = m.pool.DialSMTP(ctx, target, m.allowPrivate)
		if proxy != "" {
			fields["route"] = "proxy"
			fields["proxy"] = proxy
		}
	} else {
		conn, err = netguard.Dial(ctx, "tcp", target, m.allowPrivate)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	tc := m.tlsConfig.Clone()
	tc.MinVersion = max(tc.MinVersion, tls.VersionTLS12)
	tc.ServerName = s.Host
	var client *smtp.Client
	if s.TLSMode == model.SMTPTLSImplicit {
		secure := tls.Client(conn, tc)
		if err := secure.HandshakeContext(ctx); err != nil {
			return err
		}
		client = smtp.NewClient(secure)
	} else {
		client, err = smtp.NewClientStartTLS(conn, tc)
		if err != nil {
			return err
		}
	}
	defer client.Close()
	client.CommandTimeout = 10 * time.Second
	client.SubmissionTimeout = 15 * time.Second
	if s.Username != "" {
		// Probe EHLO before selecting an auth method, so greeting failures stay retryable.
		if _, ok := client.TLSConnectionState(); !ok {
			return errAuth
		}
		if err := client.Hello("localhost"); err != nil {
			return err
		}
		var auth sasl.Client
		switch {
		case client.SupportsAuth("PLAIN"):
			auth = sasl.NewPlainClient("", s.Username, s.Password)
		case client.SupportsAuth("LOGIN"):
			auth = sasl.NewLoginClient(s.Username, s.Password)
		default:
			return errAuth
		}
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	from, _ := mail.ParseAddress(s.From)
	if err := client.Mail(from.Address, nil); err != nil {
		return err
	}
	for _, to := range s.To {
		a, _ := mail.ParseAddress(to)
		if err := client.Rcpt(a.Address, nil); err != nil {
			return err
		}
	}
	wc, err := client.Data()
	if err != nil {
		return err
	}
	if _, err = wc.Write(message); err != nil {
		return err
	}
	if err = wc.Close(); err != nil {
		var reply *smtp.SMTPError
		if errors.As(err, &reply) {
			return err
		}
		return &DeliveryUncertainError{Err: err}
	}
	// Once DATA received a positive reply, QUIT cannot change the outcome.
	_ = client.Quit()
	return nil
}

// Never relay arbitrary server response text, including reflected credentials.
func failure(err error) (hint string, permanent bool) {
	var reply *smtp.SMTPError
	var diagnostic *proxypool.DiagnosticError
	var tlsErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &reply):
		if reply.Code == 535 {
			return "SMTP 535 认证失败，请检查账号和授权码（QQ / 163 需使用授权码）", true
		}
		if reply.Code >= 500 {
			return fmt.Sprintf("SMTP %d 拒绝投递，请检查认证和收发地址", reply.Code), true
		}
		return fmt.Sprintf("SMTP %d 暂时拒绝投递", reply.Code), false
	case errors.As(err, &diagnostic):
		return diagnostic.Cause, false
	case errors.Is(err, netguard.ErrPrivate):
		return "SMTP 目标为非公网地址（private），已阻止连接", true
	case errors.Is(err, errAuth):
		return errAuth.Error(), true
	case errors.Is(err, errKey):
		return errKey.Error(), true
	case errors.Is(err, ErrNotConfigured):
		return ErrNotConfigured.Error(), true
	case errors.As(err, &tlsErr):
		return "SMTP TLS 证书验证失败，请检查主机名和证书", true
	default:
		return "SMTP 连接失败或超时，请检查网络与 TLS 设置", false
	}
}
