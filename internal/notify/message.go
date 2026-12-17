package notify

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"

	"greencloud-monitor/internal/model"
)

func stock(q *int, state string) string {
	if q != nil {
		return fmt.Sprint(*q)
	}
	if state == model.StockStateUnmetered {
		return "未标余量"
	}
	return "未知"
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

func (m *Mailer) render(ctx context.Context, s model.SMTPSettings, n *model.NotificationLog, p model.NotificationPayload) ([]byte, error) {
	bundle, err := m.loadTemplates(ctx)
	if err != nil {
		return nil, err
	}
	kind := n.Category
	if kind == model.NotifCategoryTest {
		kind = p.TriggerType
		if kind == model.EventRestocked {
			kind = model.NotifCategoryStock
		}
	}
	result, err := m.renderTemplate(ctx, kind, bundle[kind], p)
	if err != nil {
		return nil, err
	}
	n.Subject = result.Subject
	if n.Category == model.NotifCategoryTest && kind != model.NotifCategoryTest && !strings.HasPrefix(n.Subject, "[测试] ") {
		n.Subject = "[测试] " + n.Subject
	}
	if n.UncertainCompensated && !strings.HasPrefix(n.Subject, compensation) {
		n.Subject = compensation + n.Subject
	}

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
	for _, part := range []struct{ typ, content string }{{"text/plain", result.Text}, {"text/html", result.HTML}} {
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
