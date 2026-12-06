package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	relayTryCloudflareRe = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

	// relayCloudflaredDownloadBaseURL points to official cloudflared releases; tests override it.
	relayCloudflaredDownloadBaseURL = "https://github.com/cloudflare/cloudflared/releases/latest/download"

	// relayGitHubMirrorPrefix is the GH-Proxy prefix used for official GitHub release downloads.
	relayGitHubMirrorPrefix = "https://gh-proxy.org/"

	// relayCloudflaredGOARCH defaults to runtime.GOARCH; tests may override it.
	relayCloudflaredGOARCH = runtime.GOARCH

	// relayCloudflaredSearchPaths lists candidate locations checked before PATH.
	relayCloudflaredSearchPaths = []string{
		"/data/enginex/bin/cloudflared",
		"/usr/local/bin/cloudflared",
	}

	// relayCloudflaredLookPath defaults to exec.LookPath; tests may override it.
	relayCloudflaredLookPath = exec.LookPath
)

var relayGitHubMirrorHosts = map[string]bool{
	"github.com":                           true,
	"api.github.com":                       true,
	"raw.githubusercontent.com":            true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
	"gist.githubusercontent.com":           true,
	"codeload.github.com":                  true,
}

func relayWrapGitHubMirrorURL(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return "", false
	}
	if !relayGitHubMirrorHosts[strings.ToLower(u.Hostname())] {
		return "", false
	}
	prefix := strings.TrimRight(relayGitHubMirrorPrefix, "/")
	if prefix == "" {
		return "", false
	}
	return prefix + "/" + rawURL, true
}

func relayCloudflaredCandidateURLs(rawURL string) []string {
	mirrored, canWrap := relayWrapGitHubMirrorURL(rawURL)
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("ENGINEX_GITHUB_MIRROR")))
	if !canWrap || mode == "off" {
		return []string{rawURL}
	}
	if mode == "gh-proxy" {
		return []string{mirrored}
	}
	// auto mode: prefer mirror when TZ hints China, otherwise direct first with mirror fallback.
	tz := strings.TrimPrefix(strings.TrimSpace(os.Getenv("TZ")), ":")
	if tz == "" {
		if b, err := os.ReadFile("/etc/timezone"); err == nil {
			tz = strings.TrimSpace(string(b))
		}
	}
	switch tz {
	case "Asia/Shanghai", "Asia/Chongqing", "Asia/Harbin", "Asia/Urumqi", "PRC":
		return []string{mirrored, rawURL}
	default:
		return []string{rawURL, mirrored}
	}
}

func (s *server) setPublicURL(raw string) {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	s.publicMu.Lock()
	s.public = u
	if strings.HasSuffix(u, ".trycloudflare.com") {
		s.tunnelURL = u
	}
	if s.spotify != nil {
		s.spotify.mu.Lock()
		if u != "" {
			s.spotify.httpsRedirect = u + "/oauth/spotify/callback"
		} else {
			s.spotify.httpsRedirect = ""
		}
		s.spotify.mu.Unlock()
	}
	s.publicMu.Unlock()
}

func (s *server) publicURL() string {
	s.publicMu.RLock()
	defer s.publicMu.RUnlock()
	return s.public
}

func (s *server) spotifyHTTPSRedirect() string {
	s.publicMu.RLock()
	defer s.publicMu.RUnlock()
	if s.spotify == nil {
		return ""
	}
	s.spotify.mu.Lock()
	defer s.spotify.mu.Unlock()
	return s.spotify.httpsRedirect
}

func (s *server) quickTunnelURL() string {
	s.publicMu.RLock()
	defer s.publicMu.RUnlock()
	if s.tunnelURL != "" {
		return s.tunnelURL
	}
	if strings.HasSuffix(s.public, ".trycloudflare.com") {
		return s.public
	}
	return ""
}

func relayListenLocalURL(listenAddr string) string {
	listenAddr = strings.TrimSpace(listenAddr)
	if strings.HasPrefix(listenAddr, "http://") || strings.HasPrefix(listenAddr, "https://") {
		return listenAddr
	}
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" || port == "0" {
		port = "6595"
	}
	return "http://127.0.0.1:" + port
}

func relayIsExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

func findOrInstallCloudflared(ctx context.Context, stateDir string) (string, error) {
	if stateDir != "" {
		cand := filepath.Join(stateDir, "bin", "cloudflared")
		if relayIsExecutable(cand) {
			return cand, nil
		}
	}
	for _, p := range relayCloudflaredSearchPaths {
		if relayIsExecutable(p) {
			return p, nil
		}
	}
	if p, err := relayCloudflaredLookPath("cloudflared"); err == nil && relayIsExecutable(p) {
		return p, nil
	}

	var asset string
	switch relayCloudflaredGOARCH {
	case "arm":
		asset = "cloudflared-linux-arm"
	case "arm64":
		asset = "cloudflared-linux-arm64"
	case "amd64":
		asset = "cloudflared-linux-amd64"
	default:
		return "", fmt.Errorf("unsupported CPU architecture for cloudflared: %s", relayCloudflaredGOARCH)
	}

	if stateDir == "" {
		return "", errors.New("state directory is required to install cloudflared")
	}
	dst := filepath.Join(stateDir, "bin", "cloudflared")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}

	dlURL := strings.TrimRight(relayCloudflaredDownloadBaseURL, "/") + "/" + asset
	hc := &http.Client{Timeout: 10 * time.Minute}
	if strings.HasPrefix(strings.ToLower(dlURL), "https://") {
		hc.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			if !strings.EqualFold(r.URL.Scheme, "https") {
				return errors.New("refusing HTTPS to non-HTTPS redirect")
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		}
	}
	candidates := relayCloudflaredCandidateURLs(dlURL)
	var resp *http.Response
	var err error
	for i, candURL := range candidates {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, candURL, nil)
		if rerr != nil {
			err = rerr
			continue
		}
		req.Header.Set("User-Agent", "EngineX-OS")
		resp, err = hc.Do(req)
		if err != nil {
			if i < len(candidates)-1 && ctx.Err() == nil {
				continue
			}
			return "", fmt.Errorf("download %s: %w", asset, err)
		}
		if resp.StatusCode != http.StatusOK {
			code := resp.StatusCode
			resp.Body.Close()
			if i < len(candidates)-1 && ctx.Err() == nil {
				err = fmt.Errorf("download %s: HTTP %d", asset, code)
				continue
			}
			return "", fmt.Errorf("download %s: HTTP %d", asset, code)
		}
		break
	}
	if resp == nil {
		return "", fmt.Errorf("download %s: %w", asset, err)
	}
	defer resp.Body.Close()

	const maxCloudflaredBytes = 128 << 20
	f, err := os.CreateTemp(filepath.Dir(dst), ".cloudflared-*.tmp")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxCloudflaredBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n == 0 || n > maxCloudflaredBytes {
		return "", fmt.Errorf("download %s: invalid size %d", asset, n)
	}
	if wantSHA := strings.TrimSpace(os.Getenv("ENGINEX_CLOUDFLARED_SHA256")); wantSHA != "" {
		gotSHA := hex.EncodeToString(h.Sum(nil))
		if !strings.EqualFold(gotSHA, wantSHA) {
			return "", fmt.Errorf("download %s: SHA-256 mismatch (got %s)", asset, gotSHA)
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	cleanup = false
	return dst, nil
}

// startQuickTunnel launches cloudflared Quick Tunnel for listenAddr, downloading the binary
// to <stateDir>/bin/cloudflared if needed, and returns the assigned https://*.trycloudflare.com URL.
func startQuickTunnel(ctx context.Context, listenAddr, stateDir string, onURL ...func(string)) (string, error) {
	url, _, err := startQuickTunnelProc(ctx, listenAddr, stateDir, onURL...)
	return url, err
}

func startQuickTunnelProc(ctx context.Context, listenAddr, stateDir string, onURL ...func(string)) (string, <-chan error, error) {
	bin, err := findOrInstallCloudflared(ctx, stateDir)
	if err != nil {
		return "", nil, err
	}
	localURL := relayListenLocalURL(listenAddr)
	cmd := exec.CommandContext(ctx, bin, "tunnel", "--no-autoupdate", "--url", localURL)
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return "", nil, err
	}

	exited := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		_ = pw.Close()
		exited <- waitErr
		close(exited)
	}()

	type result struct {
		url string
		err error
	}
	resCh := make(chan result, 1)
	var once sync.Once
	sendRes := func(u string, e error) {
		once.Do(func() {
			resCh <- result{url: u, err: e}
		})
	}

	go func() {
		defer pr.Close()
		var lastLine string
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 64<<10), 1<<20)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line != "" {
				lastLine = line
			}
			if u := relayTryCloudflareRe.FindString(line); u != "" {
				for _, fn := range onURL {
					if fn != nil {
						fn(u)
					}
				}
				sendRes(u, nil)
			}
		}
		if lastLine != "" {
			sendRes("", errors.New(lastLine))
		} else {
			sendRes("", errors.New("cloudflared exited without producing a trycloudflare.com URL"))
		}
	}()

	select {
	case r := <-resCh:
		if r.err != nil {
			return "", nil, r.err
		}
		return r.url, exited, nil
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}
}

// runQuickTunnelSupervised keeps a Quick Tunnel running until ctx is canceled,
// restarting cloudflared with bounded backoff if it exits unexpectedly.
func runQuickTunnelSupervised(ctx context.Context, listenAddr, stateDir string, onURL func(string), onErr func(error)) {
	backoffs := []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}
	attempt := 0
	for ctx.Err() == nil {
		_, exited, err := startQuickTunnelProc(ctx, listenAddr, stateDir, onURL)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if onErr != nil {
				onErr(err)
			}
		} else {
			attempt = 0
			select {
			case waitErr := <-exited:
				if ctx.Err() != nil {
					return
				}
				if onErr != nil {
					if waitErr != nil {
						onErr(fmt.Errorf("cloudflared exited: %w", waitErr))
					} else {
						onErr(errors.New("cloudflared exited unexpectedly"))
					}
				}
			case <-ctx.Done():
				return
			}
		}
		delay := backoffs[min(attempt, len(backoffs)-1)]
		attempt++
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
