package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	defaultGitHubRepo  = "LaokeQwQ/EngineX-OS-Prime4Plus"
	defaultGHProxyBase = "https://gh-proxy.org/"
	defaultMirrorMode  = "auto"
	geoIPProbeTimeout  = 2500 * time.Millisecond
	geoIPMaxBodyBytes  = 8192
	geoIPCacheTTL      = time.Hour
	geoIPFailTTL       = 60 * time.Second
)

var (
	defaultGeoIPURLs = []string{
		"https://myip.ipip.net/json",
		"https://api.ip.sb/geoip",
		"https://ipinfo.io/country",
	}
	installerMirrorNow            = time.Now
	installerLocalTZFunc          = detectInstallerTimeZone
	installerAllowUnsafeRedirects bool
)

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
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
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
	return strings.TrimRight(b, "/") + "/" + strings.TrimSpace(rawURL)
}

func isInstallerLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if h == "localhost" {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

func isRestrictedInstallerRedirectHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() || addr.IsMulticast() {
			return true
		}
		if addr.Is4() {
			b := addr.As4()
			if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
				return true
			}
		}
	}
	return false
}

func validateInstallerRedirectURL(u *url.URL) error {
	if u == nil || !strings.EqualFold(u.Scheme, "https") {
		return errors.New("refusing non-HTTPS redirect")
	}
	if u.User != nil {
		return errors.New("refusing redirect with userinfo")
	}
	if isRestrictedInstallerRedirectHost(u.Hostname()) {
		return errors.New("refusing redirect to local or private address")
	}
	return nil
}

func cloneInstallerHTTPClient(hc *http.Client, rawURL string) *http.Client {
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Minute}
	}
	cloned := *hc
	origCheck := hc.CheckRedirect
	enforceStrict := !installerAllowUnsafeRedirects && !isInstallerLoopbackURL(rawURL)
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if enforceStrict {
			if err := validateInstallerRedirectURL(req.URL); err != nil {
				return err
			}
		}
		if origCheck != nil {
			return origCheck(req, via)
		}
		return nil
	}
	return &cloned
}

func installerAttemptContext(ctx context.Context, idx, total int, clientTimeout time.Duration) (context.Context, context.CancelFunc) {
	remaining := total - idx
	if remaining <= 1 {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok {
		rem := time.Until(deadline)
		if rem <= 0 {
			return ctx, func() {}
		}
		budget := rem / time.Duration(remaining)
		if budget < time.Millisecond {
			budget = time.Millisecond
		}
		return context.WithTimeout(ctx, budget)
	}
	if clientTimeout > 0 {
		budget := clientTimeout / time.Duration(remaining)
		if budget < time.Millisecond {
			budget = time.Millisecond
		}
		return context.WithTimeout(ctx, budget)
	}
	return ctx, func() {}
}

type installerCancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *installerCancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	if c.cancel != nil {
		c.cancel()
	}
	return err
}

func detectInstallerTimeZone() string {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		return strings.TrimPrefix(tz, ":")
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		if tz := strings.TrimSpace(string(b)); tz != "" {
			return tz
		}
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if idx := strings.Index(target, "zoneinfo/"); idx >= 0 {
			return strings.TrimSpace(target[idx+len("zoneinfo/"):])
		}
	}
	if tz := strings.TrimSpace(time.Local.String()); tz != "" && tz != "Local" {
		return tz
	}
	return ""
}

func isChinaInstallerTZ(tz string) bool {
	switch strings.TrimSpace(tz) {
	case "Asia/Shanghai", "Asia/Chongqing", "Asia/Harbin", "Asia/Urumqi", "PRC":
		return true
	default:
		return false
	}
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
	for {
		now := installerMirrorNow()
		o.mirrorMu.Lock()
		ttl := o.chinaCacheTTL
		if ttl <= 0 {
			ttl = geoIPCacheTTL
		}
		if o.chinaChecked && (o.chinaCheckedAt.IsZero() || now.Sub(o.chinaCheckedAt) < ttl) {
			res := o.chinaDetected
			o.mirrorMu.Unlock()
			return res
		}
		if ch := o.chinaInflight; ch != nil {
			o.mirrorMu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				tz := ""
				if installerLocalTZFunc != nil {
					tz = installerLocalTZFunc()
				}
				return isChinaInstallerTZ(tz)
			}
		}
		ch := make(chan struct{})
		o.chinaInflight = ch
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
		if !resolved && ctx.Err() != nil {
			o.mirrorMu.Lock()
			o.chinaInflight = nil
			close(ch)
			o.mirrorMu.Unlock()
			tz := ""
			if installerLocalTZFunc != nil {
				tz = installerLocalTZFunc()
			}
			return isChinaInstallerTZ(tz)
		}
		usedTTL := geoIPCacheTTL
		if !resolved {
			usedTTL = geoIPFailTTL
			// Fall back to local timezone hint only when all GeoIP probes are unreachable.
			tz := ""
			if installerLocalTZFunc != nil {
				tz = installerLocalTZFunc()
			}
			detected = isChinaInstallerTZ(tz)
		}

		o.mirrorMu.Lock()
		o.chinaDetected = detected
		o.chinaChecked = true
		o.chinaCheckedAt = installerMirrorNow()
		o.chinaCacheTTL = usedTTL
		o.chinaInflight = nil
		close(ch)
		o.mirrorMu.Unlock()
		return detected
	}
}

func githubCandidates(ctx context.Context, o *options, rawURL string) []string {
	trimmed := strings.TrimSpace(rawURL)
	if !canMirrorGitHubURL(trimmed) {
		return []string{trimmed}
	}
	mode, err := normalizeMirrorMode(o.Mirror)
	if err != nil || mode == "off" {
		return []string{trimmed}
	}
	mirrored := wrapGHProxyURL(o.MirrorBase, trimmed)
	if mode == "gh-proxy" {
		return []string{mirrored, trimmed}
	}
	// auto mode: prefer gh-proxy.org for China IP (fallback direct); prefer direct elsewhere (fallback gh-proxy.org).
	if detectChinaIP(ctx, o) {
		return []string{mirrored, trimmed}
	}
	return []string{trimmed, mirrored}
}

func doGitHubCandidateGET(ctx context.Context, o *options, rawURL, targetURL string, idx, total int, accept string) (*http.Response, error) {
	client := cloneInstallerHTTPClient(o.HTTP, rawURL)
	attemptCtx, attemptCancel := installerAttemptContext(ctx, idx, total, client.Timeout)
	req, err := http.NewRequestWithContext(attemptCtx, "GET", targetURL, nil)
	if err != nil {
		attemptCancel()
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "enginex-installer")
	resp, err := client.Do(req)
	if err != nil {
		attemptCancel()
		return nil, err
	}
	resp.Body = &installerCancelReadCloser{ReadCloser: resp.Body, cancel: attemptCancel}
	return resp, nil
}

func doGitHubGET(ctx context.Context, o *options, rawURL, accept string) (*http.Response, error) {
	candidates := githubCandidates(ctx, o, rawURL)
	var lastErr error
	for i, target := range candidates {
		resp, err := doGitHubCandidateGET(ctx, o, rawURL, target, i, len(candidates), accept)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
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
