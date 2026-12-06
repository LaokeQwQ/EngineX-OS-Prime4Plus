package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// GitHub Mirror / China IP accelerator (https://gh-proxy.org/<original_https_url>).
// Strict host allowlist ensures localhost, 127.0.0.1, private IPs, and custom httptest
// endpoints are NEVER rewritten.

var (
	githubMirrorPrefix = "https://gh-proxy.org/"
	githubMirrorHosts  = map[string]bool{
		"github.com":                           true,
		"api.github.com":                       true,
		"raw.githubusercontent.com":            true,
		"objects.githubusercontent.com":        true,
		"release-assets.githubusercontent.com": true,
		"gist.githubusercontent.com":           true,
		"codeload.github.com":                  true,
	}

	// Overridable in tests for deterministic China IP / GeoIP / fallback verification.
	githubMirrorGeoIPURLs = []string{
		"https://myip.ipip.net/json",
		"https://api.ip.sb/geoip",
		"https://ipinfo.io/country",
	}
	githubMirrorGeoIPClient *http.Client
	githubMirrorNow         = time.Now
	githubMirrorTZFunc      = detectLocalTimeZone

	githubMirrorGeoMu      sync.Mutex
	githubMirrorGeoChecked time.Time
	githubMirrorGeoIsCN    bool
)

const (
	githubMirrorGeoCacheTTL = time.Hour
	githubMirrorGeoTimeout  = 3 * time.Second
)

var chinaTimeZones = map[string]bool{
	"Asia/Shanghai":  true,
	"Asia/Chongqing": true,
	"Asia/Harbin":    true,
	"Asia/Urumqi":    true,
	"PRC":            true,
}

func resetGitHubMirrorGeoCache() {
	githubMirrorGeoMu.Lock()
	githubMirrorGeoChecked = time.Time{}
	githubMirrorGeoIsCN = false
	githubMirrorGeoMu.Unlock()
}

func detectLocalTimeZone() string {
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
	return ""
}

func isChinaTimeZone(tz string) bool {
	return chinaTimeZones[strings.TrimSpace(tz)]
}

// wrapGitHubMirrorURL rewrites only official HTTPS GitHub URLs to
// https://gh-proxy.org/<original_https_url>. Localhost, private IPs, HTTP URLs,
// and non-GitHub hosts are never rewritten.
func wrapGitHubMirrorURL(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if !githubMirrorHosts[host] {
		return "", false
	}
	prefix := strings.TrimRight(githubMirrorPrefix, "/")
	if prefix == "" {
		return "", false
	}
	return prefix + "/" + rawURL, true
}

func parseGeoIPChina(body []byte) (isCN bool, ok bool) {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return false, false
	}
	// Plain-text response (e.g. ipinfo.io/country -> "CN" or "US").
	if len(text) == 2 && text[0] >= 'A' && text[0] <= 'Z' && text[1] >= 'A' && text[1] <= 'Z' {
		return text == "CN", true
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return false, false
	}
	for _, key := range []string{"country_code", "countryCode", "country"} {
		if v, exists := obj[key]; exists {
			if s, okStr := v.(string); okStr && strings.TrimSpace(s) != "" {
				c := strings.TrimSpace(s)
				return strings.EqualFold(c, "CN") || c == "中国" || strings.EqualFold(c, "China"), true
			}
		}
	}
	// myip.ipip.net/json format: {"ret":"ok","data":{"ip":"...","location":["中国","上海",...]}}
	if data, okMap := obj["data"].(map[string]any); okMap {
		if c, okStr := data["country"].(string); okStr && strings.TrimSpace(c) != "" {
			cc := strings.TrimSpace(c)
			return strings.EqualFold(cc, "CN") || cc == "中国" || strings.EqualFold(cc, "China"), true
		}
		if loc, okArr := data["location"].([]any); okArr && len(loc) > 0 {
			if s, okStr := loc[0].(string); okStr && strings.TrimSpace(s) != "" {
				cc := strings.TrimSpace(s)
				return strings.EqualFold(cc, "CN") || cc == "中国" || strings.EqualFold(cc, "China"), true
			}
		}
	}
	return false, false
}

func probeChinaIP(ctx context.Context) (isCN bool, ok bool) {
	hc := githubMirrorGeoIPClient
	if hc == nil {
		hc = &http.Client{Timeout: githubMirrorGeoTimeout}
	}
	for _, endpoint := range githubMirrorGeoIPURLs {
		if strings.TrimSpace(endpoint) == "" {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, githubMirrorGeoTimeout)
		req, err := http.NewRequestWithContext(pctx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "EngineX-OS")
		req.Header.Set("Accept", "application/json, text/plain")
		resp, err := hc.Do(req)
		if err != nil {
			cancel()
			continue
		}
		b, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		resp.Body.Close()
		cancel()
		if rerr != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		if cn, parsed := parseGeoIPChina(b); parsed {
			return cn, true
		}
	}
	return false, false
}

// isChinaIP returns whether the deck appears to be on a Mainland China IP, cached for 1h.
// Falls back to the saved/local timezone hint if GeoIP probes are unreachable.
func isChinaIP(ctx context.Context, tzHint string) bool {
	now := githubMirrorNow()
	githubMirrorGeoMu.Lock()
	if !githubMirrorGeoChecked.IsZero() && now.Sub(githubMirrorGeoChecked) < githubMirrorGeoCacheTTL {
		cn := githubMirrorGeoIsCN
		githubMirrorGeoMu.Unlock()
		return cn
	}
	githubMirrorGeoMu.Unlock()

	cn, ok := probeChinaIP(ctx)
	if !ok {
		tz := strings.TrimSpace(tzHint)
		if tz == "" && githubMirrorTZFunc != nil {
			tz = githubMirrorTZFunc()
		}
		cn = isChinaTimeZone(tz)
	}

	githubMirrorGeoMu.Lock()
	githubMirrorGeoChecked = githubMirrorNow()
	githubMirrorGeoIsCN = cn
	githubMirrorGeoMu.Unlock()
	return cn
}

type githubCandidate struct {
	url      string
	mirrored bool
}

func githubCandidateURLs(ctx context.Context, rawURL, mode, tzHint string) []githubCandidate {
	mirrored, canWrap := wrapGitHubMirrorURL(rawURL)
	if !canWrap || mode == "off" {
		return []githubCandidate{{url: rawURL, mirrored: false}}
	}
	if mode == "gh-proxy" {
		return []githubCandidate{{url: mirrored, mirrored: true}}
	}
	// mode == "auto" (default): pick preferred route first and keep the other as transparent fallback.
	if isChinaIP(ctx, tzHint) {
		return []githubCandidate{
			{url: mirrored, mirrored: true},
			{url: rawURL, mirrored: false},
		}
	}
	return []githubCandidate{
		{url: rawURL, mirrored: false},
		{url: mirrored, mirrored: true},
	}
}

// githubDoGET executes an HTTP GET for rawURL with GitHub mirror routing & transparent fallback.
func githubDoGET(ctx context.Context, hc *http.Client, rawURL, mode, tzHint string, headers http.Header) (*http.Response, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	candidates := githubCandidateURLs(ctx, rawURL, mode, tzHint)
	var lastResp *http.Response
	var lastErr error
	for i, c := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "EngineX-OS")
		for k, vals := range headers {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		resp, err := hc.Do(req)
		hasFallback := i < len(candidates)-1
		if err != nil {
			lastErr = err
			if hasFallback && ctx.Err() == nil {
				continue
			}
			return nil, err
		}
		// Transparent fallback when the first route fails with 5xx/429 (or proxy 403/404).
		retryableStatus := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests ||
			(c.mirrored && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound))
		if hasFallback && retryableStatus && ctx.Err() == nil {
			resp.Body.Close()
			lastResp = nil
			lastErr = errors.New("HTTP " + resp.Status)
			continue
		}
		return resp, nil
	}
	if lastResp != nil {
		return lastResp, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("request failed")
}

func (s *Server) githubMirrorSettings() (mode, tz string) {
	if s == nil {
		return "auto", ""
	}
	s.uiMu.Lock()
	mode = s.loadUI().GitHubMirror
	tz = s.loadSavedTimeZoneLocked()
	s.uiMu.Unlock()
	if mode == "" {
		mode = "auto"
	}
	return mode, tz
}

func (s *Server) githubDoGET(ctx context.Context, hc *http.Client, rawURL string, headers http.Header) (*http.Response, error) {
	mode, tz := s.githubMirrorSettings()
	return githubDoGET(ctx, hc, rawURL, mode, tz, headers)
}
