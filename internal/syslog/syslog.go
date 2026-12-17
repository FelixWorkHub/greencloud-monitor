// Package syslog records diagnostic events in SQLite and the process log.
package syslog

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"unicode"

	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
)

type Logger struct{ st *store.Store }

func New(st *store.Store) *Logger { return &Logger{st: st} }

var (
	userinfo   = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s?#]*@`)
	sensitive  = regexp.MustCompile(`(?i)pass|secret|token|auth|cookie|credential|key`)
	unsafeText = regexp.MustCompile(`(?i)<[!/?a-z]|\b(?:basic|bearer)\s+\S+|(?:pass(?:word)?|secret|token|authorization|cookie|credential|api[_-]?key)\s*["']?\s*[:=]`)
)

func clean(s string) string {
	s = userinfo.ReplaceAllString(s, "${1}***@")
	if unsafeText.MatchString(s) {
		return "[redacted]"
	}
	if utf8.RuneCountInString(s) > 512 {
		s = string([]rune(s)[:512])
	}
	return s
}

// Only pass simple data to either encoder. Unsupported objects (errors,
// []byte, custom marshalers) could contain raw response data or secrets.
func sanitize(v reflect.Value, depth int) any {
	if depth > 12 {
		return "[redacted]"
	}
	if !v.IsValid() {
		return nil
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		return sanitize(v.Elem(), depth+1)
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return "[redacted]"
		}
		out := map[string]any{}
		it := v.MapRange()
		for it.Next() {
			k := it.Key().String()
			switch strings.ToLower(k) {
			case "location_key", "parser_key", "dedupe_key":
			default:
				if sensitive.MatchString(k) {
					continue
				}
			}
			out[clean(k)] = sanitize(it.Value(), depth+1)
		}
		return out
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return "[redacted]"
		}
		out := make([]any, v.Len())
		for i := range out {
			out[i] = sanitize(v.Index(i), depth+1)
		}
		return out
	case reflect.String:
		return clean(v.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint()
	case reflect.Float32, reflect.Float64:
		return v.Float()
	case reflect.Bool:
		return v.Bool()
	}
	return "[redacted]"
}

func (l *Logger) Log(ctx context.Context, level, module, message string, detail map[string]any) {
	l.LogBounded(context.WithoutCancel(ctx), level, module, message, detail)
}

// LogBounded honors a caller-owned cleanup deadline for time-sensitive requests.
func (l *Logger) LogBounded(ctx context.Context, level, module, message string, detail map[string]any) {
	if l == nil {
		return
	}
	priority := slog.LevelInfo
	switch level {
	case model.LogLevelError:
		priority = slog.LevelError
	case model.LogLevelWarn:
		priority = slog.LevelWarn
	default:
		level = model.LogLevelInfo
	}
	switch module {
	case model.LogModSystem, model.LogModCollector, model.LogModProxy, model.LogModWatch, model.LogModNotify, model.LogModAuth:
	default:
		module = model.LogModSystem
	}
	msg := clean(message)
	raw, err := json.Marshal(sanitize(reflect.ValueOf(detail), 0))
	if _, versioned := detail["v"]; versioned && err == nil {
		raw, err = json.Marshal(NormalizeDetailForAPI(string(raw)))
	}
	if err != nil || len(raw) > maxDetail {
		raw = []byte("{}")
	}
	entry := model.SystemLog{CreatedAt: time.Now().UnixMilli(), Level: level, Module: module, Message: msg, DetailJSON: string(raw)}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	slog.Log(ctx, priority, msg, "module", module, "detail", json.RawMessage(raw))
	if l.st != nil && l.st.InsertSystemLog(ctx, entry) != nil {
		slog.Error("cannot persist system log", "module", module)
	}
}

func (l *Logger) Info(ctx context.Context, module, message string, detail map[string]any) {
	l.Log(ctx, model.LogLevelInfo, module, message, detail)
}

func (l *Logger) Warn(ctx context.Context, module, message string, detail map[string]any) {
	l.Log(ctx, model.LogLevelWarn, module, message, detail)
}

func (l *Logger) Error(ctx context.Context, module, message string, detail map[string]any) {
	l.Log(ctx, model.LogLevelError, module, message, detail)
}

const maxDetail = 16 << 10

// BuildDetailV1 accepts only local event and diagnostic templates. The logger
// applies the same field projection to new records and historical API reads.
func BuildDetailV1(event, stage, code, cause, hint string, fields map[string]any) map[string]any {
	d := map[string]any{"v": 1, "event": event, "stage": stage, "context": fields}
	if code != "" {
		d["error_code"] = code
	}
	if cause != "" {
		d["cause"] = cause
	}
	if hint != "" {
		d["hint"] = hint
	}
	return d
}

var (
	safeID      = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	safeVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,127}$`)
	safeEvent   = regexp.MustCompile(`^(collector|watch|notify|proxy|auth|system)\.[a-z_]{1,48}$`)
	safeAddr    = regexp.MustCompile(`^(http|https|socks5|socks5h)://([a-zA-Z0-9.-]+|\[[a-fA-F0-9:]+\]):[0-9]{1,5}$`)
	credential  = regexp.MustCompile(`(?i)\b(?:basic|bearer|password|username|token|secret|cookie|authorization|credential|api[_-]?key)\b`)
	contextKeys = strings.Fields(`run_id batch_id source_id trigger attempt attempts concurrency route proxy_id proxy exit_ip exit_location geo_status geo_elapsed_ms remote_ip dial_ms elapsed_ms http_status parsed_count in_stock_count out_of_stock_count unmetered_count unknown_count next_due_at not_before next_retry_at reason product_id external_id product_name location price_raw price_minor currency cycle event_id revision prev_state curr_state prev_qty curr_qty qty stock_state rule_id matched_count triggered_count enqueued_count mode total_count updated_count enqueued_immediate_count notification_id status version enabled interval_s min_qty cooldown_s smtp_use_proxy notify_current notify_sold_out notify_increase notify_unmetered total ok_count fail_count incomplete_count unsaved_count geo_ok_count geo_unavailable_count category save_status`)
	stages      = strings.Fields(`proxy_dns proxy_dial proxy_auth proxy_tunnel proxy_tls target_tls target_http target_body config target_dns target_dial parse commit batch complete schedule geo watch notify auth settings system`)
	codes       = strings.Fields(`dns_error dial_timeout connection_refused proxy_auth_failed tunnel_handshake_failed proxy_tls_error tls_error target_timeout target_http_error tunnel_timeout proxy_unreachable config_error target_dns_error target_connection_refused transport_error target_body_error target_blocked challenge_detected stale_cache invalid_structure shrink_pending commit_failed batch_timeout canceled pool_exhausted`)
)

func trimText(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// SafeText is for business labels only, never a way to log a transport error.
func SafeText(s string) string {
	if unsafeText.MatchString(s) || credential.MatchString(s) || strings.ContainsAny(s, "@<>") || strings.Contains(s, "://") || s == "[redacted]" {
		return "已隐藏"
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s)
	return trimText(strings.TrimSpace(s), 512)
}

func proxyAddress(s string) bool {
	if !safeAddr.MatchString(s) {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(u.Port())
	return err == nil && n > 0 && n <= 65535
}

func scalar(k string, v any) (any, bool) {
	s, _ := v.(string)
	if v == nil {
		switch k {
		case "version", "mode", "total_count", "updated_count", "enqueued_immediate_count":
			return nil, false
		}
		return nil, true
	}
	switch k {
	case "next_due_at", "not_before", "next_retry_at":
		t, err := time.Parse(time.RFC3339Nano, s)
		if n, ok := v.(json.Number); ok {
			ms, e := n.Int64()
			err = e
			t = time.UnixMilli(ms)
		}
		if err == nil && t.Year() >= 0 && t.Year() < 10000 {
			return t.UTC().Format(time.RFC3339Nano), true
		}
		return nil, false
	case "enabled", "smtp_use_proxy", "notify_current", "notify_sold_out", "notify_increase", "notify_unmetered", "ok":
		_, ok := v.(bool)
		return v, ok
	case "exit_ip", "remote_ip":
		ip, err := netip.ParseAddr(s)
		return ip.String(), err == nil && ip.Zone() == ""
	case "proxy":
		return s, proxyAddress(s)
	case "mode":
		return s, s == "toggle" || s == "overwrite"
	case "route":
		return s, s == "proxy" || s == "direct"
	case "version":
		return s, safeVersion.MatchString(s) && !credential.MatchString(s)
	case "run_id", "batch_id", "external_id":
		return s, safeID.MatchString(s) && !credential.MatchString(s)
	case "product_name", "location", "price_raw", "name", "exit_location":
		if _, ok := v.(string); !ok {
			return "已隐藏", true
		}
		return SafeText(s), true
	case "stage":
		return s, slices.Contains(stages, s)
	case "error_code":
		return s, s == "" || slices.Contains(codes, s)
	case "trigger":
		return s, slices.Contains([]string{"single", "preview", "scheduled", "manual", "batch"}, s)
	case "geo_status":
		return s, s == "ok" || s == "unavailable" || s == "skipped"
	case "category":
		return s, slices.Contains([]string{"stock", "alert", "test", "recovery"}, s)
	case "curr_state", "prev_state", "stock_state":
		return s, slices.Contains([]string{"unknown", "unmetered", "in_stock", "out_of_stock"}, s)
	case "kind":
		return s, s == "direct" || s == "filter"
	case "trigger_type":
		return s, slices.Contains([]string{"current_in_stock", "restocked", "sold_out", "qty_increased", "became_unmetered"}, s)
	case "status":
		return s, slices.Contains([]string{"ok", "error", "pending", "sending", "accepted", "retry", "failed", "delivery_uncertain", "canceled", "superseded"}, s)
	case "save_status":
		return s, slices.Contains([]string{"saved", "preview", "changed", "deleted", "skipped", "write_failed"}, s)
	case "reason":
		return s, slices.Contains(codes, s) || slices.Contains([]string{"http_401", "http_403", "http_429", "rate_limited_3x", "cloudflare_challenge", "fetch_error"}, s)
	case "currency", "cycle":
		return s, safeID.MatchString(s) && !credential.MatchString(s) && len(s) <= 20
	default:
		n, ok := v.(json.Number)
		if !ok {
			return nil, false
		}
		i, err := n.Int64()
		return i, err == nil && i >= 0
	}
}

func projectContext(dst, src map[string]any) {
	for _, k := range contextKeys {
		v, ok := src[k]
		if !ok {
			continue
		}
		if _, exists := dst[k]; !exists && len(dst) >= 48 {
			continue
		}
		if k == "route" {
			if addr, ok := v.(string); ok && proxyAddress(addr) {
				dst["route"] = "proxy"
				dst["proxy"] = addr
				continue
			}
		}
		if value, ok := scalar(k, v); ok {
			dst[k] = value
		}
	}
}

var arrays = map[string][]string{
	"chain":           strings.Fields("attempt proxy_id proxy stage ok error_code elapsed_ms"),
	"triggered_rules": strings.Fields("rule_id name kind min_qty trigger_type"),
	"failures":        strings.Fields("proxy_id stage error_code http_status elapsed_ms save_status"),
	"changes":         strings.Fields("field before after"),
}

func projectRow(key string, row map[string]any) map[string]any {
	out := map[string]any{}
	if key == "changes" {
		field, _ := row["field"].(string)
		if !slices.Contains(contextKeys, field) {
			return nil
		}
		out["field"] = field
		for _, k := range []string{"before", "after"} {
			v, ok := row[k]
			x, valid := scalar(field, v)
			if !ok || !valid {
				return nil
			}
			out[k] = x
		}
		if out["before"] == out["after"] {
			return nil
		}
		return out
	}
	for _, k := range arrays[key] {
		if v, ok := row[k]; ok {
			if x, valid := scalar(k, v); valid {
				out[k] = x
			}
		}
	}
	return out
}

// NormalizeDetailForAPI treats stored JSON as untrusted, including legacy rows.
func NormalizeDetailForAPI(raw string) map[string]any {
	out := map[string]any{}
	var m map[string]any
	if len(raw) > 2<<20 || !json.Valid([]byte(raw)) {
		return out
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if d.Decode(&m) != nil || m == nil {
		return out
	}
	fields := map[string]any{}
	projectContext(fields, m)
	nested, _ := m["context"].(map[string]any)
	projectContext(fields, nested)
	if fields["route"] == "direct" {
		delete(fields, "proxy")
		delete(fields, "proxy_id")
	}
	if len(fields) > 0 {
		out["context"] = fields
	}
	if m["v"] != json.Number("1") {
		switch m["error"] {
		case "Proxy connection or TLS error", "HTTP connection or TLS error":
			out["cause"] = "网络连接或 TLS 握手失败"
		case "Response read failed":
			out["cause"] = "响应读取失败"
		}
		return fitDetail(out)
	}
	event, _ := m["event"].(string)
	if !safeEvent.MatchString(event) {
		return fitDetail(out)
	}
	out["v"] = 1
	out["event"] = event
	for _, key := range []string{"stage", "error_code"} {
		if s, ok := m[key].(string); ok && s != "" {
			if x, ok := scalar(key, s); ok {
				out[key] = x
			}
		}
	}
	for k, n := range map[string]int{"cause": 120, "hint": 240} {
		if s, ok := m[k].(string); ok && s != "" {
			out[k] = trimText(SafeText(s), n)
		}
	}
	tags := []string{}
	rawTags, _ := m["summary_tags"].([]any)
	for _, v := range rawTags {
		if s, ok := v.(string); ok {
			tag := trimText(SafeText(s), 24)
			if tag != "" && !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
			if len(tags) == 4 {
				break
			}
		}
	}
	if len(tags) > 0 {
		out["summary_tags"] = tags
	}
	omitted := int64(0)
	if n, ok := m["omitted_count"].(json.Number); ok {
		if x, err := n.Int64(); err == nil && x >= 0 && x < 1<<50 {
			omitted = x
		}
	}
	for key := range arrays {
		values, ok := m[key].([]any)
		if !ok {
			continue
		}
		rows := []map[string]any{}
		seen := map[int64]bool{}
		limit := 20
		if key == "changes" {
			limit = 12
		}
		for _, item := range values {
			v, _ := item.(map[string]any)
			r := projectRow(key, v)
			if len(r) == 0 {
				continue
			}
			if key == "triggered_rules" {
				id, _ := r["rule_id"].(int64)
				if id <= 0 || seen[id] {
					continue
				}
				seen[id] = true
			}
			if len(rows) < limit {
				rows = append(rows, r)
			} else {
				omitted++
				if key != "failures" {
					rows[limit-1] = r
				}
			}
		}
		out[key] = rows
	}
	if omitted != 0 || m["omitted_count"] != nil {
		out["omitted_count"] = omitted
	}
	return fitDetail(out)
}

func fitDetail(out map[string]any) map[string]any {
	for {
		b, err := json.Marshal(out)
		if err == nil && len(b) <= maxDetail {
			return out
		}
		largest := ""
		var rows []map[string]any
		for _, k := range []string{"triggered_rules", "chain", "changes", "failures"} {
			if r, ok := out[k].([]map[string]any); ok && len(r) > len(rows) {
				largest = k
				rows = r
			}
		}
		if len(rows) > 0 {
			n, _ := out["omitted_count"].(int64)
			out["omitted_count"] = n + 1
			idx := max(0, len(rows)-2)
			out[largest] = slices.Delete(rows, idx, idx+1)
			continue
		}
		if _, ok := out["summary_tags"]; ok {
			delete(out, "summary_tags")
			continue
		}
		fields, _ := out["context"].(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(fields)) {
			if k != "run_id" && k != "batch_id" {
				delete(fields, k)
				break
			}
		}
	}
}
