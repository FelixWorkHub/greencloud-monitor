package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"greencloud-monitor/internal/model"
)

const notificationColumns = `SELECT id,event_id,source_id,product_id,rule_id,episode_id,category,dedupe_key,subject,payload_json,
    recipients_masked,message_id,status,attempts,uncertain_compensated,next_try_at,lease_until,last_error,created_at,accepted_at`
const notificationSelect = notificationColumns + ` FROM notification_logs`
const notificationFrom = ` FROM notification_logs WHERE (?='' OR category=?) AND (?='' OR status=?)`
const notificationOrder = ` ORDER BY created_at DESC,id DESC`

func scanNotification(row scanner) (model.NotificationLog, error) {
	var n model.NotificationLog
	err := row.Scan(&n.ID, &n.EventID, &n.SourceID, &n.ProductID, &n.RuleID, &n.EpisodeID, &n.Category, &n.DedupeKey, &n.Subject, &n.PayloadJSON,
		&n.RecipientsMasked, &n.MessageID, &n.Status, &n.Attempts, &n.UncertainCompensated, &n.NextTryAt, &n.LeaseUntil, &n.LastError, &n.CreatedAt, &n.AcceptedAt)
	return n, err
}

func (s *Store) ListNotifications(ctx context.Context, category, status string, limit int) ([]model.NotificationLog, error) {
	return list(ctx, s.db, scanNotification, notificationColumns+notificationFrom+notificationOrder+` LIMIT ?`,
		category, category, status, status, pageSize(limit))
}

func (s *Store) ListNotificationsPage(ctx context.Context, category, status string, req PageRequest) ([]model.NotificationLog, *PageInfo, error) {
	return listPage(ctx, s, req, scanNotification, notificationColumns, notificationFrom, notificationOrder,
		[]any{category, category, status, status})
}

func (s *Store) GetNotification(ctx context.Context, id int64) (model.NotificationLog, error) {
	return scanNotification(s.db.QueryRowContext(ctx, notificationSelect+` WHERE id=?`, id))
}

// RetryNotification atomically requeues only user-retryable outcomes, retaining the original episode and compensation flag.
func (s *Store) RetryNotification(ctx context.Context, id, nowMs int64) error {
	return changed(s.db.ExecContext(ctx, `UPDATE notification_logs SET status='retry',next_try_at=?,lease_until=NULL,attempts=0,last_error=''
        WHERE id=? AND status IN ('failed','delivery_uncertain')`, nowMs, id))
}

// SaveSMTPSettings replaces the entire configuration. The caller supplies a sealed password (or nil for no password).
func (s *Store) SaveSMTPSettings(ctx context.Context, settings model.SMTPSettings, ciphertext, nonce []byte, updatedAt int64) error {
	if (len(ciphertext) == 0) != (len(nonce) == 0) {
		return errors.New("SMTP ciphertext and nonce must be supplied together")
	}
	raw, err := json.Marshal(settings) // model.SMTPSettings.Password is excluded by its JSON tag.
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings(key,value_json,ciphertext,nonce,updated_at) VALUES('smtp',?,?,?,?)
        ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,ciphertext=excluded.ciphertext,nonce=excluded.nonce,updated_at=excluded.updated_at`,
		string(raw), ciphertext, nonce, updatedAt)
	return err
}

func (s *Store) LoadSMTPSettings(ctx context.Context) (settings model.SMTPSettings, ciphertext, nonce []byte, exists bool, err error) {
	settings.TestCooldownS = 10 // Missing row or legacy JSON. Explicit zero disables throttling.
	var raw []byte
	err = s.db.QueryRowContext(ctx, `SELECT value_json,ciphertext,nonce FROM settings WHERE key='smtp'`).Scan(&raw, &ciphertext, &nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil, nil, false, nil
	}
	if err != nil {
		return settings, nil, nil, false, err
	}
	err = json.Unmarshal(raw, &settings)
	return settings, ciphertext, nonce, true, err
}

func (s *Store) LoadNotificationTemplates(ctx context.Context) (model.NotificationTemplates, bool, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key='notification_templates'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var templates model.NotificationTemplates
	err = json.Unmarshal(raw, &templates)
	return templates, true, err
}

func (s *Store) SaveNotificationTemplates(ctx context.Context, templates model.NotificationTemplates, updatedAt int64) error {
	raw, err := json.Marshal(templates)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings(key,value_json,updated_at) VALUES('notification_templates',?,?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, string(raw), updatedAt)
	return err
}

// Read only the live branding value, including from older, partial general settings.
func (s *Store) NotificationSiteName(ctx context.Context) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(json_extract(value_json,'$.site_name'),'') FROM settings WHERE key=?`, generalSettingsKey).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) || err == nil && strings.TrimSpace(name) == "" {
		return model.DefaultSiteName, nil
	}
	return strings.TrimSpace(name), err
}
