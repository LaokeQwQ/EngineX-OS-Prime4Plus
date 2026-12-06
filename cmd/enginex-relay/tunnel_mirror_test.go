package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestRelayGitHubMirrorWrapAndCandidates(t *testing.T) {
	u := "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-arm"
	got, ok := relayWrapGitHubMirrorURL("  " + u + "  ")
	if !ok || got != "https://gh-proxy.org/"+u {
		t.Fatalf("relayWrapGitHubMirrorURL = (%q, %v)", got, ok)
	}
	for _, blocked := range []string{
		"http://127.0.0.1:8080/dl",
		"https://localhost:9443/dl",
		"https://example.com/dl",
		"https://user:secret@github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-arm",
		"https://github.com:8443/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-arm",
	} {
		if m, ok := relayWrapGitHubMirrorURL(blocked); ok || m != "" {
			t.Fatalf("blocked URL %q wrapped to %q", blocked, m)
		}
	}

	t.Setenv("ENGINEX_GITHUB_MIRROR", "gh-proxy")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{"https://gh-proxy.org/" + u, u}) {
		t.Fatalf("gh-proxy mode = %v", c)
	}
	t.Setenv("ENGINEX_GITHUB_MIRROR", "off")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{u}) {
		t.Fatalf("off mode = %v", c)
	}
	t.Setenv("ENGINEX_GITHUB_MIRROR", "auto")
	t.Setenv("TZ", "Asia/Shanghai")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{"https://gh-proxy.org/" + u, u}) {
		t.Fatalf("auto CN TZ = %v", c)
	}
	t.Setenv("TZ", "UTC")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{u, "https://gh-proxy.org/" + u}) {
		t.Fatalf("auto non-CN TZ = %v", c)
	}
}

func TestRelayRedirectPolicyBlocksDowngradeAndPrivateAddresses(t *testing.T) {
	for _, bad := range []string{
		"http://github.com/a",
		"https://user:pass@github.com/a",
		"https://127.0.0.1/a",
		"https://localhost/a",
		"https://10.0.0.1/a",
		"https://169.254.169.254/latest/meta-data",
		"https://[::1]/a",
		"https://[::ffff:127.0.0.1]/a",
	} {
		u, err := url.Parse(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateRelayRedirectURL(u); err == nil {
			t.Errorf("validateRelayRedirectURL(%q) = nil, want error", bad)
		}
	}
	good, _ := url.Parse("https://objects.githubusercontent.com/release/cloudflared")
	if err := validateRelayRedirectURL(good); err != nil {
		t.Fatalf("validateRelayRedirectURL(valid) = %v", err)
	}
}

type relayErrAfterReader struct {
	prefix []byte
	sent   bool
	err    error
}

func (r *relayErrAfterReader) Read(p []byte) (int, error) {
	if !r.sent && len(r.prefix) > 0 {
		r.sent = true
		n := copy(p, r.prefix)
		return n, nil
	}
	return 0, r.err
}

func (r *relayErrAfterReader) Close() error { return nil }

func TestRelayFindOrInstallCloudflaredMirrorFallbackAndValidation(t *testing.T) {
	const (
		baseURL   = "https://github.com/cloudflare/cloudflared/releases/latest/download"
		directURL = baseURL + "/cloudflared-linux-arm64"
		mirrorURL = "https://gh-proxy.org/" + directURL
	)
	elfBinary := append([]byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}, []byte("relay-cloudflared-elf")...)
	scriptBinary := []byte("#!/bin/sh\necho relay-ok\n")

	makeResp := func(status int, body []byte, contentLength int64) *http.Response {
		return &http.Response{
			StatusCode:    status,
			Status:        http.StatusText(status),
			ContentLength: contentLength,
			Header:        make(http.Header),
			Body:          io.NopCloser(bytes.NewReader(body)),
		}
	}

	setup := func(t *testing.T, rt func(*http.Request) (*http.Response, error), maxBytes int64) string {
		t.Helper()
		oldBase := relayCloudflaredDownloadBaseURL
		oldArch := relayCloudflaredGOARCH
		oldMax := relayCloudflaredMaxBytes
		oldPaths := relayCloudflaredSearchPaths
		oldLook := relayCloudflaredLookPath
		oldClient := relayCloudflaredHTTPClient
		t.Cleanup(func() {
			relayCloudflaredDownloadBaseURL = oldBase
			relayCloudflaredGOARCH = oldArch
			relayCloudflaredMaxBytes = oldMax
			relayCloudflaredSearchPaths = oldPaths
			relayCloudflaredLookPath = oldLook
			relayCloudflaredHTTPClient = oldClient
		})
		relayCloudflaredDownloadBaseURL = baseURL
		relayCloudflaredGOARCH = "arm64"
		relayCloudflaredMaxBytes = maxBytes
		relayCloudflaredSearchPaths = nil
		relayCloudflaredLookPath = func(string) (string, error) { return "", os.ErrNotExist }
		relayCloudflaredHTTPClient = &http.Client{Transport: roundTripFunc(rt)}
		t.Setenv("ENGINEX_GITHUB_MIRROR", "gh-proxy")
		t.Setenv("ENGINEX_CLOUDFLARED_SHA256", "")
		return t.TempDir()
	}

	t.Run("HTML HTTP 200 from mirror falls back to direct ELF", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		stateDir := setup(t, func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			visited = append(visited, r.URL.String())
			mu.Unlock()
			if r.URL.String() == mirrorURL {
				html := []byte("<html><body>Just a moment...</body></html>")
				return makeResp(http.StatusOK, html, int64(len(html))), nil
			}
			return makeResp(http.StatusOK, elfBinary, int64(len(elfBinary))), nil
		}, 128<<20)

		bin, err := findOrInstallCloudflared(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("findOrInstallCloudflared failed to fall back on HTML 200: %v", err)
		}
		if !slices.Equal(visited, []string{mirrorURL, directURL}) {
			t.Fatalf("visited = %v, want [%s %s]", visited, mirrorURL, directURL)
		}
		got, err := os.ReadFile(bin)
		if err != nil || !bytes.Equal(got, elfBinary) {
			t.Fatalf("installed bytes = %q err=%v, want ELF", got, err)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(bin), ".cloudflared-*.tmp")); len(left) != 0 {
			t.Fatalf("temp files left behind: %v", left)
		}
	})

	t.Run("HTML HTTP 200 from mirror falls back to direct script fixture", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		stateDir := setup(t, func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			visited = append(visited, r.URL.String())
			mu.Unlock()
			if r.URL.String() == mirrorURL {
				return makeResp(http.StatusOK, []byte("<html>waf</html>"), -1), nil
			}
			return makeResp(http.StatusOK, scriptBinary, int64(len(scriptBinary))), nil
		}, 128<<20)

		bin, err := findOrInstallCloudflared(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("findOrInstallCloudflared failed to fall back to script: %v", err)
		}
		if !slices.Equal(visited, []string{mirrorURL, directURL}) {
			t.Fatalf("visited = %v", visited)
		}
		got, err := os.ReadFile(bin)
		if err != nil || !bytes.Equal(got, scriptBinary) {
			t.Fatalf("installed script = %q err=%v", got, err)
		}
	})

	t.Run("mid-stream EOF and Content-Length truncation fall back to direct", func(t *testing.T) {
		for _, mode := range []string{"unexpected_eof", "truncated_content_length"} {
			t.Run(mode, func(t *testing.T) {
				var mu sync.Mutex
				var visited []string
				stateDir := setup(t, func(r *http.Request) (*http.Response, error) {
					mu.Lock()
					visited = append(visited, r.URL.String())
					mu.Unlock()
					if r.URL.String() == mirrorURL {
						if mode == "unexpected_eof" {
							return &http.Response{
								StatusCode:    http.StatusOK,
								ContentLength: -1,
								Header:        make(http.Header),
								Body:          &relayErrAfterReader{prefix: elfBinary[:8], err: io.ErrUnexpectedEOF},
							}, nil
						}
						return makeResp(http.StatusOK, elfBinary[:8], int64(len(elfBinary)+100)), nil
					}
					return makeResp(http.StatusOK, elfBinary, int64(len(elfBinary))), nil
				}, 128<<20)

				bin, err := findOrInstallCloudflared(context.Background(), stateDir)
				if err != nil {
					t.Fatalf("%s fallback failed: %v", mode, err)
				}
				if !slices.Equal(visited, []string{mirrorURL, directURL}) {
					t.Fatalf("%s visited = %v", mode, visited)
				}
				got, err := os.ReadFile(bin)
				if err != nil || !bytes.Equal(got, elfBinary) {
					t.Fatalf("%s content mismatch: err=%v", mode, err)
				}
			})
		}
	})

	t.Run("oversize and zero-byte mirror bodies fall back to direct", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body []byte
		}{
			{"oversize", append([]byte{0x7f, 'E', 'L', 'F'}, bytes.Repeat([]byte{'A'}, 64)...)},
			{"zero_bytes", nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var mu sync.Mutex
				var visited []string
				stateDir := setup(t, func(r *http.Request) (*http.Response, error) {
					mu.Lock()
					visited = append(visited, r.URL.String())
					mu.Unlock()
					if r.URL.String() == mirrorURL {
						return makeResp(http.StatusOK, tc.body, int64(len(tc.body))), nil
					}
					return makeResp(http.StatusOK, elfBinary, int64(len(elfBinary))), nil
				}, 64)

				bin, err := findOrInstallCloudflared(context.Background(), stateDir)
				if err != nil {
					t.Fatalf("%s fallback failed: %v", tc.name, err)
				}
				if !slices.Equal(visited, []string{mirrorURL, directURL}) {
					t.Fatalf("%s visited = %v", tc.name, visited)
				}
				got, err := os.ReadFile(bin)
				if err != nil || !bytes.Equal(got, elfBinary) {
					t.Fatalf("%s content mismatch: err=%v", tc.name, err)
				}
			})
		}
	})

	t.Run("SHA-256 mismatch on mirror falls back to direct", func(t *testing.T) {
		sum := sha256.Sum256(elfBinary)
		wantSHA := hex.EncodeToString(sum[:])
		var mu sync.Mutex
		var visited []string
		stateDir := setup(t, func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			visited = append(visited, r.URL.String())
			mu.Unlock()
			if r.URL.String() == mirrorURL {
				wrongELF := append([]byte{0x7f, 'E', 'L', 'F'}, []byte("tampered-elf")...)
				return makeResp(http.StatusOK, wrongELF, int64(len(wrongELF))), nil
			}
			return makeResp(http.StatusOK, elfBinary, int64(len(elfBinary))), nil
		}, 128<<20)
		t.Setenv("ENGINEX_CLOUDFLARED_SHA256", wantSHA)

		bin, err := findOrInstallCloudflared(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("SHA-256 fallback failed: %v", err)
		}
		if !slices.Equal(visited, []string{mirrorURL, directURL}) {
			t.Fatalf("visited = %v", visited)
		}
		got, err := os.ReadFile(bin)
		if err != nil || !bytes.Equal(got, elfBinary) {
			t.Fatalf("installed bytes mismatch: err=%v", err)
		}
	})

	t.Run("all candidates returning HTML never installs corrupt binary", func(t *testing.T) {
		stateDir := setup(t, func(r *http.Request) (*http.Response, error) {
			html := []byte("<!DOCTYPE html><html>blocked</html>")
			return makeResp(http.StatusOK, html, int64(len(html))), nil
		}, 128<<20)
		// Also seed a 0-byte leftover file to verify relayIsExecutable rejects it.
		binPath := filepath.Join(stateDir, "bin", "cloudflared")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := findOrInstallCloudflared(context.Background(), stateDir); err == nil || !strings.Contains(err.Error(), "non-executable") {
			t.Fatalf("expected non-executable error, got %v", err)
		}
		if st, err := os.Stat(binPath); err == nil && st.Size() != 0 {
			t.Fatalf("corrupt HTML overwrote destination binary (%d bytes)", st.Size())
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(binPath), ".cloudflared-*.tmp")); len(left) != 0 {
			t.Fatalf("temp files left behind: %v", left)
		}
	})
}
