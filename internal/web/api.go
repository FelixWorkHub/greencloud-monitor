package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"greencloud-monitor/internal/collector"
	"greencloud-monitor/internal/config"
	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/notify"
	"greencloud-monitor/internal/proxypool"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/watch"
)

type sourceDTO struct {
	ID                  int64   `json:"id"`
	URL                 string  `json:"url"`
	Host                string  `json:"host"`
	Title               string  `json:"title"`
	Enabled             bool    `json:"enabled"`
	IntervalS           int     `json:"interval_s"`
	PausedReason        string  `json:"paused_reason"`
	Health              string  `json:"health"`
	Stale               bool    `json:"stale"`
	LastAttemptAt       *string `json:"last_attempt_at"`
	LastValidatedAt     *string `json:"last_validated_at"`
	LastBodyAt          *string `json:"last_body_at"`
	NextDueAt           string  `json:"next_due_at"`
	LastHTTP            *int    `json:"last_http"`
	LastError           string  `json:"last_error"`
	ConsecutiveFailures int     `json:"consecutive_failures"`
	LastValidCount      *int    `json:"last_valid_count"`
	HostNotBefore       *string `json:"host_not_before"`
	HostPausedReason    string  `json:"host_paused_reason"`
}

type sourcesResponse struct {
	Sources []sourceDTO `json:"sources"`
}

type sourceResponse struct {
	Source sourceDTO `json:"source"`
}

type watchDTO struct {
	RuleID          int64 `json:"rule_id"`
	Enabled         bool  `json:"enabled"`
	MinQty          int   `json:"min_qty"`
	NotifyCurrent   bool  `json:"notify_current"`
	NotifyIncrease  bool  `json:"notify_increase"`
	NotifySoldOut   bool  `json:"notify_sold_out"`
	NotifyUnmetered bool  `json:"notify_unmetered"`
	CooldownS       int   `json:"cooldown_s"`
}

type putWatchResponse struct {
	Watch             watchDTO `json:"watch"`
	EnqueuedImmediate bool     `json:"enqueued_immediate"`
}

type productDTO struct {
	ID              int64           `json:"id"`
	SourceID        int64           `json:"source_id"`
	ExternalID      string          `json:"external_id"`
	Name            string          `json:"name"`
	Slug            string          `json:"slug"`
	OrderURL        string          `json:"order_url"`
	PriceRaw        string          `json:"price_raw"`
	PriceMinor      *int64          `json:"price_minor"`
	Currency        string          `json:"currency"`
	CycleRaw        string          `json:"cycle_raw"`
	Cycle           string          `json:"cycle"`
	LocationDisplay string          `json:"location_display"`
	LocationKey     string          `json:"location_key"`
	RAMMB           *int            `json:"ram_mb"`
	Cores           *int            `json:"cores"`
	DiskGB          *int            `json:"disk_gb"`
	CPUText         string          `json:"cpu_text"`
	RAMText         string          `json:"ram_text"`
	DiskText        string          `json:"disk_text"`
	BandwidthText   string          `json:"bandwidth_text"`
	Features        []model.Feature `json:"features"`
	Notes           []string        `json:"notes"`
	StockState      string          `json:"stock_state"`
	Qty             *int            `json:"qty"`
	QtyRaw          string          `json:"qty_raw"`
	ParseReason     string          `json:"parse_reason"`
	LastNumericQty  *int            `json:"last_numeric_qty"`
	Presence        string          `json:"presence"`
	IdentitySuspect bool            `json:"identity_suspect"`
	Stale           bool            `json:"stale"`
	FirstSeenAt     string          `json:"first_seen_at"`
	LastSeenAt      string          `json:"last_seen_at"`
	ChangedAt       string          `json:"changed_at"`
	Revision        int64           `json:"revision"`
	Watch           watchDTO        `json:"watch"`
}

type statsDTO struct {
	Total      int `json:"total"`
	InStock    int `json:"in_stock"`
	OutOfStock int `json:"out_of_stock"`
	Unmetered  int `json:"unmetered"`
	Unknown    int `json:"unknown"`
	Watched    int `json:"watched"`
}

type productsResponse struct {
	LatestErrorLogID int64        `json:"latest_error_log_id"`
	ServerTime       string       `json:"server_time"`
	SMTPConfigured   bool         `json:"smtp_configured"`
	Source           sourceDTO    `json:"source"`
	Stats            statsDTO     `json:"stats"`
	Products         []productDTO `json:"products"`
}

type eventDTO struct {
	ID              int64           `json:"id"`
	ProductID       int64           `json:"product_id"`
	ExternalID      string          `json:"external_id"`
	ProductName     string          `json:"product_name"`
	LocationDisplay string          `json:"location_display"`
	LocationKey     string          `json:"location_key"`
	Revision        int64           `json:"revision"`
	Kind            string          `json:"kind"`
	Before          json.RawMessage `json:"before"`
	After           json.RawMessage `json:"after"`
	ObservedAt      string          `json:"observed_at"`
}

type eventsResponse struct {
	*store.PageInfo
	Events     []eventDTO `json:"events"`
	NextCursor string     `json:"next_cursor"`
}

type refreshResponse struct {
	RunID  string `json:"run_id"`
	Status string `json:"status"`
}

type testEmailResponse struct {
	OK        bool   `json:"ok"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
}

type notificationDTO struct {
	ID               int64   `json:"id"`
	Category         string  `json:"category"`
	Subject          string  `json:"subject"`
	RecipientsMasked string  `json:"recipients_masked"`
	Status           string  `json:"status"`
	Attempts         int     `json:"attempts"`
	LastError        string  `json:"last_error"`
	CreatedAt        string  `json:"created_at"`
	AcceptedAt       *string `json:"accepted_at"`
	CanRetry         bool    `json:"can_retry"`
}

type notificationsResponse struct {
	*store.PageInfo
	Notifications []notificationDTO `json:"notifications"`
}

type notificationResponse struct {
	Notification notificationDTO `json:"notification"`
}

func toSourceDTO(src model.Source, hl model.HostLimit, nowMs int64) sourceDTO {
	stale := model.IsSourceStale(src, nowMs)
	dto := sourceDTO{
		ID:                  src.ID,
		URL:                 src.URL,
		Host:                src.Host,
		Title:               src.Title,
		Enabled:             src.Enabled,
		IntervalS:           src.IntervalS,
		PausedReason:        src.PausedReason,
		Health:              sourceHealth(src, hl, stale),
		Stale:               stale,
		LastAttemptAt:       model.FormatRFC3339Ptr(src.LastAttemptAt),
		LastValidatedAt:     model.FormatRFC3339Ptr(src.LastValidatedAt),
		LastBodyAt:          model.FormatRFC3339Ptr(src.LastBodyAt),
		NextDueAt:           model.FormatRFC3339Ms(src.NextDueAt),
		LastHTTP:            src.LastHTTP,
		LastError:           src.LastError,
		ConsecutiveFailures: src.ConsecutiveFailures,
		LastValidCount:      src.LastValidCount,
		HostPausedReason:    hl.PausedReason,
	}
	if hl.NotBefore > 0 {
		nb := model.FormatRFC3339Ms(hl.NotBefore)
		dto.HostNotBefore = &nb
	}
	return dto
}

func sourceHealth(src model.Source, hl model.HostLimit, stale bool) string {
	switch {
	case !src.Enabled:
		return "disabled"
	case src.PausedReason != "" || hl.PausedReason != "":
		return "paused"
	case src.ConsecutiveFailures > 0:
		return "backing_off"
	case stale:
		return "stale"
	default:
		return "healthy"
	}
}

func defaultWatchDTO() watchDTO {
	return watchDTO{
		RuleID:        0,
		Enabled:       false,
		MinQty:        1,
		NotifyCurrent: true,
		CooldownS:     1800,
	}
}

func watchDTOFromRule(r model.WatchRule) watchDTO {
	return watchDTO{
		RuleID:          r.ID,
		Enabled:         r.Enabled,
		MinQty:          r.MinQty,
		NotifyCurrent:   r.NotifyCurrent,
		NotifyIncrease:  r.NotifyIncrease,
		NotifySoldOut:   r.NotifySoldOut,
		NotifyUnmetered: r.NotifyUnmetered,
		CooldownS:       r.CooldownS,
	}
}

func extractFeatureTexts(features []model.Feature) (cpu, ram, disk, bandwidth string) {
	for _, f := range features {
		label := strings.ToLower(strings.TrimSpace(f.Label))
		switch label {
		case "cpu":
			if cpu == "" {
				cpu = f.Value
			}
		case "ram":
			if ram == "" {
				ram = f.Value
			}
		case "hard drive", "disk", "storage":
			if disk == "" {
				disk = f.Value
			}
		case "bandwidth", "traffic":
			if bandwidth == "" {
				bandwidth = f.Value
			}
		}
	}
	return cpu, ram, disk, bandwidth
}

func toProductDTO(it store.ProductWithWatch, stale bool) productDTO {
	cpu, ram, disk, bandwidth := extractFeatureTexts(it.Features)
	features := it.Features
	if features == nil {
		features = []model.Feature{}
	}
	notes := it.Notes
	if notes == nil {
		notes = []string{}
	}
	w := defaultWatchDTO()
	if it.Watch != nil {
		w = watchDTOFromRule(*it.Watch)
	}
	return productDTO{
		ID:              it.ID,
		SourceID:        it.SourceID,
		ExternalID:      it.ExternalID,
		Name:            it.Name,
		Slug:            it.Slug,
		OrderURL:        it.OrderURL,
		PriceRaw:        it.PriceRaw,
		PriceMinor:      it.PriceMinor,
		Currency:        it.Currency,
		CycleRaw:        it.CycleRaw,
		Cycle:           it.Cycle,
		LocationDisplay: it.LocationDisplay,
		LocationKey:     it.LocationKey,
		RAMMB:           it.RAMMB,
		Cores:           it.Cores,
		DiskGB:          it.DiskGB,
		CPUText:         cpu,
		RAMText:         ram,
		DiskText:        disk,
		BandwidthText:   bandwidth,
		Features:        features,
		Notes:           notes,
		StockState:      it.StockState,
		Qty:             it.Qty,
		QtyRaw:          it.QtyRaw,
		ParseReason:     it.ParseReason,
		LastNumericQty:  it.LastNumericQty,
		Presence:        it.Presence,
		IdentitySuspect: it.IdentitySuspect,
		Stale:           stale,
		FirstSeenAt:     model.FormatRFC3339Ms(it.FirstSeenAt),
		LastSeenAt:      model.FormatRFC3339Ms(it.LastSeenAt),
		ChangedAt:       model.FormatRFC3339Ms(it.ChangedAt),
		Revision:        it.Revision,
		Watch:           w,
	}
}

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	nowMs := s.now().UnixMilli()
	sources, err := s.st.ListSources(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load sources")
		return
	}
	out := make([]sourceDTO, 0, len(sources))
	for _, src := range sources {
		hl, err := s.st.GetHostLimit(ctx, src.Host)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "cannot load source state")
			return
		}
		out = append(out, toSourceDTO(src, hl, nowMs))
	}
	writeJSON(w, http.StatusOK, sourcesResponse{Sources: out})
}

type patchSourceInput struct {
	Enabled   *bool `json:"enabled"`
	IntervalS *int  `json:"interval_s"`
}

func (s *Server) handlePatchSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid source id")
		return
	}
	var in patchSourceInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeError(w, err)
		return
	}
	src, err := s.st.GetSource(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "source not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load source")
		return
	}
	enabled, intervalS := src.Enabled, src.IntervalS
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.IntervalS != nil {
		if *in.IntervalS < config.MinIntervalSeconds || *in.IntervalS > config.MaxIntervalSeconds {
			writeError(w, http.StatusBadRequest, "interval_s must be between 30 and 3600")
			return
		}
		intervalS = *in.IntervalS
	}
	if err := s.st.UpdateSourceConfig(ctx, id, enabled, intervalS); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "source not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot update source")
		return
	}
	src.Enabled, src.IntervalS = enabled, intervalS
	hl, err := s.st.GetHostLimit(ctx, src.Host)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load source state")
		return
	}
	if s.log != nil {
		s.log.Info(ctx, model.LogModSystem, "已更新采集源设置", syslog.BuildDetailV1(
			"system.source_updated", "settings", "", "", "",
			map[string]any{"source_id": id, "enabled": enabled, "interval_s": intervalS},
		))
	}
	writeJSON(w, http.StatusOK, sourceResponse{Source: toSourceDTO(src, hl, s.now().UnixMilli())})
}

func (s *Server) handleRefreshSource(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid source id")
		return
	}
	if s.col == nil {
		writeError(w, http.StatusServiceUnavailable, "collector unavailable")
		return
	}
	runID, retryAt, err := s.col.TriggerManualRefresh(r.Context(), id)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, refreshResponse{RunID: runID, Status: "running"})
	case errors.Is(err, collector.ErrSourceNotFound):
		writeError(w, http.StatusNotFound, "source not found")
	case errors.Is(err, collector.ErrSourcePaused):
		writeError(w, http.StatusConflict, "source or host paused")
	case errors.Is(err, collector.ErrRateLimited):
		if retryAt == nil {
			t := s.now().Add(30 * time.Second)
			retryAt = &t
		}
		writeRefreshRateLimited(w, s.now(), *retryAt)
	default:
		writeError(w, http.StatusInternalServerError, "cannot trigger refresh")
	}
}

type refreshRateLimitResponse struct {
	Error             string `json:"error"`
	RetryAfter        string `json:"retry_after"`
	RetryAfterSeconds int    `json:"retry_after_seconds"`
}

func writeRefreshRateLimited(w http.ResponseWriter, now, until time.Time) {
	secs := int(math.Ceil(until.Sub(now).Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, refreshRateLimitResponse{
		Error:             "刷新冷却中，请稍后再试",
		RetryAfter:        until.UTC().Format(time.RFC3339),
		RetryAfterSeconds: secs,
	})
}

type fetchRunDTO struct {
	ID          string  `json:"id"`
	SourceID    int64   `json:"source_id"`
	Trigger     string  `json:"trigger"`
	StartedAt   string  `json:"started_at"`
	FinishedAt  *string `json:"finished_at"`
	HTTPStatus  *int    `json:"http_status"`
	Outcome     string  `json:"outcome"`
	ParsedCount int     `json:"parsed_count"`
	ErrorText   string  `json:"error_text"`
}

type fetchRunResponse struct {
	Run fetchRunDTO `json:"run"`
}

func toFetchRunDTO(r model.FetchRun) fetchRunDTO {
	return fetchRunDTO{
		ID:          r.ID,
		SourceID:    r.SourceID,
		Trigger:     r.Trigger,
		StartedAt:   model.FormatRFC3339Ms(r.StartedAt),
		FinishedAt:  model.FormatRFC3339Ptr(r.FinishedAt),
		HTTPStatus:  r.HTTPStatus,
		Outcome:     r.Outcome,
		ParsedCount: r.ParsedCount,
		ErrorText:   r.ErrorText,
	}
}

func (s *Server) handleGetFetchRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid source id")
		return
	}
	runID := strings.TrimSpace(r.PathValue("run_id"))
	if runID == "" {
		writeError(w, http.StatusBadRequest, "invalid run id")
		return
	}
	run, err := s.st.GetFetchRun(ctx, id, runID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "fetch run not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load fetch run")
		return
	}
	writeJSON(w, http.StatusOK, fetchRunResponse{Run: toFetchRunDTO(run)})
}

func (s *Server) handleResumeSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid source id")
		return
	}
	if s.col == nil {
		writeError(w, http.StatusServiceUnavailable, "collector unavailable")
		return
	}
	src, err := s.col.ResumeSource(ctx, id)
	if errors.Is(err, collector.ErrSourceNotFound) || errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "source not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot resume source")
		return
	}
	hl, err := s.st.GetHostLimit(ctx, src.Host)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load source state")
		return
	}
	if s.log != nil {
		s.log.Info(ctx, model.LogModCollector, "已恢复采集源监控", syslog.BuildDetailV1(
			"collector.source_resumed", "settings", "", "", "",
			map[string]any{"source_id": id, "enabled": src.Enabled},
		))
	}
	writeJSON(w, http.StatusOK, sourceResponse{Source: toSourceDTO(src, hl, s.now().UnixMilli())})
}

func (s *Server) handleListProducts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.now()
	nowMs := now.UnixMilli()

	sources, err := s.st.ListSources(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load sources")
		return
	}
	if len(sources) == 0 {
		writeError(w, http.StatusInternalServerError, "no source configured")
		return
	}
	src := sources[0]
	hl, err := s.st.GetHostLimit(ctx, src.Host)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load source state")
		return
	}
	items, err := s.st.ListProductsWithWatch(ctx, src.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load products")
		return
	}

	stale := model.IsSourceStale(src, nowMs)
	source := toSourceDTO(src, hl, nowMs)
	stats := statsDTO{}
	products := make([]productDTO, 0, len(items))
	for _, it := range items {
		if it.Watch != nil && it.Watch.Enabled {
			stats.Watched++
		}
		if it.Presence == model.PresenceActive {
			stats.Total++
			switch it.StockState {
			case model.StockStateInStock:
				stats.InStock++
			case model.StockStateOutOfStock:
				stats.OutOfStock++
			case model.StockStateUnmetered:
				stats.Unmetered++
			case model.StockStateUnknown:
				stats.Unknown++
			}
		}
		products = append(products, toProductDTO(it, stale))
	}

	latestErrorID, err := s.st.LatestErrorLogID(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load error watermark")
		return
	}
	resp := productsResponse{
		LatestErrorLogID: latestErrorID,
		ServerTime:       "",
		SMTPConfigured:   s.mailer != nil && s.mailer.IsConfigured(ctx),
		Source:           source,
		Stats:            stats,
		Products:         products,
	}
	canonical, err := json.Marshal(resp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot encode response")
		return
	}
	sum := sha256.Sum256(canonical)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	resp.ServerTime = now.UTC().Format(time.RFC3339)
	writeJSON(w, http.StatusOK, resp)
}

func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		if p == "*" {
			return true
		}
		p = strings.TrimPrefix(p, "W/")
		if p == etag {
			return true
		}
	}
	return false
}

func (s *Server) handlePutWatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid product id")
		return
	}
	var in watch.DirectWatchInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeError(w, err)
		return
	}
	if in.MinQty < 1 || in.CooldownS < 0 {
		writeError(w, http.StatusBadRequest, "min_qty must be positive and cooldown_s non-negative")
		return
	}
	if s.eng == nil {
		writeError(w, http.StatusServiceUnavailable, "watch engine unavailable")
		return
	}
	rule, enqueued, err := s.eng.UpsertDirectWatch(ctx, id, in)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "product not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot save watch rule")
		return
	}
	if s.log != nil {
		enqueuedCount := 0
		if enqueued {
			enqueuedCount = 1
		}
		s.log.Info(ctx, model.LogModWatch, "已更新监控规则", syslog.BuildDetailV1(
			"watch.rule_updated", "settings", "", "", "",
			map[string]any{
				"product_id":       id,
				"rule_id":          rule.ID,
				"enabled":          rule.Enabled,
				"min_qty":          rule.MinQty,
				"cooldown_s":       rule.CooldownS,
				"notify_current":   rule.NotifyCurrent,
				"notify_sold_out":  rule.NotifySoldOut,
				"notify_increase":  rule.NotifyIncrease,
				"notify_unmetered": rule.NotifyUnmetered,
				"enqueued_count":   enqueuedCount,
			},
		))
	}
	writeJSON(w, http.StatusOK, putWatchResponse{Watch: watchDTOFromRule(rule), EnqueuedImmediate: enqueued})
}

type putWatchBatchRequest struct {
	Mode            string  `json:"mode"`
	ProductIDs      []int64 `json:"product_ids"`
	Enabled         *bool   `json:"enabled"`
	MinQty          *int    `json:"min_qty"`
	NotifyCurrent   *bool   `json:"notify_current"`
	NotifyIncrease  *bool   `json:"notify_increase"`
	NotifySoldOut   *bool   `json:"notify_sold_out"`
	NotifyUnmetered *bool   `json:"notify_unmetered"`
	CooldownS       *int    `json:"cooldown_s"`
}

type batchWatchDTO struct {
	ProductID int64    `json:"product_id"`
	Watch     watchDTO `json:"watch"`
}

type putWatchBatchResponse struct {
	UpdatedCount           int             `json:"updated_count"`
	EnqueuedImmediateCount int             `json:"enqueued_immediate_count"`
	Watches                []batchWatchDTO `json:"watches"`
}

func (s *Server) handlePutWatchBatch(w http.ResponseWriter, r *http.Request) {
	var req putWatchBatchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	in := watch.DirectWatchInput{Enabled: *req.Enabled}
	if req.Mode == "overwrite" {
		if req.MinQty == nil || req.CooldownS == nil || req.NotifyCurrent == nil || req.NotifyIncrease == nil ||
			req.NotifySoldOut == nil || req.NotifyUnmetered == nil {
			writeError(w, http.StatusBadRequest, "overwrite requires all watch settings")
			return
		}
		in.MinQty, in.CooldownS = *req.MinQty, *req.CooldownS
		in.NotifyCurrent, in.NotifyIncrease = *req.NotifyCurrent, *req.NotifyIncrease
		in.NotifySoldOut, in.NotifyUnmetered = *req.NotifySoldOut, *req.NotifyUnmetered
	}
	if s.eng == nil {
		writeError(w, http.StatusServiceUnavailable, "watch engine unavailable")
		return
	}
	ctx := r.Context()
	rules, enqueued, err := s.eng.BatchDirectWatches(ctx, req.ProductIDs, req.Mode, in)
	if err != nil {
		switch {
		case errors.Is(err, watch.ErrInvalidWatchBatch):
			writeError(w, http.StatusBadRequest, "invalid watch batch")
		case errors.Is(err, watch.ErrWatchProductMissing):
			writeError(w, http.StatusBadRequest, "product not found")
		default:
			writeError(w, http.StatusInternalServerError, "cannot save watch rules")
		}
		return
	}
	if s.log != nil {
		s.log.Info(ctx, model.LogModWatch, "已批量更新监控规则", syslog.BuildDetailV1(
			"watch.batch_updated", "settings", "", "", "", map[string]any{
				"mode": req.Mode, "enabled": in.Enabled, "total_count": len(rules),
				"updated_count": len(rules), "enqueued_immediate_count": enqueued,
			}))
	}
	resp := putWatchBatchResponse{
		UpdatedCount: len(rules), EnqueuedImmediateCount: enqueued, Watches: make([]batchWatchDTO, len(rules)),
	}
	for i, rule := range rules {
		resp.Watches[i] = batchWatchDTO{ProductID: *rule.ProductID, Watch: watchDTOFromRule(rule)}
	}
	writeJSON(w, http.StatusOK, resp)
}

func rawJSONOrNull(raw string) json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return json.RawMessage("null")
	}
	return json.RawMessage(trimmed)
}

func toEventDTO(e model.StockEvent) eventDTO {
	return eventDTO{
		ID:              e.ID,
		ProductID:       e.ProductID,
		ExternalID:      e.ExternalID,
		ProductName:     e.ProductName,
		LocationDisplay: e.LocationDisplay,
		LocationKey:     e.LocationKey,
		Revision:        e.Revision,
		Kind:            e.Kind,
		Before:          rawJSONOrNull(e.BeforeJSON),
		After:           rawJSONOrNull(e.AfterJSON),
		ObservedAt:      model.FormatRFC3339Ms(e.ObservedAt),
	}
}

// A nil request selects the v1.2 cursor/limit contract.
func parsePage(w http.ResponseWriter, q url.Values) (*store.PageRequest, bool) {
	if !q.Has("page") && !q.Has("page_size") {
		return nil, true
	}
	req := &store.PageRequest{Page: 1, PageSize: model.DefaultPageSize}
	if q.Has("page") {
		n, err := strconv.ParseUint(q.Get("page"), 10, strconv.IntSize-1)
		if err != nil || n == 0 {
			writeError(w, http.StatusBadRequest, "invalid page")
			return nil, false
		}
		req.Page = int(n)
	}
	if q.Has("page_size") {
		raw := q.Get("page_size")
		if raw == "all" {
			raw = "0"
		}
		size, err := strconv.Atoi(raw)
		if err != nil || strconv.Itoa(size) != raw || !model.ValidPageSize(size) {
			writeError(w, http.StatusBadRequest, "invalid page_size")
			return nil, false
		}
		req.PageSize = size
	}
	return req, true
}

func legacyListLimit(w http.ResponseWriter, q url.Values) (int, bool) {
	raw := q.Get("limit")
	if raw == "" {
		return 50, true
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 {
		writeError(w, http.StatusBadRequest, "invalid limit")
		return 0, false
	}
	return min(limit, 200), true
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	var productID int64
	if raw := q.Get("product_id"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			writeError(w, http.StatusBadRequest, "invalid product_id")
			return
		}
		productID = v
	}
	f := store.EventFilter{ProductID: productID, Kind: q.Get("kind"), Location: q.Get("location"), Query: strings.TrimSpace(q.Get("q"))}
	if utf8.RuneCountInString(f.Query) > 100 {
		writeError(w, http.StatusBadRequest, "q too long")
		return
	}
	page, ok := parsePage(w, q)
	if !ok {
		return
	}
	var items []model.StockEvent
	var resp eventsResponse
	var err error
	if page != nil {
		items, resp.PageInfo, err = s.st.ListEventsPage(ctx, f, *page)
	} else {
		var cursor int64
		if raw := q.Get("cursor"); raw != "" {
			cursor, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || cursor < 0 {
				writeError(w, http.StatusBadRequest, "invalid cursor")
				return
			}
		}
		limit, ok := legacyListLimit(w, q)
		if !ok {
			return
		}
		items, err = s.st.ListFilteredEvents(ctx, f, cursor, limit+1)
		if len(items) > limit {
			items = items[:limit]
			resp.NextCursor = strconv.FormatInt(items[len(items)-1].ID, 10)
		}
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load events")
		return
	}
	resp.Events = make([]eventDTO, 0, len(items))
	for _, e := range items {
		resp.Events = append(resp.Events, toEventDTO(e))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetSMTP(w http.ResponseWriter, r *http.Request) {
	if s.mailer == nil {
		writeError(w, http.StatusServiceUnavailable, "mailer unavailable")
		return
	}
	dto, err := s.mailer.GetSMTPSettingsDTO(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load SMTP settings")
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handlePutSMTP(w http.ResponseWriter, r *http.Request) {
	if s.mailer == nil {
		writeError(w, http.StatusServiceUnavailable, "mailer unavailable")
		return
	}
	var in notify.SaveSMTPInput
	if err := decodeMailRequest(w, r, &in, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	dto, err := s.mailer.SaveSMTPSettings(r.Context(), in)
	if err != nil {
		writeMailError(w, err)
		return
	}
	if s.log != nil {
		s.log.Info(r.Context(), model.LogModNotify, "已更新 SMTP 发信设置", syslog.BuildDetailV1(
			"notify.smtp_updated", "settings", "", "", "",
			map[string]any{"enabled": dto.Configured},
		))
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleTestSMTP(w http.ResponseWriter, r *http.Request) {
	if s.mailer == nil {
		writeError(w, http.StatusServiceUnavailable, "mailer unavailable")
		return
	}
	var req struct {
		Template string `json:"template"`
	}
	req.Template = "test"
	if err := decodeMailRequest(w, r, &req, true); err != nil {
		writeDecodeError(w, err)
		return
	}
	elapsedMS, retryAt, err := s.mailer.SendTestEmail(r.Context(), req.Template)
	if err == nil {
		writeJSON(w, http.StatusOK, testEmailResponse{
			OK:        true,
			ElapsedMS: elapsedMS,
			Message:   "测试邮件已由 SMTP 服务器接收，请检查收件箱及垃圾箱。",
		})
		return
	}
	if errors.Is(err, notify.ErrTestRateLimited) {
		now := s.now()
		seconds := max(1, int(math.Ceil(retryAt.Sub(now).Seconds())))
		writeRateLimited(w, now, *retryAt, "测试发信冷却中，请在 "+strconv.Itoa(seconds)+" 秒后重试")
		return
	}
	if errors.Is(err, notify.ErrInvalidTemplate) || errors.Is(err, notify.ErrSettingsStorage) {
		writeMailError(w, err)
		return
	}
	status := http.StatusBadGateway
	if errors.Is(err, notify.ErrNotConfigured) || err.Error() == notify.ErrNotConfigured.Error() || strings.Contains(err.Error(), "无法解密 SMTP 密码") {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, testEmailResponse{OK: false, ElapsedMS: elapsedMS, Error: err.Error()})
}

func toNotificationDTO(n model.NotificationLog) notificationDTO {
	return notificationDTO{
		ID:               n.ID,
		Category:         n.Category,
		Subject:          n.Subject,
		RecipientsMasked: n.RecipientsMasked,
		Status:           n.Status,
		Attempts:         n.Attempts,
		LastError:        n.LastError,
		CreatedAt:        model.FormatRFC3339Ms(n.CreatedAt),
		AcceptedAt:       model.FormatRFC3339Ptr(n.AcceptedAt),
		CanRetry:         n.Status == model.NotifStatusFailed || n.Status == model.NotifStatusDeliveryUncertain,
	}
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	page, ok := parsePage(w, q)
	if !ok {
		return
	}
	var items []model.NotificationLog
	var info *store.PageInfo
	var err error
	if page != nil {
		items, info, err = s.st.ListNotificationsPage(ctx, q.Get("category"), q.Get("status"), *page)
	} else {
		limit, ok := legacyListLimit(w, q)
		if !ok {
			return
		}
		items, err = s.st.ListNotifications(ctx, q.Get("category"), q.Get("status"), limit)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load notifications")
		return
	}
	out := make([]notificationDTO, 0, len(items))
	for _, n := range items {
		out = append(out, toNotificationDTO(n))
	}
	writeJSON(w, http.StatusOK, notificationsResponse{PageInfo: info, Notifications: out})
}

func (s *Server) handleRetryNotification(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid notification id")
		return
	}
	err := s.st.RetryNotification(ctx, id, s.now().UnixMilli())
	if errors.Is(err, sql.ErrNoRows) {
		if _, getErr := s.st.GetNotification(ctx, id); errors.Is(getErr, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "notification not found")
		} else if getErr != nil {
			writeError(w, http.StatusInternalServerError, "cannot load notification")
		} else {
			writeError(w, http.StatusConflict, "notification is not retryable")
		}
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot retry notification")
		return
	}
	if s.mailer != nil {
		s.mailer.Wake()
	}
	n, err := s.st.GetNotification(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load notification")
		return
	}
	writeJSON(w, http.StatusOK, notificationResponse{Notification: toNotificationDTO(n)})
}

type proxyDTO struct {
	ID                  int64   `json:"id"`
	Name                string  `json:"name"`
	Scheme              string  `json:"scheme"`
	Host                string  `json:"host"`
	Port                int     `json:"port"`
	Username            string  `json:"username"`
	PasswordSet         bool    `json:"password_set"`
	Enabled             bool    `json:"enabled"`
	LastTestStatus      string  `json:"last_test_status"`
	LastTestHTTP        *int    `json:"last_test_http"`
	LastTestMS          *int64  `json:"last_test_ms"`
	LastTestError       string  `json:"last_test_error"`
	LastTestAt          *string `json:"last_test_at"`
	LastExitIP          *string `json:"last_exit_ip"`
	LastExitCountry     *string `json:"last_exit_country"`
	LastExitCountryCode *string `json:"last_exit_country_code"`
	LastExitRegion      *string `json:"last_exit_region"`
	LastExitCity        *string `json:"last_exit_city"`
	LastTestStage       string  `json:"last_test_stage"`
	CreatedAt           string  `json:"created_at"`
	UpdatedAt           string  `json:"updated_at"`
}

type proxyPolicyDTO struct {
	SMTPUseProxy bool `json:"smtp_use_proxy"`
}

type proxiesResponse struct {
	Proxies     []proxyDTO     `json:"proxies"`
	Policy      proxyPolicyDTO `json:"policy"`
	ActiveCount int            `json:"active_count"`
}

type proxyResponse struct {
	Proxy       proxyDTO `json:"proxy"`
	ActiveCount int      `json:"active_count"`
}

type proxyDeleteResponse struct {
	Deleted     bool `json:"deleted"`
	ActiveCount int  `json:"active_count"`
}

type proxyPolicyResponse struct {
	Policy proxyPolicyDTO `json:"policy"`
}

type proxyTestResponse struct {
	OK              bool      `json:"ok"`
	HTTPStatus      *int      `json:"http_status"`
	ElapsedMS       int64     `json:"elapsed_ms"`
	Error           string    `json:"error"`
	Stage           string    `json:"stage"`
	ErrorCode       string    `json:"error_code"`
	Hint            string    `json:"hint"`
	DialMS          *int64    `json:"dial_ms"`
	ExitIP          *string   `json:"exit_ip"`
	ExitCountry     *string   `json:"exit_country"`
	ExitCountryCode *string   `json:"exit_country_code"`
	ExitRegion      *string   `json:"exit_region"`
	ExitCity        *string   `json:"exit_city"`
	GeoStatus       string    `json:"geo_status"`
	GeoElapsedMS    *int64    `json:"geo_elapsed_ms"`
	SaveStatus      string    `json:"save_status"`
	Proxy           *proxyDTO `json:"proxy"`
}

type proxyTestRateLimitResponse struct {
	Error             string `json:"error"`
	RetryAfterSeconds int    `json:"retry_after_seconds"`
}

type batchProxyItemDTO struct {
	ProxyID int64                 `json:"proxy_id"`
	Result  model.ProxyTestResult `json:"result"`
	Proxy   *proxyDTO             `json:"proxy"`
}

type batchProxyResponse struct {
	Total     int                 `json:"total"`
	OKCount   int                 `json:"ok_count"`
	FailCount int                 `json:"fail_count"`
	ElapsedMS int64               `json:"elapsed_ms"`
	Results   []batchProxyItemDTO `json:"results"`
}

func toProxyDTO(p model.Proxy) proxyDTO {
	return proxyDTO{
		ID:                  p.ID,
		Name:                p.Name,
		Scheme:              p.Scheme,
		Host:                p.Host,
		Port:                p.Port,
		Username:            p.Username,
		PasswordSet:         p.PasswordEnc != "",
		Enabled:             p.Enabled,
		LastTestStatus:      p.LastTestStatus,
		LastTestHTTP:        p.LastTestHTTP,
		LastTestMS:          p.LastTestMS,
		LastTestError:       p.LastTestError,
		LastTestAt:          model.FormatRFC3339Ptr(p.LastTestAt),
		LastExitIP:          p.LastExitIP,
		LastExitCountry:     p.LastExitCountry,
		LastExitCountryCode: p.LastExitCountryCode,
		LastExitRegion:      p.LastExitRegion,
		LastExitCity:        p.LastExitCity,
		LastTestStage:       p.LastTestStage,
		CreatedAt:           model.FormatRFC3339Ms(p.CreatedAt),
		UpdatedAt:           model.FormatRFC3339Ms(p.UpdatedAt),
	}
}

func toProxyTestResponse(res model.ProxyTestResult, proxy *proxyDTO) proxyTestResponse {
	return proxyTestResponse{
		OK:              res.OK,
		HTTPStatus:      res.HTTPStatus,
		ElapsedMS:       res.ElapsedMS,
		Error:           res.Error,
		Stage:           res.Stage,
		ErrorCode:       res.ErrorCode,
		Hint:            res.Hint,
		DialMS:          res.DialMS,
		ExitIP:          res.ExitIP,
		ExitCountry:     res.ExitCountry,
		ExitCountryCode: res.ExitCountryCode,
		ExitRegion:      res.ExitRegion,
		ExitCity:        res.ExitCity,
		GeoStatus:       res.GeoStatus,
		GeoElapsedMS:    res.GeoElapsedMS,
		SaveStatus:      res.SaveStatus,
		Proxy:           proxy,
	}
}

type proxyWriteRequest struct {
	Name          string `json:"name"`
	Scheme        string `json:"scheme"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password"`
	Enabled       *bool  `json:"enabled"`
}

func (req proxyWriteRequest) input(enabled bool) proxypool.Input {
	return proxypool.Input{
		Name:          req.Name,
		Scheme:        req.Scheme,
		Host:          req.Host,
		Port:          req.Port,
		Username:      req.Username,
		Password:      req.Password,
		ClearPassword: req.ClearPassword,
		Enabled:       enabled,
	}
}

type proxyTestInputRequest struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Scheme        string `json:"scheme"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password"`
	Enabled       *bool  `json:"enabled"`
}

func (req proxyTestInputRequest) input() proxypool.Input {
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	return proxypool.Input{
		Name:          req.Name,
		Scheme:        req.Scheme,
		Host:          req.Host,
		Port:          req.Port,
		Username:      req.Username,
		Password:      req.Password,
		ClearPassword: req.ClearPassword,
		Enabled:       enabled,
	}
}

func (s *Server) requirePool(w http.ResponseWriter) bool {
	if s.pool == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy pool unavailable")
		return false
	}
	return true
}

func writeProxyTestRateLimited(w http.ResponseWriter, rle *proxypool.RateLimitError) {
	secs := int(math.Ceil(rle.RetryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, proxyTestRateLimitResponse{
		Error:             "代理测试冷却中，请稍后再试",
		RetryAfterSeconds: secs,
	})
}

func writeBatchTestRateLimited(w http.ResponseWriter, rle *proxypool.RateLimitError) {
	secs := int(math.Ceil(rle.RetryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, proxyTestRateLimitResponse{
		Error:             "批量测试冷却中或另一批测试正在进行，请稍后再试",
		RetryAfterSeconds: secs,
	})
}

func (s *Server) handleListProxies(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	ctx := r.Context()
	proxies, err := s.pool.List(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load proxies")
		return
	}
	policy, err := s.pool.Policy(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load proxy policy")
		return
	}
	active, err := s.pool.ActiveCount(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot count proxies")
		return
	}
	out := make([]proxyDTO, 0, len(proxies))
	for _, p := range proxies {
		out = append(out, toProxyDTO(p))
	}
	writeJSON(w, http.StatusOK, proxiesResponse{
		Proxies:     out,
		Policy:      proxyPolicyDTO{SMTPUseProxy: policy.SMTPUseProxy},
		ActiveCount: active,
	})
}

func (s *Server) handleCreateProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	var req proxyWriteRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	ctx := r.Context()
	p, err := s.pool.Create(ctx, req.input(enabled))
	if err != nil {
		if errors.Is(err, proxypool.ErrInvalidInput) {
			writeError(w, http.StatusBadRequest, "invalid proxy configuration")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot create proxy")
		return
	}
	active, err := s.pool.ActiveCount(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot count proxies")
		return
	}
	writeJSON(w, http.StatusCreated, proxyResponse{Proxy: toProxyDTO(p), ActiveCount: active})
}

func (s *Server) handleUpdateProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid proxy id")
		return
	}
	var req proxyWriteRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	enabled := false
	if req.Enabled != nil {
		enabled = *req.Enabled
	} else if cur, err := s.st.GetProxy(ctx, id); err == nil {
		enabled = cur.Enabled
	}
	p, err := s.pool.Update(ctx, id, req.input(enabled))
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "proxy not found")
		case errors.Is(err, proxypool.ErrInvalidInput):
			writeError(w, http.StatusBadRequest, "invalid proxy configuration")
		default:
			writeError(w, http.StatusInternalServerError, "cannot update proxy")
		}
		return
	}
	active, err := s.pool.ActiveCount(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot count proxies")
		return
	}
	writeJSON(w, http.StatusOK, proxyResponse{Proxy: toProxyDTO(p), ActiveCount: active})
}

type proxyToggleRequest struct {
	Enabled *bool `json:"enabled"`
}

func (s *Server) handleToggleProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid proxy id")
		return
	}
	var req proxyToggleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	if err := s.pool.SetEnabled(ctx, id, *req.Enabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "proxy not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot update proxy")
		return
	}
	p, err := s.st.GetProxy(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "proxy not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot load proxy")
		return
	}
	active, err := s.pool.ActiveCount(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot count proxies")
		return
	}
	writeJSON(w, http.StatusOK, proxyResponse{Proxy: toProxyDTO(p), ActiveCount: active})
}

func (s *Server) handleDeleteProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid proxy id")
		return
	}
	if err := s.pool.Delete(ctx, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "proxy not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot delete proxy")
		return
	}
	active, err := s.pool.ActiveCount(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot count proxies")
		return
	}
	writeJSON(w, http.StatusOK, proxyDeleteResponse{Deleted: true, ActiveCount: active})
}

type proxyPolicyRequest struct {
	SMTPUseProxy *bool `json:"smtp_use_proxy"`
}

func (s *Server) handlePutProxyPolicy(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	var req proxyPolicyRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.SMTPUseProxy == nil {
		writeError(w, http.StatusBadRequest, "smtp_use_proxy is required")
		return
	}
	if err := s.pool.SavePolicy(r.Context(), model.ProxyPolicy{SMTPUseProxy: *req.SMTPUseProxy}); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save proxy policy")
		return
	}
	writeJSON(w, http.StatusOK, proxyPolicyResponse{Policy: proxyPolicyDTO{SMTPUseProxy: *req.SMTPUseProxy}})
}

func (s *Server) handleTestSavedProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	ctx := r.Context()
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid proxy id")
		return
	}
	res, p, err := s.pool.TestSaved(ctx, id)
	if err != nil {
		var rle *proxypool.RateLimitError
		switch {
		case errors.As(err, &rle):
			writeProxyTestRateLimited(w, rle)
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "proxy not found")
		case errors.Is(err, proxypool.ErrProxyBusy), errors.Is(err, proxypool.ErrProxyConflict):
			writeError(w, http.StatusConflict, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "cannot test proxy")
		}
		return
	}
	dto := toProxyDTO(p)
	writeJSON(w, http.StatusOK, toProxyTestResponse(res, &dto))
}

func (s *Server) handleTestProxyInput(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	var req proxyTestInputRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	res, err := s.pool.TestInput(r.Context(), req.ID, req.input())
	if err != nil {
		var rle *proxypool.RateLimitError
		switch {
		case errors.As(err, &rle):
			writeProxyTestRateLimited(w, rle)
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "proxy not found")
		case errors.Is(err, proxypool.ErrInvalidInput):
			writeError(w, http.StatusBadRequest, "invalid proxy configuration")
		case errors.Is(err, proxypool.ErrProxyBusy), errors.Is(err, proxypool.ErrProxyConflict):
			writeError(w, http.StatusConflict, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "cannot test proxy")
		}
		return
	}
	writeJSON(w, http.StatusOK, toProxyTestResponse(res, nil))
}

// validateEmptyJSONObject accepts an empty body or a single empty JSON object.
func validateEmptyJSONObject(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] != '{' {
		return errors.New("request body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var dst struct{}
	if err := dec.Decode(&dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func (s *Server) handleTestAllProxies(w http.ResponseWriter, r *http.Request) {
	if !s.requirePool(w) {
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "批量测试不接受查询参数")
		return
	}
	if err := validateEmptyJSONObject(w, r); err != nil {
		writeDecodeError(w, err)
		return
	}
	// Batch tests may run for up to 45 seconds; extend the server's write
	// deadline for this authorized route before any response is written.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(48 * time.Second))

	batch, err := s.pool.TestAll(r.Context())
	if err != nil {
		var rle *proxypool.RateLimitError
		switch {
		case errors.As(err, &rle):
			writeBatchTestRateLimited(w, rle)
		case errors.Is(err, proxypool.ErrProxyBusy):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "批量测试超时，结果未确认，请刷新代理列表")
		default:
			writeError(w, http.StatusInternalServerError, "批量测试失败，结果未确认，请刷新代理列表")
		}
		return
	}
	results := make([]batchProxyItemDTO, 0, len(batch.Results))
	for _, item := range batch.Results {
		var proxy *proxyDTO
		if item.Proxy != nil {
			dto := toProxyDTO(*item.Proxy)
			proxy = &dto
		}
		results = append(results, batchProxyItemDTO{
			ProxyID: item.ProxyID,
			Result:  item.Result,
			Proxy:   proxy,
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	if batch.BatchID != "" {
		w.Header().Set("X-Proxy-Batch-ID", batch.BatchID)
	}
	writeJSON(w, http.StatusOK, batchProxyResponse{
		Total:     batch.Total,
		OKCount:   batch.OKCount,
		FailCount: batch.FailCount,
		ElapsedMS: batch.ElapsedMS,
		Results:   results,
	})
}

type systemLogDTO struct {
	ID        int64           `json:"id"`
	CreatedAt string          `json:"created_at"`
	Level     string          `json:"level"`
	Module    string          `json:"module"`
	Message   string          `json:"message"`
	Detail    json.RawMessage `json:"detail"`
}

type logsResponse struct {
	*store.PageInfo
	Logs         []systemLogDTO `json:"logs"`
	HasMore      bool           `json:"has_more"`
	NextBeforeID int64          `json:"next_before_id"`
}

var validLogModules = map[string]bool{
	model.LogModSystem:    true,
	model.LogModCollector: true,
	model.LogModProxy:     true,
	model.LogModWatch:     true,
	model.LogModNotify:    true,
	model.LogModAuth:      true,
}

func logDetailJSON(raw string) json.RawMessage {
	normalized := syslog.NormalizeDetailForAPI(raw)
	if normalized == nil {
		normalized = map[string]any{}
	}
	encoded, err := json.Marshal(normalized)
	if err != nil || len(encoded) == 0 || string(encoded) == "null" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(encoded)
}

func toSystemLogDTO(v model.SystemLog) systemLogDTO {
	return systemLogDTO{
		ID:        v.ID,
		CreatedAt: model.FormatRFC3339Ms(v.CreatedAt),
		Level:     v.Level,
		Module:    v.Module,
		Message:   v.Message,
		Detail:    logDetailJSON(v.DetailJSON),
	}
}

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	module := strings.TrimSpace(q.Get("module"))
	if module != "" && !validLogModules[module] {
		writeError(w, http.StatusBadRequest, "invalid module")
		return
	}
	level := strings.ToUpper(strings.TrimSpace(q.Get("level")))
	if level != "" && level != model.LogLevelInfo && level != model.LogLevelWarn && level != model.LogLevelError {
		writeError(w, http.StatusBadRequest, "invalid level")
		return
	}
	search := strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(search) > 128 {
		writeError(w, http.StatusBadRequest, "q too long")
		return
	}
	page, ok := parsePage(w, q)
	if !ok {
		return
	}
	f := store.SystemLogFilter{Module: module, Level: level, Query: search}
	var entries []model.SystemLog
	var info *store.PageInfo
	var hasMore bool
	var err error
	if page != nil {
		entries, info, err = s.st.ListSystemLogsPage(ctx, f, *page)
	} else {
		if raw := q.Get("before_id"); raw != "" {
			f.BeforeID, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || f.BeforeID <= 0 {
				writeError(w, http.StatusBadRequest, "invalid before_id")
				return
			}
		}
		f.Limit = 100
		if raw := q.Get("limit"); raw != "" {
			f.Limit, err = strconv.Atoi(raw)
			if err != nil || f.Limit < 1 || f.Limit > 200 {
				writeError(w, http.StatusBadRequest, "invalid limit")
				return
			}
		}
		entries, hasMore, err = s.st.ListSystemLogs(ctx, f)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load logs")
		return
	}
	out := make([]systemLogDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, toSystemLogDTO(e))
	}
	var nextBeforeID int64
	if hasMore && len(entries) > 0 {
		nextBeforeID = entries[len(entries)-1].ID
	}
	writeJSON(w, http.StatusOK, logsResponse{PageInfo: info, Logs: out, HasMore: hasMore, NextBeforeID: nextBeforeID})
}
