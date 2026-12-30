package webui

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errPerfModeBlocked = errors.New("paused by Performance mode")

// Built-in Performance mode levels (Settings -> Device and Web Console).
// Every level is reversible from the deck itself; higher levels disable more
// optional EngineX (and, in Ultra, unused stock) work while keeping USB/SD,
// audio safety fixes, and Engine Link intact.
const (
	PerfModeStandard = "standard"
	PerfModeClub     = "club"
	PerfModeMinimal  = "minimal"
	PerfModeUltra    = "ultra"
)

var uiPerformanceModes = []string{
	PerfModeStandard,
	PerfModeClub,
	PerfModeMinimal,
	PerfModeUltra,
}

// legacyClubModePausedPath is the saved state file of the older minimal-club-mode Mod.
// Override in tests.
var legacyClubModePausedPath = "/data/enginex/mods-state/minimal-club-mode/paused.json"

// NormalizePerformanceMode maps any unknown value to PerfModeStandard.
func NormalizePerformanceMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case PerfModeClub:
		return PerfModeClub
	case PerfModeMinimal:
		return PerfModeMinimal
	case PerfModeUltra:
		return PerfModeUltra
	default:
		return PerfModeStandard
	}
}

// PerfModeBlocksOptionalServices reports whether the mode pauses optional
// downloads/deemix, Stems, Live Stream, EngineX streaming sources, background
// batch analysis, and third-party Mods (Club, Minimal, Ultra).
func PerfModeBlocksOptionalServices(mode string) bool {
	switch NormalizePerformanceMode(mode) {
	case PerfModeClub, PerfModeMinimal, PerfModeUltra:
		return true
	default:
		return false
	}
}

// PerfModeMinimalVisuals reports whether the mode hides EngineX visual extras
// (Minimal, Ultra).
func PerfModeMinimalVisuals(mode string) bool {
	switch NormalizePerformanceMode(mode) {
	case PerfModeMinimal, PerfModeUltra:
		return true
	default:
		return false
	}
}

// PerfModeIsUltra reports whether the mode is Ultra (bare stock + essential fixes).
func PerfModeIsUltra(mode string) bool {
	return NormalizePerformanceMode(mode) == PerfModeUltra
}

// PerformanceModeFromSettingsFile reads performance_mode= without taking the UI
// lock. For settings.conf it uses the same effective source as loadUI, including
// the guard's /run fallback when /data is full. Falls back to legacy minimal-club-mode
// paused.json when no explicit performance_mode= line is present.
func PerformanceModeFromSettingsFile(settingsPath string) string {
	read := os.ReadFile
	if filepath.Base(settingsPath) == "settings.conf" {
		read = func(path string) ([]byte, error) { return readSettingsBytes(filepath.Dir(path)) }
	}
	if raw, err := read(settingsPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				continue
			}
			if strings.TrimSpace(k) == "performance_mode" {
				return NormalizePerformanceMode(v)
			}
		}
	}
	if legacyClubModeActive(legacyClubModePausedPath) {
		return PerfModeClub
	}
	return PerfModeStandard
}

func legacyClubModeActive(path string) bool {
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || len(raw) > 16<<10 {
		return false
	}
	var snap struct {
		Active bool   `json:"active"`
		Phase  string `json:"phase"`
	}
	if json.Unmarshal(raw, &snap) != nil {
		return false
	}
	return snap.Active && snap.Phase != "restore-needed"
}

// PerformanceMode returns the current normalized performance mode.
func (s *Server) PerformanceMode() string {
	if s == nil {
		return PerfModeStandard
	}
	s.uiMu.Lock()
	mode := s.loadUI().PerformanceMode
	s.uiMu.Unlock()
	return NormalizePerformanceMode(mode)
}

// SetOnPerfModeChange registers a callback invoked when performanceMode changes.
func (s *Server) SetOnPerfModeChange(fn func(string)) {
	s.callbacksMu.Lock()
	s.onPerfModeChange = fn
	s.callbacksMu.Unlock()
}

func (s *Server) notifyPerfModeChange(mode string) {
	s.callbacksMu.Lock()
	fn := s.onPerfModeChange
	s.callbacksMu.Unlock()
	if fn != nil {
		fn(mode)
	}
}

// SetEnsureDeemixd registers an on-demand launcher called on first download use.
func (s *Server) SetEnsureDeemixd(fn func() error) {
	s.callbacksMu.Lock()
	s.ensureDeemixd = fn
	s.callbacksMu.Unlock()
}

// deezerSignInEvery: the downloader keeps a sign-in for longer, and asks nothing while it has one.
const deezerSignInEvery = 5 * time.Minute

// SetDeezerSignIn registers what has the Deezer account ready for a LOAD.
func (s *Server) SetDeezerSignIn(fn func()) {
	s.callbacksMu.Lock()
	s.deezerSignIn = fn
	s.callbacksMu.Unlock()
}

// deezerOpened: the DJ looks at a list of Deezer, so a LOAD is likely next. It must not begin with a sign-in (#475).
func (s *Server) deezerOpened() {
	if s == nil {
		return
	}
	s.callbacksMu.Lock()
	fn := s.deezerSignIn
	due := fn != nil && time.Since(s.deezerSignedIn) >= deezerSignInEvery
	if due {
		s.deezerSignedIn = time.Now()
	}
	s.callbacksMu.Unlock()
	if due && !PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		go fn()
	}
}

// EnsureDeemixdOnFirstUse starts embedded deemixd when a download or Deezer
// queue is first requested in Standard mode, and refuses in Club/Minimal/Ultra.
func (s *Server) EnsureDeemixdOnFirstUse() error {
	if PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		return errPerfModeBlocked
	}
	s.callbacksMu.Lock()
	fn := s.ensureDeemixd
	s.callbacksMu.Unlock()
	if fn != nil {
		return fn()
	}
	return nil
}

// uiBusyHold is how long background workers pause after a browser or layer-switch event.
const uiBusyHold = 2 * time.Second

// MarkUIBusy records active DJ interaction (browsing, scrolling, layer switching)
// so background workers yield immediately. Wake the scheduler once per burst;
// repeated scrolling extends the window without launching a tuner per event.
func (s *Server) MarkUIBusy(kind string) {
	if s == nil || s.libraryAnalysis == nil {
		return
	}
	now := time.Now()
	until := now.Add(uiBusyHold)
	a := &s.libraryAnalysis.activity
	a.Lock()
	wasBusy := now.Before(a.uiBusyUntil)
	if until.After(a.uiBusyUntil) {
		a.uiBusyUntil = until
	}
	a.Unlock()
	if !wasBusy {
		s.notifyAutoSched()
	}
	s.triggerInputBoost()
}

// uiBusy reports whether the DJ recently interacted with the browser or layer switch.
func (s *Server) uiBusy() bool {
	if s == nil || s.libraryAnalysis == nil {
		return false
	}
	a := &s.libraryAnalysis.activity
	a.Lock()
	busy := time.Now().Before(a.uiBusyUntil)
	a.Unlock()
	return busy
}

// handleUIBusy handles loopback-only POST /v1/enginex/ui-busy?kind=browse|layer|scroll.
// Fast, allocation-light, never blocks on disk or network.
func (s *Server) handleUIBusy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if host != "" && !net.ParseIP(host).IsLoopback() {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	s.MarkUIBusy(r.URL.Query().Get("kind"))
	w.WriteHeader(http.StatusNoContent)
}

// Before the scheduler takes ownership, inputBooster temporarily lifts CPU scaling_min_freq to stock max (e.g. 1608 MHz
// on plain RK3288) on mains when cool (<80 C) during touch/browse/layer bursts,
// then restores the idle floor so steady temperature stays ~72 C (#237/#298).
type inputBooster struct {
	mu        sync.Mutex
	sysRoot   string
	boostHold time.Duration
	boosted   bool
	prevMin   string
	boostMin  string
	timer     *time.Timer
	disabled  bool
}

var (
	inputBoostSysRoot = "/sys"
	inputBoostHold    = 1500 * time.Millisecond
)

func (s *Server) triggerInputBoost() {
	b := &s.inputBoost
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.disabled {
		return
	}
	sys := b.sysRoot
	if sys == "" {
		sys = inputBoostSysRoot
	}
	if sys == "/sys" && !isDeckStateDir(s.cfg.StateDir) {
		return
	}
	s.uiMu.Lock()
	v := s.loadUI()
	s.uiMu.Unlock()
	if !v.AutoSched || v.PerfProfile != "balanced" || s.inSafeMode() {
		b.restoreLocked(sys)
		return
	}
	hold := b.boostHold
	if hold <= 0 {
		hold = inputBoostHold
	}
	// Never boost on battery or without positive evidence of a cool deck.
	hot := hottestTempMC(sys)
	if hot <= 0 || hot >= 80000 || onBatteryPower(filepath.Join(sys, "class", "power_supply")) {
		if b.boosted {
			b.restoreLocked(sys)
		}
		return
	}
	cpu0 := filepath.Join(sys, "devices", "system", "cpu", "cpu0", "cpufreq")
	gov := readTrimmedSys(filepath.Join(cpu0, "scaling_governor"))
	if gov != "ondemand" {
		// Already in performance (Ultra) or unsupported platform (sandbox/macOS).
		return
	}
	maxFreq := readTrimmedSys(filepath.Join(cpu0, "scaling_max_freq"))
	curMin := readTrimmedSys(filepath.Join(cpu0, "scaling_min_freq"))
	if maxFreq == "" || curMin == "" {
		return
	}
	if !b.boosted {
		if curMin == maxFreq {
			return
		}
		b.prevMin = curMin
		b.boostMin = maxFreq
		changeCPUFloor(sys, curMin, maxFreq)
		b.boosted = true
	}
	if b.timer != nil {
		b.timer.Reset(hold)
	} else {
		b.timer = time.AfterFunc(hold, func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.boosted {
				b.restoreLocked(sys)
			}
		})
	}
}

func (b *inputBooster) restoreLocked(sys string) {
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.boosted && b.prevMin != "" {
		// A newer thermal/profile decision owns any floor it changed.
		changeCPUFloor(sys, b.boostMin, b.prevMin)
	}
	b.boosted = false
	b.prevMin = ""
	b.boostMin = ""
}

func (b *inputBooster) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.disabled = true
	sys := b.sysRoot
	if sys == "" {
		sys = inputBoostSysRoot
	}
	b.restoreLocked(sys)
}

func readTrimmedSys(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func hottestTempMC(sys string) int {
	matches, _ := filepath.Glob(filepath.Join(sys, "class", "thermal", "thermal_zone*", "temp"))
	hot := 0
	for _, p := range matches {
		if readTrimmedSys(filepath.Join(filepath.Dir(p), "type")) == "reserve-thermal" {
			continue
		}
		if n, err := strconv.Atoi(readTrimmedSys(p)); err == nil && n > hot {
			hot = n
		}
	}
	return hot
}

func changeCPUFloor(sys, from, to string) {
	for i := 0; i < 4; i++ {
		p := filepath.Join(sys, "devices", "system", "cpu", "cpu"+strconv.Itoa(i), "cpufreq", "scaling_min_freq")
		if readTrimmedSys(p) == from {
			_ = os.WriteFile(p, []byte(to+"\n"), 0o644)
		}
	}
}

// applyPerformanceModeSideEffects updates live background services when
// performanceMode changes (safe live changes; QML/hook-level Ultra changes
// apply at next Engine start).
func (s *Server) applyPerformanceModeSideEffects(prevMode, nextMode string) {
	prevMode = NormalizePerformanceMode(prevMode)
	nextMode = NormalizePerformanceMode(nextMode)
	if prevMode == nextMode {
		return
	}
	if PerfModeBlocksOptionalServices(nextMode) {
		// Stop live broadcaster if running.
		if s.BroadcastEnabled() {
			_ = s.SetBroadcastEnabled(false)
		}
		// Cancel active background library analysis & track gain backfill.
		s.cancelBackgroundAnalysisForPerfMode()
		// Stop third-party mods cleanly (reversible; enabled state preserved in mods state).
		go s.modsManager().StopEnabled()
		// Clear browse caches to free RAM.
		s.releaseBrowseCaches()
	} else if PerfModeBlocksOptionalServices(prevMode) && nextMode == PerfModeStandard {
		// Returning to Standard: resume enabled mods.
		go s.modsResume()
	}
	// Re-apply perf-tune clocks for the new level (best effort, off request path).
	s.triggerPerfTuneAsync()
	s.notifyPerfModeChange(nextMode)
}

func (s *Server) cancelBackgroundAnalysisForPerfMode() {
	if s.libraryAnalysis != nil {
		s.libraryAnalysis.mu.Lock()
		for _, j := range s.libraryAnalysis.jobs {
			if j != nil && j.cancel != nil {
				j.cancel()
			}
		}
		s.libraryAnalysis.mu.Unlock()
	}
	s.trackGainQMu.Lock()
	tgq := s.trackGainQ
	s.trackGainQMu.Unlock()
	if tgq != nil {
		tgq.stopBackfill()
	}
}
