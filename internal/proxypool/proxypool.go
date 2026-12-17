// Package proxypool manages administrator-configured outbound tunnels.
package proxypool

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/crypto"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
)

type Pool struct {
	st           *store.Store
	ciph         *crypto.Cipher
	log          *syslog.Logger
	now          func() time.Time
	cursor       atomic.Uint64
	editMu       sync.Mutex
	tests        *testGate
	target, ua   string
	allowPrivate bool
	testTLS      *tls.Config
	geoFixtures  []string
}

type Option func(*Pool)

func WithLogger(l *syslog.Logger) Option { return func(p *Pool) { p.log = l } }

// A synthetic test clock has its own time domain, independent of wall time.
func WithClock(f func() time.Time) Option { return func(p *Pool) { p.now = f; p.tests = &testGate{} } }

// WithAllowPrivateTarget permits a local connectivity endpoint in tests.
func WithAllowPrivateTarget(v bool) Option       { return func(p *Pool) { p.allowPrivate = v } }
func WithTestTargetURL(v string) Option          { return func(p *Pool) { p.target = v } }
func WithTestTransportTLS(tc *tls.Config) Option { return func(p *Pool) { p.testTLS = tc.Clone() } }

func New(st *store.Store, ciph *crypto.Cipher, cfg config.Config, opts ...Option) *Pool {
	p := &Pool{st: st, ciph: ciph, now: time.Now, tests: &processTests, log: syslog.New(st), target: model.DefaultSourceURL, ua: cfg.HTTPUserAgent, testTLS: &tls.Config{}}
	if p.ua == "" {
		p.ua = config.DefaultUserAgent
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

type Input struct {
	Name          string `json:"name"`
	Scheme        string `json:"scheme"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password"`
	Enabled       bool   `json:"enabled"`
}

// Input accepts a password from the form, but must never serialize it.
func (in Input) MarshalJSON() ([]byte, error) {
	type fields Input
	return json.Marshal(struct {
		fields
		Password string `json:"password,omitempty"`
	}{fields: fields(in)})
}

var (
	hostLabel       = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	ErrInvalidInput = errors.New("invalid proxy configuration")
	errCipher       = errors.New("proxy credential encryption or decryption failed")
)

func validHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (p *Pool) prepare(in Input, v model.Proxy) (model.Proxy, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	switch in.Scheme {
	case model.ProxySchemeHTTP, model.ProxySchemeHTTPS, model.ProxySchemeSOCKS5, model.ProxySchemeSOCKS5H:
	default:
		return model.Proxy{}, fmt.Errorf("%w: scheme", ErrInvalidInput)
	}
	if !validHost(in.Host) {
		return model.Proxy{}, fmt.Errorf("%w: host", ErrInvalidInput)
	}
	if in.Port < 1 || in.Port > 65535 {
		return model.Proxy{}, fmt.Errorf("%w: port", ErrInvalidInput)
	}
	if utf8.RuneCountInString(in.Name) > 64 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 {
		return model.Proxy{}, fmt.Errorf("%w: name", ErrInvalidInput)
	}
	if v.PasswordEnc != "" && !in.ClearPassword && in.Password == "" && (in.Scheme != v.Scheme || in.Host != v.Host || in.Port != v.Port || in.Username != v.Username) {
		return model.Proxy{}, ErrInvalidInput
	}
	if (in.Scheme == "socks5" || in.Scheme == "socks5h") && (len(in.Username) > 255 || len(in.Password) > 255) {
		return model.Proxy{}, ErrInvalidInput
	}
	v.Name, v.Host, v.Port, v.Scheme, v.Username, v.Enabled = in.Name, in.Host, in.Port, in.Scheme, in.Username, in.Enabled
	switch {
	case in.ClearPassword:
		v.PasswordEnc = ""
	case in.Password != "":
		if p.ciph == nil {
			return model.Proxy{}, errCipher
		}
		// The shared AES-GCM cipher provides a 96-bit nonce separately. Store
		// base64(nonce || ciphertext) in the single password_enc column.
		ct, nonce, err := p.ciph.Encrypt([]byte(in.Password))
		if err != nil {
			return model.Proxy{}, errCipher
		}
		v.PasswordEnc = base64.StdEncoding.EncodeToString(append(nonce, ct...))
	}
	v.UpdatedAt = p.now().UnixMilli()
	return v, nil
}

func (p *Pool) List(ctx context.Context) ([]model.Proxy, error) { return p.st.ListProxies(ctx) }
func (p *Pool) ActiveCount(ctx context.Context) (int, error) {
	enabled, err := p.st.ListEnabledProxies(ctx)
	return len(enabled), err
}

func (p *Pool) record(ctx context.Context, event, msg string, v model.Proxy) {
	p.log.Info(ctx, model.LogModProxy, msg, syslog.BuildDetailV1("proxy."+event, "settings", "", "", "", map[string]any{"proxy_id": v.ID, "proxy": display(v), "enabled": v.Enabled}))
}

func (p *Pool) Create(ctx context.Context, in Input) (model.Proxy, error) {
	v, err := p.prepare(in, model.Proxy{})
	if err != nil {
		return model.Proxy{}, err
	}
	v.CreatedAt = v.UpdatedAt
	v.ID, err = p.st.CreateProxy(ctx, v)
	if err != nil {
		return model.Proxy{}, err
	}
	p.record(ctx, "created", "已添加代理", v)
	return v, nil
}

func (p *Pool) Update(ctx context.Context, id int64, in Input) (model.Proxy, error) {
	p.editMu.Lock()
	defer p.editMu.Unlock()
	v, err := p.st.GetProxy(ctx, id)
	if err != nil {
		return model.Proxy{}, err
	}
	v, err = p.prepare(in, v)
	if err != nil {
		return model.Proxy{}, err
	}
	if err = p.st.UpdateProxy(ctx, v); err != nil {
		return model.Proxy{}, err
	}
	v, err = p.st.GetProxy(ctx, id)
	if err != nil {
		return model.Proxy{}, err
	}
	p.record(ctx, "updated", "已更新代理配置", v)
	return v, nil
}

func (p *Pool) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	p.editMu.Lock()
	defer p.editMu.Unlock()
	v, err := p.st.GetProxy(ctx, id)
	if err != nil {
		return err
	}
	if err = p.st.SetProxyEnabled(ctx, id, enabled, p.now().UnixMilli()); err != nil {
		return err
	}
	v.Enabled = enabled
	p.record(ctx, "enabled_changed", "已更新代理启停状态", v)
	return nil
}

func (p *Pool) Delete(ctx context.Context, id int64) error {
	p.editMu.Lock()
	defer p.editMu.Unlock()
	v, err := p.st.GetProxy(ctx, id)
	if err != nil {
		return err
	}
	if err = p.st.DeleteProxy(ctx, id); err != nil {
		return err
	}
	p.record(ctx, "deleted", "已删除代理", v)
	return nil
}

func (p *Pool) Policy(ctx context.Context) (model.ProxyPolicy, error) {
	return p.st.GetProxyPolicy(ctx)
}

func (p *Pool) SavePolicy(ctx context.Context, v model.ProxyPolicy) error {
	if err := p.st.SaveProxyPolicy(ctx, v, p.now().UnixMilli()); err != nil {
		return err
	}
	p.log.Info(ctx, model.LogModProxy, "已更新发信代理策略", syslog.BuildDetailV1("proxy.policy_changed", "settings", "", "", "", map[string]any{"smtp_use_proxy": v.SMTPUseProxy}))
	return nil
}

type ResolvedProxy struct {
	model.Proxy `json:"-"`
	password    string
	tlsConfig   *tls.Config
}

func display(v model.Proxy) string {
	return v.Scheme + "://" + net.JoinHostPort(v.Host, strconv.Itoa(v.Port))
}

func (v ResolvedProxy) DisplayAddr() string { return display(v.Proxy) }
func (v ResolvedProxy) Label() string {
	if v.Name != "" {
		return v.Name + " (" + v.DisplayAddr() + ")"
	}
	return v.DisplayAddr()
}

func (v ResolvedProxy) String() string { return v.DisplayAddr() }
func (p *Pool) resolve(v model.Proxy) (ResolvedProxy, error) {
	r := ResolvedProxy{Proxy: v, tlsConfig: p.testTLS}
	if v.PasswordEnc != "" {
		const nonceSize = 12
		raw, err := base64.StdEncoding.DecodeString(v.PasswordEnc)
		if err != nil || len(raw) <= nonceSize || p.ciph == nil {
			return ResolvedProxy{}, errCipher
		}
		secret, err := p.ciph.Decrypt(raw[nonceSize:], raw[:nonceSize])
		if err != nil {
			return ResolvedProxy{}, errCipher
		}
		r.password = string(secret)
		r.PasswordEnc = ""
	}
	return r, nil
}

func (p *Pool) SelectOrder(ctx context.Context) ([]ResolvedProxy, error) {
	rows, err := p.st.ListEnabledProxies(ctx)
	if err != nil {
		return nil, err
	}
	order := make([]ResolvedProxy, len(rows))
	if len(rows) == 0 {
		return order, nil
	}
	start := int((p.cursor.Add(1) - 1) % uint64(len(rows)))
	for i := range rows {
		order[i], err = p.resolve(rows[(start+i)%len(rows)])
		if err != nil {
			return nil, err
		}
	}
	return order, nil
}
