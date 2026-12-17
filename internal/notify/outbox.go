package notify

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/syslog"
)

const (
	lease        = 60 * time.Second
	compensation = "[补发确认] "
)

var retryDelays = []time.Duration{15 * time.Second, 60 * time.Second, 180 * time.Second}

func (m *Mailer) Start(ctx context.Context) {
	m.once.Do(func() {
		go func() {
			tick := time.NewTicker(2 * time.Second)
			defer tick.Stop()
			for ctx.Err() == nil {
				if err := m.drain(ctx); err != nil && ctx.Err() == nil {
					slog.Error("cannot process SMTP outbox")
				}
				select {
				case <-ctx.Done():
					return
				case <-m.wake:
				case <-tick.C:
				}
			}
		}()
	})
}

func (m *Mailer) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Mailer) drain(ctx context.Context) error {
	now := m.now()
	// A crash may have happened immediately after DATA. Never assume the first
	// delivery failed, and never automatically compensate the same message twice.
	recovered, err := m.st.DB().ExecContext(ctx, `UPDATE notification_logs SET lease_until=NULL,
 status=CASE uncertain_compensated WHEN 0 THEN 'retry' ELSE 'delivery_uncertain' END,
 next_try_at=CASE WHEN uncertain_compensated=0 THEN ? END,
 subject=CASE WHEN uncertain_compensated=0 AND instr(subject,?)<>1 THEN ?||subject ELSE subject END,
 uncertain_compensated=1,last_error='发送租期已过，回执不明'
 WHERE status='sending' AND lease_until<?`, now.Add(retryDelays[0]).UnixMilli(), compensation, compensation, now.UnixMilli())
	if err != nil {
		return err
	}
	if count, _ := recovered.RowsAffected(); count > 0 {
		m.log.Warn(ctx, model.LogModNotify, "已处理租约过期的发信任务", syslog.BuildDetailV1("notify.uncertain", "notify", "", "发信租约已过期，无法确认接收结果", "核对收件箱，补发可能重复送达", map[string]any{"total": count}))
	}
	for ctx.Err() == nil {
		now = m.now()
		var id int64
		err = m.st.DB().QueryRowContext(ctx, `UPDATE notification_logs SET status='sending',lease_until=?,next_try_at=NULL WHERE id=(
 SELECT id FROM notification_logs WHERE status IN ('pending','retry') AND (next_try_at IS NULL OR next_try_at<=?) ORDER BY id LIMIT 1) RETURNING id`, now.Add(lease).UnixMilli(), now.UnixMilli()).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err = m.deliver(ctx, id); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (m *Mailer) verify(ctx context.Context, n model.NotificationLog, p model.NotificationPayload) (string, error) {
	if n.Category != model.NotifCategoryStock {
		return "", nil
	}
	if m.now().UnixMilli()-n.CreatedAt > (15 * time.Minute).Milliseconds() {
		return model.NotifStatusExpired, nil
	}
	var stock, episode string
	var qty *int
	var threshold int
	err := m.st.DB().QueryRowContext(ctx, `SELECT p.stock_state,p.qty,r.min_qty,COALESCE(rs.last_episode_id,'')
 FROM products p JOIN watch_rules r ON r.source_id=p.source_id LEFT JOIN rule_state rs ON rs.rule_id=r.id AND rs.product_id=p.id
 WHERE p.id=? AND r.id=? AND r.enabled=1 AND p.identity_suspect=0 AND p.presence='active' AND (r.kind='filter' OR r.product_id=p.id)`, n.ProductID, n.RuleID).Scan(&stock, &qty, &threshold, &episode)
	if errors.Is(err, sql.ErrNoRows) {
		return model.NotifStatusCanceled, nil
	}
	if err != nil {
		return "", err
	}
	switch p.TriggerType {
	case model.EventSoldOut:
		if stock != model.StockStateOutOfStock {
			return model.NotifStatusCanceled, nil
		}
	case model.EventBecameUnmetered:
		if stock != model.StockStateUnmetered {
			return model.NotifStatusCanceled, nil
		}
	default:
		if stock != model.StockStateInStock || qty == nil || *qty < threshold || episode != n.EpisodeID {
			return model.NotifStatusCanceled, nil
		}
	}
	return "", nil
}

// deliver returns a sanitized delivery error separately from database errors.
// Only a failed database operation should interrupt processing of other jobs.
func (m *Mailer) deliver(ctx context.Context, id int64) (error, error) {
	return m.deliverWithDetails(ctx, id, map[string]any{})
}

func (m *Mailer) deliverWithDetails(ctx context.Context, id int64, fields map[string]any) (error, error) {
	n, err := m.st.GetNotification(ctx, id)
	if err != nil {
		return nil, err
	}
	var p model.NotificationPayload
	if err = json.Unmarshal([]byte(n.PayloadJSON), &p); err != nil {
		n.Status = model.NotifStatusFailed
		n.LastError = "无效的邮件内容"
		return errors.New(n.LastError), m.finish(ctx, n, fields)
	}
	status, err := m.verify(ctx, n, p)
	if err != nil {
		return nil, err
	}
	if status != "" {
		n.Status = status
		return nil, m.finish(ctx, n, fields)
	}
	s, _, err := m.resolve(ctx)
	if err != nil && !errors.Is(err, errKey) {
		return nil, err
	}
	n.Attempts++
	if err == nil && validate(s) != nil {
		err = ErrNotConfigured
	}
	if err == nil {
		n.RecipientsMasked = masked(s.To)
		if n.MessageID == "" {
			n.MessageID = "<" + rand.Text() + "@greencloud-monitor.local>"
		}
		msg, renderErr := m.render(ctx, s, &n, p)
		if renderErr != nil {
			n.Status = model.NotifStatusFailed
			n.LastError = "邮件生成失败"
			if errors.Is(renderErr, ErrSettingsStorage) {
				return ErrSettingsStorage, m.finish(ctx, n, fields)
			}
			return errors.New(n.LastError), m.finish(ctx, n, fields)
		}
		err = m.send(ctx, s, msg, fields)
		if d, ok := errors.AsType[*proxypool.DiagnosticError](err); ok {
			fields["reason"] = d.ErrorCode
		}
	}
	now := m.now()
	var uncertain *DeliveryUncertainError
	switch {
	case err == nil:
		n.Status = model.NotifStatusAccepted
		n.AcceptedAt = new(now.UnixMilli())
		n.LastError = ""
	case errors.As(err, &uncertain):
		n.LastError = uncertain.Error()
		n.Status = model.NotifStatusDeliveryUncertain
		if !n.UncertainCompensated {
			n.UncertainCompensated = true
			n.Status = model.NotifStatusRetry
			n.NextTryAt = new(now.Add(retryDelays[0]).UnixMilli())
			if !strings.HasPrefix(n.Subject, compensation) {
				n.Subject = compensation + n.Subject
			}
		}
	default:
		hint, permanent := failure(err)
		n.LastError = hint
		n.Status = model.NotifStatusFailed
		if !permanent && n.Attempts <= len(retryDelays) {
			n.Status = model.NotifStatusRetry
			n.NextTryAt = new(now.Add(retryDelays[n.Attempts-1]).UnixMilli())
		}
	}
	if err != nil {
		err = errors.New(n.LastError)
	}
	return err, m.finish(ctx, n, fields)
}

func (m *Mailer) finish(ctx context.Context, n model.NotificationLog, fields map[string]any) error {
	// Preserve a received SMTP acknowledgement even if the caller disconnected.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result, err := m.st.DB().ExecContext(ctx, `UPDATE notification_logs SET status=?,attempts=?,last_error=?,next_try_at=?,lease_until=NULL,
 subject=?,uncertain_compensated=?,accepted_at=?,recipients_masked=?,message_id=? WHERE id=? AND status='sending' AND lease_until=?`,
		n.Status, n.Attempts, n.LastError, n.NextTryAt, n.Subject, n.UncertainCompensated, n.AcceptedAt, n.RecipientsMasked, n.MessageID, n.ID, n.LeaseUntil)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err == nil && rows != 1 {
		return errors.New("SMTP lease lost")
	}
	if err != nil {
		return err
	}
	fields["notification_id"] = n.ID
	fields["category"] = n.Category
	fields["attempts"] = n.Attempts
	fields["status"] = n.Status
	if n.NextTryAt != nil {
		fields["next_retry_at"] = n.NextTryAt
	}
	var event, msg, level string
	switch n.Status {
	case model.NotifStatusAccepted:
		event, msg, level = "accepted", "SMTP 服务器已接收邮件", model.LogLevelInfo
	case model.NotifStatusFailed:
		event, msg, level = "failed", "邮件投递失败", model.LogLevelError
	case model.NotifStatusDeliveryUncertain:
		event, msg, level = "uncertain", "邮件投递回执不明", model.LogLevelWarn
	case model.NotifStatusRetry:
		event, msg, level = "retry", "邮件投递暂时失败，已安排重试", model.LogLevelWarn
		if n.UncertainCompensated {
			event, msg = "uncertain", "邮件投递回执不明，已安排补发"
		}
	default:
		return nil
	}
	m.log.Log(ctx, level, model.LogModNotify, msg, deliveryDetail(event, n.LastError, fields))
	return nil
}

func deliveryDetail(event, cause string, fields map[string]any) map[string]any {
	stage, code, hint := "notify", "", ""
	if cause != "" {
		hint = "检查 SMTP 配置、网络与 TLS 设置，并核对收发地址"
	}
	switch {
	case strings.HasPrefix(cause, "SMTP 535"):
		hint = "核对账号，QQ / 163 请使用邮箱授权码，勿用登录密码"
	case event == "uncertain" || strings.Contains(cause, "最终回执"):
		hint = "请先核对收件箱，补发可能导致重复送达"
	case fields["reason"] != nil:
		if reason, ok := fields["reason"].(string); ok {
			d := proxypool.Diagnostic(reason)
			hint, stage, code = d.Hint, d.Stage, d.ErrorCode
		}
	case event == "retry":
		hint = "按计划等待重试，若持续失败请检查网络和发信服务状态"
	}
	return syslog.BuildDetailV1("notify."+event, stage, code, cause, hint, fields)
}

func (m *Mailer) SendTestEmail(ctx context.Context, templateKind string) (int64, *time.Time, error) {
	now := m.now()
	p, err := sample(templateKind, "", now)
	if err != nil {
		return 0, nil, err
	}
	s, _, _, _, err := m.st.LoadSMTPSettings(ctx)
	if err != nil || s.TestCooldownS < 0 || s.TestCooldownS > 300 {
		return 0, nil, ErrSettingsStorage
	}
	var id int64
	var retryAt *time.Time
	data, _ := json.Marshal(p)
	err = m.st.WithTx(ctx, func(tx *sql.Tx) error {
		if s.TestCooldownS > 0 {
			var last *int64
			if err := tx.QueryRowContext(ctx, `SELECT max(created_at) FROM notification_logs WHERE category='test'`).Scan(&last); err != nil {
				return err
			}
			if last != nil {
				until := *last + int64(s.TestCooldownS)*1000
				if now.UnixMilli() < until {
					retryAt = new(time.UnixMilli(until))
					return ErrTestRateLimited
				}
			}
		}
		return tx.QueryRowContext(ctx, `INSERT INTO notification_logs(category,dedupe_key,subject,payload_json,status,lease_until,created_at)
 VALUES('test',?,'[绿云监控] 测试邮件',?,'sending',?,?) RETURNING id`, "test:"+rand.Text(), string(data), now.Add(lease).UnixMilli(), now.UnixMilli()).Scan(&id)
	})
	if err != nil {
		if errors.Is(err, ErrTestRateLimited) {
			return 0, retryAt, err
		}
		return 0, nil, ErrSettingsStorage
	}
	start := time.Now()
	fields := map[string]any{"notification_id": id, "category": "test"}
	sendErr, dbErr := m.deliverWithDetails(ctx, id, fields)
	elapsed := time.Since(start).Milliseconds()
	fields["elapsed_ms"] = elapsed
	if sendErr != nil || dbErr != nil {
		cause := "测试邮件记录写入失败"
		if dbErr == nil {
			cause = sendErr.Error()
		}
		m.log.Warn(ctx, model.LogModNotify, "测试邮件未确认接收", deliveryDetail("test", cause, fields))
	} else {
		m.log.Info(ctx, model.LogModNotify, "SMTP 服务器已接收测试邮件", deliveryDetail("test", "", fields))
	}
	if dbErr != nil {
		return elapsed, nil, ErrSettingsStorage
	}
	return elapsed, nil, sendErr
}
