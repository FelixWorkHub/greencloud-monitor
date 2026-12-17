package notify

import (
	"context"
	"html"
	"regexp"
	"strings"
	"time"
	"unicode"

	"greencloud-monitor/internal/model"
)

type Rendered struct {
	Subject  string   `json:"subject"`
	Text     string   `json:"text"`
	HTML     string   `json:"html"`
	Warnings []string `json:"warnings"`
}

type renderer struct {
	kind   string
	values map[string]string
	draft  bool // Keep valid template placeholders when normalizing for storage.
	w      *warnings
}

func newRenderer(kind, site string, p model.NotificationPayload, tz *time.Location, draft bool) *renderer {
	r := &renderer{kind: kind, values: map[string]string{}, draft: draft, w: newWarnings()}
	for _, v := range catalog(kind, site, p, tz) {
		r.values[v.Name] = v.Example
	}
	return r
}

var placeholder = regexp.MustCompile(`\{\{[^{}]*\}\}`)

func (r *renderer) expand(src string) string {
	return placeholder.ReplaceAllStringFunc(src, func(token string) string {
		key := token[2 : len(token)-2]
		value, ok := r.values[key]
		if !ok {
			name := ""
			if safeName.MatchString(key) {
				name = " " + token
			}
			r.w.add("发现未识别占位符" + name + "（已按原样保留）")
		}
		if !ok || r.draft {
			return token
		}
		return value
	})
}

func (m *Mailer) Preview(ctx context.Context, kind, scenario string, t model.NotificationTemplate) (Rendered, error) {
	p, err := sample(kind, scenario, m.now())
	if err != nil {
		return Rendered{}, err
	}
	return m.renderTemplate(ctx, kind, t, p)
}

func (m *Mailer) renderTemplate(ctx context.Context, kind string, t model.NotificationTemplate, p model.NotificationPayload) (Rendered, error) {
	if !validTemplate(t) {
		return Rendered{}, ErrInvalidTemplate
	}
	site, err := m.st.NotificationSiteName(ctx)
	if err != nil {
		return Rendered{}, ErrSettingsStorage
	}
	r := newRenderer(kind, site, p, m.tz, false)
	subject := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, r.expand(t.Subject))
	out := Rendered{Subject: strings.Join(strings.Fields(subject), " "), Text: r.expand(t.BodyText)}
	switch t.Mode {
	case "text":
		out.HTML = `<div style="white-space: pre-wrap">` + html.EscapeString(out.Text) + `</div>`
	case "card":
		out.HTML = card(kind, t.AccentColor, out.Subject, out.Text, func(name string) string {
			v := r.values[name]
			if (name == "order_url" || name == "source_url") && !validLink(v) {
				r.w.add(badLink)
				return ""
			}
			return v
		})
	case "custom_html":
		var fallback string
		out.HTML, fallback, err = r.sanitize(t.CustomHTML)
		if err != nil {
			return Rendered{}, ErrInvalidTemplate
		}
		if strings.TrimSpace(t.BodyText) == "" {
			out.Text = fallback
		}
	}
	out.Warnings = r.w.list
	return out, nil
}

// The editable starter and built-in card share the same inline, table-based layout.
func card(kind, color, subject, body string, value func(string) string) string {
	var b strings.Builder
	b.WriteString(`<table width="100%" cellpadding="0" cellspacing="0" style="background: #f4f4f5; font-family: Arial, sans-serif; color: #27272a">` +
		`<tbody><tr><td align="center" style="padding: 24px 12px">` +
		`<table width="100%" cellpadding="0" cellspacing="0" style="max-width: 600px; background: #ffffff; border-top: 5px solid ` + color + `; border-radius: 12px">` +
		`<tbody><tr><td style="padding: 28px; font-size: 15px; line-height: 1.7; word-break: break-word">` +
		`<h2 style="margin: 0 0 18px; font-size: 21px; color: ` + color + `">` + html.EscapeString(subject) + `</h2>`)
	// Keep essential event facts visible even if the editable body is brief.
	var facts string
	switch kind {
	case "stock":
		facts = value("product_name") + " · " + value("event_label") + " · " + value("prev_stock") + " → " + value("curr_stock")
	case "alert", "recovery":
		facts = value("source_title") + " · " + value("alert_code")
	case "test":
		facts = value("site_name") + " · SMTP 连通测试"
	}
	b.WriteString(`<div style="background: #f4f4f5; padding: 12px 16px; margin: 0 0 18px; border-radius: 8px"><strong>` +
		html.EscapeString(facts) + `</strong><br><small style="color: #52525b">` + html.EscapeString(value("observed_at")) + `</small></div>`)
	body = strings.ReplaceAll(body, "\r\n", "\n")
	for paragraph := range strings.SplitSeq(body, "\n\n") {
		b.WriteString(`<p style="margin: 0 0 16px">` + strings.ReplaceAll(html.EscapeString(paragraph), "\n", "<br>") + `</p>`)
	}
	button := func(name, label string) {
		if href := value(name); href != "" {
			b.WriteString(`<a href="` + html.EscapeString(href) + `" style="display: inline-block; padding: 9px 16px; margin: 4px 8px 0 0; border-radius: 6px; background: ` + color + `; color: #ffffff; text-decoration: none; font-weight: bold" target="_blank" rel="noopener noreferrer">` + label + `</a>`)
		}
	}
	if kind == "stock" {
		button("order_url", "前往购买")
	}
	if kind != "test" {
		button("source_url", "分类页面")
	}
	b.WriteString(`</td></tr></tbody></table></td></tr></tbody></table>`)
	return b.String()
}
