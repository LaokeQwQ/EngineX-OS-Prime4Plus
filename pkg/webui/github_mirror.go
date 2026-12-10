package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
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

	// githubAllowUnsafeRedirects is a test-only escape hatch so httptest.Server
	// redirect scenarios can opt out of the HTTPS/public-IP redirect guard when needed.
	githubAllowUnsafeRedirects bool

	githubMirrorGeoMu       sync.Mutex
	githubMirrorGeoChecked  time.Time
	githubMirrorGeoTTL      time.Duration
	githubMirrorGeoIsCN     bool
	githubMirrorGeoInflight chan struct{}
)

const (
	githubMirrorGeoCacheTTL = time.Hour
	githubMirrorGeoFailTTL  = 60 * time.Second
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
	githubMirrorGeoTTL = 0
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

// wrapGitHubMirrorURL rewrites only official HTTPS GitHub URLs (default/443 port,
// no userinfo) to https://gh-proxy.org/<original_https_url>. Localhost, private IPs,
// HTTP URLs, custom ports, credentials, and non-GitHub hosts are never rewritten.
func wrapGitHubMirrorURL(rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return "", false
	}
	if port := u.Port(); port != "" && port != "443" {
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
	return prefix + "/" + trimmed, true
}

func isLoopbackTestURL(rawURL string) bool {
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

func isRestrictedRedirectHost(host string) bool {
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
			// Block RFC 6598 shared/CGNAT address space (100.64.0.0/10).
			if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
				return true
			}
		}
	}
	return false
}

func validateGitHubRedirectURL(u *url.URL) error {
	if u == nil || !strings.EqualFold(u.Scheme, "https") {
		return errors.New("refusing non-HTTPS redirect")
	}
	if u.User != nil {
		return errors.New("refusing redirect with userinfo")
	}
	if isRestrictedRedirectHost(u.Hostname()) {
		return errors.New("refusing redirect to local or private address")
	}
	return nil
}

// cloneGitHubHTTPClient returns a shallow clone of hc with a strict CheckRedirect
// policy enforcing HTTPS, no userinfo, and no loopback/link-local/private IP SSRF.
func cloneGitHubHTTPClient(hc *http.Client, rawURL string) *http.Client {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	cloned := *hc
	origCheck := hc.CheckRedirect
	enforceStrict := !githubAllowUnsafeRedirects && !isLoopbackTestURL(rawURL)
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if enforceStrict {
			if err := validateGitHubRedirectURL(req.URL); err != nil {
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

// githubAttemptContext bounds an individual candidate attempt so that a hanging
// first route leaves remaining timeout budget for the fallback route.
func githubAttemptContext(ctx context.Context, idx, total int, clientTimeout time.Duration) (context.Context, context.CancelFunc) {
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

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	if c.cancel != nil {
		c.cancel()
	}
	return err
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
	var urls []string
	for _, endpoint := range githubMirrorGeoIPURLs {
		if u := strings.TrimSpace(endpoint); u != "" {
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 {
		return false, false
	}
	timeout := githubMirrorGeoTimeout
	if dl, hasDL := ctx.Deadline(); hasDL {
		if rem := time.Until(dl) / 3; rem > 0 && rem < timeout {
			if rem < 250*time.Millisecond {
				rem = 250 * time.Millisecond
			}
			timeout = rem
		}
	}
	pctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	type geoRes struct {
		cn bool
		ok bool
	}
	ch := make(chan geoRes, len(urls))
	for _, endpoint := range urls {
		go func(ep string) {
			req, err := http.NewRequestWithContext(pctx, http.MethodGet, ep, nil)
			if err != nil {
				ch <- geoRes{}
				return
			}
			req.Header.Set("User-Agent", "EngineX-OS")
			req.Header.Set("Accept", "application/json, text/plain")
			resp, err := hc.Do(req)
			if err != nil {
				ch <- geoRes{}
				return
			}
			b, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
			resp.Body.Close()
			if rerr != nil || resp.StatusCode != http.StatusOK {
				ch <- geoRes{}
				return
			}
			if cn, parsed := parseGeoIPChina(b); parsed {
				ch <- geoRes{cn: cn, ok: true}
				return
			}
			ch <- geoRes{}
		}(endpoint)
	}
	for range urls {
		select {
		case r := <-ch:
			if r.ok {
				return r.cn, true
			}
		case <-ctx.Done():
			return false, false
		}
	}
	return false, false
}

func chinaTimeZoneFallback(tzHint string) bool {
	tz := strings.TrimSpace(tzHint)
	if tz == "" && githubMirrorTZFunc != nil {
		tz = githubMirrorTZFunc()
	}
	return isChinaTimeZone(tz)
}

// isChinaIP returns whether the deck appears to be on a Mainland China IP.
// Successful GeoIP results are cached for 1h; offline probe failures fall back to
// the saved/local timezone hint and are cached for only 60s so recovery after boot
// happens promptly. Concurrent callers are deduplicated via singleflight.
func isChinaIP(ctx context.Context, tzHint string) bool {
	for {
		now := githubMirrorNow()
		githubMirrorGeoMu.Lock()
		ttl := githubMirrorGeoTTL
		if ttl <= 0 {
			ttl = githubMirrorGeoCacheTTL
		}
		if !githubMirrorGeoChecked.IsZero() && now.Sub(githubMirrorGeoChecked) < ttl {
			cn := githubMirrorGeoIsCN
			githubMirrorGeoMu.Unlock()
			return cn
		}
		if ch := githubMirrorGeoInflight; ch != nil {
			githubMirrorGeoMu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return chinaTimeZoneFallback(tzHint)
			}
		}
		ch := make(chan struct{})
		githubMirrorGeoInflight = ch
		githubMirrorGeoMu.Unlock()

		cn, ok := probeChinaIP(ctx)
		if !ok && ctx.Err() != nil {
			githubMirrorGeoMu.Lock()
			githubMirrorGeoInflight = nil
			close(ch)
			githubMirrorGeoMu.Unlock()
			return chinaTimeZoneFallback(tzHint)
		}
		usedTTL := githubMirrorGeoCacheTTL
		if !ok {
			usedTTL = githubMirrorGeoFailTTL
			cn = chinaTimeZoneFallback(tzHint)
		}

		githubMirrorGeoMu.Lock()
		githubMirrorGeoChecked = githubMirrorNow()
		githubMirrorGeoTTL = usedTTL
		githubMirrorGeoIsCN = cn
		githubMirrorGeoInflight = nil
		close(ch)
		githubMirrorGeoMu.Unlock()
		return cn
	}
}

type githubCandidate struct {
	url      string
	mirrored bool
}

func githubCandidateURLs(ctx context.Context, rawURL, mode, tzHint string) []githubCandidate {
	trimmed := strings.TrimSpace(rawURL)
	mirrored, canWrap := wrapGitHubMirrorURL(trimmed)
	if !canWrap || mode == "off" {
		return []githubCandidate{{url: trimmed, mirrored: false}}
	}
	if mode == "gh-proxy" {
		return []githubCandidate{
			{url: mirrored, mirrored: true},
			{url: trimmed, mirrored: false},
		}
	}
	// mode == "auto" (default): pick preferred route first and keep the other as transparent fallback.
	if isChinaIP(ctx, tzHint) {
		return []githubCandidate{
			{url: mirrored, mirrored: true},
			{url: trimmed, mirrored: false},
		}
	}
	return []githubCandidate{
		{url: trimmed, mirrored: false},
		{url: mirrored, mirrored: true},
	}
}

// githubDoCandidateGET issues a single candidate GET with a safe cloned client
// (strict HTTPS/non-private CheckRedirect) and a bounded per-attempt timeout.
func githubDoCandidateGET(ctx context.Context, hc *http.Client, rawURL, targetURL string, idx, total int, headers http.Header) (*http.Response, error) {
	client := cloneGitHubHTTPClient(hc, rawURL)
	attemptCtx, attemptCancel := githubAttemptContext(ctx, idx, total, client.Timeout)
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		attemptCancel()
		return nil, err
	}
	req.Header.Set("User-Agent", "EngineX-OS")
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		attemptCancel()
		return nil, err
	}
	resp.Body = &cancelReadCloser{ReadCloser: resp.Body, cancel: attemptCancel}
	return resp, nil
}

// githubDoGET executes an HTTP GET for rawURL with GitHub mirror routing, bounded
// per-attempt timeouts, strict redirect validation, and transparent fallback on
// network errors or ANY non-200 status when another candidate remains.
func githubDoGET(ctx context.Context, hc *http.Client, rawURL, mode, tzHint string, headers http.Header) (*http.Response, error) {
	candidates := githubCandidateURLs(ctx, rawURL, mode, tzHint)
	var lastErr error
	for i, c := range candidates {
		resp, err := githubDoCandidateGET(ctx, hc, rawURL, c.url, i, len(candidates), headers)
		hasFallback := i < len(candidates)-1
		if err != nil {
			lastErr = err
			if hasFallback && ctx.Err() == nil {
				continue
			}
			return nil, err
		}
		if hasFallback && resp.StatusCode != http.StatusOK && ctx.Err() == nil {
			resp.Body.Close()
			lastErr = errors.New("HTTP " + resp.Status)
			continue
		}
		return resp, nil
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

func (s *Server) githubCandidateURLs(ctx context.Context, rawURL string) []githubCandidate {
	mode, tz := s.githubMirrorSettings()
	return githubCandidateURLs(ctx, rawURL, mode, tz)
}

func (s *Server) githubDoGET(ctx context.Context, hc *http.Client, rawURL string, headers http.Header) (*http.Response, error) {
	mode, tz := s.githubMirrorSettings()
	return githubDoGET(ctx, hc, rawURL, mode, tz, headers)
}
