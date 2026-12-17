package store

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"greencloud-monitor/internal/model"
)

func TestGeneralSettingsPersistence(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "settings.db")
	s := openTest(t, path)
	got, err := s.LoadGeneralSettings(ctx)
	must(t, err)
	if got != model.DefaultGeneralSettings() {
		t.Fatalf("defaults = %+v", got)
	}
	count(t, s, "settings", 0)
	exec(t, s, `INSERT INTO settings(key,value_json,ciphertext,nonce,updated_at) VALUES
        ('smtp','{}',x'01',x'02',11),('proxy_policy','{"enabled":true}',NULL,NULL,12)`)
	got.IconMode = "upload"
	got.IconPreset = "radar"
	got.IconDataURL = "data:image/jpeg;base64,/9j/"
	got.SiteName = "  云  "
	got.SiteTag = "  "
	got.RepoURL = ""
	got.DefaultProductView = "card"
	got.DefaultPageSize = 0
	saved, err := s.SaveGeneralSettings(ctx, got, 1700000000000)
	must(t, err)
	got.SiteName, got.SiteTag = "云", ""
	if saved != got {
		t.Fatalf("saved = %+v", saved)
	}
	must(t, s.Close())
	s = openTest(t, path)
	reloaded, err := s.LoadGeneralSettings(ctx)
	must(t, err)
	if reloaded != got {
		t.Fatalf("restart = %+v", reloaded)
	}
	var raw string
	must(t, s.db.QueryRow(`SELECT value_json FROM settings WHERE key='general_settings' AND updated_at=1700000000000 AND ciphertext IS NULL AND nonce IS NULL`).Scan(&raw))
	want, err := json.Marshal(got)
	must(t, err)
	if raw != string(want) {
		t.Fatal("stored DTO differs")
	}
	got.IconMode = "preset"
	saved, err = s.SaveGeneralSettings(ctx, got, 1700000000001)
	must(t, err)
	if saved.IconDataURL != "" {
		t.Fatal("preset retained upload")
	}
	got.IconMode, got.IconDataURL = "upload", ""
	saved, err = s.SaveGeneralSettings(ctx, got, 1700000000002)
	must(t, err)
	if saved.IconMode != "preset" || saved.IconPreset != "radar" {
		t.Fatalf("fallback = %+v", saved)
	}
	count(t, s, "settings", 3)
	count(t, s, `settings WHERE key='smtp' AND value_json='{}' AND ciphertext=x'01' AND nonce=x'02' AND updated_at=11`, 1)
	count(t, s, `settings WHERE key='proxy_policy' AND value_json='{"enabled":true}' AND updated_at=12`, 1)
	count(t, s, `settings WHERE key='general_settings' AND updated_at=1700000000002`, 1)
	count(t, s, `sources WHERE interval_s=60`, 1)
	count(t, s, `schema_migrations WHERE version>3`, 0)
	for _, bad := range []string{"{", "null", "{}", `{"site_name":null}`} {
		exec(t, s, `UPDATE settings SET value_json=? WHERE key='general_settings'`, bad)
		if _, err := s.LoadGeneralSettings(ctx); err == nil {
			t.Fatal("corrupt settings read")
		}
		if _, err := s.SaveGeneralSettings(ctx, got, 99); err == nil {
			t.Fatal("corrupt settings replaced")
		}
		must(t, s.db.QueryRow(`SELECT value_json FROM settings WHERE key='general_settings'`).Scan(&raw))
		if raw != bad {
			t.Fatal("corrupt row changed")
		}
	}
	must(t, s.Close())
	if _, err := s.LoadGeneralSettings(ctx); err == nil {
		t.Fatal("closed DB read succeeded")
	}
}

func TestGeneralSettingsIcon(t *testing.T) {
	data := func(mime, raw string) string {
		return "data:image/" + mime + ";base64," + base64.StdEncoding.EncodeToString([]byte(raw))
	}
	const png = "\x89PNG\r\n\x1a\n"
	for mime, magic := range map[string]string{"png": png, "jpeg": "\xff\xd8\xff", "webp": "RIFF....WEBP", "x-icon": "\x00\x00\x01\x00", "vnd.microsoft.icon": "\x00\x00\x01\x00"} {
		if !validIcon(data(mime, magic)) || validIcon(data(mime, magic[:len(magic)-1])) || validIcon(data(mime, "invalid header")) {
			t.Errorf("incorrect magic check for %s", mime)
		}
	}
	full := png + strings.Repeat("a", 65536-len(png))
	if !validIcon(data("png", full)) {
		t.Error("64 KiB should fit")
	}
	for i, raw := range []string{data("png", full+"a"), data("PNG", png), data("svg+xml", png), data("png;charset=utf-8", png), data("jpeg", png), data("png", png) + "\n", "data:image/png;base64,iVBORw0KGgp=", "data:image/png;base64,iVBORw0KGgo", "data:image/png;base64,", "https://example.org/img.png"} {
		if validIcon(raw) {
			t.Errorf("accepted bad icon %d", i)
		}
	}
}

func TestGeneralSettingsRepoURL(t *testing.T) {
	prefix := "https://example.org/"
	maxURL := prefix + strings.Repeat("路", 256-len(prefix))
	for _, raw := range []string{"", model.DefaultRepoURL, "https://8.8.8.8:443/repo", "https://[2606:4700:4700::1111]/repo", "https://code.example.com:8443/p?a=1#b", maxURL} {
		if !validRepoURL(raw) {
			t.Errorf("rejected %q", raw)
		}
	}
	for _, host := range []string{"", "localhost", "localHOST.", "myhost", "host.local", "svc.internal", "x.lan", "x.localhost", "a..org", "-a.org", "a-.org", "a_b.org", strings.Repeat("x", 64) + ".org", "example.org:0", "example.org:", "example.org:65536", "example.org:bad", "user@example.org", "[example.org]", "[8.8.8.8]", "127.0.0.1", "127.1", "0177.0.0.1", "0x7f.0x01", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.1.2", "0.0.0.0", "224.0.0.1", "240.0.0.1", "192.0.2.1", "100.64.0.1", "[::]", "[::1]", "[fe80::1]", "[fc00::1]", "[ff00::1]", "[2001:db8::1]", "[::ffff:8.8.8.8]", "[::ffff:127.0.0.1]"} {
		if validRepoURL("https://" + host + "/p") {
			t.Errorf("accepted %q", host)
		}
	}
	for _, raw := range []string{"http://example.org", "//example.org", maxURL + "x", prefix + "\n", prefix + "\u0085"} {
		if validRepoURL(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
}
