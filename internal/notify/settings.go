// Package notify resolves encrypted SMTP settings and delivers the durable outbox.
package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/mail"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/crypto"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
)

var (
	ErrSettingsStorage = errors.New("无法读取或保存邮件设置")
	ErrTestRateLimited = errors.New("test email rate limited")
	ErrNotConfigured   = errors.New("SMTP 尚未配置，请检查邮箱设置")
	errKey             = errors.New("无法解密 SMTP 密码，请检查主密钥或重新保存密码")
)

type Mailer struct {
	pool         *proxypool.Pool
	log          *syslog.Logger
	st           *store.Store
	ciph         *crypto.Cipher
	cfg          config.Config
	now          func() time.Time
	tz           *time.Location
	tlsConfig    *tls.Config
	allowPrivate bool
	once         sync.Once
	saveMu       sync.Mutex
	wake         chan struct{}
}

type Option func(*Mailer)

func WithProxyPool(p *proxypool.Pool) Option { return func(m *Mailer) { m.pool = p } }
func WithLogger(l *syslog.Logger) Option     { return func(m *Mailer) { m.log = l } }

func WithClock(f func() time.Time) Option { return func(m *Mailer) { m.now = f } }
func WithTLSConfig(c *tls.Config) Option  { return func(m *Mailer) { m.tlsConfig = c.Clone() } }
func WithAllowPrivateNet(v bool) Option   { return func(m *Mailer) { m.allowPrivate = v } }

func New(st *store.Store, ciph *crypto.Cipher, cfg config.Config, opts ...Option) *Mailer {
	loc, err := time.LoadLocation(cfg.TZ)
	if err != nil {
		loc = time.UTC
	}
	m := &Mailer{st: st, ciph: ciph, cfg: cfg, tz: loc, now: time.Now, tlsConfig: &tls.Config{}, allowPrivate: cfg.SMTPAllowPrivateNet, wake: make(chan struct{}, 1)}
	for _, o := range opts {
		o(m)
	}
	return m
}

type SaveSMTPInput struct {
	TestCooldownS *int   `json:"test_cooldown_seconds"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	TLSMode       string `json:"tls_mode"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password"`
	From          string `json:"from"`
	To            string `json:"to"`
}

func validHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) > 253 {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, ch := range part {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

func validate(s model.SMTPSettings) error {
	if s.TestCooldownS < 0 || s.TestCooldownS > 300 {
		return errors.New("测试冷却时间须为 0–300 秒")
	}
	if !validHost(s.Host) {
		return errors.New("invalid SMTP host")
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("SMTP port must be 1–65535")
	}
	if s.TLSMode != model.SMTPTLSImplicit && s.TLSMode != model.SMTPTLSStartTLS {
		return errors.New("invalid SMTP TLS mode")
	}
	if len(s.To) < 1 || len(s.To) > 3 {
		return errors.New("expected 1–3 recipients")
	}
	for _, address := range append([]string{s.From}, s.To...) {
		if _, err := mail.ParseAddress(address); err != nil || strings.ContainsAny(address, "\r\n") {
			return errors.New("invalid SMTP address")
		}
	}
	return nil
}

func (m *Mailer) resolve(ctx context.Context) (model.SMTPSettings, map[string]bool, error) {
	base, ciphertext, nonce, _, err := m.st.LoadSMTPSettings(ctx)
	if err != nil {
		return base, nil, err
	}
	if len(ciphertext) != 0 && !m.cfg.SMTPOverrides.PasswordSet {
		if m.ciph == nil {
			return base, nil, errKey
		}
		secret, err := m.ciph.Decrypt(ciphertext, nonce)
		if err != nil {
			return base, nil, errKey
		}
		base.Password = string(secret)
		clear(secret)
	}
	s, locked := m.cfg.ApplySMTPOverrides(base)
	return s, locked, nil
}

func (m *Mailer) GetSMTPSettingsDTO(ctx context.Context) (model.SMTPSettingsDTO, error) {
	s, locked, err := m.resolve(ctx)
	if err != nil {
		return model.SMTPSettingsDTO{}, err
	}
	return model.SMTPSettingsDTO{
		Host: s.Host, Port: s.Port, TLSMode: s.TLSMode, Username: s.Username, PasswordSet: s.Password != "",
		From: s.From, To: strings.Join(s.To, ","), Configured: validate(s) == nil, AllowPrivateNet: m.allowPrivate,
		EnvLocked: locked, TestCooldownS: s.TestCooldownS,
	}, nil
}

func (m *Mailer) IsConfigured(ctx context.Context) bool {
	dto, err := m.GetSMTPSettingsDTO(ctx)
	return err == nil && dto.Configured
}

func (m *Mailer) SaveSMTPSettings(ctx context.Context, in SaveSMTPInput) (model.SMTPSettingsDTO, error) {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	var zero model.SMTPSettingsDTO
	s := model.SMTPSettings{
		Host: strings.TrimSpace(in.Host), Port: in.Port, TLSMode: in.TLSMode, Username: strings.TrimSpace(in.Username),
		From: strings.TrimSpace(in.From), To: config.ParseRecipients(in.To),
	}
	previous, ciphertext, nonce, _, err := m.st.LoadSMTPSettings(ctx)
	if err != nil {
		return zero, ErrSettingsStorage
	}
	s.TestCooldownS = previous.TestCooldownS
	if in.TestCooldownS != nil {
		s.TestCooldownS = *in.TestCooldownS
	}
	resolved, _ := m.cfg.ApplySMTPOverrides(s)
	if err := validate(resolved); err != nil {
		return zero, err
	}
	switch {
	case in.Password != "":
		if m.ciph == nil {
			return zero, errKey
		}
		ciphertext, nonce, err = m.ciph.Encrypt([]byte(in.Password))
		if err != nil {
			return zero, err
		}
	case in.ClearPassword:
		ciphertext, nonce = nil, nil
	}
	if err = m.st.SaveSMTPSettings(ctx, s, ciphertext, nonce, m.now().UnixMilli()); err != nil {
		return zero, ErrSettingsStorage
	}
	return m.GetSMTPSettingsDTO(ctx)
}
