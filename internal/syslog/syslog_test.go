package syslog

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
)

func TestRedaction(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "logs.db"), 60)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var output bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	l := New(st)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	l.Warn(ctx, model.LogModProxy, "proxy http://user:hide_me@server:8000", map[string]any{
		"nested":       []any{map[string]string{"PassWord": "hide_me", "APIKey": "hide_me", "location_key": "safe", "URL": "socks5://user:hide_me@server:5000"}},
		"Access_Token": "hide_me", "html": "<html>hide_me", "text": "Basic hide_me", "long": strings.Repeat("字", 550), "body": []byte("hide_me"),
	})
	rows, more, err := st.ListSystemLogs(t.Context(), store.SystemLogFilter{})
	if err != nil || more || len(rows) != 1 {
		t.Fatal(err, len(rows))
	}
	r := rows[0]
	if r.Level != "WARN" || r.Message != "proxy http://***@server:8000" || !strings.Contains(r.DetailJSON, "safe") || !strings.Contains(r.DetailJSON, "socks5://***@server:5000") || strings.Contains(r.Message+r.DetailJSON+output.String(), "hide_me") {
		t.Fatal("redaction failed")
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(r.DetailJSON), &data); err != nil || utf8.RuneCountInString(data["long"].(string)) != 512 {
		t.Fatal("length")
	}
	(*Logger)(nil).Info(ctx, model.LogModSystem, "noop", nil)
	New(nil).Error(ctx, model.LogModSystem, "no database", nil)
}

func TestDetailProjectionAndBudget(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "detail.db"), 60)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var buf bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	d := BuildDetailV1("watch.restocked", "watch", "", "已确认库存增加", "请核对库存", map[string]any{"run_id": "run_123", "prev_qty": 0, "curr_qty": nil, "product_name": "<b>leak_me</b>", "price_raw": "password=leak_me", "proxy": "http://alice:leak_me@proxy.example:83", "location": "leak_me@example.org", "unknown": "leak_me", "password": "leak_me", "not_before": 1700000000000})
	d["summary_tags"] = []string{"库存", "库存", "有货", "三", "四", "五"}
	d["changes"] = []map[string]any{{"field": "qty", "before": 0, "after": 3}, {"field": "password", "before": "leak_me", "after": nil}}
	rules := []map[string]any{}
	for i := 1; i <= 40; i++ {
		rules = append(rules, map[string]any{"rule_id": i, "name": strings.Repeat("长", 512), "kind": "direct", "min_qty": 1, "trigger_type": "restocked", "secret": "leak_me"})
	}
	d["triggered_rules"] = append(rules, rules[0])
	New(st).Info(t.Context(), model.LogModWatch, "补货", d)
	logs, _, err := st.ListSystemLogs(t.Context(), store.SystemLogFilter{})
	if err != nil || len(logs) != 1 {
		t.Fatal(err, len(logs))
	}
	raw := logs[0].DetailJSON
	if len(raw) > 16<<10 || strings.Contains(raw+buf.String(), "leak_me") || !json.Valid([]byte(raw)) {
		t.Fatal("unsafe projection")
	}
	for _, key := range []string{`"event":"watch.restocked"`, `"prev_qty":0`, `"curr_qty":null`, `"run_id":"run_123"`, `"rule_id":40`, `"omitted_count":`, `"not_before":"2023-11-14T22:13:20Z"`, `"before":0`, `"cause":"已确认库存增加"`} {
		if !strings.Contains(raw, key) {
			t.Error("missing", key)
		}
	}
}
func TestNormalizeLegacyAndUntrusted(t *testing.T) {
	for _, raw := range []string{`[]`, `true`, `null`, `{"a":`, `{} {}`, `{"v":7,"__proto__":"leak_me","error":"leak_me","cause":"leak_me"}`, `{"v":1,"event":"proxy.test_ok","error_code":"leak_me","chain":[{"proxy":"http://x:leak_me@server:23"}],"context":{"constructor":"leak_me","proxy":"http://localhost:22/?t=leak_me"}}`} {
		b, _ := json.Marshal(NormalizeDetailForAPI(raw))
		if strings.Contains(string(b), "leak_me") {
			t.Fatal(string(b))
		}
	}
	projection := NormalizeDetailForAPI(`{"error":"HTTP connection or TLS error","route":"socks5h://proxy.local:443","attempt":1,"context":{"attempt":2}}`)
	c := projection["context"].(map[string]any)
	if c["attempt"] != int64(2) || c["proxy"] != "socks5h://proxy.local:443" || c["route"] != "proxy" || projection["cause"] == nil {
		t.Fatal(projection)
	}
}

func TestStartupVersionProjection(t *testing.T) {
	detail := NormalizeDetailForAPI(`{"v":1,"event":"system.started","stage":"system","context":{"version":"v1.4.0","commit":"test123","build_date":"2026-12-17"}}`)
	fields, _ := detail["context"].(map[string]any)
	if len(fields) != 1 || fields["version"] != "v1.4.0" {
		t.Fatalf("startup detail = %+v", detail)
	}
	for _, invalid := range []string{`null`, `123`, `"password=secret"`, `"https://example.org"`} {
		if got := NormalizeDetailForAPI(`{"context":{"version":` + invalid + `}}`); got["context"] != nil {
			t.Errorf("unsafe version in detail: %+v", got)
		}
	}
}

func TestWatchBatchDetailProjection(t *testing.T) {
	for _, mode := range []string{"toggle", "overwrite"} {
		raw := `{"v":1,"event":"watch.batch_updated","stage":"settings","context":{"mode":"` + mode + `","enabled":false,"total_count":2,"updated_count":2,"enqueued_immediate_count":0,"product_ids":[100,101],"password":"secret"}}`
		detail := NormalizeDetailForAPI(raw)
		fields, _ := detail["context"].(map[string]any)
		if detail["event"] != "watch.batch_updated" || detail["stage"] != "settings" || len(fields) != 5 || fields["mode"] != mode || fields["enabled"] != false || fields["total_count"] != int64(2) || fields["updated_count"] != int64(2) || fields["enqueued_immediate_count"] != int64(0) {
			t.Fatalf("batch detail: %+v", detail)
		}
	}
	for _, raw := range []string{
		`{"context":{"mode":"secret","enabled":"true","total_count":-1,"updated_count":1.5,"enqueued_immediate_count":"2"}}`,
		`{"mode":null,"total_count":null,"updated_count":null,"enqueued_immediate_count":null}`,
	} {
		if detail := NormalizeDetailForAPI(raw); detail["context"] != nil {
			t.Fatalf("unsafe batch fields: %+v", detail)
		}
	}
}

func TestTemplateAuditProjection(t *testing.T) {
	fields := map[string]any{"subject": "sensitive", "body_text": "sensitive", "custom_html": "<b>sensitive</b>", "variables": "sensitive", "password": "sensitive"}
	detail, err := json.Marshal(BuildDetailV1("notify.templates_updated", "settings", "", "", "", fields))
	if err != nil {
		t.Fatal(err)
	}
	got := NormalizeDetailForAPI(string(detail))
	filtered, err := json.Marshal(got)
	if err != nil || strings.Contains(string(filtered), "sensitive") || got["event"] != "notify.templates_updated" || got["stage"] != "settings" {
		t.Fatal(string(filtered), err)
	}
}
