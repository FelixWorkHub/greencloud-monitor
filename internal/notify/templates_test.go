package notify

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"sync"
	"testing"
	"time"

	"greencloud-monitor/internal/model"
)

func TestSanitizeMailHTML(t *testing.T) {
	src := `<!doctype html><!--hidden--><div onclick="alert(1)" id="secret"><script>alert(1)</script><img src=x onerror=alert(1)><svg onload="alert(1)"><a>discard</a></svg><iframe src="https://evil.com">discard</iframe><style>body{color:red}</style><object><p>discard</p></object><embed src="x">
	<unknown><b>保留</b></unknown><form><input><button>保存</button></form>
	<a href="javascript:alert(1)">1</a><a href="https://u:p@evil.com">2</a><a href="jav&#x61;script:alert(1)">3</a>
	<a href="//evil.com">4</a><a href="https://evil.com&#92;foo">5</a><a href="data:text/html,bad">6</a>
	<a href="https://evil.com/&#10;x">7</a><a href="/path">8</a><a href="{{order_url}}/x">9</a>
	<a href={{source_url}} title={{product_name}}>unquoted</a><a href="{{product_name}}">not link</a>
	<p style="background:url(https://evil.com/p.png);width:expression(1);position:fixed;color:#123;display:table-cell;display:none; border:1px solid #fff; padding:4px 0;">样式</p>
	<p style="background:u&#114;l (x);width:e x P r e s s i o n(1);font-family: b e h a v i o r;line-height:1/* */;margin:&#92;0;bad">bad</p>
	<table cellpadding="1" cellspacing="0" border="0" width="100%"><tr><td colspan="0" rowspan="2" width="101%" align="left" valign="middle">A</td><td>B</td></tr></table>
	<a href="{{source_url}}" target="_self" rel="opener" title="{{product_name}}">分类</a><br>结束<script>alert(1)</script></div>`
	p := model.NotificationPayload{SourceURL: "https://example.com/?a=1&b=2", ProductName: `"><script>alert(2)</script>`}
	r := newRenderer("stock", "site", p, time.UTC, false)
	clean, plain, err := r.sanitize(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<script", "<img", "<style", "<svg", "<iframe", "<object", "alert(1)", "discard", "onclick", "evil.com", "javascript:", "position:", "url(", "expression(", "display: none", "hidden", `colspan=`, `width="101%"`, `_self`, "<form", "<input", "<button"} {
		if strings.Contains(clean, bad) || strings.Contains(plain, bad) {
			t.Errorf("retained %q: %s / %s", bad, clean, plain)
		}
	}
	for _, good := range []string{`title="&#34;&gt;&lt;script&gt;alert(2)&lt;/script&gt;"`, "<b>保留</b>", "保存", "color: #123", "display: table-cell", "border: 1px solid #fff", `rowspan="2"`, `href="https://example.com/?a=1&amp;b=2"`, `target="_blank" rel="noopener noreferrer"`} {
		if !strings.Contains(clean, good) {
			t.Errorf("missing %q: %s", good, clean)
		}
	}
	if strings.Count(clean, "href=") != 1 || !strings.Contains(plain, "A\tB") || !strings.Contains(plain, "分类 (https://example.com/?a=1&b=2)\n结束") {
		t.Error(clean, plain)
	}
	warnings := strings.Join(r.w.list, "|")
	if strings.Count(warnings, badLink) != 1 || strings.Count(warnings, "标签 script") != 1 || strings.Contains(warnings, "evil.com") || !strings.Contains(warnings, "样式属性 position") {
		t.Error(warnings)
	}
	r = newRenderer("stock", "site", p, time.UTC, false)
	clean2, plain2, err := r.sanitize(clean)
	if err != nil || clean2 != clean || plain2 != plain || len(r.w.list) != 0 {
		t.Fatal("not idempotent", clean2, r.w.list, err)
	}
}

func TestRenderLiteralAndDangerousVariables(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 250)
	p := model.NotificationPayload{TriggerType: "restocked", ProductName: "<script>\r\n{{site_name}}", SourceURL: "javascript:alert(1)", OrderURL: "https://u:p@evil.com"}
	tpl := DefaultTemplates()["stock"]
	tpl.Subject = "{{product_name}} {{foo}} {{foo}}"
	tpl.BodyText = "{{product_name}} {{ alert_detail }} {{alert_detail}} {{if .foo}}"
	tpl.CustomHTML = `<p>{{product_name}}</p><a href="{{source_url}}">分类</a><a href="{{order_url}}">购买</a>`
	for _, mode := range []string{"card", "text", "custom_html"} {
		tpl.Mode = mode
		got, err := f.m.renderTemplate(f.ctx, "stock", tpl, p)
		if err != nil || got.Subject != "<script> {{site_name}} {{foo}} {{foo}}" || !strings.Contains(got.Text, "{{ alert_detail }} {{alert_detail}} {{if .foo}}") || !strings.Contains(got.HTML, "&lt;script&gt;") || strings.Contains(got.HTML, "href=") || strings.Contains(got.HTML, "<script>") || strings.Count(strings.Join(got.Warnings, " "), "{{foo}}") != 1 {
			t.Fatal(mode, got, err)
		}
	}
	tpl.BodyText = ""
	got, err := f.m.renderTemplate(f.ctx, "stock", tpl, p)
	if err != nil || !strings.Contains(got.Text, "{{site_name}}") || !strings.Contains(got.Text, "购买") {
		t.Fatal(got, err)
	}
	for _, trigger := range []string{"restocked", "current_in_stock", "qty_increased", "sold_out", "became_unmetered"} {
		p.TriggerType = trigger
		p.PrevState = model.StockStateUnmetered
		got, err = f.m.renderTemplate(f.ctx, "stock", DefaultTemplates()["stock"], p)
		if err != nil || !strings.Contains(got.Text, "未标余量 → 未知") || !strings.Contains(got.Subject, eventLabels[trigger]) || eventLabels[trigger] == "" {
			t.Fatal(trigger, err, got)
		}
	}
}

func TestPreviewMatchesAllTemplateDeliveries(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 250)
	f.input.TestCooldownS = new(0)
	if _, err := f.m.SaveSMTPSettings(f.ctx, f.input); err != nil {
		t.Fatal(err)
	}
	general := model.DefaultGeneralSettings()
	general.SiteName = "新站点"
	if _, err := f.st.SaveGeneralSettings(f.ctx, general, 1); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"card", "text", "custom_html"} {
		bundle := DefaultTemplates()
		for k, tpl := range bundle {
			tpl.Mode = mode
			if mode == "custom_html" {
				tpl.BodyText = ""
			}
			bundle[k] = tpl
		}
		saved, err := f.m.SaveTemplates(f.ctx, bundle)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range kinds {
			if w := saved.Warnings[kind]; w == nil || len(w) != 0 {
				t.Fatal(kind, w)
			}
			if saved.Templates[kind].CustomHTML != bundle[kind].CustomHTML {
				t.Fatal("starter changed", kind, saved.Templates[kind].CustomHTML)
			}
			preview, err := f.m.Preview(f.ctx, kind, "", bundle[kind])
			if err != nil || len(preview.Warnings) != 0 || preview.Text == "" || preview.HTML == "" || !strings.Contains(preview.Subject, "新站点") {
				t.Fatal(kind, preview, err)
			}
			if _, _, err = f.m.SendTestEmail(f.ctx, kind); err != nil {
				t.Fatal(err)
			}
			msg := f.message()
			subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
			want := preview.Subject
			if kind != "test" {
				want = "[测试] " + want
			}
			if err != nil || subject != want {
				t.Fatal(kind, mode, subject, want, err)
			}
			_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
			if err != nil {
				t.Fatal(err)
			}
			reader := multipart.NewReader(msg.Body, params["boundary"])
			for i, want := range []string{preview.Text, preview.HTML} {
				part, err := reader.NextPart()
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(part)
				if err != nil || !strings.HasPrefix(part.Header.Get("Content-Type"), []string{"text/plain", "text/html"}[i]) || strings.ReplaceAll(string(data), "\r\n", "\n") != want {
					t.Fatalf("%s %s part %d: %q want %q: %v", kind, mode, i, data, want, err)
				}
			}
		}
	}
}

func TestSharedCooldownConcurrencyAndBoundary(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 250)
	if _, _, err := f.m.SendTestEmail(f.ctx, "restocked"); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 16)
	for i := range cap(results) {
		wg.Go(func() { _, _, err := f.m.SendTestEmail(f.ctx, kinds[i%4]); results <- err })
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else if !errors.Is(err, ErrTestRateLimited) {
			t.Fatal(err)
		}
	}
	if accepted != 1 {
		t.Fatal(accepted)
	}
	f.message()
	start := f.now
	f.input.TestCooldownS = new(300)
	if _, err := f.m.SaveSMTPSettings(f.ctx, f.input); err != nil {
		t.Fatal(err)
	}
	f.now = start.Add(300*time.Second - time.Millisecond)
	if _, until, err := f.m.SendTestEmail(f.ctx, "stock"); !errors.Is(err, ErrTestRateLimited) || until == nil || !until.Equal(start.Add(300*time.Second)) {
		t.Fatal(until, err)
	}
	f.now = f.now.Add(time.Millisecond)
	if _, _, err := f.m.SendTestEmail(f.ctx, "recovery"); err != nil {
		t.Fatal(err)
	}
	f.input.TestCooldownS = new(0)
	if _, err := f.m.SaveSMTPSettings(f.ctx, f.input); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.m.SendTestEmail(f.ctx, "alert"); err != nil {
		t.Fatal(err)
	}
}

func TestSimulatedStockRetryUsesLiveTemplate(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 451)
	if _, _, err := f.m.SendTestEmail(f.ctx, "stock"); err == nil {
		t.Fatal("expected transient error")
	}
	original := f.message().Header.Get("Message-ID")
	bundle := DefaultTemplates()
	tpl := bundle["stock"]
	tpl.Subject = "[测试] 修改后的 {{product_name}}"
	bundle["stock"] = tpl
	if _, err := f.m.SaveTemplates(f.ctx, bundle); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(15 * time.Second)
	n := f.drain("retry")
	if n.Category != "test" || n.Subject != "[测试] 修改后的 Tokyo KVM" || f.message().Header.Get("Message-ID") != original {
		t.Fatal(n)
	}
}

func TestStoredHTMLRecheckedAndLegacyTestPayload(t *testing.T) {
	f := setup(t, model.SMTPTLSImplicit, 250)
	bundle := DefaultTemplates()
	for _, kind := range kinds {
		tpl := bundle[kind]
		tpl.Subject = kind + " {{site_name}}"
		tpl.Mode = "custom_html"
		tpl.BodyText = ""
		tpl.CustomHTML = `<p>正常内容</p><script>unsafe</script><a href="javascript:bad()">链接</a>`
		bundle[kind] = tpl
	}
	// Simulate a row written by another application, bypassing SaveTemplates.
	if err := f.st.SaveNotificationTemplates(f.ctx, bundle, 1); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO settings(key,value_json,updated_at) VALUES('general_settings','{"site_name":"  "}',1)`)
	for i, kind := range []string{"alert", "recovery", "test"} {
		f.exec(`INSERT INTO notification_logs(category,dedupe_key,subject,payload_json,status,created_at) VALUES(?,?,'old',json_object('trigger_type',?),'pending',1)`, kind, kind, kind)
		if err := f.m.drain(f.ctx); err != nil {
			t.Fatal(err)
		}
		n, err := f.st.GetNotification(f.ctx, int64(i+1))
		if err != nil || n.Subject != kind+" GreenCloud" || n.Status != "accepted" {
			t.Fatal(n, err)
		}
		msg := f.message()
		_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		if err != nil {
			t.Fatal(err)
		}
		reader := multipart.NewReader(msg.Body, params["boundary"])
		for range 2 {
			part, err := reader.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(part)
			if err != nil || !strings.Contains(string(data), "正常内容") || strings.Contains(string(data), "unsafe") || strings.Contains(string(data), "javascript:") {
				t.Fatal(string(data), err)
			}
		}
	}
	f.exec(`UPDATE settings SET value_json='corrupt-private' WHERE key='notification_templates'`)
	f.queue()
	if err := f.m.drain(f.ctx); err != nil {
		t.Fatal(err)
	}
	n, err := f.st.GetNotification(f.ctx, 4)
	if err != nil || n.Status != "failed" || n.LastError != "邮件生成失败" || len(f.s.messages) != 0 {
		t.Fatal(n, err)
	}
}
