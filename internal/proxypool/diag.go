package proxypool

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http/httptrace"
	"sync"
	"syscall"
	"time"
)

// DiagnosticError never formats or retains upstream headers, frames or text.
type DiagnosticError struct {
	Stage      string `json:"stage"`
	ErrorCode  string `json:"error_code"`
	Cause      string `json:"cause"`
	Hint       string `json:"hint"`
	HTTPStatus *int   `json:"http_status"`
	sentinel   error
}

func (d *DiagnosticError) Error() string { return d.Cause }
func (d *DiagnosticError) Unwrap() error { return d.sentinel }
func (d *DiagnosticError) Is(target error) bool {
	return target == errTunnel && (d.Stage == "proxy_dns" || d.Stage == "proxy_dial" || d.Stage == "proxy_auth" || d.Stage == "proxy_tls" || d.Stage == "proxy_tunnel")
}

var diagnostics = map[string]struct{ stage, cause, hint string }{
	"dns_error":                 {"proxy_dns", "代理域名 DNS 解析失败", "核对主机拼写，在监控容器内检查 DNS 与内网域名解析"},
	"dial_timeout":              {"proxy_dial", "代理服务器连接超时", "核对防火墙、NAT 映射和代理端口，确认容器可达代理网段"},
	"connection_refused":        {"proxy_dial", "代理服务器拒绝连接（端口未监听）", "检查服务是否运行、监听地址和宿主机端口映射"},
	"proxy_auth_failed":         {"proxy_auth", "代理认证失败（用户名或密码错误）", "重新填写用户名和密码，核对认证方式、账户权限及出口白名单"},
	"tunnel_handshake_failed":   {"proxy_tunnel", "代理隧道握手失败（协议或端口不匹配）", "确认 HTTP、HTTPS、SOCKS5 协议与端口配对，核查 CONNECT 443 许可"},
	"proxy_tls_error":           {"proxy_tls", "代理服务器 TLS 证书或握手失败", "检查代理证书、主机名和 HTTPS 协议设置"},
	"tunnel_timeout":            {"proxy_tunnel", "代理隧道握手超时", "检查隧道许可和上游延迟"},
	"proxy_unreachable":         {"proxy_dial", "无法连接代理服务器", "检查代理地址、网络路由和防火墙"},
	"pool_exhausted":            {"proxy_dial", "所有可用代理均连接失败", "查看本次尝试链，逐条测试代理"},
	"config_error":              {"config", "代理配置不可用或凭据解密失败", "核对主密钥和代理配置并重新保存"},
	"target_dns_error":          {"target_dns", "目标网站 DNS 解析失败", "检查容器 DNS 和出网策略"},
	"target_connection_refused": {"target_dial", "目标网站拒绝连接", "检查容器出网策略和站点可用性"},
	"tls_error":                 {"target_tls", "目标网站 TLS 证书或握手失败", "检查系统时间、CA 证书链与 TLS 拦截设备，保持证书验证开启"},
	"target_timeout":            {"target_http", "目标网站响应超时", "查看拨号与总耗时，检查线路延迟和站点状态，按退避时间再试"},
	"target_http_error":         {"target_http", "目标网站返回异常状态", "核对站点可用性"},
	"target_body_error":         {"target_body", "目标网站正文读取失败", "检查响应大小、编码和传输完整性"},
	"transport_error":           {"target_http", "暂时无法判断原因，请按运行编号查看日志", "对照本次日志检查网络后重测"},
	"target_blocked":            {"target_dial", "目标地址或跳转路径被拒绝", "复核允许的监控源、路径与公网地址"},
	"challenge_detected":        {"parse", "目标网站要求验证或登录", "请人工核验访问，确认后再恢复采集"},
	"stale_cache":               {"target_http", "目标网站缓存已过期", "等待缓存更新后重试"},
	"invalid_structure":         {"parse", "无法解析目标页面", "检查页面结构和响应类型"},
	"shrink_pending":            {"parse", "机型数量骤减，等待复核", "等待下一次独立采集样本确认"},
	"commit_failed":             {"commit", "采集结果写入失败", "检查磁盘空间和数据库状态"},
	"batch_timeout":             {"batch", "批次超时，未完成测试", "刷新后对未完成的代理逐条测试"},
	"canceled":                  {"batch", "请求已取消", "请刷新确认最新状态"},
}

func Diagnostic(code string) *DiagnosticError {
	v, ok := diagnostics[code]
	if !ok {
		return Diagnostic("transport_error")
	}
	return &DiagnosticError{Stage: v.stage, ErrorCode: code, Cause: v.cause, Hint: v.hint}
}

func HTTPDiagnostic(status int) *DiagnosticError {
	d := Diagnostic("target_http_error")
	d.HTTPStatus = &status
	d.Cause = fmt.Sprintf("目标网站返回 HTTP %d", status)
	switch {
	case status == 403 || status == 401:
		d.Hint = "检查访问限制或 Cloudflare 挑战"
	case status == 429:
		d.Hint = "按限流时间等待，避免重复请求"
	case status/100 == 5:
		d.Hint = "查看源站波动并等待重试"
	case status/100 == 3:
		d.Hint = "核对固定列表地址和跳转配置"
	}
	return d
}

func refused(err error) bool {
	// Windows reports WSAECONNREFUSED (10061) from net.Dialer.
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.Errno(10061))
}

func timeout(err error) bool {
	e, ok := errors.AsType[net.Error](err)
	return errors.Is(err, context.DeadlineExceeded) || ok && e.Timeout()
}

func proxyFailure(err error, stage string, budget time.Duration) *DiagnosticError {
	if errors.Is(err, context.Canceled) {
		d := Diagnostic("canceled")
		d.Stage = stage
		d.sentinel = context.Canceled
		return d
	}
	if d, ok := errors.AsType[*DiagnosticError](err); ok {
		return d
	}
	_, dns := errors.AsType[*net.DNSError](err)
	var d *DiagnosticError
	switch {
	case stage == "proxy_tls":
		d = Diagnostic("proxy_tls_error")
	case stage == "proxy_tunnel":
		d = Diagnostic("tunnel_handshake_failed")
		if timeout(err) {
			d = Diagnostic("tunnel_timeout")
		}
	case dns:
		d = Diagnostic("dns_error")
	case refused(err):
		d = Diagnostic("connection_refused")
		d.sentinel = syscall.ECONNREFUSED
	case timeout(err):
		d = Diagnostic("dial_timeout")
		d.Cause += "（" + budget.Truncate(time.Millisecond).String() + "）"
	default:
		d = Diagnostic("proxy_unreachable")
	}
	if timeout(err) {
		d.sentinel = context.DeadlineExceeded
	}
	return d
}

func TargetDiagnostic(err error, stage string) *DiagnosticError {
	if d, ok := errors.AsType[*DiagnosticError](err); ok {
		return d
	}
	_, dns := errors.AsType[*net.DNSError](err)
	_, cert := errors.AsType[*tls.CertificateVerificationError](err)
	_, record := errors.AsType[tls.RecordHeaderError](err)
	d := Diagnostic("transport_error")
	d.Stage = stage
	switch {
	case errors.Is(err, context.Canceled):
		d = Diagnostic("canceled")
		d.Stage = stage
		d.sentinel = context.Canceled
	case dns:
		d = Diagnostic("target_dns_error")
	case refused(err):
		d = Diagnostic("target_connection_refused")
		d.sentinel = syscall.ECONNREFUSED
	case timeout(err):
		d = Diagnostic("target_timeout")
		d.Stage = stage
		d.sentinel = context.DeadlineExceeded
	case stage == "target_tls" || cert || record:
		d = Diagnostic("tls_error")
	case stage == "target_body":
		d = Diagnostic("target_body_error")
	}
	return d
}

// RequestTrace is per attempt. Transport callbacks can outlive RoundTrip.
type RequestTrace struct {
	mu     sync.Mutex
	stage  string
	start  time.Time
	dialMS *int64
}

func (t *RequestTrace) Context(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn:           func(string) { t.mu.Lock(); defer t.mu.Unlock(); t.stage = "target_dial"; t.start = time.Now() },
		TLSHandshakeStart: func() { t.finishDial("target_tls") },
		GotConn: func(i httptrace.GotConnInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.stage = "target_http"
			if !i.Reused && t.dialMS == nil && !t.start.IsZero() {
				t.dialMS = new(time.Since(t.start).Milliseconds())
			}
		},
	})
}

func (t *RequestTrace) finishDial(stage string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stage = stage
	if !t.start.IsZero() {
		t.dialMS = new(time.Since(t.start).Milliseconds())
	}
}

func (t *RequestTrace) Measurement() (string, *int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stage == "" {
		return "target_http", nil
	}
	if t.dialMS == nil && t.stage == "target_dial" {
		return t.stage, new(time.Since(t.start).Milliseconds())
	}
	return t.stage, t.dialMS
}
