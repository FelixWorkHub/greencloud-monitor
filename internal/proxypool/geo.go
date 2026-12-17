package proxypool

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"greencloud-monitor/internal/collector/netguard"
	"greencloud-monitor/internal/model"
)

const (
	geoPrimary  = "https://ipwho.is/?fields=success,ip,country_code,region,city"
	geoFallback = "https://ipapi.co/json/"
	geoLimit    = 32 << 10
)

// WithGeoEndpoints supplies up to two local HTTPS fixtures. Only effective with
// WithAllowPrivateTarget, never populated from settings or request parameters.
func WithGeoEndpoints(endpoints ...string) Option {
	return func(p *Pool) { p.geoFixtures = append([]string{}, endpoints[:min(len(endpoints), 2)]...) }
}

// Each explicit GET has a fresh transport. net/http may detach DialContext from
// the request while racing for an idle connection, so bind it to both contexts.
func (p *Pool) testGET(ctx context.Context, r ResolvedProxy, target string, geo bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Fragment != "" {
		return nil, Diagnostic("target_blocked")
	}
	host, port := req.URL.Hostname(), req.URL.Port()
	if port == "" {
		port = "443"
	}
	expected := net.JoinHostPort(host, port)
	dest := expected
	if geo {
		if !p.allowPrivate && target != geoPrimary && target != geoFallback {
			return nil, Diagnostic("target_blocked")
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, Diagnostic("target_blocked")
		}
		if !p.allowPrivate || p.geoFixtures == nil {
			ips, err = netguard.PublicAddresses(ips)
			if err != nil {
				return nil, Diagnostic("target_blocked")
			}
		}
		dest = net.JoinHostPort(ips[0].Unmap().String(), port)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Encoding", "identity")
	} else {
		if !p.allowPrivate && target != model.DefaultSourceURL {
			return nil, Diagnostic("target_blocked")
		}
		req.Header.Set("User-Agent", p.ua)
	}
	tc := p.testTLS.Clone()
	tc.ServerName = host
	tc.MinVersion = max(tc.MinVersion, tls.VersionTLS12)
	tr := &http.Transport{ForceAttemptHTTP2: true, DisableKeepAlives: true, DisableCompression: geo, TLSClientConfig: tc, DialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		if addr != expected {
			return nil, Diagnostic("target_blocked")
		}
		bound, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(dialCtx, cancel)
		defer stop()
		conn, err := DialThroughProxy(bound, r, dest)
		if err != nil {
			return nil, err
		}
		// The transport can also detach the target TLS handshake. Every
		// probe owns one socket and cancels ctx immediately after body.Close.
		context.AfterFunc(ctx, func() { conn.Close() })
		return conn, nil
	}}
	if geo {
		tr.MaxResponseHeaderBytes = 16 << 10
	}
	defer tr.CloseIdleConnections()
	// RoundTrip performs exactly one exchange and never interprets Location.
	return tr.RoundTrip(req)
}

func (p *Pool) lookupGeo(ctx context.Context, r ResolvedProxy, result *model.ProxyTestResult) {
	endpoints := []string{geoPrimary, geoFallback}
	if p.allowPrivate {
		endpoints = p.geoFixtures
	}
	start := time.Now()
	ctx, cancel := context.WithDeadline(ctx, start.Add(4*time.Second))
	defer cancel()
	deadline, _ := ctx.Deadline()
	budget := deadline.Sub(start)
	if len(endpoints) == 0 || ctx.Err() != nil || budget < 100*time.Millisecond {
		return
	}
	result.GeoStatus = "unavailable"
	defer func() { result.GeoElapsedMS = new(time.Since(start).Milliseconds()) }()
	for i, target := range endpoints {
		if ctx.Err() != nil || time.Until(deadline) < 100*time.Millisecond {
			return
		}
		end := deadline
		if i == 0 {
			end = start.Add(budget / 2)
		}
		attempt, stop := context.WithDeadline(ctx, end)
		data, ok := p.geoRequest(attempt, r, target, i == 0)
		stop()
		if ok {
			result.GeoStatus = "ok"
			result.ExitIP = &data.ip
			result.ExitCountryCode = &data.code
			result.ExitCountry = new(countries[data.code])
			result.ExitRegion = data.region
			result.ExitCity = data.city
			return
		}
	}
}

type geoData struct {
	ip, code     string
	region, city *string
}

func (p *Pool) geoRequest(ctx context.Context, r ResolvedProxy, target string, primary bool) (geoData, bool) {
	resp, err := p.testGET(ctx, r, target, true)
	if err != nil {
		return geoData{}, false
	}
	defer resp.Body.Close()
	typ, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	delete(params, "charset")
	if err != nil || len(params) > 0 || typ != "application/json" || len(resp.Header.Values("Content-Type")) != 1 || resp.StatusCode != 200 || resp.ContentLength > geoLimit || resp.Uncompressed {
		return geoData{}, false
	}
	for _, enc := range resp.Header.Values("Content-Encoding") {
		if !strings.EqualFold(enc, "identity") {
			return geoData{}, false
		}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, geoLimit+1))
	if err != nil || ctx.Err() != nil {
		return geoData{}, false
	}
	data, ok := parseGeo(b, primary)
	for _, v := range []*string{data.region, data.city} {
		if v != nil && (r.password != "" && strings.Contains(*v, r.password) || r.Username != "" && strings.Contains(*v, r.Username)) {
			return geoData{}, false
		}
	}
	return data, ok
}

// Token traversal rejects duplicate names even in ignored fields. A struct
// unmarshal would also accept case-insensitive keys and silently merge values.
func geoValue(d *json.Decoder, depth int) (any, bool) {
	t, err := d.Token()
	if err != nil {
		return nil, false
	}
	delim, compound := t.(json.Delim)
	if !compound {
		return t, true
	}
	if depth >= 8 || delim != '{' && delim != '[' {
		return nil, false
	}
	obj := map[string]any{}
	for d.More() {
		var key string
		if delim == '{' {
			k, err := d.Token()
			var ok bool
			key, ok = k.(string)
			if err != nil || !ok {
				return nil, false
			}
			if _, exists := obj[key]; exists {
				return nil, false
			}
		}
		val, ok := geoValue(d, depth+1)
		if !ok {
			return nil, false
		}
		if delim == '{' {
			obj[key] = val
		}
	}
	_, err = d.Token()
	if delim == '[' {
		return delim, err == nil
	}
	return obj, err == nil
}

func parseGeo(b []byte, primary bool) (geoData, bool) {
	if len(b) > geoLimit || !utf8.Valid(b) {
		return geoData{}, false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, valid := geoValue(d, 0)
	m, ok := v.(map[string]any)
	if !valid || !ok {
		return geoData{}, false
	}
	if _, err := d.Token(); err != io.EOF {
		return geoData{}, false
	}
	flag, present := m["error"]
	if primary && m["success"] != true || !primary && present && flag != false {
		return geoData{}, false
	}
	s, _ := m["ip"].(string)
	ip, err := netip.ParseAddr(s)
	if err != nil || !netguard.IsPublic(ip) {
		return geoData{}, false
	}
	code, _ := m["country_code"].(string)
	if len(code) != 2 || strings.IndexFunc(code, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') }) >= 0 {
		return geoData{}, false
	}
	code = strings.ToUpper(code)
	if countries[code] == "" {
		return geoData{}, false
	}
	region, ok := place(m["region"])
	if !ok {
		return geoData{}, false
	}
	city, ok := place(m["city"])
	if !ok {
		return geoData{}, false
	}
	return geoData{ip.Unmap().String(), code, region, city}, true
}

func place(v any) (*string, bool) {
	if v == nil {
		return nil, true
	}
	s, ok := v.(string)
	if !ok || strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || r == utf8.RuneError
	}) >= 0 || strings.ContainsAny(s, `<>:/\@=?&#`) || strings.Contains(strings.ToLower(s), "www.") {
		return nil, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	return &s, utf8.RuneCountInString(s) <= 64
}
