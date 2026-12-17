package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"greencloud-monitor/internal/model"
)

const (
	DefaultListenAddr      = ":8080"
	DefaultDBPath          = "/data/monitor.db"
	DefaultAdminUsername   = "admin"
	DefaultIntervalSeconds = 60
	MinIntervalSeconds     = 30
	MaxIntervalSeconds     = 3600
	DefaultUserAgent       = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// SMTPEnvOverrides captures optional SMTP settings injected by environment variables.
type SMTPEnvOverrides struct {
	HostSet     bool
	Host        string
	PortSet     bool
	Port        int
	TLSModeSet  bool
	TLSMode     string
	UsernameSet bool
	Username    string
	PasswordSet bool
	Password    string
	FromSet     bool
	From        string
	ToSet       bool
	To          []string
}

// Config holds process runtime configuration loaded from environment variables.
type Config struct {
	TZ                     string
	ListenAddr             string
	DBPath                 string
	MasterKeyPath          string
	MasterKeyB64           string
	AuthEnabled            bool
	AdminUsername          string
	AdminPassword          string
	DefaultIntervalSeconds int
	HTTPUserAgent          string
	SMTPAllowPrivateNet    bool
	SMTPOverrides          SMTPEnvOverrides
}

// Load reads and validates configuration from environment variables (supporting *_FILE variants).
func Load() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup allows unit testing with an injected env lookup function.
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(key string) (string, bool, error) {
		if filePath, ok := lookup(key + "_FILE"); ok && strings.TrimSpace(filePath) != "" {
			raw, err := os.ReadFile(strings.TrimSpace(filePath))
			if err != nil {
				return "", false, fmt.Errorf("read %s_FILE (%s): %w", key, filePath, err)
			}
			return strings.TrimRight(string(raw), "\r\n"), true, nil
		}
		v, ok := lookup(key)
		return v, ok, nil
	}

	cfg := Config{
		TZ:                     "Asia/Shanghai",
		ListenAddr:             DefaultListenAddr,
		DBPath:                 DefaultDBPath,
		AuthEnabled:            true,
		AdminUsername:          DefaultAdminUsername,
		DefaultIntervalSeconds: DefaultIntervalSeconds,
		HTTPUserAgent:          DefaultUserAgent,
	}

	if v, ok, err := get("TZ"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.TZ = strings.TrimSpace(v)
	}

	if v, ok, err := get("LISTEN_ADDR"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.ListenAddr = strings.TrimSpace(v)
	}

	if v, ok, err := get("DB_PATH"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.DBPath = strings.TrimSpace(v)
	}
	cfg.MasterKeyPath = filepath.Join(filepath.Dir(cfg.DBPath), ".master.key")

	if v, ok, err := get("MASTER_KEY_B64"); err != nil {
		return cfg, err
	} else if ok {
		cfg.MasterKeyB64 = strings.TrimSpace(v)
	}

	if v, ok, err := get("AUTH_ENABLED"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return cfg, fmt.Errorf("invalid AUTH_ENABLED %q: %w", v, err)
		}
		cfg.AuthEnabled = b
	}

	if v, ok, err := get("ADMIN_USERNAME"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.AdminUsername = strings.TrimSpace(v)
	}

	if v, ok, err := get("ADMIN_PASSWORD"); err != nil {
		return cfg, err
	} else if ok {
		cfg.AdminPassword = v
	}

	if cfg.AuthEnabled && strings.TrimSpace(cfg.AdminPassword) == "" {
		return cfg, errors.New("ADMIN_PASSWORD is required when AUTH_ENABLED=true")
	}

	if v, ok, err := get("DEFAULT_INTERVAL_SECONDS"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		sec, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return cfg, fmt.Errorf("invalid DEFAULT_INTERVAL_SECONDS %q: %w", v, err)
		}
		if sec < MinIntervalSeconds || sec > MaxIntervalSeconds {
			return cfg, fmt.Errorf("DEFAULT_INTERVAL_SECONDS must be between %d and %d", MinIntervalSeconds, MaxIntervalSeconds)
		}
		cfg.DefaultIntervalSeconds = sec
	}

	if v, ok, err := get("HTTP_USER_AGENT"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.HTTPUserAgent = strings.TrimSpace(v)
	}

	if v, ok, err := get("SMTP_ALLOW_PRIVATE_NET"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return cfg, fmt.Errorf("invalid SMTP_ALLOW_PRIVATE_NET %q: %w", v, err)
		}
		cfg.SMTPAllowPrivateNet = b
	}

	// Optional SMTP_* overrides
	if v, ok, err := get("SMTP_HOST"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.SMTPOverrides.HostSet = true
		cfg.SMTPOverrides.Host = strings.TrimSpace(v)
	}
	if v, ok, err := get("SMTP_PORT"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		p, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || p < 1 || p > 65535 {
			return cfg, fmt.Errorf("invalid SMTP_PORT %q", v)
		}
		cfg.SMTPOverrides.PortSet = true
		cfg.SMTPOverrides.Port = p
	}
	if v, ok, err := get("SMTP_TLS_MODE"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		mode := strings.TrimSpace(v)
		if mode != model.SMTPTLSImplicit && mode != model.SMTPTLSStartTLS {
			return cfg, fmt.Errorf("invalid SMTP_TLS_MODE %q (expected implicit_tls or starttls)", mode)
		}
		cfg.SMTPOverrides.TLSModeSet = true
		cfg.SMTPOverrides.TLSMode = mode
	}
	if v, ok, err := get("SMTP_USERNAME"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.SMTPOverrides.UsernameSet = true
		cfg.SMTPOverrides.Username = strings.TrimSpace(v)
	}
	if v, ok, err := get("SMTP_PASSWORD"); err != nil {
		return cfg, err
	} else if ok && v != "" {
		cfg.SMTPOverrides.PasswordSet = true
		cfg.SMTPOverrides.Password = v
	}
	if v, ok, err := get("SMTP_FROM"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		cfg.SMTPOverrides.FromSet = true
		cfg.SMTPOverrides.From = strings.TrimSpace(v)
	}
	if v, ok, err := get("SMTP_TO"); err != nil {
		return cfg, err
	} else if ok && strings.TrimSpace(v) != "" {
		recips := ParseRecipients(v)
		if len(recips) == 0 || len(recips) > 3 {
			return cfg, fmt.Errorf("SMTP_TO must contain 1 to 3 recipients")
		}
		cfg.SMTPOverrides.ToSet = true
		cfg.SMTPOverrides.To = recips
	}

	return cfg, nil
}

// ParseRecipients splits a comma-separated recipient string into clean trimmed emails.
func ParseRecipients(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		addr := strings.TrimSpace(p)
		if addr == "" {
			continue
		}
		lower := strings.ToLower(addr)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, addr)
	}
	return out
}

// ApplySMTPOverrides overlays env overrides onto DB settings and returns locked field map.
func (c Config) ApplySMTPOverrides(base model.SMTPSettings) (model.SMTPSettings, map[string]bool) {
	out := base
	locked := map[string]bool{
		"host":     false,
		"port":     false,
		"tls_mode": false,
		"username": false,
		"password": false,
		"from":     false,
		"to":       false,
	}
	ov := c.SMTPOverrides
	if ov.HostSet {
		out.Host = ov.Host
		locked["host"] = true
	}
	if ov.PortSet {
		out.Port = ov.Port
		locked["port"] = true
	}
	if ov.TLSModeSet {
		out.TLSMode = ov.TLSMode
		locked["tls_mode"] = true
	}
	if ov.UsernameSet {
		out.Username = ov.Username
		locked["username"] = true
	}
	if ov.PasswordSet {
		out.Password = ov.Password
		locked["password"] = true
	}
	if ov.FromSet {
		out.From = ov.From
		locked["from"] = true
	}
	if ov.ToSet {
		out.To = append([]string(nil), ov.To...)
		locked["to"] = true
	}
	return out, locked
}
