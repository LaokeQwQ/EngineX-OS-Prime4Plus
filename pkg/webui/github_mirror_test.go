package webui

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/releasesig"
)

func TestDefaultGitHubRepoIsPrime4Plus(t *testing.T) {
	if defaultGitHubRepo != "LaokeQwQ/EngineX-OS-Prime4Plus" {
		t.Fatalf("defaultGitHubRepo = %q, want LaokeQwQ/EngineX-OS-Prime4Plus", defaultGitHubRepo)
	}
}

func TestWrapGitHubMirrorURLAllowlist(t *testing.T) {
	oldPrefix := githubMirrorPrefix
	githubMirrorPrefix = "https://gh-proxy.org/"
	t.Cleanup(func() { githubMirrorPrefix = oldPrefix })

	allowed := []string{
		"https://api.github.com/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest",
		"https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0/PRIME4PLUS-Update.img",
		"https://github.com:443/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0/PRIME4PLUS-Update.img",
		"https://raw.githubusercontent.com/LaokeQwQ/EngineX-OS-Prime4Plus/main/README.md",
		"https://objects.githubusercontent.com/github-production-release-asset/foo",
		"https://release-assets.githubusercontent.com/asset.tar.gz",
		"https://gist.githubusercontent.com/user/id/raw/file",
		"https://codeload.github.com/LaokeQwQ/EngineX-OS-Prime4Plus/tar.gz/main",
	}
	for _, u := range allowed {
		got, ok := wrapGitHubMirrorURL("  " + u + "  ")
		want := "https://gh-proxy.org/" + u
		if !ok || got != want {
			t.Errorf("wrapGitHubMirrorURL(%q) = (%q, %v), want (%q, true)", u, got, ok, want)
		}
	}

	blocked := []string{
		"http://github.com/LaokeQwQ/EngineX-OS-Prime4Plus",
		"https://127.0.0.1:8443/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest",
		"http://127.0.0.1:8080/api/ui",
		"https://localhost:9000/file.img",
		"https://192.168.1.5/file.img",
		"https://evil-github.com/file.img",
		"https://github.com.evil.example/file.img",
		"https://user:pass@github.com/private",
		"https://github.com:8443/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0/file.img",
		"https://api.github.com:8080/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest",
	}
	for _, u := range blocked {
		if got, ok := wrapGitHubMirrorURL(u); ok || got != "" {
			t.Errorf("wrapGitHubMirrorURL(%q) unexpectedly wrapped -> (%q, %v)", u, got, ok)
		}
	}
}

func TestGeoIPChinaDetectionCacheAndTimezoneFallback(t *testing.T) {
	oldURLs := githubMirrorGeoIPURLs
	oldClient := githubMirrorGeoIPClient
	oldNow := githubMirrorNow
	oldTZ := githubMirrorTZFunc
	t.Cleanup(func() {
		githubMirrorGeoIPURLs = oldURLs
		githubMirrorGeoIPClient = oldClient
		githubMirrorNow = oldNow
		githubMirrorTZFunc = oldTZ
		resetGitHubMirrorGeoCache()
	})

	cases := []struct {
		name string
		body string
		want bool
	}{
		{"ipip CN", `{"ret":"ok","data":{"ip":"1.2.3.4","location":["中国","上海","上海","","电信"]}}`, true},
		{"ip.sb CN", `{"country_code":"CN","country":"China"}`, true},
		{"ipinfo CN", "CN\n", true},
		{"ipinfo US", "US\n", false},
		{"ip.sb JP", `{"country_code":"JP","country":"Japan"}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetGitHubMirrorGeoCache()
			hits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
			githubMirrorGeoIPURLs = []string{srv.URL}
			githubMirrorGeoIPClient = srv.Client()
			githubMirrorNow = func() time.Time { return now }
			githubMirrorTZFunc = func() string { return "UTC" }

			if got := isChinaIP(context.Background(), ""); got != tc.want {
				t.Fatalf("isChinaIP = %v, want %v", got, tc.want)
			}
			// Cached for 1h: second call must not hit the GeoIP server again.
			now = now.Add(30 * time.Minute)
			if got := isChinaIP(context.Background(), ""); got != tc.want || hits != 1 {
				t.Fatalf("cached isChinaIP = %v hits=%d, want %v hits=1", got, hits, tc.want)
			}
		})
	}

	// Unreachable GeoIP falls back to saved/local timezone hint, and caches failure for ONLY 60s (not 1h).
	resetGitHubMirrorGeoCache()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	githubMirrorNow = func() time.Time { return now }
	var probeHits atomic.Int32
	var online atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probeHits.Add(1)
		if !online.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("CN\n"))
	}))
	defer srv.Close()
	githubMirrorGeoIPURLs = []string{srv.URL}
	githubMirrorGeoIPClient = srv.Client()
	githubMirrorTZFunc = func() string { return "America/Los_Angeles" }
	if !isChinaIP(context.Background(), "Asia/Shanghai") {
		t.Fatal("expected timezone hint Asia/Shanghai to detect China when GeoIP fails")
	}
	// Still cached within 60s failure TTL.
	now = now.Add(30 * time.Second)
	_ = isChinaIP(context.Background(), "America/New_York")
	if probeHits.Load() != 1 {
		t.Fatalf("expected failure cache hit within 60s, hits=%d", probeHits.Load())
	}
	// After 61s, failure TTL expires and probe retries now that network is online!
	online.Store(true)
	now = now.Add(31 * time.Second)
	if !isChinaIP(context.Background(), "America/New_York") || probeHits.Load() != 2 {
		t.Fatalf("expected GeoIP re-probe after 60s failure TTL: hits=%d", probeHits.Load())
	}

	// Singleflight: 10 concurrent callers on cold cache issue exactly 1 GeoIP request!
	resetGitHubMirrorGeoCache()
	var sfHits atomic.Int32
	gate := make(chan struct{})
	sfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sfHits.Add(1)
		<-gate
		w.Write([]byte("CN\n"))
	}))
	defer sfSrv.Close()
	githubMirrorGeoIPURLs = []string{sfSrv.URL}
	githubMirrorGeoIPClient = sfSrv.Client()
	var wg sync.WaitGroup
	results := make([]bool, 10)
	for i := range 10 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = isChinaIP(context.Background(), "")
		}(i)
	}
	time.Sleep(40 * time.Millisecond)
	close(gate)
	wg.Wait()
	if sfHits.Load() != 1 {
		t.Fatalf("GeoIP singleflight hits = %d, want 1", sfHits.Load())
	}
	for i, r := range results {
		if !r {
			t.Fatalf("caller %d got false, want true", i)
		}
	}
}

type mirrorRoundTripFunc func(*http.Request) (*http.Response, error)

func (f mirrorRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHubDoGETRoutingAndTransparentFallback(t *testing.T) {
	oldPrefix := githubMirrorPrefix
	oldURLs := githubMirrorGeoIPURLs
	oldClient := githubMirrorGeoIPClient
	oldNow := githubMirrorNow
	t.Cleanup(func() {
		githubMirrorPrefix = oldPrefix
		githubMirrorGeoIPURLs = oldURLs
		githubMirrorGeoIPClient = oldClient
		githubMirrorNow = oldNow
		resetGitHubMirrorGeoCache()
	})

	githubMirrorPrefix = "https://gh-proxy.org/"
	target := "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0/SHA256SUMS.txt"
	mirrored := "https://gh-proxy.org/" + target

	setGeoCN := func(cn bool) {
		resetGitHubMirrorGeoCache()
		githubMirrorGeoMu.Lock()
		githubMirrorGeoChecked = time.Now()
		githubMirrorGeoTTL = githubMirrorGeoCacheTTL
		githubMirrorGeoIsCN = cn
		githubMirrorGeoMu.Unlock()
	}

	makeResp := func(status int, body string) *http.Response {
		return &http.Response{
			StatusCode: status,
			Status:     http.StatusText(status),
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}
	}

	// 1. Auto mode on CN IP: retries next candidate on ANY non-200 status (400, 403, 404, 502).
	setGeoCN(true)
	for _, code := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusBadGateway} {
		var mu sync.Mutex
		var visited []string
		hc := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			visited = append(visited, r.URL.String())
			mu.Unlock()
			if r.URL.String() == mirrored {
				return makeResp(code, "proxy rejected"), nil
			}
			return makeResp(http.StatusOK, "direct-ok"), nil
		})}
		resp, err := githubDoGET(context.Background(), hc, target, "auto", "", nil)
		if err != nil {
			t.Fatalf("status %d fallback error: %v", code, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(b) != "direct-ok" || !slices.Equal(visited, []string{mirrored, target}) {
			t.Fatalf("status %d fallback: body=%q visited=%v", code, b, visited)
		}
	}

	// 2. Bounded per-attempt timeout: candidate 1 hangs until its per-attempt ctx expires,
	// leaving remaining parent ctx budget for candidate 2 to succeed!
	setGeoCN(true)
	var visited []string
	var mu sync.Mutex
	parentCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	hcHang := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		visited = append(visited, r.URL.String())
		mu.Unlock()
		if r.URL.String() == mirrored {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return makeResp(http.StatusOK, "direct-recovered"), nil
	})}
	resp, err := githubDoGET(parentCtx, hcHang, target, "auto", "", nil)
	if err != nil {
		t.Fatalf("bounded per-attempt timeout failed to fall back: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "direct-recovered" || !slices.Equal(visited, []string{mirrored, target}) {
		t.Fatalf("bounded timeout fallback: body=%q visited=%v", b, visited)
	}

	// 3. mode=gh-proxy includes direct GitHub fallback ([mirrored, direct]); mode=off uses direct only.
	visited = nil
	hcProxyFail := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		visited = append(visited, r.URL.String())
		if r.URL.String() == mirrored {
			return makeResp(http.StatusForbidden, "waf"), nil
		}
		return makeResp(http.StatusOK, "fallback-ok"), nil
	})}
	resp, err = githubDoGET(context.Background(), hcProxyFail, target, "gh-proxy", "", nil)
	if err != nil {
		t.Fatalf("gh-proxy mode fallback failed: %v", err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "fallback-ok" || !slices.Equal(visited, []string{mirrored, target}) {
		t.Fatalf("gh-proxy fallback: body=%q visited=%v", b, visited)
	}

	visited = nil
	hcOff := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		visited = append(visited, r.URL.String())
		return makeResp(http.StatusOK, "ok"), nil
	})}
	resp, err = githubDoGET(context.Background(), hcOff, target, "off", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !slices.Equal(visited, []string{target}) {
		t.Fatalf("off mode visited=%v", visited)
	}
}

func TestGitHubRedirectPolicyBlocksDowngradeAndSSRF(t *testing.T) {
	for _, bad := range []string{
		"http://github.com/asset",
		"https://user:token@github.com/asset",
		"https://127.0.0.1/admin",
		"https://localhost/admin",
		"https://foo.localhost/admin",
		"https://printer.local/admin",
		"https://10.0.0.5/internal",
		"https://172.16.0.1/internal",
		"https://192.168.1.1/router",
		"https://169.254.169.254/latest/meta-data",
		"https://100.64.0.1/tailnet",
		"https://[::1]/loopback",
		"https://[::ffff:127.0.0.1]/mapped",
	} {
		u, err := url.Parse(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateGitHubRedirectURL(u); err == nil {
			t.Errorf("validateGitHubRedirectURL(%q) = nil, want error", bad)
		}
	}
	good, _ := url.Parse("https://objects.githubusercontent.com/github-production-release-asset/123")
	if err := validateGitHubRedirectURL(good); err != nil {
		t.Fatalf("validateGitHubRedirectURL(good) = %v", err)
	}

	// Verify end-to-end via cloneGitHubHTTPClient CheckRedirect rejecting proxy redirect to 127.0.0.1.
	target := "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0/file.img"
	hc := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "gh-proxy.org" || r.URL.Host == "github.com" {
			h := make(http.Header)
			h.Set("Location", "https://127.0.0.1:8443/secret")
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     h,
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    r,
			}, nil
		}
		t.Fatalf("SSRF redirect was followed to %s!", r.URL.String())
		return nil, nil
	})}
	_, err := githubDoGET(context.Background(), hc, target, "off", "", nil)
	if err == nil || !strings.Contains(err.Error(), "local or private") {
		t.Fatalf("expected SSRF redirect refusal, got %v", err)
	}
}

func TestCorruptHTTP200ProxyFallsBackAcrossUpdateFlow(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldKeys := releaseTrustedKeys
	releaseTrustedKeys = func() ([]ed25519.PublicKey, error) { return []ed25519.PublicKey{pub}, nil }
	t.Cleanup(func() { releaseTrustedKeys = oldKeys })

	payload := []byte("real-signed-bundle-payload-bytes")
	sumBytes := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sumBytes[:])
	const (
		assetName = "PRIME4PLUS-9.9.9-EngineX-OS-Update.img"
		tag       = "v9.9.9"
	)
	sums := []byte(wantSHA + "  " + assetName + "\n" + releasesig.TagDigest(tag) + "  " + releasesig.TagEntryName + "\n")
	sig, err := releasesig.Sign(priv, sums)
	if err != nil {
		t.Fatal(err)
	}

	const apiURL = "https://api.github.com/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest"
	const dlBase = "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v9.9.9/"
	const assetURL = dlBase + assetName
	const sumsURL = dlBase + releasesig.SumsAssetName
	const sigURL = dlBase + releasesig.SigAssetName

	makeResp := func(status int, body []byte) *http.Response {
		return &http.Response{
			StatusCode:    status,
			Status:        http.StatusText(status),
			ContentLength: int64(len(body)),
			Header:        make(http.Header),
			Body:          io.NopCloser(strings.NewReader(string(body))),
		}
	}

	var mu sync.Mutex
	var visited []string
	hc := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		u := r.URL.String()
		mu.Lock()
		visited = append(visited, u)
		mu.Unlock()
		// Every gh-proxy.org request returns HTTP 200 with a Cloudflare HTML challenge page!
		if strings.HasPrefix(u, "https://gh-proxy.org/") {
			return makeResp(http.StatusOK, []byte("<html><body>Just a moment...</body></html>")), nil
		}
		switch u {
		case apiURL:
			return makeResp(http.StatusOK, []byte(`{"tag_name":"v9.9.9","html_url":"https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/v9.9.9","assets":[{"name":"`+assetName+`","browser_download_url":"`+assetURL+`"}]}`)), nil
		case sumsURL:
			return makeResp(http.StatusOK, sums), nil
		case sigURL:
			return makeResp(http.StatusOK, sig), nil
		case assetURL:
			return makeResp(http.StatusOK, payload), nil
		default:
			return makeResp(http.StatusNotFound, nil), nil
		}
	})}

	uiDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("github_mirror=gh-proxy\n"), 0o644)
	verFile := filepath.Join(t.TempDir(), "version.txt")
	_ = os.WriteFile(verFile, []byte("5.4.0\n"), 0o644)

	s := New(Config{UIDir: uiDir, StateDir: t.TempDir(), HTTP: hc, VersionFile: verFile}, nil)
	defer s.Close()

	// 1. checkRelease: HTTP 200 HTML from gh-proxy fails JSON decode -> falls back to direct GitHub!
	st := s.checkRelease(context.Background(), "LaokeQwQ/EngineX-OS-Prime4Plus")
	if st.Error != "" || st.Latest != "v9.9.9" {
		t.Fatalf("checkRelease did not fall back on corrupt HTTP 200 proxy body: %+v (visited=%v)", st, visited)
	}

	// 2. signedAssetDigest: HTTP 200 HTML from gh-proxy fails Ed25519 -> falls back to direct GitHub!
	gotSHA, msg := s.signedAssetDigest(assetURL, tag)
	if msg != "" || gotSHA != wantSHA {
		t.Fatalf("signedAssetDigest did not fall back on corrupt HTTP 200 proxy body: sha=%q msg=%q (visited=%v)", gotSHA, msg, visited)
	}

	// 3. downloadBundle: HTTP 200 HTML from gh-proxy fails SHA-256 -> falls back to direct GitHub!
	dest := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if dmsg := s.downloadBundle(assetURL, dest, wantSHA); dmsg != "" {
		t.Fatalf("downloadBundle did not fall back on corrupt HTTP 200 proxy body: %q (visited=%v)", dmsg, visited)
	}
	gotBytes, err := os.ReadFile(dest)
	if err != nil || string(gotBytes) != string(payload) {
		t.Fatalf("downloadBundle wrote wrong bytes: err=%v got=%q", err, gotBytes)
	}
}

func TestCheckReleaseEmptyJSONMirrorFallbackAndShortRetryBackoff(t *testing.T) {
	const apiURL = "https://api.github.com/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest"
	const mirrorAPI = "https://gh-proxy.org/" + apiURL
	const validJSON = `{"tag_name":"v9.9.9","html_url":"https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/v9.9.9","assets":[]}`

	makeResp := func(status int, body string) *http.Response {
		return &http.Response{
			StatusCode:    status,
			Status:        http.StatusText(status),
			ContentLength: int64(len(body)),
			Header:        make(http.Header),
			Body:          io.NopCloser(strings.NewReader(body)),
		}
	}

	for _, tc := range []struct {
		name      string
		proxyBody string
	}{
		{"empty_object", `{}`},
		{"proxy_error_json", `{"code":403,"msg":"blocked"}`},
		{"blank_tag", `{"tag_name":"   "}`},
	} {
		t.Run("fallback_"+tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var visited []string
			hc := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				u := r.URL.String()
				mu.Lock()
				visited = append(visited, u)
				mu.Unlock()
				if u == mirrorAPI {
					return makeResp(http.StatusOK, tc.proxyBody), nil
				}
				if u == apiURL {
					return makeResp(http.StatusOK, validJSON), nil
				}
				return makeResp(http.StatusNotFound, ""), nil
			})}
			uiDir := t.TempDir()
			_ = os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("github_mirror=gh-proxy\n"), 0o644)
			verFile := filepath.Join(t.TempDir(), "version.txt")
			_ = os.WriteFile(verFile, []byte("5.4.0\n"), 0o644)

			s := New(Config{UIDir: uiDir, StateDir: t.TempDir(), HTTP: hc, VersionFile: verFile}, nil)
			defer s.Close()

			st := s.checkRelease(context.Background(), "LaokeQwQ/EngineX-OS-Prime4Plus")
			if st.Error != "" || st.Latest != "v9.9.9" || !st.UpdateAvailable {
				t.Fatalf("checkRelease did not fall back on %s: %+v (visited=%v)", tc.name, st, visited)
			}
			if !slices.Equal(visited, []string{mirrorAPI, apiURL}) {
				t.Fatalf("visited = %v, want [%s %s]", visited, mirrorAPI, apiURL)
			}
		})
	}

	t.Run("all_candidates_empty_json_fails_with_1min_retry_backoff", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		hc := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			visited = append(visited, r.URL.String())
			mu.Unlock()
			return makeResp(http.StatusOK, `{"code":403,"msg":"blocked"}`), nil
		})}
		uiDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("github_mirror=gh-proxy\n"), 0o644)
		verFile := filepath.Join(t.TempDir(), "version.txt")
		_ = os.WriteFile(verFile, []byte("5.4.0\n"), 0o644)

		s := New(Config{UIDir: uiDir, StateDir: t.TempDir(), HTTP: hc, VersionFile: verFile}, nil)
		defer s.Close()

		before := time.Now()
		st := s.checkRelease(context.Background(), "LaokeQwQ/EngineX-OS-Prime4Plus")
		if st.Error != "missing release tag" || st.Latest != "" || st.UpdateAvailable {
			t.Fatalf("expected missing release tag error on empty release JSON, got %+v", st)
		}
		if !slices.Equal(visited, []string{mirrorAPI, apiURL}) {
			t.Fatalf("visited = %v, want [%s %s]", visited, mirrorAPI, apiURL)
		}
		// Must use 1-minute retry backoff, not cache an empty "up to date" for the normal cache lifetime.
		retryIn := updateCacheFor - before.Sub(st.checked)
		if retryIn > 2*time.Minute || retryIn < 0 {
			t.Fatalf("unexpected retry backoff %v (checked=%v)", retryIn, st.checked)
		}
	})
}

func TestGeoIPParallelProbeDoesNotStarveFastEndpoint(t *testing.T) {
	oldURLs := githubMirrorGeoIPURLs
	oldClient := githubMirrorGeoIPClient
	t.Cleanup(func() {
		githubMirrorGeoIPURLs = oldURLs
		githubMirrorGeoIPClient = oldClient
		resetGitHubMirrorGeoCache()
	})
	resetGitHubMirrorGeoCache()

	releaseSlow := make(chan struct{})
	slow1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-releaseSlow:
		case <-r.Context().Done():
		}
	}))
	defer slow1.Close()
	slow2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-releaseSlow:
		case <-r.Context().Done():
		}
	}))
	defer slow2.Close()
	defer close(releaseSlow)
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("CN\n"))
	}))
	defer fast.Close()

	githubMirrorGeoIPURLs = []string{slow1.URL, slow2.URL, fast.URL}
	githubMirrorGeoIPClient = &http.Client{Timeout: 3 * time.Second}

	start := time.Now()
	if !isChinaIP(context.Background(), "") {
		t.Fatal("expected isChinaIP=true from fast 3rd endpoint")
	}
	if elapsed := time.Since(start); elapsed > 750*time.Millisecond {
		t.Fatalf("parallel GeoIP probe took %v despite instant 3rd endpoint (sequential starvation)", elapsed)
	}
}
