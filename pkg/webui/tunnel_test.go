package webui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func doTunnelReq(t *testing.T, s *Server, method, body string) (int, TunnelStatus, string) {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, "/api/tunnel", bytes.NewReader([]byte(body)))
	} else {
		req = httptest.NewRequest(method, "/api/tunnel", nil)
	}
	req.Header.Set("Authorization", "Bearer "+s.AccessToken())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var st TunnelStatus
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	return w.Code, st, w.Body.String()
}

func TestTunnelQuickAndNamedModes(t *testing.T) {
	stateDir := t.TempDir()
	uiDir := t.TempDir()

	// Fake cloudflared script that prints a Quick Tunnel URL for --url mode,
	// or a Registered tunnel connection message for run --token mode.
	fakeScript := `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "run" ]; then
    echo "2026-11-08T00:00:00Z INF Registered tunnel connection connIndex=0"
    exec sleep 30
  fi
done
echo "2026-11-08T00:00:00Z INF +--------------------------------------------------------------------------------------------+"
echo "2026-11-08T00:00:00Z INF |  https://enginex-deck-9876.trycloudflare.com                                               |"
echo "2026-11-08T00:00:00Z INF +--------------------------------------------------------------------------------------------+"
exec sleep 30
`
	var downloads atomic.Int32
	dlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cloudflared-linux-arm64" {
			downloads.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(fakeScript))
			return
		}
		http.NotFound(w, r)
	}))
	defer dlSrv.Close()

	oldBase := cloudflaredDownloadBaseURL
	oldArch := cloudflaredGOARCH
	oldPaths := cloudflaredSearchPaths
	oldLook := cloudflaredLookPath
	oldInstall := cloudflaredInstallPath

	installTarget := filepath.Join(stateDir, "bin", "cloudflared")
	cloudflaredDownloadBaseURL = dlSrv.URL
	cloudflaredGOARCH = "arm64"
	cloudflaredSearchPaths = nil
	cloudflaredLookPath = func(string) (string, error) { return "", os.ErrNotExist }
	cloudflaredInstallPath = installTarget

	defer func() {
		cloudflaredDownloadBaseURL = oldBase
		cloudflaredGOARCH = oldArch
		cloudflaredSearchPaths = oldPaths
		cloudflaredLookPath = oldLook
		cloudflaredInstallPath = oldInstall
	}()

	// Use the real constructor: startup resume must finish before the first
	// enable request and before the package-level mocks are restored.
	s := New(Config{StateDir: stateDir, UIDir: uiDir, AccessToken: "ABCD-2345"}, nil)
	defer func() { s.TunnelManager().Stop(); tunnelManagers.Delete(s) }()

	// 1. Initial GET /api/tunnel is stopped.
	code, st, raw := doTunnelReq(t, s, http.MethodGet, "")
	if code != http.StatusOK || st.Enabled || st.Status != "stopped" || st.AccessCode != "ABCD-2345" {
		t.Fatalf("initial status: %d %+v (%s)", code, st, raw)
	}
	if got := s.PublicTunnelURL(); got != "" {
		t.Fatalf("expected empty PublicTunnelURL when stopped, got %q", got)
	}

	// 2. Enable Quick Tunnel (auto-downloads cloudflared and extracts trycloudflare.com URL).
	code, st, raw = doTunnelReq(t, s, http.MethodPost, `{"enabled":true}`)
	if code != http.StatusOK || !st.Enabled || st.Status != "running" {
		t.Fatalf("start quick tunnel: %d %+v (%s)", code, st, raw)
	}
	if st.PublicURL != "https://enginex-deck-9876.trycloudflare.com" {
		t.Fatalf("unexpected publicUrl: %q", st.PublicURL)
	}
	if got := s.PublicTunnelURL(); got != "https://enginex-deck-9876.trycloudflare.com" {
		t.Fatalf("PublicTunnelURL() = %q", got)
	}
	if n := downloads.Load(); n != 1 {
		t.Fatalf("expected 1 on-demand binary download, got %d", n)
	}
	if info, err := os.Stat(installTarget); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed binary not executable: %v %v", info, err)
	}

	// Verify persisted config.
	cfgBytes, err := os.ReadFile(filepath.Join(stateDir, "tunnel-config.json"))
	if err != nil || !strings.Contains(string(cfgBytes), `"enabled": true`) && !strings.Contains(string(cfgBytes), `"enabled":true`) {
		t.Fatalf("tunnel-config.json not persisted: %v %s", err, cfgBytes)
	}

	// 3. Switch to Named Tunnel with token.
	code, st, raw = doTunnelReq(t, s, http.MethodPost, `{"enabled":true,"token":"eyJhIjoiVEVTVF9UT0tFTiJ9"}`)
	if code != http.StatusOK || !st.Enabled || st.Status != "running" || !st.HasToken {
		t.Fatalf("named tunnel: %d %+v (%s)", code, st, raw)
	}

	// 4. Reject bad token.
	if code, _, _ := doTunnelReq(t, s, http.MethodPost, `{"enabled":true,"token":"--bad-flag"}`); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for flag-like token, got %d", code)
	}

	// 5. Stop tunnel.
	code, st, raw = doTunnelReq(t, s, http.MethodPost, `{"enabled":false}`)
	if code != http.StatusOK || st.Enabled || st.Status != "stopped" || st.PublicURL != "" {
		t.Fatalf("stop tunnel: %d %+v (%s)", code, st, raw)
	}
	if got := s.PublicTunnelURL(); got != "" {
		t.Fatalf("expected empty PublicTunnelURL after stop, got %q", got)
	}
}

type tunnelErrAfterReader struct {
	prefix []byte
	sent   bool
	err    error
}

func (r *tunnelErrAfterReader) Read(p []byte) (int, error) {
	if !r.sent && len(r.prefix) > 0 {
		r.sent = true
		n := copy(p, r.prefix)
		return n, nil
	}
	return 0, r.err
}

func (r *tunnelErrAfterReader) Close() error { return nil }

func TestTunnelInstallBinaryMirrorFallbackAndValidation(t *testing.T) {
	const (
		baseURL   = "https://github.com/cloudflare/cloudflared/releases/latest/download"
		directURL = baseURL + "/cloudflared-linux-arm64"
		mirrorURL = "https://gh-proxy.org/" + directURL
	)
	elfBinary := append([]byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}, []byte("webui-cloudflared-elf")...)
	scriptBinary := []byte("#!/bin/sh\necho ok\n")

	makeResp := func(status int, body []byte, contentLength int64) *http.Response {
		return &http.Response{
			StatusCode:    status,
			Status:        http.StatusText(status),
			ContentLength: contentLength,
			Header:        make(http.Header),
			Body:          io.NopCloser(bytes.NewReader(body)),
		}
	}

	setup := func(t *testing.T, rt func(*http.Request) (*http.Response, error), maxBytes int64) (*TunnelManager, string) {
		t.Helper()
		oldBase := cloudflaredDownloadBaseURL
		oldArch := cloudflaredGOARCH
		oldMax := cloudflaredMaxBytes
		oldPaths := cloudflaredSearchPaths
		oldLook := cloudflaredLookPath
		oldInstall := cloudflaredInstallPath
		t.Cleanup(func() {
			cloudflaredDownloadBaseURL = oldBase
			cloudflaredGOARCH = oldArch
			cloudflaredMaxBytes = oldMax
			cloudflaredSearchPaths = oldPaths
			cloudflaredLookPath = oldLook
			cloudflaredInstallPath = oldInstall
		})
		stateDir := t.TempDir()
		installTarget := filepath.Join(stateDir, "bin", "cloudflared")
		cloudflaredDownloadBaseURL = baseURL
		cloudflaredGOARCH = "arm64"
		cloudflaredMaxBytes = maxBytes
		cloudflaredSearchPaths = nil
		cloudflaredLookPath = func(string) (string, error) { return "", os.ErrNotExist }
		cloudflaredInstallPath = installTarget
		t.Setenv("ENGINEX_CLOUDFLARED_SHA256", "")

		m := NewTunnelManager(stateDir, "http://127.0.0.1:8080", &http.Client{Transport: mirrorRoundTripFunc(rt)})
		m.mirrorSettings = func() (string, string) { return "gh-proxy", "" }
		return m, installTarget
	}

	t.Run("HTML HTTP 200 from mirror falls back to direct ELF", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		m, target := setup(t, func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			visited = append(visited, r.URL.String())
			mu.Unlock()
			if r.URL.String() == mirrorURL {
				html := []byte("<html><body>Just a moment...</body></html>")
				return makeResp(http.StatusOK, html, int64(len(html))), nil
			}
			return makeResp(http.StatusOK, elfBinary, int64(len(elfBinary))), nil
		}, 128<<20)

		dst, err := m.installBinary(context.Background())
		if err != nil {
			t.Fatalf("installBinary failed to fall back on HTML 200: %v", err)
		}
		if dst != target {
			t.Fatalf("dst = %q, want %q", dst, target)
		}
		if !slices.Equal(visited, []string{mirrorURL, directURL}) {
			t.Fatalf("visited = %v, want [%s %s]", visited, mirrorURL, directURL)
		}
		got, err := os.ReadFile(dst)
		if err != nil || !bytes.Equal(got, elfBinary) {
			t.Fatalf("installed bytes = %q err=%v, want ELF", got, err)
		}
		if info, err := os.Stat(dst); err != nil || info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("installed binary not executable: %v %v", info, err)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), ".cloudflared-*.tmp")); len(left) != 0 {
			t.Fatalf("temp files left behind: %v", left)
		}
	})

	t.Run("HTML HTTP 200 from mirror falls back to direct script fixture", func(t *testing.T) {
		var mu sync.Mutex
		var visited []string
		m, _ := setup(t, func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			visited = append(visited, r.URL.String())
			mu.Unlock()
			if r.URL.String() == mirrorURL {
				return makeResp(http.StatusOK, []byte("<html>waf</html>"), -1), nil
			}
			return makeResp(http.StatusOK, scriptBinary, int64(len(scriptBinary))), nil
		}, 128<<20)

		dst, err := m.installBinary(context.Background())
		if err != nil {
			t.Fatalf("installBinary failed to fall back to script: %v", err)
		}
		if !slices.Equal(visited, []string{mirrorURL, directURL}) {
			t.Fatalf("visited = %v", visited)
		}
		got, err := os.ReadFile(dst)
		if err != nil || !bytes.Equal(got, scriptBinary) {
			t.Fatalf("installed script = %q err=%v", got, err)
		}
	})

	t.Run("mid-stream EOF and Content-Length truncation fall back to direct", func(t *testing.T) {
		for _, mode := range []string{"unexpected_eof", "truncated_content_length"} {
			t.Run(mode, func(t *testing.T) {
				var mu sync.Mutex
				var visited []string
				m, _ := setup(t, func(r *http.Request) (*http.Response, error) {
					mu.Lock()
					visited = append(visited, r.URL.String())
					mu.Unlock()
					if r.URL.String() == mirrorURL {
						if mode == "unexpected_eof" {
							return &http.Response{
								StatusCode:    http.StatusOK,
								ContentLength: -1,
								Header:        make(http.Header),
								Body:          &tunnelErrAfterReader{prefix: elfBinary[:8], err: io.ErrUnexpectedEOF},
							}, nil
						}
						return makeResp(http.StatusOK, elfBinary[:8], int64(len(elfBinary)+100)), nil
					}
					return makeResp(http.StatusOK, elfBinary, int64(len(elfBinary))), nil
				}, 128<<20)

				dst, err := m.installBinary(context.Background())
				if err != nil {
					t.Fatalf("%s fallback failed: %v", mode, err)
				}
				if !slices.Equal(visited, []string{mirrorURL, directURL}) {
					t.Fatalf("%s visited = %v", mode, visited)
				}
				got, err := os.ReadFile(dst)
				if err != nil || !bytes.Equal(got, elfBinary) {
					t.Fatalf("%s installed content mismatch: err=%v", mode, err)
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
				m, _ := setup(t, func(r *http.Request) (*http.Response, error) {
					mu.Lock()
					visited = append(visited, r.URL.String())
					mu.Unlock()
					if r.URL.String() == mirrorURL {
						return makeResp(http.StatusOK, tc.body, int64(len(tc.body))), nil
					}
					return makeResp(http.StatusOK, elfBinary, int64(len(elfBinary))), nil
				}, 64)

				dst, err := m.installBinary(context.Background())
				if err != nil {
					t.Fatalf("%s fallback failed: %v", tc.name, err)
				}
				if !slices.Equal(visited, []string{mirrorURL, directURL}) {
					t.Fatalf("%s visited = %v", tc.name, visited)
				}
				got, err := os.ReadFile(dst)
				if err != nil || !bytes.Equal(got, elfBinary) {
					t.Fatalf("%s installed content mismatch: err=%v", tc.name, err)
				}
			})
		}
	})

	t.Run("SHA-256 mismatch on mirror falls back to direct", func(t *testing.T) {
		sum := sha256.Sum256(elfBinary)
		wantSHA := hex.EncodeToString(sum[:])
		var mu sync.Mutex
		var visited []string
		m, _ := setup(t, func(r *http.Request) (*http.Response, error) {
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

		dst, err := m.installBinary(context.Background())
		if err != nil {
			t.Fatalf("SHA-256 fallback failed: %v", err)
		}
		if !slices.Equal(visited, []string{mirrorURL, directURL}) {
			t.Fatalf("visited = %v", visited)
		}
		got, err := os.ReadFile(dst)
		if err != nil || !bytes.Equal(got, elfBinary) {
			t.Fatalf("installed bytes mismatch: err=%v", err)
		}
	})

	t.Run("all candidates returning HTML never installs corrupt binary", func(t *testing.T) {
		m, target := setup(t, func(r *http.Request) (*http.Response, error) {
			html := []byte("<!DOCTYPE html><html>blocked</html>")
			return makeResp(http.StatusOK, html, int64(len(html))), nil
		}, 128<<20)

		if _, err := m.installBinary(context.Background()); err == nil || !strings.Contains(err.Error(), "non-executable") {
			t.Fatalf("expected non-executable error, got %v", err)
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("corrupt binary must not be installed: stat=%v", err)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".cloudflared-*.tmp")); len(left) != 0 {
			t.Fatalf("temp files left behind: %v", left)
		}
	})
}
