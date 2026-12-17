package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/model"
)

const generalSettingsKey = "general_settings"

var ErrInvalidGeneralSettings = errors.New("invalid general settings")

var iconDataURL = regexp.MustCompile(`^data:image/(png|jpeg|webp|x-icon|vnd\.microsoft\.icon);base64,[A-Za-z0-9+/=]+$`)

func validIcon(raw string) bool {
	match := iconDataURL.FindStringSubmatch(raw)
	if match == nil {
		return false
	}
	_, encoded, _ := strings.Cut(raw, ",")
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > 64<<10 {
		return false
	}
	switch match[1] {
	case "png":
		return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	case "jpeg":
		return bytes.HasPrefix(data, []byte("\xff\xd8\xff"))
	case "webp":
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	case "x-icon", "vnd.microsoft.icon":
		return bytes.HasPrefix(data, []byte("\x00\x00\x01\x00"))
	}
	return false
}

var domainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var domainTLD = regexp.MustCompile(`^([a-z]{2,63}|xn--[a-z0-9-]+)$`)

// Only validate the link locally. No DNS or outbound requests are involved.
func validRepoURL(raw string) bool {
	if raw == "" {
		return true
	}
	if utf8.RuneCountInString(raw) > 256 || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Is6() == strings.HasPrefix(u.Host, "[") && !ip.Is4In6() && netguard.IsPublic(ip)
	}
	if strings.HasPrefix(u.Host, "[") {
		return false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	labels := strings.Split(host, ".")
	if len(host) > 253 || len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return false
		}
	}
	tld := labels[len(labels)-1]
	switch tld {
	case "localhost", "local", "localdomain", "lan", "home", "internal", "intranet", "corp", "private", "test", "invalid", "example", "onion", "arpa":
		return false
	}
	return domainTLD.MatchString(tld)
}

func normalizeGeneral(g *model.GeneralSettings) bool {
	if strings.IndexFunc(g.SiteName, unicode.IsControl) >= 0 || strings.IndexFunc(g.SiteTag, unicode.IsControl) >= 0 {
		return false
	}
	g.SiteName = strings.TrimSpace(g.SiteName)
	g.SiteTag = strings.TrimSpace(g.SiteTag)
	if g.SiteName == "" || utf8.RuneCountInString(g.SiteName) > 40 || utf8.RuneCountInString(g.SiteTag) > 16 {
		return false
	}
	switch g.IconPreset {
	case model.IconShieldPulse, model.IconServerRack, model.IconRadar, model.IconTerminal, model.IconCloudBolt, model.IconGlobeRing:
	default:
		return false
	}
	if g.IconDataURL != "" && !validIcon(g.IconDataURL) {
		return false
	}
	switch g.IconMode {
	case model.IconModePreset:
		g.IconDataURL = ""
	case model.IconModeUpload:
		if g.IconDataURL == "" {
			g.IconMode = model.IconModePreset
		}
	default:
		return false
	}
	return validRepoURL(g.RepoURL) && model.ValidPageSize(g.DefaultPageSize) &&
		(g.DefaultProductView == model.ProductViewList || g.DefaultProductView == model.ProductViewCard)
}

const selectGeneral = `SELECT value_json FROM settings WHERE key=?`

func scanGeneral(row scanner) (model.GeneralSettings, error) {
	var raw []byte
	var g model.GeneralSettings
	if err := row.Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return model.DefaultGeneralSettings(), nil
	} else if err != nil {
		return g, err
	}
	if json.Unmarshal(raw, &g) != nil || !normalizeGeneral(&g) {
		return model.GeneralSettings{}, errors.New("corrupt general settings")
	}
	return g, nil
}

func (s *Store) LoadGeneralSettings(ctx context.Context) (model.GeneralSettings, error) {
	return scanGeneral(s.db.QueryRowContext(ctx, selectGeneral, generalSettingsKey))
}

func (s *Store) SaveGeneralSettings(ctx context.Context, g model.GeneralSettings, updatedAt int64) (model.GeneralSettings, error) {
	if !normalizeGeneral(&g) {
		return model.GeneralSettings{}, ErrInvalidGeneralSettings
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return model.GeneralSettings{}, err
	}
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		// Do not silently overwrite an unreadable record, even on a direct PUT.
		if _, err := scanGeneral(tx.QueryRowContext(ctx, selectGeneral, generalSettingsKey)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value_json,updated_at) VALUES(?,?,?)
            ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, generalSettingsKey, string(raw), updatedAt)
		return err
	})
	return g, err
}
