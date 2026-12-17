package model

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	DefaultSiteName = "GreenCloud"
	DefaultSiteTag  = "监控"
	DefaultRepoURL  = "https://github.com/FelixWorkHub/greencloud-monitor"
	DefaultPageSize = 20
	IconModePreset  = "preset"
	IconModeUpload  = "upload"
	IconShieldPulse = "shield_pulse"
	IconServerRack  = "server_rack"
	IconRadar       = "radar"
	IconTerminal    = "terminal"
	IconCloudBolt   = "cloud_bolt"
	IconGlobeRing   = "globe_ring"
	ProductViewList = "list"
	ProductViewCard = "card"
)

type GeneralSettings struct {
	SiteName           string `json:"site_name"`
	SiteTag            string `json:"site_tag"`
	IconMode           string `json:"icon_mode"`
	IconPreset         string `json:"icon_preset"`
	IconDataURL        string `json:"icon_data_url"`
	RepoURL            string `json:"repo_url"`
	DefaultPageSize    int    `json:"default_page_size"`
	DefaultProductView string `json:"default_product_view"`
}

func DefaultGeneralSettings() GeneralSettings {
	return GeneralSettings{
		SiteName: DefaultSiteName, SiteTag: DefaultSiteTag, RepoURL: DefaultRepoURL,
		IconMode: IconModePreset, IconPreset: IconShieldPulse,
		DefaultPageSize: DefaultPageSize, DefaultProductView: ProductViewList,
	}
}

// UnmarshalJSON requires a complete replacement both on the wire and in storage.
// Explicit zero and empty strings are distinct from missing or null fields.
func (g *GeneralSettings) UnmarshalJSON(raw []byte) error {
	var fields map[string]*json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	var v GeneralSettings
	required := map[string]any{
		"site_name": &v.SiteName, "site_tag": &v.SiteTag,
		"icon_mode": &v.IconMode, "icon_preset": &v.IconPreset, "icon_data_url": &v.IconDataURL,
		"repo_url": &v.RepoURL, "default_page_size": &v.DefaultPageSize, "default_product_view": &v.DefaultProductView,
	}
	if len(fields) != len(required) {
		return errors.New("expected complete general settings")
	}
	for key, dst := range required {
		if fields[key] == nil || json.Unmarshal(*fields[key], dst) != nil {
			return errors.New("invalid general settings field")
		}
	}
	*g = v
	return nil
}

func ValidPageSize(size int) bool {
	switch size {
	case 0, 20, 30, 50, 100, 300:
		return true
	}
	return false
}

// Stock states defined by PRD section 2.4.
const (
	StockStateInStock    = "in_stock"
	StockStateOutOfStock = "out_of_stock"
	StockStateUnmetered  = "unmetered"
	StockStateUnknown    = "unknown"
)

// Product presence states defined by PRD section 2.4.
const (
	PresenceActive   = "active"
	PresenceMissing  = "missing"
	PresenceArchived = "archived"
)

// Watch rule kinds.
const (
	RuleKindDirect = "direct"
	RuleKindFilter = "filter"
)

// Stock event kinds.
const (
	EventDiscovered      = "discovered"
	EventRestocked       = "restocked"
	EventSoldOut         = "sold_out"
	EventQtyIncreased    = "qty_increased"
	EventQtyDecreased    = "qty_decreased"
	EventBecameUnmetered = "became_unmetered"
	EventBecameUnknown   = "became_unknown"
	EventSpecChanged     = "spec_changed"
	EventMissing         = "missing"
	EventReappeared      = "reappeared"
	EventArchived        = "archived"
	EventIdentityChanged = "identity_changed"
)

// Notification categories and statuses (PRD section 4.3 & 4.4).
const (
	NotifCategoryStock    = "stock"
	NotifCategoryAlert    = "alert"
	NotifCategoryRecovery = "recovery"
	NotifCategoryTest     = "test"

	NotifStatusPending           = "pending"
	NotifStatusSending           = "sending"
	NotifStatusRetry             = "retry"
	NotifStatusAccepted          = "accepted"
	NotifStatusFailed            = "failed"
	NotifStatusDeliveryUncertain = "delivery_uncertain"
	NotifStatusExpired           = "expired"
	NotifStatusCanceled          = "canceled"
)

// SMTP TLS modes.
const (
	SMTPTLSImplicit = "implicit_tls"
	SMTPTLSStartTLS = "starttls"
)

// DefaultSourceURL is the MVP Budget KVM Sale page.
const (
	DefaultSourceURL       = "https://greencloudvps.com/billing/store/budget-kvm-sale"
	DefaultSourceHost      = "greencloudvps.com"
	DefaultSourceTitle     = "Budget KVM Sale"
	DefaultSourceParserKey = "whmcs_standard_cart"
)

// Feature is a single ordered key-value spec line from a product card.
type Feature struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// ParsedProduct represents one parsed product card before persistence.
type ParsedProduct struct {
	ExternalID      string    `json:"external_id"`
	Name            string    `json:"name"`
	Slug            string    `json:"slug"`
	OrderURL        string    `json:"order_url"`
	PriceRaw        string    `json:"price_raw"`
	PriceMinor      *int64    `json:"price_minor,omitempty"`
	Currency        string    `json:"currency,omitempty"`
	CycleRaw        string    `json:"cycle_raw"`
	Cycle           string    `json:"cycle,omitempty"`
	Features        []Feature `json:"features"`
	Notes           []string  `json:"notes"`
	LocationDisplay string    `json:"location_display,omitempty"`
	LocationKey     string    `json:"location_key,omitempty"`
	RAMMB           *int      `json:"ram_mb,omitempty"`
	Cores           *int      `json:"cores,omitempty"`
	DiskGB          *int      `json:"disk_gb,omitempty"`
	StockState      string    `json:"stock_state"`
	Qty             *int      `json:"qty"`
	QtyRaw          string    `json:"qty_raw,omitempty"`
	ParseReason     string    `json:"parse_reason,omitempty"`
}

// ParseResult represents a validated page parse output.
type ParseResult struct {
	Title             string          `json:"title"`
	Products          []ParsedProduct `json:"products"`
	StrictCardCount   int             `json:"strict_card_count"`
	BroadCardCount    int             `json:"broad_card_count"`
	StructureDrift    bool            `json:"structure_drift"`
	ValidNumericCount int             `json:"valid_numeric_count"`
	UnknownCount      int             `json:"unknown_count"`
}

// Source mirrors the sources table.
type Source struct {
	ID                  int64  `json:"id"`
	URL                 string `json:"url"`
	Host                string `json:"host"`
	Title               string `json:"title"`
	ParserKey           string `json:"parser_key"`
	Enabled             bool   `json:"enabled"`
	IntervalS           int    `json:"interval_s"`
	PausedReason        string `json:"paused_reason,omitempty"`
	LastAttemptAt       *int64 `json:"last_attempt_at,omitempty"`
	LastValidatedAt     *int64 `json:"last_validated_at,omitempty"`
	LastBodyAt          *int64 `json:"last_body_at,omitempty"`
	NextDueAt           int64  `json:"next_due_at"`
	LastHTTP            *int   `json:"last_http,omitempty"`
	LastError           string `json:"last_error,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	LastValidCount      *int   `json:"last_valid_count,omitempty"`
	CandidateShrinkHash string `json:"-"`
	ETag                string `json:"-"`
	LastModified        string `json:"-"`
	LastAlertCode       string `json:"-"`
	LastAlertAt         *int64 `json:"-"`
	RecoveryStreak      int    `json:"-"`
}

// HostLimit mirrors the host_limits table.
type HostLimit struct {
	Host           string `json:"host"`
	NotBefore      int64  `json:"not_before"`
	RateLimitCount int    `json:"rate_limit_count"`
	PausedReason   string `json:"paused_reason,omitempty"`
}

// Product mirrors the products table.
type Product struct {
	ID              int64     `json:"id"`
	SourceID        int64     `json:"source_id"`
	ExternalID      string    `json:"external_id"`
	Name            string    `json:"name"`
	Slug            string    `json:"slug,omitempty"`
	OrderURL        string    `json:"order_url,omitempty"`
	PriceRaw        string    `json:"price_raw,omitempty"`
	PriceMinor      *int64    `json:"price_minor,omitempty"`
	Currency        string    `json:"currency,omitempty"`
	CycleRaw        string    `json:"cycle_raw,omitempty"`
	Cycle           string    `json:"cycle,omitempty"`
	Features        []Feature `json:"features"`
	Notes           []string  `json:"notes"`
	LocationKey     string    `json:"location_key,omitempty"`
	RAMMB           *int      `json:"ram_mb,omitempty"`
	Cores           *int      `json:"cores,omitempty"`
	DiskGB          *int      `json:"disk_gb,omitempty"`
	StockState      string    `json:"stock_state"`
	Qty             *int      `json:"qty"`
	QtyRaw          string    `json:"qty_raw,omitempty"`
	ParseReason     string    `json:"parse_reason,omitempty"`
	LastNumericQty  *int      `json:"last_numeric_qty,omitempty"`
	LastNumericAt   *int64    `json:"last_numeric_at,omitempty"`
	Presence        string    `json:"presence"`
	MissingCount    int       `json:"missing_count"`
	NoQtyCount      int       `json:"no_qty_count"`
	IdentitySuspect bool      `json:"identity_suspect"`
	FirstSeenAt     int64     `json:"first_seen_at"`
	LastSeenAt      int64     `json:"last_seen_at"`
	ChangedAt       int64     `json:"changed_at"`
	Revision        int64     `json:"revision"`
}

// WatchRule mirrors the watch_rules table.
type WatchRule struct {
	ID              int64  `json:"id"`
	SourceID        int64  `json:"source_id"`
	Kind            string `json:"kind"`
	ProductID       *int64 `json:"product_id,omitempty"`
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	FilterJSON      string `json:"filter_json,omitempty"`
	MinQty          int    `json:"min_qty"`
	NotifyCurrent   bool   `json:"notify_current"`
	NotifyIncrease  bool   `json:"notify_increase"`
	NotifySoldOut   bool   `json:"notify_sold_out"`
	NotifyUnmetered bool   `json:"notify_unmetered"`
	CooldownS       int    `json:"cooldown_s"`
	UpdatedAt       int64  `json:"updated_at"`
}

// RuleState mirrors the rule_state table.
type RuleState struct {
	RuleID            int64  `json:"rule_id"`
	ProductID         int64  `json:"product_id"`
	LastEligible      *bool  `json:"last_eligible,omitempty"`
	LastQty           *int   `json:"last_qty,omitempty"`
	LastUnmetered     bool   `json:"last_unmetered"`
	PendingInitial    bool   `json:"pending_initial"`
	LastEpisodeID     string `json:"last_episode_id,omitempty"`
	LastEnqueuedAt    *int64 `json:"last_enqueued_at,omitempty"`
	LastIncreaseAt    *int64 `json:"last_increase_at,omitempty"`
	EvaluatedRevision int64  `json:"evaluated_revision"`
}

// StockEvent mirrors the stock_events table.
type StockEvent struct {
	ID              int64  `json:"id"`
	ProductID       int64  `json:"product_id"`
	ExternalID      string `json:"external_id,omitempty"`
	ProductName     string `json:"product_name,omitempty"`
	LocationDisplay string `json:"location_display"`
	LocationKey     string `json:"location_key"`
	Revision        int64  `json:"revision"`
	Kind            string `json:"kind"`
	BeforeJSON      string `json:"before_json,omitempty"`
	AfterJSON       string `json:"after_json"`
	ObservedAt      int64  `json:"observed_at"`
}

// NotificationLog mirrors the notification_logs table (also the transactional outbox).
type NotificationLog struct {
	ID                   int64  `json:"id"`
	EventID              *int64 `json:"event_id,omitempty"`
	SourceID             *int64 `json:"source_id,omitempty"`
	ProductID            *int64 `json:"product_id,omitempty"`
	RuleID               *int64 `json:"rule_id,omitempty"`
	EpisodeID            string `json:"episode_id,omitempty"`
	Category             string `json:"category"`
	DedupeKey            string `json:"dedupe_key"`
	Subject              string `json:"subject"`
	PayloadJSON          string `json:"payload_json"`
	RecipientsMasked     string `json:"recipients_masked"`
	MessageID            string `json:"message_id"`
	Status               string `json:"status"`
	Attempts             int    `json:"attempts"`
	UncertainCompensated bool   `json:"uncertain_compensated"`
	NextTryAt            *int64 `json:"next_try_at,omitempty"`
	LeaseUntil           *int64 `json:"lease_until,omitempty"`
	LastError            string `json:"last_error,omitempty"`
	CreatedAt            int64  `json:"created_at"`
	AcceptedAt           *int64 `json:"accepted_at,omitempty"`
}

// FetchRun mirrors the fetch_runs rolling audit table.
type FetchRun struct {
	ID          string `json:"id"`
	SourceID    int64  `json:"source_id"`
	Trigger     string `json:"trigger"` // scheduled / manual
	StartedAt   int64  `json:"started_at"`
	FinishedAt  *int64 `json:"finished_at,omitempty"`
	HTTPStatus  *int   `json:"http_status,omitempty"`
	Outcome     string `json:"outcome"` // running / ok / not_modified / error / paused / shrink_pending
	ParsedCount int    `json:"parsed_count"`
	ErrorText   string `json:"error_text,omitempty"`
}

// SMTPSettings holds resolved SMTP configuration (internal use; Password is never returned by API).
type SMTPSettings struct {
	TestCooldownS int      `json:"test_cooldown_seconds"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	TLSMode       string   `json:"tls_mode"`
	Username      string   `json:"username"`
	Password      string   `json:"-"`
	From          string   `json:"from"`
	To            []string `json:"to"`
}

// IsConfigured reports whether the minimum required SMTP fields are present.
func (s SMTPSettings) IsConfigured() bool {
	return s.Host != "" && s.Port > 0 && s.From != "" && len(s.To) > 0
}

// SMTPSettingsDTO is the masked API representation of SMTP settings.
type SMTPSettingsDTO struct {
	TestCooldownS   int             `json:"test_cooldown_seconds"`
	Host            string          `json:"host"`
	Port            int             `json:"port"`
	TLSMode         string          `json:"tls_mode"`
	Username        string          `json:"username"`
	PasswordSet     bool            `json:"password_set"`
	From            string          `json:"from"`
	To              string          `json:"to"`
	Configured      bool            `json:"configured"`
	AllowPrivateNet bool            `json:"allow_private_net"`
	EnvLocked       map[string]bool `json:"env_locked"`
}

// NotificationPayload is serialized into notification_logs.payload_json.
type NotificationPayload struct {
	TriggerType string `json:"trigger_type"` // restocked / current_in_stock / qty_increased / sold_out / became_unmetered / alert / recovery / test
	ProductName string `json:"product_name,omitempty"`
	ExternalID  string `json:"external_id,omitempty"`
	Location    string `json:"location,omitempty"`
	CPU         string `json:"cpu,omitempty"`
	RAM         string `json:"ram,omitempty"`
	Disk        string `json:"disk,omitempty"`
	Bandwidth   string `json:"bandwidth,omitempty"`
	PriceRaw    string `json:"price_raw,omitempty"`
	CycleRaw    string `json:"cycle_raw,omitempty"`
	PrevQty     *int   `json:"prev_qty,omitempty"`
	CurrQty     *int   `json:"curr_qty,omitempty"`
	PrevState   string `json:"prev_state,omitempty"`
	CurrState   string `json:"curr_state,omitempty"`
	OrderURL    string `json:"order_url,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	SourceTitle string `json:"source_title,omitempty"`
	Notes       string `json:"notes,omitempty"`
	AlertCode   string `json:"alert_code,omitempty"`
	AlertDetail string `json:"alert_detail,omitempty"`
	ObservedAt  int64  `json:"observed_at"`
}

// IsSourceStale returns whether a source's data is stale per PRD section 2.4.
func IsSourceStale(s Source, nowMs int64) bool {
	if s.PausedReason != "" || s.ConsecutiveFailures > 0 || s.LastValidatedAt == nil {
		return true
	}
	thresholdMs := int64(s.IntervalS*2+30) * 1000
	return nowMs-*s.LastValidatedAt > thresholdMs
}

// FormatRFC3339Ms formats Unix milliseconds as RFC3339 UTC.
func FormatRFC3339Ms(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// FormatRFC3339Ptr formats a nullable Unix millisecond pointer.
func FormatRFC3339Ptr(ms *int64) *string {
	if ms == nil {
		return nil
	}
	s := FormatRFC3339Ms(*ms)
	return &s
}

const (
	ProxySchemeHTTP    = "http"
	ProxySchemeHTTPS   = "https"
	ProxySchemeSOCKS5  = "socks5"
	ProxySchemeSOCKS5H = "socks5h"
)

type Proxy struct {
	ID                  int64   `json:"id"`
	Name                string  `json:"name"`
	Scheme              string  `json:"scheme"`
	Host                string  `json:"host"`
	Port                int     `json:"port"`
	Username            string  `json:"username"`
	PasswordEnc         string  `json:"-"`
	Enabled             bool    `json:"enabled"`
	LastTestStatus      string  `json:"last_test_status"`
	LastTestHTTP        *int    `json:"last_test_http"`
	LastTestMS          *int64  `json:"last_test_ms"`
	LastTestError       string  `json:"last_test_error"`
	LastTestAt          *int64  `json:"last_test_at"`
	LastExitIP          *string `json:"last_exit_ip"`
	LastExitCountry     *string `json:"last_exit_country"`
	LastExitCountryCode *string `json:"last_exit_country_code"`
	LastExitRegion      *string `json:"last_exit_region"`
	LastExitCity        *string `json:"last_exit_city"`
	LastTestStage       string  `json:"last_test_stage"`
	CreatedAt           int64   `json:"created_at"`
	UpdatedAt           int64   `json:"updated_at"`
}

type ProxyPolicy struct {
	SMTPUseProxy bool `json:"smtp_use_proxy"`
}

type ProxyTestResult struct {
	OK              bool    `json:"ok"`
	HTTPStatus      *int    `json:"http_status"`
	ElapsedMS       int64   `json:"elapsed_ms"`
	Error           string  `json:"error"`
	Stage           string  `json:"stage"`
	ErrorCode       string  `json:"error_code"`
	Hint            string  `json:"hint"`
	DialMS          *int64  `json:"dial_ms"`
	ExitIP          *string `json:"exit_ip"`
	ExitCountry     *string `json:"exit_country"`
	ExitCountryCode *string `json:"exit_country_code"`
	ExitRegion      *string `json:"exit_region"`
	ExitCity        *string `json:"exit_city"`
	GeoStatus       string  `json:"geo_status"`
	GeoElapsedMS    *int64  `json:"geo_elapsed_ms"`
	SaveStatus      string  `json:"save_status"`
}
type BatchProxyItem struct {
	ProxyID int64           `json:"proxy_id"`
	Result  ProxyTestResult `json:"result"`
	Proxy   *Proxy          `json:"proxy"`
}
type BatchProxyTestResult struct {
	Total     int              `json:"total"`
	OKCount   int              `json:"ok_count"`
	FailCount int              `json:"fail_count"`
	ElapsedMS int64            `json:"elapsed_ms"`
	BatchID   string           `json:"-"`
	Results   []BatchProxyItem `json:"results"`
}

const (
	LogLevelInfo    = "INFO"
	LogLevelWarn    = "WARN"
	LogLevelError   = "ERROR"
	LogModSystem    = "system"
	LogModCollector = "collector"
	LogModProxy     = "proxy"
	LogModWatch     = "watch"
	LogModNotify    = "notify"
	LogModAuth      = "auth"
)

type SystemLog struct {
	ID         int64  `json:"id"`
	CreatedAt  int64  `json:"created_at"`
	Level      string `json:"level"`
	Module     string `json:"module"`
	Message    string `json:"message"`
	DetailJSON string `json:"detail_json"`
}

type NotificationTemplate struct {
	Mode        string `json:"mode"`
	AccentColor string `json:"accent_color"`
	Subject     string `json:"subject"`
	BodyText    string `json:"body_text"`
	CustomHTML  string `json:"custom_html"`
}

type NotificationTemplates map[string]NotificationTemplate

// Reject null strings and unknown keys both at the API boundary and in storage.
func (t *NotificationTemplate) UnmarshalJSON(raw []byte) error {
	var fields map[string]*string
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	var v NotificationTemplate
	allowed := map[string]*string{"mode": &v.Mode, "accent_color": &v.AccentColor, "subject": &v.Subject, "body_text": &v.BodyText, "custom_html": &v.CustomHTML}
	for key, value := range fields {
		if allowed[key] == nil || value == nil {
			return errors.New("invalid notification template field")
		}
		*allowed[key] = *value
	}
	if fields == nil {
		return errors.New("expected notification template")
	}
	*t = v
	return nil
}
