package notify

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/syslog"
)

var kinds = []string{"stock", "alert", "recovery", "test"}
var scenarios = map[string][]string{
	"stock": {"restocked", "sold_out", "qty_increased"}, "alert": {"alert"}, "recovery": {"recovery"}, "test": {"test"},
}
var eventLabels = map[string]string{"restocked": "补货", "current_in_stock": "首次有货", "qty_increased": "库存增加", "sold_out": "已售罄", "became_unmetered": "未标余量（请核验可购）"}
var ErrInvalidTemplate = errors.New("邮件模板或场景无效")
var accentColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func DefaultTemplates() model.NotificationTemplates {
	templates := model.NotificationTemplates{
		"stock": {Mode: "card", AccentColor: "#059669", Subject: "[{{site_name}}] {{event_label}} · {{product_name}}", BodyText: `触发类型：{{event_label}}
机型：{{product_name}} · PID {{pid}}
机房：{{location}}
CPU：{{cpu}} · RAM：{{ram}} · 硬盘：{{disk}} · 流量：{{bandwidth}}
价格：{{price}}/{{cycle}}
库存：{{prev_stock}} → {{curr_stock}}
退款条款与备注：{{notes}}

观测时间：{{observed_at}}
购买链接：{{order_url}}
分类页面：{{source_url}}`},
		"alert": {Mode: "card", AccentColor: "#e11d48", Subject: "[{{site_name}}] 监控异常 · {{source_title}}", BodyText: `监控异常 · {{source_title}}
故障类型：{{alert_code}}
详情：{{alert_detail}}

观测时间：{{observed_at}}
分类页面：{{source_url}}`},
		"recovery": {Mode: "card", AccentColor: "#059669", Subject: "[{{site_name}}] 异常恢复 · {{source_title}}", BodyText: `监控已恢复 · {{source_title}}
连续两次采集成功。原故障：{{alert_code}}

观测时间：{{observed_at}}
分类页面：{{source_url}}`},
		"test": {Mode: "card", AccentColor: "#18181b", Subject: "[{{site_name}}] 测试邮件", BodyText: `这是 {{site_name}} 的测试邮件。如收到此邮件，说明 SMTP 发信配置可用。
请确认收件箱和垃圾邮件设置。

观测时间：{{observed_at}}`},
	}
	for kind, t := range templates {
		t.CustomHTML = card(kind, t.AccentColor, t.Subject, t.BodyText, func(name string) string { return "{{" + name + "}}" })
		templates[kind] = t
	}
	return templates
}

func sample(kind, scenario string, now time.Time) (model.NotificationPayload, error) {
	choices := scenarios[kind]
	if len(choices) == 0 {
		return model.NotificationPayload{}, ErrInvalidTemplate
	}
	if scenario == "" {
		scenario = choices[0]
	}
	if !slices.Contains(choices, scenario) {
		return model.NotificationPayload{}, ErrInvalidTemplate
	}
	p := model.NotificationPayload{TriggerType: scenario, ObservedAt: now.UnixMilli(), SourceTitle: "Budget KVM Sale", SourceURL: "https://example.com/budget-kvm"}
	switch kind {
	case "stock":
		p.ProductName, p.Location, p.ExternalID = "Tokyo KVM", "Tokyo, Japan", "1001"
		p.CPU, p.RAM, p.Disk, p.Bandwidth = "2 vCPU", "4 GB", "40 GB NVMe", "2 TB"
		p.PriceRaw, p.CycleRaw, p.OrderURL = "$25.00", "年", "https://example.com/order?pid=1001"
		p.PrevQty, p.CurrQty = new(0), new(5)
		p.PrevState, p.CurrState = model.StockStateOutOfStock, model.StockStateInStock
		if scenario == "sold_out" {
			p.PrevQty, p.CurrQty = new(5), new(0)
			p.PrevState, p.CurrState = p.CurrState, p.PrevState
		}
		if scenario == "qty_increased" {
			p.PrevQty = new(2)
			p.PrevState = model.StockStateInStock
		}
	case "alert", "recovery":
		p.AlertCode = "fetch_error"
		if kind == "alert" {
			p.AlertDetail = "请求超时，暂时无法获取分类页面。"
		}
	}
	return p, nil
}

type Variable struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Example string `json:"example"`
}

// The same ordered catalog supplies examples and the only values available to expansion.
func catalog(kind, site string, p model.NotificationPayload, tz *time.Location) []Variable {
	items := []Variable{
		{"site_name", "网站名称", site}, {"source_title", "分类名称", p.SourceTitle}, {"source_url", "分类链接", p.SourceURL},
		{"observed_at", "观测时间", time.UnixMilli(p.ObservedAt).In(tz).Format("2006-01-02 15:04:05.000 -07:00") + " (" + tz.String() + ")"},
	}
	switch kind {
	case "stock":
		if strings.TrimSpace(p.Notes) == "" {
			p.Notes = "下单前请核实商家的退款条款。"
		}
		items = append(items, []Variable{
			{"event_label", "事件类型", eventLabels[p.TriggerType]}, {"product_name", "商品名称", p.ProductName}, {"pid", "商品 PID", p.ExternalID},
			{"location", "机房", p.Location}, {"price", "价格", p.PriceRaw}, {"cycle", "周期", p.CycleRaw},
			{"prev_stock", "原库存", stock(p.PrevQty, p.PrevState)}, {"curr_stock", "当前库存", stock(p.CurrQty, p.CurrState)},
			{"cpu", "处理器", p.CPU}, {"ram", "内存", p.RAM}, {"disk", "硬盘", p.Disk}, {"bandwidth", "流量", p.Bandwidth},
			{"notes", "备注", p.Notes}, {"order_url", "购买链接", p.OrderURL},
		}...)
	case "alert", "recovery":
		items = append(items, Variable{"alert_code", "故障类型", p.AlertCode})
		if kind == "alert" {
			items = append(items, Variable{"alert_detail", "故障详情", syslog.SafeText(p.AlertDetail)})
		}
	}
	return items
}

func validTemplate(t model.NotificationTemplate) bool {
	if !accentColor.MatchString(t.AccentColor) || strings.IndexFunc(t.Subject, unicode.IsControl) >= 0 ||
		strings.TrimSpace(t.Subject) == "" || utf8.RuneCountInString(strings.TrimSpace(t.Subject)) > 200 ||
		utf8.RuneCountInString(t.BodyText) > 8000 || len(t.CustomHTML) > 32768 {
		return false
	}
	switch t.Mode {
	case "card", "text":
		return strings.TrimSpace(t.BodyText) != ""
	case "custom_html":
		return strings.TrimSpace(t.CustomHTML) != ""
	}
	return false
}

func validBundle(bundle model.NotificationTemplates) bool {
	if len(bundle) != len(kinds) {
		return false
	}
	for _, kind := range kinds {
		if !validTemplate(bundle[kind]) {
			return false
		}
	}
	return true
}

func (m *Mailer) loadTemplates(ctx context.Context) (model.NotificationTemplates, error) {
	bundle, ok, err := m.st.LoadNotificationTemplates(ctx)
	if err != nil || ok && !validBundle(bundle) {
		return nil, ErrSettingsStorage
	}
	if !ok {
		return DefaultTemplates(), nil
	}
	return bundle, nil
}

type TemplateSettings struct {
	Templates model.NotificationTemplates `json:"templates"`
	Defaults  model.NotificationTemplates `json:"defaults"`
	Variables map[string][]Variable       `json:"variables"`
	Allowlist Allowlist                   `json:"html_allowlist"`
}

func (m *Mailer) TemplateSettings(ctx context.Context) (TemplateSettings, error) {
	bundle, err := m.loadTemplates(ctx)
	if err != nil {
		return TemplateSettings{}, err
	}
	vars := make(map[string][]Variable)
	now := m.now()
	for _, kind := range kinds {
		p, _ := sample(kind, "", now)
		vars[kind] = catalog(kind, model.DefaultSiteName, p, m.tz)
	}
	return TemplateSettings{bundle, DefaultTemplates(), vars, allow}, nil
}

type SavedTemplates struct {
	Templates model.NotificationTemplates `json:"templates"`
	Warnings  map[string][]string         `json:"warnings"`
}

func (m *Mailer) SaveTemplates(ctx context.Context, in model.NotificationTemplates) (SavedTemplates, error) {
	if !validBundle(in) {
		return SavedTemplates{}, ErrInvalidTemplate
	}
	out := SavedTemplates{model.NotificationTemplates{}, map[string][]string{}}
	for _, kind := range kinds {
		t := in[kind]
		t.Subject = strings.TrimSpace(t.Subject)
		r := newRenderer(kind, "", model.NotificationPayload{}, m.tz, true)
		r.expand(t.Subject)
		r.expand(t.BodyText)
		var err error
		t.CustomHTML, _, err = r.sanitize(t.CustomHTML)
		if err != nil || !validTemplate(t) {
			return SavedTemplates{}, ErrInvalidTemplate
		}
		out.Templates[kind], out.Warnings[kind] = t, r.w.list
	}
	// Never replace a corrupt record with defaults or a new draft silently.
	if _, err := m.loadTemplates(ctx); err != nil {
		return SavedTemplates{}, err
	}
	if err := m.st.SaveNotificationTemplates(ctx, out.Templates, m.now().UnixMilli()); err != nil {
		return SavedTemplates{}, ErrSettingsStorage
	}
	return out, nil
}
