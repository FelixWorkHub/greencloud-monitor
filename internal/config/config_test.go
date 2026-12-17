package config

import (
	"os"
	"path/filepath"
	"testing"

	"greencloud-monitor/internal/model"
)

func mapLookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestLoadRequiresPasswordWhenAuthEnabled(t *testing.T) {
	if _, err := LoadFromLookup(mapLookup(map[string]string{})); err == nil {
		t.Fatalf("expected error when AUTH_ENABLED=true and ADMIN_PASSWORD is empty")
	}

	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"AUTH_ENABLED": "false",
	}))
	if err != nil {
		t.Fatalf("unexpected error with AUTH_ENABLED=false: %v", err)
	}
	if cfg.AuthEnabled {
		t.Fatalf("expected AuthEnabled=false")
	}
	if cfg.DefaultIntervalSeconds != 60 {
		t.Fatalf("expected default interval 60, got %d", cfg.DefaultIntervalSeconds)
	}
}

func TestLoadFileSecretsAndIntervalBounds(t *testing.T) {
	dir := t.TempDir()
	pwFile := filepath.Join(dir, "admin_pw")
	if err := os.WriteFile(pwFile, []byte("secret-from-file\n"), 0o600); err != nil {
		t.Fatalf("write pw file: %v", err)
	}

	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"ADMIN_PASSWORD_FILE":      pwFile,
		"DEFAULT_INTERVAL_SECONDS": "45",
		"SMTP_HOST":                "smtp.qq.com",
		"SMTP_PORT":                "465",
		"SMTP_TLS_MODE":            "implicit_tls",
		"SMTP_TO":                  "a@example.com, b@example.com",
	}))
	if err != nil {
		t.Fatalf("LoadFromLookup failed: %v", err)
	}
	if cfg.AdminPassword != "secret-from-file" {
		t.Fatalf("expected secret-from-file, got %q", cfg.AdminPassword)
	}
	if cfg.DefaultIntervalSeconds != 45 {
		t.Fatalf("expected 45s interval, got %d", cfg.DefaultIntervalSeconds)
	}

	merged, locked := cfg.ApplySMTPOverrides(model.SMTPSettings{
		Host: "old.example.com",
		Port: 587,
	})
	if merged.Host != "smtp.qq.com" || merged.Port != 465 || !locked["host"] || !locked["port"] || locked["username"] {
		t.Fatalf("unexpected SMTP override merge: %+v locked=%+v", merged, locked)
	}

	// Out-of-bounds interval fails
	if _, err := LoadFromLookup(mapLookup(map[string]string{
		"AUTH_ENABLED":             "false",
		"DEFAULT_INTERVAL_SECONDS": "10",
	})); err == nil {
		t.Fatalf("expected error for interval < 30")
	}
}
