package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/releasesig"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func httpResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestDefaultRepoIsPrime4PlusAndMirrorFlag(t *testing.T) {
	o := &options{}
	o.defaults()
	if o.Repo != "LaokeQwQ/EngineX-OS-Prime4Plus" {
		t.Fatalf("default Repo = %q, want LaokeQwQ/EngineX-OS-Prime4Plus", o.Repo)
	}
	if o.Mirror != "auto" {
		t.Fatalf("default Mirror = %q, want auto", o.Mirror)
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fOpts := &options{}
	registerFlags(fs, fOpts)
	if err := fs.Parse([]string{"--mirror", "gh-proxy"}); err != nil {
		t.Fatalf("parse flags: %v", err)
	}
	if fOpts.Repo != "LaokeQwQ/EngineX-OS-Prime4Plus" || fOpts.Mirror != "gh-proxy" {
		t.Fatalf("got repo=%q mirror=%q", fOpts.Repo, fOpts.Mirror)
	}
	// Invalid --mirror value is rejected by run().
	bad := testOpts(t)
	bad.Mirror = "invalid-mode"
	if err := run(ctxT(t), bad); err == nil || !strings.Contains(err.Error(), "invalid --mirror") {
		t.Fatalf("expected invalid --mirror error, got %v", err)
	}
}

func TestCanMirrorGitHubURLStrictAllowlist(t *testing.T) {
	allow := []string{
		"https://api.github.com/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest",
		"https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0.1/file.img",
		"https://github.com:443/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0.1/file.img",
		"https://raw.githubusercontent.com/LaokeQwQ/EngineX-OS-Prime4Plus/main/README.md",
		"https://objects.githubusercontent.com/github-production-release-asset/123",
		"https://release-assets.githubusercontent.com/github-production-release-asset/123",
	}
	for _, u := range allow {
		if !canMirrorGitHubURL("  " + u + "  ") {
			t.Errorf("canMirrorGitHubURL(%q) = false, want true", u)
		}
		if got := wrapGHProxyURL("", "  "+u+"  "); got != "https://gh-proxy.org/"+u {
			t.Errorf("wrapGHProxyURL(%q) = %q", u, got)
		}
	}
	deny := []string{
		"http://github.com/LaokeQwQ/EngineX-OS-Prime4Plus",
		"https://user:token@github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0.1/file.img",
		"https://github.com:8443/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0.1/file.img",
		"https://api.github.com:8080/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest",
		"https://127.0.0.1:8443/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest",
		"https://localhost:8080/api",
		"https://github.com.evil.example/foo",
		"https://public.inmusiccdn.com/Engine/5.4.0/RELEASE/dfc200413d8b1d63/PRIME4PLUS-5.4.0-Update.img",
		"not-a-url",
	}
	for _, u := range deny {
		if canMirrorGitHubURL(u) {
			t.Errorf("canMirrorGitHubURL(%q) = true, want false", u)
		}
	}
}

func TestParseChinaGeoIP(t *testing.T) {
	cases := []struct {
		body   string
		wantCN bool
		wantOK bool
	}{
		{"CN\n", true, true},
		{"US\n", false, true},
		{`{"country_code":"CN","ip":"1.2.3.4"}`, true, true},
		{`{"country_code":"DE","ip":"1.2.3.4"}`, false, true},
		{`{"ret":"ok","data":{"ip":"1.2.3.4","location":["中国","上海","上海","","电信"]}}`, true, true},
		{`{"ret":"ok","data":{"ip":"1.2.3.4","location":["美国","加利福尼亚"]}}`, false, true},
		{"", false, false},
		{"<html>bad</html>", false, false},
	}
	for _, tc := range cases {
		cn, ok := parseChinaGeoIP([]byte(tc.body))
		if cn != tc.wantCN || ok != tc.wantOK {
			t.Errorf("parseChinaGeoIP(%q) = (%v, %v), want (%v, %v)", tc.body, cn, ok, tc.wantCN, tc.wantOK)
		}
	}
}

func TestGitHubMirrorModesAndFallback(t *testing.T) {
	const apiURL = "https://api.github.com/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest"
	const mirrorURL = "https://gh-proxy.org/" + apiURL

	t.Run("auto China IP uses gh-proxy first and caches GeoIP", func(t *testing.T) {
		var geoCalls atomic.Int32
		geoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			geoCalls.Add(1)
			w.Write([]byte("CN\n"))
		}))
		defer geoSrv.Close()

		var seen []string
		o := &options{
			Mirror:    "auto",
			GeoIPURLs: []string{geoSrv.URL},
			Out:       &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.String(), geoSrv.URL) {
					return http.DefaultTransport.RoundTrip(r)
				}
				seen = append(seen, r.URL.String())
				if r.URL.String() == mirrorURL {
					return httpResp(200, `{"tag_name":"v5.4.0.1"}`), nil
				}
				return nil, errors.New("direct blocked")
			})},
		}
		var rel release
		if err := getJSON(context.Background(), o, apiURL, &rel); err != nil {
			t.Fatalf("getJSON failed: %v", err)
		}
		if rel.Tag != "v5.4.0.1" {
			t.Fatalf("tag = %q", rel.Tag)
		}
		// Second call must reuse cached GeoIP result without re-probing.
		if err := getJSON(context.Background(), o, apiURL, &rel); err != nil {
			t.Fatalf("second getJSON failed: %v", err)
		}
		if count := geoCalls.Load(); count != 1 {
			t.Fatalf("geoCalls = %d, want 1 (cached)", count)
		}
		if len(seen) != 2 || seen[0] != mirrorURL || seen[1] != mirrorURL {
			t.Fatalf("seen = %v, want two gh-proxy requests", seen)
		}
	})

	t.Run("auto China IP falls back to direct when gh-proxy fails", func(t *testing.T) {
		var seen []string
		o := &options{
			Mirror:        "auto",
			chinaChecked:  true,
			chinaDetected: true,
			Out:           &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				seen = append(seen, r.URL.String())
				if r.URL.String() == mirrorURL {
					return httpResp(502, "bad gateway"), nil
				}
				return httpResp(200, `{"tag_name":"v5.4.0.2"}`), nil
			})},
		}
		var rel release
		if err := getJSON(context.Background(), o, apiURL, &rel); err != nil {
			t.Fatalf("getJSON fallback failed: %v", err)
		}
		if rel.Tag != "v5.4.0.2" {
			t.Fatalf("tag = %q", rel.Tag)
		}
		if len(seen) != 2 || seen[0] != mirrorURL || seen[1] != apiURL {
			t.Fatalf("seen = %v, want [gh-proxy, direct]", seen)
		}
	})

	t.Run("auto non-China IP tries direct first and falls back to gh-proxy on error", func(t *testing.T) {
		var seen []string
		o := &options{
			Mirror:        "auto",
			chinaChecked:  true,
			chinaDetected: false,
			Out:           &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				seen = append(seen, r.URL.String())
				if r.URL.String() == apiURL {
					return nil, errors.New("connection timed out")
				}
				return httpResp(200, `{"tag_name":"v5.4.0.3"}`), nil
			})},
		}
		var rel release
		if err := getJSON(context.Background(), o, apiURL, &rel); err != nil {
			t.Fatalf("getJSON non-CN fallback failed: %v", err)
		}
		if rel.Tag != "v5.4.0.3" {
			t.Fatalf("tag = %q", rel.Tag)
		}
		if len(seen) != 2 || seen[0] != apiURL || seen[1] != mirrorURL {
			t.Fatalf("seen = %v, want [direct, gh-proxy]", seen)
		}
	})

	t.Run("mirror off never wraps URL", func(t *testing.T) {
		var seen []string
		o := &options{
			Mirror: "off",
			Out:    &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				seen = append(seen, r.URL.String())
				return httpResp(200, `{"tag_name":"v5.4.0.4"}`), nil
			})},
		}
		var rel release
		if err := getJSON(context.Background(), o, apiURL, &rel); err != nil {
			t.Fatalf("getJSON off failed: %v", err)
		}
		if len(seen) != 1 || seen[0] != apiURL {
			t.Fatalf("seen = %v, want only direct URL", seen)
		}
	})

	t.Run("redirect SSRF blocked and corrupt HTTP 200 signedSums falls back", func(t *testing.T) {
		restoreKeys := stubTestReleaseKey(t)
		defer restoreKeys()

		// 1. Redirect to http:// or loopback/private IP is refused.
		oBadRedir := &options{
			Mirror: "off",
			Out:    &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "api.github.com" {
					resp := httpResp(302, "")
					resp.Header.Set("Location", "https://127.0.0.1:8080/internal")
					resp.Request = r
					return resp, nil
				}
				t.Fatalf("unexpected SSRF follow to %s", r.URL.String())
				return nil, nil
			})},
		}
		var rel release
		if err := getJSON(context.Background(), oBadRedir, apiURL, &rel); err == nil || !strings.Contains(err.Error(), "local or private") {
			t.Fatalf("expected SSRF redirect refusal, got %v", err)
		}

		// 2. Corrupt HTTP 200 HTML for SHA256SUMS.txt on gh-proxy falls back to direct GitHub!
		payload := []byte("signed-payload")
		sumBytes := sha256.Sum256(payload)
		wantSHA := hex.EncodeToString(sumBytes[:])
		assetName := "PRIME4PLUS-5.4.0.1-Update.img"
		sums := []byte(wantSHA + "  " + assetName + "\n" + releasesig.TagDigest("v5.4.0.1") + "  " + releasesig.TagEntryName + "\n")
		sig, err := releasesig.Sign(testReleasePriv, sums)
		if err != nil {
			t.Fatal(err)
		}
		const dlBase = "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0.1/"
		rObj := &release{
			Tag: "v5.4.0.1",
			Assets: []struct {
				Name   string `json:"name"`
				URL    string `json:"browser_download_url"`
				Digest string `json:"digest"`
			}{
				{Name: sumsFile, URL: dlBase + sumsFile},
				{Name: sigFile, URL: dlBase + sigFile},
			},
		}
		oCorrupt := &options{
			Mirror: "gh-proxy",
			Out:    &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				u := r.URL.String()
				if strings.HasPrefix(u, "https://gh-proxy.org/") {
					return httpResp(200, "<html>challenge</html>"), nil
				}
				if u == dlBase+sumsFile {
					return httpResp(200, string(sums)), nil
				}
				if u == dlBase+sigFile {
					return httpResp(200, string(sig)), nil
				}
				return httpResp(404, ""), nil
			})},
		}
		gotSums, _, err := signedSums(context.Background(), oCorrupt, rObj)
		if err != nil || !bytes.Equal(gotSums, sums) {
			t.Fatalf("signedSums did not fall back on corrupt HTTP 200 proxy body: err=%v", err)
		}
	})

	t.Run("GeoIP fallback uses installerLocalTZFunc when probes fail", func(t *testing.T) {
		oldTZ := installerLocalTZFunc
		installerLocalTZFunc = func() string { return "Asia/Shanghai" }
		t.Cleanup(func() { installerLocalTZFunc = oldTZ })

		o := &options{
			Mirror:    "auto",
			GeoIPURLs: []string{"http://127.0.0.1:1/unreachable"},
			Out:       &bytes.Buffer{},
			HTTP:      &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, errors.New("offline") })},
		}
		if !detectChinaIP(context.Background(), o) {
			t.Fatal("expected Asia/Shanghai TZ fallback to return true")
		}
		if o.chinaCacheTTL != geoIPFailTTL {
			t.Fatalf("offline GeoIP cache TTL = %v, want %v", o.chinaCacheTTL, geoIPFailTTL)
		}
	})
}

func TestSignedReleaseDownloadThroughGHProxyVerifiesEd25519AndSHA256(t *testing.T) {
	restoreKeys := stubTestReleaseKey(t)
	defer restoreKeys()

	payload := []byte("PRIME4PLUS-signed-payload-bytes")
	sumBytes := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sumBytes[:])
	assetName := "PRIME4PLUS-5.4.0.1-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img"
	sums := []byte(wantSHA + "  " + assetName + "\n" + releasesig.TagDigest("v5.4.0.1") + "  " + releasesig.TagEntryName + "\n")
	sig, err := releasesig.Sign(testReleasePriv, sums)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	const dlBase = "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/v5.4.0.1/"
	rel := &release{
		Tag: "v5.4.0.1",
		Assets: []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		}{
			{Name: assetName, URL: dlBase + assetName, Digest: "sha256:" + wantSHA},
			{Name: sumsFile, URL: dlBase + sumsFile},
			{Name: sigFile, URL: dlBase + sigFile},
		},
	}

	var mu sync.Mutex
	var requested []string
	o := &options{
		Mirror: "gh-proxy",
		Out:    &bytes.Buffer{},
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			u := r.URL.String()
			mu.Lock()
			requested = append(requested, u)
			mu.Unlock()
			switch u {
			case "https://gh-proxy.org/" + dlBase + sumsFile:
				return httpResp(200, string(sums)), nil
			case "https://gh-proxy.org/" + dlBase + sigFile:
				return httpResp(200, string(sig)), nil
			// Simulate corrupted mirror asset -> installer must reject SHA-256 and fall back to direct GitHub!
			case "https://gh-proxy.org/" + dlBase + assetName:
				return httpResp(200, "corrupted-mirror-bytes"), nil
			case dlBase + assetName:
				return httpResp(200, string(payload)), nil
			default:
				return httpResp(404, "not found"), nil
			}
		})},
	}

	gotSums, _, err := signedSums(context.Background(), o, rel)
	if err != nil {
		t.Fatalf("signedSums through gh-proxy failed: %v", err)
	}
	digest, err := signedDigest(gotSums, assetName, "sha256:"+wantSHA)
	if err != nil {
		t.Fatalf("signedDigest: %v", err)
	}
	dest := filepath.Join(t.TempDir(), assetName)
	if err := downloadLimit(context.Background(), o, dlBase+assetName, digest, dest, 1<<20); err != nil {
		t.Fatalf("downloadLimit fallback after corrupt mirror failed: %v", err)
	}
	gotData, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(gotData, payload) {
		t.Fatalf("downloaded file mismatch: err=%v got=%q", err, gotData)
	}
	// Confirm gh-proxy was hit for sums, sig, and first asset attempt, then direct fallback recovered.
	wantSeq := []string{
		"https://gh-proxy.org/" + dlBase + sumsFile,
		"https://gh-proxy.org/" + dlBase + sigFile,
		"https://gh-proxy.org/" + dlBase + assetName,
		dlBase + assetName,
	}
	if len(requested) != len(wantSeq) {
		t.Fatalf("requested = %v, want %v", requested, wantSeq)
	}
	for i := range wantSeq {
		if requested[i] != wantSeq[i] {
			t.Errorf("requested[%d] = %q, want %q", i, requested[i], wantSeq[i])
		}
	}
}

func stubTestReleaseKey(t *testing.T) func() {
	t.Helper()
	prev := releaseKeys
	releaseKeys = func() ([]ed25519.PublicKey, error) { return []ed25519.PublicKey{testReleasePub}, nil }
	return func() { releaseKeys = prev }
}

func TestInstallerReleaseEmptyJSONMirrorFallback(t *testing.T) {
	restoreKeys := stubTestReleaseKey(t)
	defer restoreKeys()

	const (
		tag       = "v5.4.0.1"
		apiBase   = "https://api.github.com"
		repo      = "LaokeQwQ/EngineX-OS-Prime4Plus"
		apiURL    = apiBase + "/repos/" + repo + "/releases/latest"
		mirrorAPI = "https://gh-proxy.org/" + apiURL
		dlBase    = "https://github.com/" + repo + "/releases/download/" + tag + "/"
		gen2Asset = "PRIME4PLUS-5.4.0.1-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img"
		gen1Asset = "SC5000-5.4.0.1-EngineX-OS-Denon-SC5000-JP07-Update.img"
		gen2Bytes = "GEN2-SIGNED-UPDATE-IMAGE"
		gen1Bytes = "AZ01-GEN1-SIGNED-UPDATE-IMAGE"
	)

	gen2Sum := sha256.Sum256([]byte(gen2Bytes))
	gen1Sum := sha256.Sum256([]byte(gen1Bytes))
	gen2Hex := hex.EncodeToString(gen2Sum[:])
	gen1Hex := hex.EncodeToString(gen1Sum[:])
	sums := []byte(gen2Hex + "  " + gen2Asset + "\n" +
		gen1Hex + "  " + gen1Asset + "\n" +
		releasesig.TagDigest(tag) + "  " + releasesig.TagEntryName + "\n")
	sig, err := releasesig.Sign(testReleasePriv, sums)
	if err != nil {
		t.Fatalf("sign sums: %v", err)
	}
	releaseBody := `{"tag_name":"` + tag + `","assets":[` +
		`{"name":"` + gen2Asset + `","browser_download_url":"` + dlBase + gen2Asset + `","digest":"sha256:` + gen2Hex + `"},` +
		`{"name":"` + gen1Asset + `","browser_download_url":"` + dlBase + gen1Asset + `","digest":"sha256:` + gen1Hex + `"},` +
		`{"name":"` + sumsFile + `","browser_download_url":"` + dlBase + sumsFile + `"},` +
		`{"name":"` + sigFile + `","browser_download_url":"` + dlBase + sigFile + `"}` +
		`]}`

	newOpts := func(t *testing.T, proxyReleaseBody string, visited *[]string, mu *sync.Mutex) *options {
		t.Helper()
		return &options{
			API:     apiBase,
			Repo:    repo,
			Mirror:  "gh-proxy",
			WorkDir: t.TempDir(),
			Out:     &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				u := r.URL.String()
				mu.Lock()
				*visited = append(*visited, u)
				mu.Unlock()
				switch u {
				case mirrorAPI:
					return httpResp(200, proxyReleaseBody), nil
				case apiURL:
					return httpResp(200, releaseBody), nil
				case "https://gh-proxy.org/" + dlBase + sumsFile, dlBase + sumsFile:
					return httpResp(200, string(sums)), nil
				case "https://gh-proxy.org/" + dlBase + sigFile, dlBase + sigFile:
					return httpResp(200, string(sig)), nil
				case "https://gh-proxy.org/" + dlBase + gen2Asset, dlBase + gen2Asset:
					return httpResp(200, gen2Bytes), nil
				case "https://gh-proxy.org/" + dlBase + gen1Asset, dlBase + gen1Asset:
					return httpResp(200, gen1Bytes), nil
				default:
					return httpResp(404, "not found"), nil
				}
			})},
		}
	}

	t.Run("fetchBundle falls back when mirror returns empty JSON", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		o := newOpts(t, `{}`, &visited, &mu)
		gotPath, err := fetchBundle(context.Background(), o, "PRIME4PLUS", o.WorkDir)
		if err != nil {
			t.Fatalf("fetchBundle failed to fall back on empty mirror JSON: %v (visited=%v)", err, visited)
		}
		if o.release != tag {
			t.Fatalf("o.release = %q, want %q", o.release, tag)
		}
		got, err := os.ReadFile(gotPath)
		if err != nil || string(got) != gen2Bytes {
			t.Fatalf("bundle content = %q err=%v", got, err)
		}
		if len(visited) < 2 || visited[0] != mirrorAPI || visited[1] != apiURL {
			t.Fatalf("expected mirror then direct API fallback, got %v", visited)
		}
	})

	t.Run("assets without a tag also require direct fallback", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		o := newOpts(t, `{"tag_name":"  ","assets":[{"name":"incomplete.img"}]}`, &visited, &mu)
		var rel release
		if err := getJSON(t.Context(), o, apiURL, &rel); err != nil || rel.Tag != tag || len(visited) != 2 || visited[1] != apiURL {
			t.Fatalf("incomplete mirror metadata: tag=%q, err=%v, visited=%v", rel.Tag, err, visited)
		}
	})

	t.Run("download fails before any request without a checksum", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		o := newOpts(t, "", &visited, &mu)
		dest := filepath.Join(o.WorkDir, gen2Asset)
		if err := download(t.Context(), o, dlBase+gen2Asset, "", dest); err == nil || len(visited) != 0 {
			t.Fatalf("download without digest: err=%v, visited=%v", err, visited)
		}
	})

	t.Run("fetchImage falls back when mirror returns proxy error JSON", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		o := newOpts(t, `{"code":403,"msg":"blocked"}`, &visited, &mu)
		gotPath, err := fetchImage(context.Background(), o, "SC5000")
		if err != nil {
			t.Fatalf("fetchImage failed to fall back on proxy error JSON: %v (visited=%v)", err, visited)
		}
		if o.release != tag {
			t.Fatalf("o.release = %q, want %q", o.release, tag)
		}
		got, err := os.ReadFile(gotPath)
		if err != nil || string(got) != gen1Bytes {
			t.Fatalf("image content = %q err=%v", got, err)
		}
		if len(visited) < 2 || visited[0] != mirrorAPI || visited[1] != apiURL {
			t.Fatalf("expected mirror then direct API fallback, got %v", visited)
		}
	})

	t.Run("all candidates returning empty JSON fails cleanly", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		o := &options{
			API:     apiBase,
			Repo:    repo,
			Mirror:  "gh-proxy",
			WorkDir: t.TempDir(),
			Out:     &bytes.Buffer{},
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				mu.Lock()
				visited = append(visited, r.URL.String())
				mu.Unlock()
				return httpResp(200, `{}`), nil
			})},
		}
		if _, err := fetchImage(context.Background(), o, "SC5000"); err == nil || !strings.Contains(err.Error(), "not a GitHub release") {
			t.Fatalf("expected not a GitHub release error, got %v", err)
		}
		if len(visited) != 2 || visited[0] != mirrorAPI || visited[1] != apiURL {
			t.Fatalf("visited = %v, want [%s %s]", visited, mirrorAPI, apiURL)
		}
	})
}

func TestInstallerMirrorProbeBudgetAndCancellation(t *testing.T) {
	var calls int
	oURLs := []string{"https://first.example", "https://second.example"}
	o := &options{
		GeoIPURLs: oURLs,
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			deadline, ok := r.Context().Deadline()
			if !ok || calls > len(oURLs) || time.Until(deadline) > geoIPProbeTimeout/time.Duration(len(oURLs)-calls+1) {
				t.Fatal("GeoIP attempt does not reserve remaining providers' time")
			}
			if calls == 1 {
				return nil, errors.New("offline")
			}
			return httpResp(200, "CN"), nil
		})},
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	detectChinaIP(cancelled, o)
	if calls != 0 || o.chinaChecked || o.chinaInflight != nil {
		t.Fatal("cancelled lookup must not start probes or cache a decision")
	}
	if !detectChinaIP(t.Context(), o) || !detectChinaIP(t.Context(), o) || calls != 2 {
		t.Fatalf("expected second provider success followed by a cache hit; calls=%d", calls)
	}
}
