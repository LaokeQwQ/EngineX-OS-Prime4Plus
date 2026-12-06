package webui

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

var (
	tryCloudflareRe = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

	// cloudflaredDownloadBaseURL points to official GitHub releases; tests override it with httptest.
	cloudflaredDownloadBaseURL = "https://github.com/cloudflare/cloudflared/releases/latest/download"

	// cloudflaredGOARCH defaults to runtime.GOARCH; tests may override it.
	cloudflaredGOARCH = runtime.GOARCH

	// cloudflaredMaxBytes caps downloaded cloudflared binary size; tests may lower it.
	cloudflaredMaxBytes int64 = 128 << 20

	// cloudflaredSearchPaths lists candidate locations checked before PATH.
	cloudflaredSearchPaths = []string{
		"/data/enginex/bin/cloudflared",
		"/data/enginex/bin/cloudflared",
		"/usr/local/bin/cloudflared",
	}

	// cloudflaredLookPath is exec.LookPath; tests may override it.
	cloudflaredLookPath = exec.LookPath

	// cloudflaredInstallPath overrides the default destination when non-empty.
	cloudflaredInstallPath string

	tunnelManagers         sync.Map // map[*Server]*TunnelManager
	tunnelManagerMu        sync.Mutex
	tunnelRoutesRegistered sync.Map // map[*Server]bool
)

// TunnelConfig is persisted to <StateDir>/tunnel-config.json.
type TunnelConfig struct {
	Enabled bool   `json:"enabled"`
	Token   string `json:"token,omitempty"`
}

// TunnelStatus is returned by GET/POST /api/tunnel.
type TunnelStatus struct {
	Enabled    bool   `json:"enabled"`
	Status     string `json:"status"` // running|starting|installing|stopped|error
	PublicURL  string `json:"publicUrl"`
	AccessCode string `json:"accessCode"`
	HasToken   bool   `json:"hasToken,omitempty"`
	Error      string `json:"error"`
}

// TunnelManager manages the cloudflared Quick Tunnel or Named Tunnel process.
type TunnelManager struct {
	mu             sync.Mutex
	stateDir       string
	localURL       string
	httpClient     *http.Client
	mirrorSettings func() (mode, tz string)

	enabled   bool
	token     string
	status    string
	publicURL string
	lastErr   string

	cancel  context.CancelFunc
	gen     uint64
	readyCh chan struct{}
}

// NewTunnelManager creates a TunnelManager backed by stateDir.
func NewTunnelManager(stateDir, localURL string, httpClient *http.Client) *TunnelManager {
	if localURL == "" {
		localURL = "http://" + ForwardAddr
	}
	m := &TunnelManager{
		stateDir:   stateDir,
		localURL:   localURL,
		httpClient: httpClient,
		status:     "stopped",
	}
	cfg := m.loadConfig()
	m.enabled = cfg.Enabled
	m.token = cfg.Token
	return m
}

func (m *TunnelManager) configPath() string {
	if m.stateDir == "" {
		return ""
	}
	return filepath.Join(m.stateDir, "tunnel-config.json")
}

func (m *TunnelManager) loadConfig() TunnelConfig {
	var cfg TunnelConfig
	if p := m.configPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &cfg)
		}
	}
	return cfg
}

func (m *TunnelManager) saveConfigLocked() error {
	p := m.configPath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return providers.SaveJSON(p, TunnelConfig{
		Enabled: m.enabled,
		Token:   m.token,
	})
}

func cloudflaredAssetName(arch string) (string, error) {
	switch arch {
	case "arm":
		return "cloudflared-linux-arm", nil
	case "arm64":
		return "cloudflared-linux-arm64", nil
	case "amd64":
		return "cloudflared-linux-amd64", nil
	default:
		return "", fmt.Errorf("unsupported CPU architecture for cloudflared: %s", arch)
	}
}

// InstallPath returns the destination path where on-demand cloudflared is downloaded.
func (m *TunnelManager) InstallPath() string {
	if cloudflaredInstallPath != "" {
		return cloudflaredInstallPath
	}
	if m.stateDir == "" || strings.HasPrefix(m.stateDir, "/data/") {
		return "/data/enginex/bin/cloudflared"
	}
	return filepath.Join(m.stateDir, "bin", "cloudflared")
}

func isExecutableFile(p string) bool {
	st, err := os.Stat(p)
	// An empty file is what a power cut right after a download can leave under the final name.
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 && st.Size() > 0
}

func (m *TunnelManager) findBinary() (string, bool) {
	for _, p := range cloudflaredSearchPaths {
		if isExecutableFile(p) {
			return p, true
		}
	}
	if m.stateDir != "" {
		cand := filepath.Join(m.stateDir, "bin", "cloudflared")
		if isExecutableFile(cand) {
			return cand, true
		}
	}
	if cloudflaredInstallPath != "" && isExecutableFile(cloudflaredInstallPath) {
		return cloudflaredInstallPath, true
	}
	if p, err := cloudflaredLookPath("cloudflared"); err == nil && isExecutableFile(p) {
		return p, true
	}
	return "", false
}

type execMagicSniffer struct {
	buf [4]byte
	n   int
}

func (s *execMagicSniffer) Write(p []byte) (int, error) {
	if s.n < len(s.buf) {
		s.n += copy(s.buf[s.n:], p)
	}
	return len(p), nil
}

func (s *execMagicSniffer) isExecutable() bool {
	b := s.buf[:s.n]
	return (len(b) >= 4 && b[0] == 0x7f && b[1] == 'E' && b[2] == 'L' && b[3] == 'F') ||
		(len(b) >= 2 && b[0] == '#' && b[1] == '!')
}

func (m *TunnelManager) prepareInstallPath() (string, error) {
	dst := m.InstallPath()
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		if m.stateDir != "" && dst != filepath.Join(m.stateDir, "bin", "cloudflared") {
			dst = filepath.Join(m.stateDir, "bin", "cloudflared")
			dir = filepath.Dir(dst)
			if err2 := os.MkdirAll(dir, 0o755); err2 != nil {
				return "", err2
			}
		} else {
			return "", err
		}
	}
	return dst, nil
}

func (m *TunnelManager) downloadCloudflaredCandidate(
	ctx context.Context,
	hc *http.Client,
	rawURL, targetURL string,
	idx, total int,
	asset string,
	maxBytes int64,
	wantSHA string,
) (string, error) {
	resp, err := githubDoCandidateGET(ctx, hc, rawURL, targetURL, idx, total, nil)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", asset, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: HTTP %d", asset, resp.StatusCode)
	}
	dst, err := m.prepareInstallPath()
	if err != nil {
		return "", err
	}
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
	var magic execMagicSniffer
	n, copyErr := io.Copy(io.MultiWriter(f, h, &magic), io.LimitReader(resp.Body, maxBytes+1))
	if copyErr != nil {
		_ = f.Close()
		return "", fmt.Errorf("download %s: %w", asset, copyErr)
	}
	if n == 0 || n > maxBytes {
		_ = f.Close()
		return "", fmt.Errorf("download %s: invalid size %d", asset, n)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		_ = f.Close()
		return "", fmt.Errorf("download %s: truncated body (%d of %d bytes)", asset, n, resp.ContentLength)
	}
	if !magic.isExecutable() {
		_ = f.Close()
		return "", fmt.Errorf("download %s: unexpected non-executable payload", asset)
	}
	if wantSHA != "" {
		gotSHA := hex.EncodeToString(h.Sum(nil))
		if !strings.EqualFold(gotSHA, wantSHA) {
			_ = f.Close()
			return "", fmt.Errorf("download %s: SHA-256 mismatch (got %s)", asset, gotSHA)
		}
	}
	syncErr := f.Sync() // the content is on the drive before the rename gives it its name
	closeErr := f.Close()
	if syncErr != nil {
		return "", syncErr
	}
	if closeErr != nil {
		return "", closeErr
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

func (m *TunnelManager) installBinary(ctx context.Context) (string, error) {
	asset, err := cloudflaredAssetName(cloudflaredGOARCH)
	if err != nil {
		return "", err
	}
	hc := m.httpClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Minute}
	}
	dlURL := strings.TrimRight(cloudflaredDownloadBaseURL, "/") + "/" + asset
	mode, tz := "auto", ""
	if m.mirrorSettings != nil {
		mode, tz = m.mirrorSettings()
	}
	candidates := githubCandidateURLs(ctx, dlURL, mode, tz)
	maxBytes := cloudflaredMaxBytes
	if maxBytes <= 0 {
		maxBytes = 128 << 20
	}
	wantSHA := strings.TrimSpace(os.Getenv("ENGINEX_CLOUDFLARED_SHA256"))
	var lastErr error
	for i, cand := range candidates {
		hasFallback := i < len(candidates)-1 && ctx.Err() == nil
		dst, err := m.downloadCloudflaredCandidate(ctx, hc, dlURL, cand.url, i, len(candidates), asset, maxBytes, wantSHA)
		if err != nil {
			lastErr = err
			if hasFallback {
				continue
			}
			return "", err
		}
		return dst, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", fmt.Errorf("download %s: no candidates", asset)
}

func validTunnelToken(tok string) error {
	if tok == "" {
		return nil
	}
	if strings.HasPrefix(tok, "-") || strings.ContainsAny(tok, " \t\r\n\"'`") {
		return errors.New("invalid cloudflare tunnel token")
	}
	return nil
}

// Configure updates the tunnel state, starting or stopping cloudflared as needed.
func (m *TunnelManager) Configure(enabled bool, token *string) error {
	return m.ConfigureContext(context.Background(), &enabled, token)
}

// ConfigureContext updates the tunnel state like Configure, aborting without
// mutating state if ctx is already cancelled once the manager lock is acquired.
func (m *TunnelManager) ConfigureContext(ctx context.Context, enabled *bool, token *string) error {
	m.mu.Lock()
	if ctx != nil && ctx.Err() != nil {
		m.mu.Unlock()
		return ctx.Err()
	}
	nextEnabled := m.enabled
	if enabled != nil {
		nextEnabled = *enabled
	}
	nextTok := m.token
	if token != nil {
		nextTok = strings.TrimSpace(*token)
	}
	if err := validTunnelToken(nextTok); err != nil {
		m.mu.Unlock()
		return err
	}
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.gen++
	myGen := m.gen
	m.enabled = nextEnabled
	m.token = nextTok
	m.publicURL = ""
	m.lastErr = ""

	if !nextEnabled {
		m.status = "stopped"
		err := m.saveConfigLocked()
		m.mu.Unlock()
		return err
	}

	if _, ok := m.findBinary(); ok {
		m.status = "starting"
	} else {
		m.status = "installing"
	}
	if err := m.saveConfigLocked(); err != nil {
		m.status = "error"
		m.lastErr = err.Error()
		m.mu.Unlock()
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	ready := make(chan struct{})
	m.readyCh = ready
	m.mu.Unlock()

	go m.runLoop(ctx, myGen, nextTok, ready)

	select {
	case <-ready:
	case <-time.After(300 * time.Millisecond):
	}
	return nil
}

// Stop terminates any running cloudflared process without erasing the saved config file.
func (m *TunnelManager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.gen++
	m.status = "stopped"
	m.publicURL = ""
}

func (m *TunnelManager) runLoop(ctx context.Context, myGen uint64, token string, ready chan struct{}) {
	var once sync.Once
	markReady := func() { once.Do(func() { close(ready) }) }
	defer markReady()

	bin, ok := m.findBinary()
	if !ok {
		m.mu.Lock()
		if m.gen == myGen {
			m.status = "installing"
		}
		m.mu.Unlock()
		var err error
		bin, err = m.installBinary(ctx)
		if err != nil {
			m.mu.Lock()
			if m.gen == myGen {
				m.status = "error"
				m.lastErr = err.Error()
			}
			m.mu.Unlock()
			return
		}
	}

	m.mu.Lock()
	if m.gen != myGen || ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	m.status = "starting"
	localURL := m.localURL
	if localURL == "" {
		localURL = "http://" + ForwardAddr
	}
	m.mu.Unlock()

	var args []string
	if token != "" {
		args = []string{"tunnel", "--no-autoupdate", "run", "--token", token}
	} else {
		args = []string{"tunnel", "--no-autoupdate", "--url", localURL}
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		m.mu.Lock()
		if m.gen == myGen {
			m.status = "error"
			m.lastErr = err.Error()
		}
		m.mu.Unlock()
		return
	}

	waitCh := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		_ = pw.Close()
		waitCh <- err
	}()

	var lastLine string
	scanner := bufio.NewScanner(pr)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			lastLine = line
		}
		if u := tryCloudflareRe.FindString(line); u != "" {
			m.mu.Lock()
			if m.gen == myGen {
				m.publicURL = u
				m.status = "running"
				m.lastErr = ""
			}
			m.mu.Unlock()
			markReady()
		} else if token != "" && (strings.Contains(line, "Registered tunnel connection") ||
			(strings.Contains(line, "Connection") && strings.Contains(line, "registered")) ||
			strings.Contains(line, "Updated to new configuration")) {
			m.mu.Lock()
			if m.gen == myGen {
				m.status = "running"
				m.lastErr = ""
			}
			m.mu.Unlock()
			markReady()
		}
	}
	_ = pr.Close()
	err := <-waitCh

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gen != myGen {
		return
	}
	if ctx.Err() != nil || !m.enabled {
		m.status = "stopped"
		m.publicURL = ""
		return
	}
	// The helper ended without being asked to, whatever its exit status: its address is dead.
	m.status = "error"
	m.publicURL = ""
	if err == nil {
		m.lastErr = "cloudflared exited unexpectedly" // after a clean exit its last line is no error text (often its own address)
	} else if lastLine != "" {
		m.lastErr = lastLine
	} else {
		m.lastErr = err.Error()
	}
}

// Status returns a snapshot of the tunnel status.
func (m *TunnelManager) Status(accessCode string) TunnelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.status
	if st == "" {
		st = "stopped"
	}
	lastErr := m.lastErr
	if m.token != "" {
		lastErr = strings.ReplaceAll(lastErr, m.token, "[redacted]")
	}
	return TunnelStatus{
		Enabled:    m.enabled,
		Status:     st,
		PublicURL:  m.publicURL,
		AccessCode: accessCode,
		HasToken:   m.token != "",
		Error:      lastErr,
	}
}

// PublicURL returns the active https://*.trycloudflare.com URL when running, or "".
func (m *TunnelManager) PublicURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.enabled && m.status == "running" && m.publicURL != "" {
		return m.publicURL
	}
	return ""
}

func safeRegisterRoute(mux *http.ServeMux, pattern string, handler http.HandlerFunc) {
	if mux == nil {
		return
	}
	defer func() { _ = recover() }()
	mux.HandleFunc(pattern, handler)
}

// RegisterTunnelRoutes registers /api/tunnel and /v1/enginex/tunnel on s.
func (s *Server) RegisterTunnelRoutes() {
	if s == nil {
		return
	}
	if _, loaded := tunnelRoutesRegistered.LoadOrStore(s, true); loaded {
		return
	}
	safeRegisterRoute(s.mux, "GET /api/tunnel", s.handleTunnel)
	safeRegisterRoute(s.mux, "POST /api/tunnel", s.handleTunnel)
	safeRegisterRoute(s.mux, "GET /v1/enginex/tunnel", s.handleTunnel)
	safeRegisterRoute(s.mux, "POST /v1/enginex/tunnel", s.handleTunnel)
	if s.tidal != nil && s.tidal.mux != nil {
		safeRegisterRoute(s.tidal.mux, "GET /v1/enginex/tunnel", s.handleTunnel)
		safeRegisterRoute(s.tidal.mux, "POST /v1/enginex/tunnel", s.handleTunnel)
	}
}

// TunnelManager returns the lazily initialized TunnelManager for this Server.
func (s *Server) TunnelManager() *TunnelManager {
	if v, ok := tunnelManagers.Load(s); ok {
		return v.(*TunnelManager)
	}
	tunnelManagerMu.Lock()
	defer tunnelManagerMu.Unlock()
	if v, ok := tunnelManagers.Load(s); ok {
		return v.(*TunnelManager)
	}
	mgr := NewTunnelManager(s.cfg.StateDir, "http://"+ForwardAddr, s.cfg.HTTP)
	mgr.mirrorSettings = s.githubMirrorSettings
	tunnelManagers.Store(s, mgr)
	return mgr
}

func (s *Server) tunnelManager() *TunnelManager {
	return s.TunnelManager()
}

// tunnelResume restarts the tunnel after a reboot if it was left enabled.
func (s *Server) tunnelResume() {
	mgr := s.TunnelManager()
	cfg := mgr.loadConfig()
	if cfg.Enabled {
		_ = mgr.Configure(true, &cfg.Token)
	}
}

// PublicTunnelURL returns the active https://*.trycloudflare.com public URL when running.
func (s *Server) PublicTunnelURL() string {
	return s.TunnelManager().PublicURL()
}

func (s *Server) handleTunnel(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.tunnelGet(w, r)
	case http.MethodPost:
		s.tunnelPost(w, r)
	default:
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) tunnelGet(w http.ResponseWriter, r *http.Request) {
	mgr := s.TunnelManager()
	respond(w, mgr.Status(s.cfg.AccessToken))
}

func (s *Server) tunnelPost(w http.ResponseWriter, r *http.Request) {
	mgr := s.TunnelManager()
	var req struct {
		Enabled *bool   `json:"enabled"`
		Token   *string `json:"token"`
	}
	if !input(w, r, &req) {
		return
	}
	clientID, writeSeq, hasWriteSeq := parseClientWriteSeq(r)
	s.tunnelWriteMu.Lock()
	defer s.tunnelWriteMu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	if hasWriteSeq && s.tunnelWriteSeq.stale(clientID, writeSeq) {
		fail(w, http.StatusConflict, errors.New("stale write sequence"))
		return
	}
	endMut := s.beginUIMutation()
	err := mgr.ConfigureContext(r.Context(), req.Enabled, req.Token)
	endMut(err == nil)
	if err != nil {
		if r.Context().Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return
		}
		fail(w, http.StatusBadRequest, err)
		return
	}
	if hasWriteSeq {
		s.tunnelWriteSeq.record(clientID, writeSeq)
	}
	respond(w, mgr.Status(s.cfg.AccessToken))
}
