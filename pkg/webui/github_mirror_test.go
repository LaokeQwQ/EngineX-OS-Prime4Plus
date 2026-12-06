package webui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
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
		"https://raw.githubusercontent.com/LaokeQwQ/EngineX-OS-Prime4Plus/main/README.md",
		"https://objects.githubusercontent.com/github-production-release-asset/foo",
		"https://release-assets.githubusercontent.com/asset.tar.gz",
		"https://gist.githubusercontent.com/user/id/raw/file",
		"https://codeload.github.com/LaokeQwQ/EngineX-OS-Prime4Plus/tar.gz/main",
	}
	for _, u := range allowed {
		got, ok := wrapGitHubMirrorURL(u)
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

	// Unreachable GeoIP falls back to saved/local timezone hint.
	resetGitHubMirrorGeoCache()
	githubMirrorGeoIPURLs = []string{"http://127.0.0.1:1/unreachable"}
	githubMirrorGeoIPClient = &http.Client{Timeout: 50 * time.Millisecond}
	githubMirrorNow = time.Now
	githubMirrorTZFunc = func() string { return "America/Los_Angeles" }
	if !isChinaIP(context.Background(), "Asia/Shanghai") {
		t.Fatal("expected timezone hint Asia/Shanghai to detect China when GeoIP fails")
	}
	resetGitHubMirrorGeoCache()
	if isChinaIP(context.Background(), "America/New_York") {
		t.Fatal("expected America/New_York not to detect China when GeoIP fails")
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

	// 1. Auto mode on CN IP: tries gh-proxy.org first; if proxy returns 502, transparently falls back to direct GitHub.
	setGeoCN(true)
	var mu sync.Mutex
	var visited []string
	hc := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		visited = append(visited, r.URL.String())
		mu.Unlock()
		if r.URL.String() == mirrored {
			return makeResp(http.StatusBadGateway, "proxy bad gateway"), nil
		}
		return makeResp(http.StatusOK, "direct-ok"), nil
	})}
	resp, err := githubDoGET(context.Background(), hc, target, "auto", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "direct-ok" || len(visited) != 2 || visited[0] != mirrored || visited[1] != target {
		t.Fatalf("CN auto fallback: body=%q visited=%v", b, visited)
	}

	// 2. Auto mode on non-CN IP: tries direct first; if direct fails with network error, falls back to gh-proxy.org.
	setGeoCN(false)
	visited = nil
	hc2 := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		visited = append(visited, r.URL.String())
		mu.Unlock()
		if r.URL.String() == target {
			return nil, context.DeadlineExceeded
		}
		return makeResp(http.StatusOK, "mirror-ok"), nil
	})}
	resp, err = githubDoGET(context.Background(), hc2, target, "auto", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "mirror-ok" || len(visited) != 2 || visited[0] != target || visited[1] != mirrored {
		t.Fatalf("non-CN auto fallback: body=%q visited=%v", b, visited)
	}

	// 3. mode=gh-proxy always uses mirror; mode=off always uses direct.
	visited = nil
	hc3 := &http.Client{Transport: mirrorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		visited = append(visited, r.URL.String())
		return makeResp(http.StatusOK, "ok"), nil
	})}
	resp, err = githubDoGET(context.Background(), hc3, target, "gh-proxy", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	resp, err = githubDoGET(context.Background(), hc3, target, "off", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(visited) != 2 || visited[0] != mirrored || visited[1] != target {
		t.Fatalf("explicit modes visited=%v", visited)
	}
}
