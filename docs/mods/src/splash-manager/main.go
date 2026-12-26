// Command splash-server is the standalone zero-dependency Go server for the
// Splash Manager community Mod (#170, originally by DJ MR. BROWN).
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const modVersion = "1.0.3"

var splashVariants = []string{
	"SplashScreen.png",
	"SplashScreen_16x9.png",
	"SplashScreen_portrait.png",
}

var allowedServerNames = map[string]bool{
	"splash-server":       true,
	"splash-server-armv7": true,
	"splash-server-arm64": true,
}

type config struct {
	stateBase  string
	stateDir   string
	backupDir  string
	customPath string
	stateFile  string
	pidFile    string
	packsDir   string
	listenAddr string
	healthAddr string
}

func loadConfig() config {
	base := os.Getenv("ENGINEX_MOD_STATE")
	if base == "" {
		base = "/data/enginex/mods-state"
	}
	packsDir := os.Getenv("ENGINEX_UI_PACKS")
	if packsDir == "" {
		packsDir = "/data/enginex/ui/packs"
	}
	listenAddr := os.Getenv("SPLASH_LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = ":8081"
	}
	stateDir := filepath.Join(base, "splash-manager")
	return config{
		stateBase:  base,
		stateDir:   stateDir,
		backupDir:  filepath.Join(stateDir, "backup"),
		customPath: filepath.Join(stateDir, "custom.png"),
		stateFile:  filepath.Join(stateDir, "state.json"),
		pidFile:    filepath.Join(stateDir, "server.pid"),
		packsDir:   packsDir,
		listenAddr: listenAddr,
		healthAddr: deriveHealthAddr(listenAddr),
	}
}

func deriveHealthAddr(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "127.0.0.1:8081"
	}
	switch host {
	case "", "0.0.0.0":
		return net.JoinHostPort("127.0.0.1", port)
	case "::":
		return net.JoinHostPort("::1", port)
	default:
		return net.JoinHostPort(host, port)
	}
}

type targetEntry struct {
	ExistedOriginally bool   `json:"existedOriginally"`
	OriginalSha256    string `json:"originalSha256,omitempty"`
	LastWrittenSha256 string `json:"lastWrittenSha256,omitempty"`
}

type splashState struct {
	Version int                    `json:"version"`
	Entries map[string]targetEntry `json:"entries"`
}

type manager struct {
	cfg                   config
	mu                    sync.Mutex
	testBeforeTargetWrite func(lang, variant string) error
}

func newManager(cfg config) *manager {
	return &manager{cfg: cfg}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	cfg := loadConfig()
	mgr := newManager(cfg)

	switch cmd {
	case "serve":
		if err := serve(mgr, cfg, stderr); err != nil {
			fmt.Fprintf(stderr, "splash-server: %v\n", err)
			return 1
		}
		return 0
	case "reapply":
		if err := mgr.reapply(); err != nil {
			fmt.Fprintf(stderr, "splash-server reapply: %v\n", err)
			return 1
		}
		return 0
	case "health":
		if !probeHealth(cfg.healthAddr, 15) {
			fmt.Fprintln(stderr, "splash-server did not become healthy")
			return 1
		}
		return 0
	case "health-once":
		if !probeHealth(cfg.healthAddr, 1) {
			fmt.Fprintln(stderr, "splash-server health check failed")
			return 1
		}
		return 0
	case "stop":
		if err := stopServer(cfg, stderr); err != nil {
			fmt.Fprintf(stderr, "splash-server stop: %v\n", err)
			return 1
		}
		return 0
	case "restore":
		if _, _, err := mgr.restore(false); err != nil {
			fmt.Fprintf(stderr, "splash-server restore: %v\n", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintln(stderr, "usage: splash-server [serve|reapply|health|health-once|stop|restore]")
		return 2
	}
}

func probeHealth(addr string, attempts int) bool {
	client := &http.Client{Timeout: 200 * time.Millisecond}
	urlStr := "http://" + addr + "/status"
	for i := 0; i < attempts; i++ {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		resp, err := client.Get(urlStr)
		if err != nil {
			continue
		}
		var body struct {
			OK bool `json:"ok"`
		}
		decErr := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && decErr == nil && body.OK {
			return true
		}
	}
	return false
}

func openExistingStateDir(cfg config) (int, error) {
	if cfg.stateBase != "" {
		baseFD, err := openDirNoFollow(cfg.stateBase)
		if err != nil {
			return -1, err
		}
		if filepath.Dir(filepath.Clean(cfg.stateDir)) == filepath.Clean(cfg.stateBase) {
			fd, err := openDirNoFollowAt(baseFD, filepath.Base(cfg.stateDir))
			_ = syscall.Close(baseFD)
			return fd, err
		}
		_ = syscall.Close(baseFD)
	}
	return openDirNoFollow(cfg.stateDir)
}

func (m *manager) openStateDirsLocked() (stateFD int, backupFD int, err error) {
	if m.cfg.stateBase != "" {
		baseFD, err := openOrCreateDirChain(m.cfg.stateBase, 0755)
		if err != nil {
			return -1, -1, err
		}
		if filepath.Dir(filepath.Clean(m.cfg.stateDir)) == filepath.Clean(m.cfg.stateBase) {
			stateFD, err = mkdirAtAndOpen(baseFD, filepath.Base(m.cfg.stateDir), 0755)
			_ = syscall.Close(baseFD)
			if err != nil {
				return -1, -1, err
			}
		} else {
			_ = syscall.Close(baseFD)
			stateFD, err = openOrCreateDirChain(m.cfg.stateDir, 0755)
			if err != nil {
				return -1, -1, err
			}
		}
	} else {
		stateFD, err = openOrCreateDirChain(m.cfg.stateDir, 0755)
		if err != nil {
			return -1, -1, err
		}
	}

	if filepath.Dir(filepath.Clean(m.cfg.backupDir)) == filepath.Clean(m.cfg.stateDir) {
		backupFD, err = mkdirAtAndOpen(stateFD, filepath.Base(m.cfg.backupDir), 0755)
	} else {
		backupFD, err = openOrCreateDirChain(m.cfg.backupDir, 0755)
	}
	if err != nil {
		_ = syscall.Close(stateFD)
		return -1, -1, err
	}
	return stateFD, backupFD, nil
}

func parsePIDFile(raw []byte) (pid int, startTime string, ok bool) {
	fields := strings.Fields(string(raw))
	if len(fields) == 0 || len(fields) > 2 {
		return 0, "", false
	}
	p, err := strconv.Atoi(fields[0])
	if err != nil || p <= 1 {
		return 0, "", false
	}
	if len(fields) == 2 {
		if _, err := strconv.ParseUint(fields[1], 10, 64); err != nil {
			return 0, "", false
		}
		return p, fields[1], true
	}
	return p, "", true
}

func parseProcStat(statBytes []byte) (state string, startTime string, ok bool) {
	s := string(statBytes)
	rparen := strings.LastIndexByte(s, ')')
	if rparen == -1 || rparen+2 >= len(s) {
		return "", "", false
	}
	fields := strings.Fields(s[rparen+1:])
	// Field 3 (state) is fields[0]; field 22 (starttime) is fields[19].
	if len(fields) < 20 {
		return "", "", false
	}
	return fields[0], fields[19], true
}

func readProcStat(pid int) (state string, startTime string, err error) {
	statBytes, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", "", err
	}
	st, start, ok := parseProcStat(statBytes)
	if !ok {
		return "", "", fmt.Errorf("malformed /proc/%d/stat", pid)
	}
	return st, start, nil
}

func procAliveWithStartTime(pid int, expectedStartTime string) bool {
	state, startTime, err := readProcStat(pid)
	if err != nil {
		return false
	}
	if expectedStartTime != "" && startTime != expectedStartTime {
		return false
	}
	return state != "Z" && state != "X"
}

func isSplashServerServeCmdline(cmdline []byte) bool {
	if len(cmdline) == 0 {
		return false
	}
	rawParts := strings.Split(string(cmdline), "\x00")
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) < 2 {
		return false
	}
	return allowedServerNames[filepath.Base(parts[0])] && parts[1] == "serve"
}

func isSplashServerServeProc(pid int) bool {
	procBase := filepath.Join("/proc", strconv.Itoa(pid))
	cmdline, err := os.ReadFile(filepath.Join(procBase, "cmdline"))
	if err != nil || !isSplashServerServeCmdline(cmdline) {
		return false
	}
	if exeTarget, err := os.Readlink(filepath.Join(procBase, "exe")); err == nil {
		exeTarget = strings.TrimSuffix(exeTarget, " (deleted)")
		if !allowedServerNames[filepath.Base(exeTarget)] {
			return false
		}
	}
	return true
}

func stopServer(cfg config, stderr io.Writer) error {
	stateFD, err := openExistingStateDir(cfg)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer syscall.Close(stateFD)

	raw, err := readFileNoFollowAt(stateFD, "server.pid")
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	pid, recordedStart, ok := parsePIDFile(raw)
	if !ok {
		_ = unlinkAt(stateFD, "server.pid")
		return nil
	}

	state1, startTime1, err := readProcStat(pid)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ESRCH) {
			_ = unlinkAt(stateFD, "server.pid")
			return nil
		}
		return err
	}
	if state1 == "Z" || state1 == "X" {
		_ = unlinkAt(stateFD, "server.pid")
		return nil
	}
	if recordedStart != "" && startTime1 != recordedStart {
		fmt.Fprintf(stderr, "splash-server stop: pid %d start time mismatch; removing stale pidfile\n", pid)
		_ = unlinkAt(stateFD, "server.pid")
		return nil
	}
	if !isSplashServerServeProc(pid) {
		fmt.Fprintf(stderr, "splash-server stop: stale pid %d is not splash-server serve; removing pidfile\n", pid)
		_ = unlinkAt(stateFD, "server.pid")
		return nil
	}

	pidfd, err := pidfdOpen(pid)
	if err == nil {
		defer syscall.Close(pidfd)
		state2, startTime2, statErr := readProcStat(pid)
		if statErr != nil || state2 == "Z" || state2 == "X" || startTime2 != startTime1 || !isSplashServerServeProc(pid) {
			_ = unlinkAt(stateFD, "server.pid")
			return nil
		}
		if sigErr := pidfdSendSignal(pidfd, 0); sigErr != nil {
			if errors.Is(sigErr, syscall.ESRCH) {
				_ = unlinkAt(stateFD, "server.pid")
				return nil
			}
			return sigErr
		}
		if sigErr := pidfdSendSignal(pidfd, syscall.SIGTERM); sigErr != nil && !errors.Is(sigErr, syscall.ESRCH) {
			return sigErr
		}
		deadline := time.Now().Add(2500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if !procAliveWithStartTime(pid, startTime1) {
				_ = unlinkAt(stateFD, "server.pid")
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
		if procAliveWithStartTime(pid, startTime1) {
			_ = pidfdSendSignal(pidfd, syscall.SIGKILL)
			killDeadline := time.Now().Add(1 * time.Second)
			for time.Now().Before(killDeadline) {
				if !procAliveWithStartTime(pid, startTime1) {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		_ = unlinkAt(stateFD, "server.pid")
		return nil
	}

	if !errors.Is(err, syscall.ENOSYS) {
		if errors.Is(err, syscall.ESRCH) {
			_ = unlinkAt(stateFD, "server.pid")
			return nil
		}
		return err
	}

	// Fallback when kernel lacks pidfd_open (ENOSYS).
	_, startTime2, statErr := readProcStat(pid)
	if statErr != nil || startTime2 != startTime1 || !isSplashServerServeProc(pid) {
		_ = unlinkAt(stateFD, "server.pid")
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !procAliveWithStartTime(pid, startTime1) {
			_ = unlinkAt(stateFD, "server.pid")
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	if procAliveWithStartTime(pid, startTime1) {
		if _, stNow, sErr := readProcStat(pid); sErr == nil && stNow == startTime1 && isSplashServerServeProc(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			killDeadline := time.Now().Add(1 * time.Second)
			for time.Now().Before(killDeadline) {
				if !procAliveWithStartTime(pid, startTime1) {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	_ = unlinkAt(stateFD, "server.pid")
	return nil
}

func writeSelfPIDFile(mgr *manager) error {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	stateFD, backupFD, err := mgr.openStateDirsLocked()
	if err != nil {
		return err
	}
	_ = syscall.Close(backupFD)
	defer syscall.Close(stateFD)

	pid := os.Getpid()
	content := fmt.Sprintf("%d\n", pid)
	if _, startTime, err := readProcStat(pid); err == nil && startTime != "" {
		content = fmt.Sprintf("%d %s\n", pid, startTime)
	}
	return writeFileAtomicAt(stateFD, "server.pid", []byte(content), 0644)
}

func serve(mgr *manager, cfg config, stderr io.Writer) error {
	if err := mgr.reapply(); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.listenAddr)
	if err != nil {
		return err
	}
	if err := writeSelfPIDFile(mgr); err != nil {
		_ = ln.Close()
		return err
	}

	srv := &http.Server{
		Handler:           mgr.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
		return <-errCh
	}
}

func (m *manager) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")

		if !validHost(r.Host) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			expectedScheme := "http"
			if r.TLS != nil {
				expectedScheme = "https"
			}
			if originVals, ok := r.Header["Origin"]; ok {
				if len(originVals) != 1 || !validOrigin(originVals[0], r.Host, expectedScheme) {
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
			}
		}

		switch r.URL.Path {
		case "/":
			if r.Method != http.MethodGet {
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, indexHTML)
		case "/status":
			if r.Method != http.MethodGet {
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			m.handleStatus(w)
		case "/current.png":
			if r.Method != http.MethodGet {
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			m.handleCurrentPNG(w)
		case "/upload":
			if r.Method != http.MethodPost {
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			m.handleUpload(w, r)
		case "/restore":
			if r.Method != http.MethodPost {
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			m.handleRestore(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (m *manager) handleStatus(w http.ResponseWriter) {
	packsFD, packs, err := discoverPacksFD(m.cfg.packsDir)
	if err == nil {
		_ = syscall.Close(packsFD)
	}
	customActive := false
	if stateFD, sErr := openExistingStateDir(m.cfg); sErr == nil {
		if fd, fErr := openFileNoFollowAt(stateFD, "custom.png"); fErr == nil {
			customActive = true
			_ = syscall.Close(fd)
		}
		_ = syscall.Close(stateFD)
	}
	resp := struct {
		OK           bool     `json:"ok"`
		Version      string   `json:"version"`
		CustomActive bool     `json:"customActive"`
		Packs        []string `json:"packs"`
		Variants     []string `json:"variants"`
	}{
		OK:           true,
		Version:      modVersion,
		CustomActive: customActive,
		Packs:        packs,
		Variants:     splashVariants,
	}
	if resp.Packs == nil {
		resp.Packs = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (m *manager) handleCurrentPNG(w http.ResponseWriter) {
	packsFD, packs, err := discoverPacksFD(m.cfg.packsDir)
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	defer syscall.Close(packsFD)

	ordered := make([]string, 0, len(packs))
	hasEn := false
	for _, p := range packs {
		if p == "en" {
			hasEn = true
		} else {
			ordered = append(ordered, p)
		}
	}
	if hasEn {
		ordered = append([]string{"en"}, ordered...)
	}
	for _, lang := range ordered {
		packFD, err := openDirNoFollowAt(packsFD, lang)
		if err != nil {
			continue
		}
		imgFD, err := walkDirNoFollowAt(packFD, []string{"Skins", "Embedded", "img"}, false, 0)
		_ = syscall.Close(packFD)
		if err != nil {
			continue
		}
		data, err := readFileNoFollowAt(imgFD, "SplashScreen.png")
		_ = syscall.Close(imgFD)
		if err != nil {
			continue
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
		return
	}
	http.NotFound(w, nil)
}

func (m *manager) handleUpload(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "image/png" {
		http.Error(w, "Content-Type must be image/png", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPNGBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "PNG exceeds 4 MiB limit", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}
	if len(data) == 0 {
		http.Error(w, "Empty request body", http.StatusBadRequest)
		return
	}
	if err := validatePNG(data); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := m.applyCustom(data); err != nil {
		http.Error(w, fmt.Sprintf("Failed to apply splash: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "OK")
}

func (m *manager) handleRestore(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-restore" {
		http.Error(w, "Content-Type must be application/x-restore", http.StatusBadRequest)
		return
	}
	restoredCount, hadCustom, err := m.restore(true)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}{
			OK:    false,
			Error: err.Error(),
		})
		return
	}
	if restoredCount == 0 && !hadCustom {
		http.Error(w, "No backup or custom splash active", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "OK")
}

// validHost validates the HTTP Host header against IPv4/IPv6 literals,
// localhost, and *.local hostnames.
func validHost(hostHeader string) bool {
	host, _, ok := parseHostHeader(hostHeader)
	if !ok {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	return isValidDotLocal(host)
}

func parseHostHeader(raw string) (host string, port string, ok bool) {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n/@\\?#") {
		return "", "", false
	}
	if strings.HasPrefix(raw, "[") {
		end := strings.IndexByte(raw, ']')
		if end <= 1 {
			return "", "", false
		}
		h := raw[1:end]
		if _, err := netip.ParseAddr(h); err != nil {
			return "", "", false
		}
		rest := raw[end+1:]
		if rest == "" {
			return h, "", true
		}
		if !strings.HasPrefix(rest, ":") {
			return "", "", false
		}
		p := rest[1:]
		if !validPort(p) {
			return "", "", false
		}
		return h, p, true
	}
	if strings.Contains(raw, "]") {
		return "", "", false
	}
	colon := strings.IndexByte(raw, ':')
	if colon == -1 {
		return raw, "", true
	}
	if strings.IndexByte(raw[colon+1:], ':') != -1 {
		return "", "", false
	}
	h := raw[:colon]
	p := raw[colon+1:]
	if h == "" || !validPort(p) {
		return "", "", false
	}
	return h, p, true
}

func validPort(p string) bool {
	if p == "" {
		return false
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

func isValidDotLocal(host string) bool {
	if len(host) > 253 {
		return false
	}
	lower := strings.ToLower(host)
	if !strings.HasSuffix(lower, ".local") {
		return false
	}
	labels := strings.Split(lower, ".")
	if len(labels) < 2 {
		return false
	}
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

// validOrigin validates that an Origin header (when present) matches the
// request's expected scheme, Host header, and normalized port.
func validOrigin(originHeader, hostHeader, expectedScheme string) bool {
	if expectedScheme != "http" && expectedScheme != "https" {
		return false
	}
	if originHeader == "" || strings.EqualFold(originHeader, "null") {
		return false
	}
	u, err := url.Parse(originHeader)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != expectedScheme {
		return false
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	reqHost, reqPort, ok := parseHostHeader(hostHeader)
	if !ok || !validHost(hostHeader) {
		return false
	}
	origHost := u.Hostname()
	origPort := u.Port()
	if origHost == "" {
		return false
	}
	if !hostsEqual(origHost, reqHost) {
		return false
	}
	defaultPort := "80"
	if expectedScheme == "https" {
		defaultPort = "443"
	}
	if origPort == "" {
		origPort = defaultPort
	}
	if reqPort == "" {
		reqPort = defaultPort
	}
	return origPort == reqPort
}

func hostsEqual(a, b string) bool {
	ipA, errA := netip.ParseAddr(a)
	ipB, errB := netip.ParseAddr(b)
	if errA == nil && errB == nil {
		return ipA == ipB
	}
	return strings.EqualFold(a, b)
}

func discoverPacksFD(packsDir string) (int, []string, error) {
	packsFD, err := openDirNoFollow(packsDir)
	if err != nil {
		return -1, nil, err
	}
	names, err := readDirNamesAt(packsFD)
	if err != nil {
		_ = syscall.Close(packsFD)
		return -1, nil, err
	}
	var packs []string
	for _, name := range names {
		if name == "" || strings.HasPrefix(name, ".") || name == ".." || strings.ContainsAny(name, "/\\\x00") {
			continue
		}
		fd, err := openDirNoFollowAt(packsFD, name)
		if err != nil {
			continue
		}
		_ = syscall.Close(fd)
		packs = append(packs, name)
	}
	sort.Strings(packs)
	return packsFD, packs, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func entryKey(lang, variant string) string {
	return lang + "/" + variant
}

func backupName(lang, variant string) string {
	return lang + "__" + variant
}

func (m *manager) loadOrMigrateStateAtLocked(stateFD, backupFD int) (*splashState, error) {
	raw, err := readFileNoFollowAt(stateFD, "state.json")
	if err == nil {
		var st splashState
		if err := json.Unmarshal(raw, &st); err != nil {
			return nil, err
		}
		if st.Entries == nil {
			st.Entries = map[string]targetEntry{}
		}
		return &st, nil
	}
	if !errors.Is(err, syscall.ENOENT) && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	st := &splashState{
		Version: 1,
		Entries: map[string]targetEntry{},
	}

	// Legacy v1.0.2 migration when backup/.done exists.
	if doneFD, doneErr := openFileNoFollowAt(backupFD, ".done"); doneErr == nil {
		_ = syscall.Close(doneFD)
		bNames, _ := readDirNamesAt(backupFD)
		for _, name := range bNames {
			if name == ".done" || !strings.Contains(name, "__") {
				continue
			}
			parts := strings.SplitN(name, "__", 2)
			if len(parts) != 2 {
				continue
			}
			lang, variant := parts[0], parts[1]
			bData, err := readFileNoFollowAt(backupFD, name)
			if err != nil {
				continue
			}
			st.Entries[entryKey(lang, variant)] = targetEntry{
				ExistedOriginally: true,
				OriginalSha256:    sha256Hex(bData),
			}
		}

		// Detect active v1.0.2 custom splash by comparing en/SplashScreen.png with its backup.
		if packsFD, packs, pErr := discoverPacksFD(m.cfg.packsDir); pErr == nil {
			defer syscall.Close(packsFD)
			if enPackFD, err := openDirNoFollowAt(packsFD, "en"); err == nil {
				enImgFD, imgErr := walkDirNoFollowAt(enPackFD, []string{"Skins", "Embedded", "img"}, false, 0)
				_ = syscall.Close(enPackFD)
				if imgErr == nil {
					enData, rErr := readFileNoFollowAt(enImgFD, "SplashScreen.png")
					_ = syscall.Close(enImgFD)
					if rErr == nil && validatePNG(enData) == nil {
						enHash := sha256Hex(enData)
						enBackup, hasEnBackup := st.Entries[entryKey("en", "SplashScreen.png")]
						if hasEnBackup && enHash != enBackup.OriginalSha256 {
							if cfd, cErr := openFileNoFollowAt(stateFD, "custom.png"); errors.Is(cErr, syscall.ENOENT) || errors.Is(cErr, os.ErrNotExist) {
								_ = writeFileAtomicAt(stateFD, "custom.png", enData, 0644)
							} else if cErr == nil {
								_ = syscall.Close(cfd)
							}
							for _, lang := range packs {
								packFD, err := openDirNoFollowAt(packsFD, lang)
								if err != nil {
									continue
								}
								imgFD, imgErr := walkDirNoFollowAt(packFD, []string{"Skins", "Embedded", "img"}, false, 0)
								_ = syscall.Close(packFD)
								if imgErr != nil {
									continue
								}
								for _, variant := range splashVariants {
									curData, err := readFileNoFollowAt(imgFD, variant)
									if err != nil || sha256Hex(curData) != enHash {
										continue
									}
									k := entryKey(lang, variant)
									ent := st.Entries[k]
									ent.LastWrittenSha256 = enHash
									st.Entries[k] = ent
								}
								_ = syscall.Close(imgFD)
							}
						}
					}
				}
			}
		}
		if err := m.saveStateAtLocked(stateFD, st); err != nil {
			return nil, err
		}
	}

	return st, nil
}

func (m *manager) saveStateAtLocked(stateFD int, st *splashState) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomicAt(stateFD, "state.json", data, 0644)
}

func (m *manager) preflightApplyLocked(stateFD, backupFD int) (int, []string, bool, error) {
	if err := checkTargetFileNoFollowAt(stateFD, "state.json"); err != nil {
		return -1, nil, false, err
	}
	if err := checkTargetFileNoFollowAt(stateFD, "custom.png"); err != nil {
		return -1, nil, false, err
	}

	packsFD, packs, err := discoverPacksFD(m.cfg.packsDir)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
			return -1, nil, false, nil
		}
		return -1, nil, false, err
	}

	for _, lang := range packs {
		packFD, err := openDirNoFollowAt(packsFD, lang)
		if err != nil {
			_ = syscall.Close(packsFD)
			return -1, nil, false, err
		}
		if err := checkDirChainNoFollowAt(packFD, []string{"Skins", "Embedded", "img"}); err != nil {
			_ = syscall.Close(packFD)
			_ = syscall.Close(packsFD)
			return -1, nil, false, err
		}
		imgFD, imgErr := walkDirNoFollowAt(packFD, []string{"Skins", "Embedded", "img"}, false, 0)
		_ = syscall.Close(packFD)
		if imgErr == nil {
			for _, variant := range splashVariants {
				if err := checkTargetFileNoFollowAt(imgFD, variant); err != nil {
					_ = syscall.Close(imgFD)
					_ = syscall.Close(packsFD)
					return -1, nil, false, err
				}
			}
			_ = syscall.Close(imgFD)
		} else if !errors.Is(imgErr, syscall.ENOENT) && !errors.Is(imgErr, os.ErrNotExist) {
			_ = syscall.Close(packsFD)
			return -1, nil, false, imgErr
		}
		for _, variant := range splashVariants {
			if err := checkTargetFileNoFollowAt(backupFD, backupName(lang, variant)); err != nil {
				_ = syscall.Close(packsFD)
				return -1, nil, false, err
			}
		}
	}

	return packsFD, packs, true, nil
}

func (m *manager) applyCustom(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stateFD, backupFD, err := m.openStateDirsLocked()
	if err != nil {
		return err
	}
	defer syscall.Close(stateFD)
	defer syscall.Close(backupFD)

	st, err := m.loadOrMigrateStateAtLocked(stateFD, backupFD)
	if err != nil {
		return err
	}

	packsFD, packs, hasPacks, err := m.preflightApplyLocked(stateFD, backupFD)
	if err != nil {
		return err
	}
	if hasPacks {
		defer syscall.Close(packsFD)
	}

	if err := writeFileAtomicAt(stateFD, "custom.png", data, 0644); err != nil {
		return err
	}
	return m.applyToPacksAtLocked(stateFD, backupFD, packsFD, packs, hasPacks, st, data)
}

func (m *manager) reapply() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stateFD, backupFD, err := m.openStateDirsLocked()
	if err != nil {
		return err
	}
	defer syscall.Close(stateFD)
	defer syscall.Close(backupFD)

	st, err := m.loadOrMigrateStateAtLocked(stateFD, backupFD)
	if err != nil {
		return err
	}

	data, err := readFileNoFollowAt(stateFD, "custom.png")
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := validatePNG(data); err != nil {
		return fmt.Errorf("stored custom.png invalid: %w", err)
	}

	packsFD, packs, hasPacks, err := m.preflightApplyLocked(stateFD, backupFD)
	if err != nil {
		return err
	}
	if hasPacks {
		defer syscall.Close(packsFD)
	}
	return m.applyToPacksAtLocked(stateFD, backupFD, packsFD, packs, hasPacks, st, data)
}

func (m *manager) applyToPacksAtLocked(stateFD, backupFD, packsFD int, packs []string, hasPacks bool, st *splashState, customData []byte) error {
	if !hasPacks {
		return m.saveStateAtLocked(stateFD, st)
	}
	customHash := sha256Hex(customData)

	for _, lang := range packs {
		packFD, err := openDirNoFollowAt(packsFD, lang)
		if err != nil {
			return err
		}
		imgFD, err := walkDirNoFollowAt(packFD, []string{"Skins", "Embedded", "img"}, true, 0755)
		_ = syscall.Close(packFD)
		if err != nil {
			return err
		}

		for _, variant := range splashVariants {
			key := entryKey(lang, variant)
			ent, hasRecord := st.Entries[key]

			curData, readErr := readFileNoFollowAt(imgFD, variant)
			var curHash string
			hadFile := false
			if readErr == nil {
				hadFile = true
				curHash = sha256Hex(curData)
				if hasRecord && ent.LastWrittenSha256 == customHash && curHash == ent.LastWrittenSha256 {
					continue
				}
				needsBackup := !hasRecord ||
					(ent.LastWrittenSha256 != "" && curHash != ent.LastWrittenSha256) ||
					(ent.LastWrittenSha256 == "" && curHash != ent.OriginalSha256)
				if needsBackup {
					bName := backupName(lang, variant)
					if err := writeFileAtomicAt(backupFD, bName, curData, 0644); err != nil {
						_ = syscall.Close(imgFD)
						return err
					}
					ent.ExistedOriginally = true
					ent.OriginalSha256 = curHash
					st.Entries[key] = ent
					if err := m.saveStateAtLocked(stateFD, st); err != nil {
						_ = syscall.Close(imgFD)
						return err
					}
				}
			} else if errors.Is(readErr, syscall.ENOENT) || errors.Is(readErr, os.ErrNotExist) {
				if !hasRecord || ent.LastWrittenSha256 != "" {
					if rmErr := unlinkAt(backupFD, backupName(lang, variant)); rmErr != nil && !errors.Is(rmErr, syscall.ENOENT) && !errors.Is(rmErr, os.ErrNotExist) {
						_ = syscall.Close(imgFD)
						return rmErr
					}
					ent.ExistedOriginally = false
					ent.OriginalSha256 = ""
					st.Entries[key] = ent
					if err := m.saveStateAtLocked(stateFD, st); err != nil {
						_ = syscall.Close(imgFD)
						return err
					}
				}
			} else {
				_ = syscall.Close(imgFD)
				return readErr
			}

			if m.testBeforeTargetWrite != nil {
				if err := m.testBeforeTargetWrite(lang, variant); err != nil {
					_ = syscall.Close(imgFD)
					return err
				}
			}

			if err := writeFileAtomicAt(imgFD, variant, customData, 0644); err != nil {
				_ = syscall.Close(imgFD)
				return err
			}
			ent.LastWrittenSha256 = customHash
			st.Entries[key] = ent
			if err := m.saveStateAtLocked(stateFD, st); err != nil {
				if hadFile {
					_ = writeFileAtomicAt(imgFD, variant, curData, 0644)
				} else {
					_ = unlinkAt(imgFD, variant)
				}
				_ = syscall.Close(imgFD)
				return err
			}
		}
		_ = syscall.Close(imgFD)
	}

	return m.saveStateAtLocked(stateFD, st)
}

func (m *manager) restore(clearCustom bool) (restoredCount int, hadCustom bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	stateFD, backupFD, err := m.openStateDirsLocked()
	if err != nil {
		return 0, false, err
	}
	defer syscall.Close(stateFD)
	defer syscall.Close(backupFD)

	st, err := m.loadOrMigrateStateAtLocked(stateFD, backupFD)
	if err != nil {
		return 0, false, err
	}

	packsFD, packsErr := openDirNoFollow(m.cfg.packsDir)
	if packsErr != nil && !errors.Is(packsErr, syscall.ENOENT) && !errors.Is(packsErr, os.ErrNotExist) {
		return 0, false, packsErr
	}
	if packsErr == nil {
		defer syscall.Close(packsFD)
	}

	keys := make([]string, 0, len(st.Entries))
	for k := range st.Entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var restoreErrs []error
	for _, key := range keys {
		ent := st.Entries[key]
		if ent.LastWrittenSha256 == "" {
			continue
		}
		parts := strings.SplitN(key, "/", 2)
		if len(parts) != 2 {
			continue
		}
		lang, variant := parts[0], parts[1]

		if packsErr != nil {
			restoreErrs = append(restoreErrs, fmt.Errorf("%s: packs dir unavailable: %w", key, packsErr))
			continue
		}

		packFD, err := openDirNoFollowAt(packsFD, lang)
		if err != nil {
			if errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
				if !ent.ExistedOriginally {
					ent.LastWrittenSha256 = ""
					st.Entries[key] = ent
					continue
				}
			}
			restoreErrs = append(restoreErrs, fmt.Errorf("%s: open pack dir: %w", key, err))
			continue
		}

		imgFD, imgErr := walkDirNoFollowAt(packFD, []string{"Skins", "Embedded", "img"}, false, 0)
		if imgErr != nil {
			if (errors.Is(imgErr, syscall.ENOENT) || errors.Is(imgErr, os.ErrNotExist)) && !ent.ExistedOriginally {
				_ = syscall.Close(packFD)
				ent.LastWrittenSha256 = ""
				st.Entries[key] = ent
				continue
			}
			if !errors.Is(imgErr, syscall.ENOENT) && !errors.Is(imgErr, os.ErrNotExist) {
				_ = syscall.Close(packFD)
				restoreErrs = append(restoreErrs, fmt.Errorf("%s: open img dir: %w", key, imgErr))
				continue
			}
		}

		if imgErr == nil {
			curData, readErr := readFileNoFollowAt(imgFD, variant)
			if readErr == nil && sha256Hex(curData) != ent.LastWrittenSha256 {
				// Externally modified (e.g. firmware update): do not clobber.
				_ = syscall.Close(imgFD)
				_ = syscall.Close(packFD)
				ent.LastWrittenSha256 = ""
				st.Entries[key] = ent
				continue
			} else if readErr != nil && !errors.Is(readErr, syscall.ENOENT) && !errors.Is(readErr, os.ErrNotExist) {
				_ = syscall.Close(imgFD)
				_ = syscall.Close(packFD)
				restoreErrs = append(restoreErrs, fmt.Errorf("%s: read target: %w", key, readErr))
				continue
			}
		}

		if ent.ExistedOriginally {
			bData, bErr := readFileNoFollowAt(backupFD, backupName(lang, variant))
			if bErr != nil {
				if imgErr == nil {
					_ = syscall.Close(imgFD)
				}
				_ = syscall.Close(packFD)
				restoreErrs = append(restoreErrs, fmt.Errorf("%s: missing backup: %w", key, bErr))
				continue
			}
			if ent.OriginalSha256 != "" && sha256Hex(bData) != ent.OriginalSha256 {
				if imgErr == nil {
					_ = syscall.Close(imgFD)
				}
				_ = syscall.Close(packFD)
				restoreErrs = append(restoreErrs, fmt.Errorf("%s: corrupted backup (sha256 mismatch)", key))
				continue
			}
			if imgErr != nil {
				imgFD, imgErr = walkDirNoFollowAt(packFD, []string{"Skins", "Embedded", "img"}, true, 0755)
				if imgErr != nil {
					_ = syscall.Close(packFD)
					restoreErrs = append(restoreErrs, fmt.Errorf("%s: create img dir: %w", key, imgErr))
					continue
				}
			}
			if wErr := writeFileAtomicAt(imgFD, variant, bData, 0644); wErr != nil {
				_ = syscall.Close(imgFD)
				_ = syscall.Close(packFD)
				restoreErrs = append(restoreErrs, fmt.Errorf("%s: write restored file: %w", key, wErr))
				continue
			}
			_ = syscall.Close(imgFD)
			_ = syscall.Close(packFD)
			restoredCount++
			ent.LastWrittenSha256 = ""
			st.Entries[key] = ent
		} else {
			if imgErr == nil {
				rmErr := unlinkAt(imgFD, variant)
				_ = syscall.Close(imgFD)
				_ = syscall.Close(packFD)
				if rmErr == nil {
					restoredCount++
				} else if !errors.Is(rmErr, syscall.ENOENT) && !errors.Is(rmErr, os.ErrNotExist) {
					restoreErrs = append(restoreErrs, fmt.Errorf("%s: remove created file: %w", key, rmErr))
					continue
				}
			} else {
				_ = syscall.Close(packFD)
			}
			ent.LastWrittenSha256 = ""
			st.Entries[key] = ent
		}
	}

	if err := m.saveStateAtLocked(stateFD, st); err != nil {
		restoreErrs = append(restoreErrs, err)
	}
	if len(restoreErrs) > 0 {
		return restoredCount, hadCustom, errors.Join(restoreErrs...)
	}

	if clearCustom {
		if cfd, cErr := openFileNoFollowAt(stateFD, "custom.png"); cErr == nil {
			_ = syscall.Close(cfd)
			hadCustom = true
			if rmErr := unlinkAt(stateFD, "custom.png"); rmErr != nil && !errors.Is(rmErr, syscall.ENOENT) && !errors.Is(rmErr, os.ErrNotExist) {
				return restoredCount, hadCustom, rmErr
			}
		} else if !errors.Is(cErr, syscall.ENOENT) && !errors.Is(cErr, os.ErrNotExist) {
			return restoredCount, hadCustom, cErr
		}
	}

	return restoredCount, hadCustom, nil
}
