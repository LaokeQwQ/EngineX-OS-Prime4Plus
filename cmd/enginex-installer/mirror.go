package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultGitHubRepo  = "LaokeQwQ/EngineX-OS-Prime4Plus"
	defaultGHProxyBase = "https://gh-proxy.org/"
	defaultMirrorMode  = "auto"
	geoIPProbeTimeout  = 2500 * time.Millisecond
	geoIPMaxBodyBytes  = 8192
)

var defaultGeoIPURLs = []string{
	"https://myip.ipip.net/json",
	"https://api.ip.sb/geoip",
	"https://ipinfo.io/country",
}

// allowedMirrorHosts restricts GH-Proxy wrapping strictly to official GitHub HTTPS endpoints.
// Localhost, 127.0.0.1, private IPs, and custom --api servers are never rewritten.
var allowedMirrorHosts = map[string]bool{
	"api.github.com":                       true,
	"github.com":                           true,
	"raw.githubusercontent.com":            true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
	"gist.githubusercontent.com":           true,
	"codeload.github.com":                  true,
}

func normalizeMirrorMode(mode string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		return defaultMirrorMode, nil
	}
	switch m {
	case "auto", "gh-proxy", "off":
		return m, nil
	default:
		return "", fmt.Errorf("无效的 --mirror 参数 %q（可选 auto、gh-proxy、off）/ invalid --mirror %q (expected auto, gh-proxy, or off)", mode, mode)
	}
}

func canMirrorGitHubURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	return allowedMirrorHosts[host]
}

func wrapGHProxyURL(base, rawURL string) string {
	b := strings.TrimSpace(base)
	if b == "" {
		b = defaultGHProxyBase
	}
	return strings.TrimRight(b, "/") + "/" + rawURL
}

func parseChinaGeoIP(body []byte) (isCN bool, ok bool) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return false, false
	}
	// Plain two-letter ISO country code (e.g. ipinfo.io/country -> "CN").
	if len(trimmed) == 2 && trimmed[0] >= 'A' && trimmed[0] <= 'Z' && trimmed[1] >= 'A' && trimmed[1] <= 'Z' {
		return trimmed == "CN", true
	}
	// JSON responses: api.ip.sb/geoip ({"country_code":"CN"}) or myip.ipip.net/json ({"ret":"ok","data":{"location":["中国",...]}}).
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return false, false
	}
	for _, key := range []string{"country_code", "countryCode", "country"} {
		if v, exists := obj[key].(string); exists && strings.TrimSpace(v) != "" {
			up := strings.ToUpper(strings.TrimSpace(v))
			return up == "CN" || up == "CHINA" || v == "中国", true
		}
	}
	if data, okData := obj["data"].(map[string]any); okData {
		if loc, okLoc := data["location"].([]any); okLoc && len(loc) > 0 {
			if first, okStr := loc[0].(string); okStr && strings.TrimSpace(first) != "" {
				s := strings.TrimSpace(first)
				return s == "中国" || strings.EqualFold(s, "China") || strings.EqualFold(s, "CN"), true
			}
		}
	}
	return false, false
}

func detectChinaIP(ctx context.Context, o *options) bool {
	o.mirrorMu.Lock()
	if o.chinaChecked {
		res := o.chinaDetected
		o.mirrorMu.Unlock()
		return res
	}
	o.mirrorMu.Unlock()

	urls := o.GeoIPURLs
	if len(urls) == 0 {
		urls = defaultGeoIPURLs
	}
	detected := false
	resolved := false
	client := o.HTTP
	if client == nil {
		client = &http.Client{Timeout: geoIPProbeTimeout}
	}
	for _, u := range urls {
		probeCtx, cancel := context.WithTimeout(ctx, geoIPProbeTimeout)
		req, err := http.NewRequestWithContext(probeCtx, "GET", u, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "enginex-installer")
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, geoIPMaxBodyBytes))
		resp.Body.Close()
		cancel()
		if rerr != nil || resp.StatusCode != 200 {
			continue
		}
		if cn, ok := parseChinaGeoIP(body); ok {
			detected = cn
			resolved = true
			break
		}
	}
	if !resolved {
		// Fall back to local timezone hint only when all GeoIP probes are unreachable.
		tzName := time.Local.String()
		switch tzName {
		case "Asia/Shanghai", "Asia/Chongqing", "Asia/Harbin", "Asia/Urumqi":
			detected = true
		}
	}

	o.mirrorMu.Lock()
	o.chinaDetected = detected
	o.chinaChecked = true
	o.mirrorMu.Unlock()
	return detected
}

func githubCandidates(ctx context.Context, o *options, rawURL string) []string {
	if !canMirrorGitHubURL(rawURL) {
		return []string{rawURL}
	}
	mode, err := normalizeMirrorMode(o.Mirror)
	if err != nil || mode == "off" {
		return []string{rawURL}
	}
	mirrored := wrapGHProxyURL(o.MirrorBase, rawURL)
	if mode == "gh-proxy" {
		return []string{mirrored, rawURL}
	}
	// auto mode: prefer gh-proxy.org for China IP (fallback direct); prefer direct elsewhere (fallback gh-proxy.org).
	if detectChinaIP(ctx, o) {
		return []string{mirrored, rawURL}
	}
	return []string{rawURL, mirrored}
}

func doGitHubGET(ctx context.Context, o *options, rawURL, accept string) (*http.Response, error) {
	candidates := githubCandidates(ctx, o, rawURL)
	var lastErr error
	for _, target := range candidates {
		req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
		if err != nil {
			lastErr = err
			continue
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		req.Header.Set("User-Agent", "enginex-installer")
		resp, err := o.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		return resp, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no download URL available for %s", rawURL)
	}
	return nil, lastErr
}
