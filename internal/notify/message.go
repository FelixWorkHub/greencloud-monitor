package notify

import (
	"bytes"
	"fmt"
	"html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"

	"greencloud-monitor/internal/model"
)

var htmlMessage = template.Must(template.New("body").Parse(`<!doctype html><html lang="zh"><body>
{{range .Lines}}<p>{{.}}</p>{{end}}
{{if .Order}}<p><a href="{{.Order}}">前往购买</a></p>{{end}}
{{if .Source}}<p><a href="{{.Source}}">分类页面</a></p>{{end}}
</body></html>`))

func stock(q *int, state string) string {
	if q != nil {
		return fmt.Sprint(*q)
	}
	if state == model.StockStateUnmetered {
		return "未标余量"
	}
	return "未知"
}

func body(p model.NotificationPayload, tz *time.Location) []string {
	var lines []string
	switch p.TriggerType {
	case "test":
		lines = []string{"这是绿云库存监控测试邮件。请确认收件箱和垃圾邮件设置。"}
	case "alert":
		lines = []string{"监控异常 · " + p.SourceTitle, "故障类型：" + p.AlertCode, "详情：" + p.AlertDetail}
	case "recovery":
		lines = []string{"监控已恢复 · " + p.SourceTitle, "连续两次采集成功。原故障：" + p.AlertCode}
	default:
		label := map[string]string{"restocked": "补货", "current_in_stock": "首次有货", "qty_increased": "库存增加", "sold_out": "已售罄", "became_unmetered": "未标余量（请核验可购）"}[p.TriggerType]
		notes := p.Notes
		if notes == "" {
			notes = "下单前请核实商家的退款条款。"
		}
		lines = []string{"触发类型：" + label, fmt.Sprintf("机型：%s · PID %s", p.ProductName, p.ExternalID), "机房：" + p.Location,
			fmt.Sprintf("CPU：%s · RAM：%s · 硬盘：%s · 流量：%s", p.CPU, p.RAM, p.Disk, p.Bandwidth), "价格：" + p.PriceRaw + "/" + p.CycleRaw,
			"库存：" + stock(p.PrevQty, p.PrevState) + " → " + stock(p.CurrQty, p.CurrState), "退款条款与备注：" + notes}
	}
	return append(lines, "观测时间："+time.UnixMilli(p.ObservedAt).In(tz).Format("2006-01-02 15:04:05.000 -07:00")+" ("+tz.String()+")")
}

func masked(to []string) string {
	var parts []string
	for _, raw := range to {
		a, err := mail.ParseAddress(raw)
		if err != nil {
			continue
		}
		i := strings.LastIndexByte(a.Address, '@')
		if i < 1 {
			continue
		}
		parts = append(parts, string([]rune(a.Address)[0])+"***"+a.Address[i:])
	}
	return strings.Join(parts, ",")
}

func (m *Mailer) render(s model.SMTPSettings, n model.NotificationLog, p model.NotificationPayload) ([]byte, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	from, _ := mail.ParseAddress(s.From)
	var to []string
	for _, raw := range s.To {
		a, _ := mail.ParseAddress(raw)
		to = append(to, a.String())
	}
	subject := mime.BEncoding.Encode("UTF-8", strings.Join(strings.Fields(n.Subject), " "))
	fmt.Fprintf(&buf, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n", from.String(), strings.Join(to, ", "), subject, m.now().In(m.tz).Format(time.RFC1123Z), n.MessageID, writer.Boundary())
	lines := body(p, m.tz)
	var html bytes.Buffer
	if err := htmlMessage.Execute(&html, struct {
		Lines         []string
		Order, Source string
	}{lines, p.OrderURL, p.SourceURL}); err != nil {
		return nil, err
	}
	if p.OrderURL != "" {
		lines = append(lines, "购买链接："+p.OrderURL)
	}
	if p.SourceURL != "" {
		lines = append(lines, "分类页面："+p.SourceURL)
	}
	for _, part := range []struct{ typ, content string }{{"text/plain", strings.Join(lines, "\r\n")}, {"text/html", html.String()}} {
		partWriter, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {part.typ + "; charset=UTF-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(partWriter)
		if _, err = qp.Write([]byte(part.content)); err != nil {
			return nil, err
		}
		if err = qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
