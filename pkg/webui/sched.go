package webui

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	schedDefaultInterval   = 2500 * time.Millisecond
	schedCPUMinWindow      = 250 * time.Millisecond // only CPU deltas; never gate playback, UI or thermal edges
	schedCPUMinTicks       = 20                     // one tick can move the measured load by at most 5 percentage points
	schedBoostHold         = 5 * time.Second
	schedUIActivityWindow  = 2500 * time.Millisecond
	schedThermalWarmLimitC = 82.0
	schedThermalWarmClearC = 79.0
	schedThermalHotLimitC  = 85.0
	schedThermalHotClearC  = 80.0
	schedCPUHighPct        = 65
	schedSlicePlayPct      = 30
	schedSliceBoostIdle    = 60
	schedSliceIdlePct      = 75
)

type schedInputs struct {
	autoSched     bool
	perfProfile   string
	safeMode      bool
	cpuPct        int
	hasCPU        bool
	maxTempC      float64
	tempValid     bool
	prevThermal   string
	playingDecks  int
	confirmedIdle bool
	uiBusy        bool
	activeJobs    bool
}

type autoScheduler struct {
	s              *Server
	procStatPath   string
	runDir         string
	uiActivityPath string
	enableOS       bool
	interval       time.Duration
	now            func() time.Time
	applyMode      func(ctx context.Context, tier string) error
	setSliceQuota  func(ctx context.Context, pct int) error

	mu             sync.Mutex
	cpu            schedCPUSample
	tier           string
	thermalStage   string
	sliceQuota     int
	hasSliceQuota  bool
	boostUntil     time.Time
	pendingTune    bool // mode change or an unsuccessful publish/apply; only step runs the tuner
	wroteSchedFile bool
	changedQuota   bool

	wakeOnDeck atomic.Bool // armed while sampling idle, consumed once by a foreground deck report
	wake       chan struct{}
	stop       chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup
	started    bool
}

func newAutoScheduler(s *Server) *autoScheduler {
	isDeck := s != nil && isDeckStateDir(s.cfg.StateDir)
	sc := &autoScheduler{
		s:              s,
		procStatPath:   "/proc/stat",
		runDir:         "/run/enginex",
		uiActivityPath: "/run/enginex/ui-activity",
		enableOS:       isDeck,
		interval:       schedDefaultInterval,
		now:            time.Now,
		thermalStage:   "cool",
		wake:           make(chan struct{}, 1),
		stop:           make(chan struct{}),
	}
	sc.applyMode = sc.defaultApplyMode
	sc.setSliceQuota = sc.defaultSetSliceQuota
	return sc
}

func (sc *autoScheduler) defaultApplyMode(ctx context.Context, _ string) error {
	if !sc.enableOS {
		return nil
	}
	script := resolvePerfTuneScript()
	if script == "" {
		return os.ErrNotExist
	}
	cmd := exec.CommandContext(ctx, script, "--if-changed")
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (sc *autoScheduler) defaultSetSliceQuota(ctx context.Context, pct int) error {
	if !sc.enableOS {
		return nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return err
	}
	arg := fmt.Sprintf("CPUQuota=%d%%", pct)
	cmd := exec.CommandContext(ctx, "systemctl", "set-property", "--runtime", "enginex-background.slice", arg)
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Runtime loops need only these four settings. Avoid loading keyboard layouts,
// cloud configuration and the whole UI model (including unrelated side effects)
// under uiMu on every poll. Re-read the effective source so settings imported
// externally and a new or expired /run fallback take effect on the next turn.
type runtimeTuning struct {
	FanMode, PerfProfile string
	AutoGC, AutoSched    bool
}

// loadRuntimeTuning is called under the same uiMu as loadUI.
func (s *Server) loadRuntimeTuning() runtimeTuning {
	v := runtimeTuning{FanMode: "auto", PerfProfile: "balanced", AutoGC: true, AutoSched: true}
	b, _ := readSettingsBytes(s.uiDir())
	for line := range bytes.Lines(b) {
		key, val, ok := bytes.Cut(bytes.TrimSpace(line), []byte("="))
		if !ok {
			continue
		}
		switch string(key) {
		case "fan_mode":
			if i := slices.Index(uiFanModes, string(val)); i >= 0 {
				v.FanMode = uiFanModes[i]
			}
		case "perf_profile":
			if i := slices.Index(uiPerfProfiles, string(val)); i >= 0 {
				v.PerfProfile = uiPerfProfiles[i]
			}
		case "auto_gc":
			v.AutoGC = string(val) != "0" && !bytes.EqualFold(val, []byte("false"))
		case "auto_sched":
			v.AutoSched = string(val) != "0" && !bytes.EqualFold(val, []byte("false"))
		}
	}
	return v
}

func readProcStatCPUCounters(path string) (busy, total uint64, ok bool) {
	if path == "" {
		return 0, 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	// The aggregate is the first row of /proc/stat. Don't allocate and
	// tokenize the per-core rows or the long interrupt list on every turn.
	rows := bufio.NewScanner(f)
	rows.Buffer(make([]byte, 512), 512)
	for rows.Scan() {
		line := rows.Bytes()
		if !bytes.HasPrefix(line, []byte("cpu ")) {
			continue
		}
		var idle uint64
		n := 0
		for field := range bytes.FieldsSeq(line[4:]) {
			v, err := strconv.ParseUint(string(field), 10, 64)
			if err != nil || v > ^uint64(0)-total {
				return 0, 0, false
			}
			total += v
			if n == 3 || n == 4 { // idle and iowait
				idle += v
			}
			n++
			if n == 8 { // guest/guest_nice are already counted in user/nice.
				break
			}
		}
		if n < 4 {
			return 0, 0, false
		}
		return total - idle, total, true
	}
	return 0, 0, false
}

type schedCPUSample struct {
	at          time.Time
	busy, total uint64
	pct         int
}

// A wake and the regular tick can be just one kernel tick apart. Keep
// accumulating across short windows instead of interpreting 1/1 as a
// sustained 100% load. A skipped reading must not renew a previous boost.
func (prev schedCPUSample) sample(path string, now time.Time) (schedCPUSample, bool) {
	elapsed := now.Sub(prev.at)
	if !prev.at.IsZero() && elapsed >= 0 && elapsed < schedCPUMinWindow {
		return prev, false
	}
	busy, total, ok := readProcStatCPUCounters(path)
	if !ok {
		return schedCPUSample{}, false
	}
	next := schedCPUSample{at: now, busy: busy, total: total}
	if prev.at.IsZero() || elapsed < 0 || busy < prev.busy || total <= prev.total {
		return next, false
	}
	used, ticks := busy-prev.busy, total-prev.total
	if ticks < schedCPUMinTicks || used > ticks || used > ^uint64(0)/100 {
		// A decreasing idle counter is a discontinuity, not saturation.
		return next, false
	}
	next.pct = int(used * 100 / ticks)
	return next, true
}

func uiActivityRecent(path string, now time.Time) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	age := now.Sub(st.ModTime())
	return age >= -5*time.Second && age <= schedUIActivityWindow
}

func hasActiveBackgroundJobs(jobs *Jobs) bool {
	if jobs == nil {
		return false
	}
	// The scheduler only needs to know whether any job is active. Avoid Jobs.List's
	// per-tick snapshot allocation and return as soon as the newest active job is found.
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	for i := len(jobs.order) - 1; i >= 0; i-- {
		switch jobs.items[jobs.order[i]].State {
		case "queued", "matching", "downloading", "analyzing", "importing":
			return true
		}
	}
	return false
}

func nextThermalStage(tempValid bool, maxTempC float64, prev string) string {
	if !tempValid || maxTempC <= 0 {
		// Losing a sensor is not evidence that a hot deck cooled down.
		// Keep the hot clamp, otherwise suppress boost until a cool sample.
		if prev == "hot" {
			return "hot"
		}
		return "warm"
	}
	if maxTempC >= schedThermalHotLimitC || (prev == "hot" && maxTempC > schedThermalHotClearC) {
		return "hot"
	}
	if maxTempC >= schedThermalWarmLimitC || ((prev == "warm" || prev == "hot") && maxTempC > schedThermalWarmClearC) {
		return "warm"
	}
	return "cool"
}

func computeSchedTier(in schedInputs, prevTier string, boostUntil, now time.Time) (tier, nextThermal string, nextBoostUntil time.Time, sliceQuota int) {
	liveBusy := in.playingDecks > 0 || !in.confirmedIdle
	nextThermal = nextThermalStage(in.tempValid, in.maxTempC, in.prevThermal)
	if in.safeMode || !in.autoSched {
		if !in.safeMode && in.perfProfile != "balanced" {
			if liveBusy {
				return in.perfProfile, nextThermal, time.Time{}, schedSlicePlayPct
			}
			return in.perfProfile, nextThermal, time.Time{}, schedSliceIdlePct
		}
		return "off", nextThermal, time.Time{}, schedSliceIdlePct
	}
	if in.perfProfile != "balanced" {
		if liveBusy {
			return in.perfProfile, nextThermal, time.Time{}, schedSlicePlayPct
		}
		return in.perfProfile, nextThermal, time.Time{}, schedSliceIdlePct
	}
	if nextThermal == "hot" {
		return "thermal", nextThermal, time.Time{}, schedSlicePlayPct
	}
	if nextThermal == "warm" {
		if liveBusy {
			return "active", nextThermal, time.Time{}, schedSlicePlayPct
		}
		return "idle", nextThermal, time.Time{}, schedSliceIdlePct
	}
	if in.uiBusy || in.activeJobs || (in.hasCPU && in.cpuPct >= schedCPUHighPct) {
		quota := schedSliceBoostIdle
		if liveBusy {
			quota = schedSlicePlayPct
		}
		return "boost", nextThermal, now.Add(schedBoostHold), quota
	}
	if prevTier == "boost" && !boostUntil.IsZero() && now.Before(boostUntil) {
		quota := schedSliceBoostIdle
		if liveBusy {
			quota = schedSlicePlayPct
		}
		return "boost", nextThermal, boostUntil, quota
	}
	if liveBusy {
		return "active", nextThermal, time.Time{}, schedSlicePlayPct
	}
	return "idle", nextThermal, time.Time{}, schedSliceIdlePct
}

func isAutoSchedTier(tier string) bool {
	switch tier {
	case "boost", "active", "idle", "thermal":
		return true
	default:
		return false
	}
}

func (sc *autoScheduler) step() {
	if sc == nil || sc.s == nil {
		return
	}
	// Consume the request before loading settings. A change during this turn
	// remains pending for the next wake, rather than being lost on success.
	sc.mu.Lock()
	requested := sc.pendingTune
	sc.pendingTune = false
	sc.mu.Unlock()

	sc.s.uiMu.Lock()
	ui := sc.s.loadRuntimeTuning()
	sc.s.uiMu.Unlock()

	safeMode := sc.s.inSafeMode()
	var playingDecks int
	var confirmedIdle bool
	if !safeMode && (ui.AutoSched || ui.PerfProfile != "balanced") {
		playingDecks, confirmedIdle = sc.s.samplePlayback(time.Now(), sc)
	}
	if !confirmedIdle {
		sc.wakeOnDeck.Store(false)
	}
	maxTemp, tempValid := sc.s.fan.schedulerTemp()

	sc.mu.Lock()
	now := sc.now()
	statPath := sc.procStatPath
	runDir := sc.runDir
	uiActPath := sc.uiActivityPath
	prevCPU := sc.cpu
	prevTier := sc.tier
	prevThermal := sc.thermalStage
	prevQuota := sc.sliceQuota
	hasPrevQuota := sc.hasSliceQuota
	boostUntil := sc.boostUntil
	applyFn := sc.applyMode
	sliceFn := sc.setSliceQuota
	canWriteDisk := sc.enableOS || (runDir != "" && runDir != "/run/enginex")
	sc.mu.Unlock()

	// CPU and job activity matter only in automatic mode. Keep measuring
	// temperature and playback in fixed profiles to protect the audio path.
	automaticProfile := !safeMode && ui.AutoSched && ui.PerfProfile == "balanced"
	var cpu schedCPUSample
	var hasCPU bool
	if automaticProfile {
		cpu, hasCPU = prevCPU.sample(statPath, now)
	}

	in := schedInputs{
		autoSched:     ui.AutoSched,
		perfProfile:   ui.PerfProfile,
		safeMode:      safeMode,
		cpuPct:        cpu.pct,
		hasCPU:        hasCPU,
		maxTempC:      maxTemp,
		tempValid:     tempValid,
		prevThermal:   prevThermal,
		playingDecks:  playingDecks,
		confirmedIdle: confirmedIdle,
	}
	// These inputs request the same boost. A hot deck cannot boost, and a
	// busy UI or high CPU load doesn't need to wait on the jobs mutex.
	if automaticProfile && !(hasCPU && cpu.pct >= schedCPUHighPct) &&
		nextThermalStage(tempValid, maxTemp, prevThermal) == "cool" {
		in.uiBusy = sc.s.uiBusy() || uiActivityRecent(uiActPath, now)
		in.activeJobs = !in.uiBusy && hasActiveBackgroundJobs(sc.s.jobs)
	}
	tier, nextThermal, nextBoost, sliceQuota := computeSchedTier(in, prevTier, boostUntil, now)

	sc.mu.Lock()
	sc.cpu = cpu
	sc.tier = tier
	sc.thermalStage = nextThermal
	sc.boostUntil = nextBoost
	tierChanged := prevTier != tier
	thermalChanged := prevThermal != nextThermal
	quotaChanged := !hasPrevQuota || prevQuota != sliceQuota
	wrotePrev := sc.wroteSchedFile
	sc.mu.Unlock()

	if (tierChanged && (tier == "boost" || prevTier == "boost" || tier == "thermal" || prevTier == "thermal")) || thermalChanged {
		sc.s.notifyFanMode()
	}

	// The shipping slice has no CPUQuota. Apply even the first idle quota,
	// and remember only confirmed changes so a failed throttle is retried.
	if quotaChanged && sliceFn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := sliceFn(ctx, sliceQuota)
		cancel()
		if err == nil {
			sc.mu.Lock()
			sc.sliceQuota = sliceQuota
			sc.hasSliceQuota = true
			sc.changedQuota = sliceQuota < schedSliceIdlePct
			sc.mu.Unlock()
		} else if sc.enableOS {
			log.Printf("stream-sync: auto-sched slice CPUQuota=%d%%: %v", sliceQuota, err)
		}
	}

	// Publish the requested tier before invoking the script. A failed write
	// must never apply a stale sched-mode or be hidden by an unchanged tier.
	changed := tierChanged || thermalChanged || requested
	automatic := isAutoSchedTier(tier)
	var err error
	if canWriteDisk && runDir != "" {
		if automatic && (changed || !wrotePrev) {
			if err = os.MkdirAll(runDir, 0o755); err == nil {
				err = writeAtomic(runDir, "sched-mode", []byte(tier+"\n"))
			}
		} else if !automatic && (wrotePrev || changed) {
			err = os.Remove(filepath.Join(runDir, "sched-mode"))
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
		if err == nil {
			sc.mu.Lock()
			sc.wroteSchedFile = automatic
			sc.mu.Unlock()
		}
	}

	// A fixed profile still has temperature-dependent CPU/GPU floors. Run
	// --if-changed on entry and at thermal edges, not on every poll.
	if err == nil && !safeMode && changed && applyFn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = applyFn(ctx, tier)
		cancel()
	}
	if err != nil {
		sc.mu.Lock()
		sc.pendingTune = true
		sc.mu.Unlock()
		if sc.enableOS {
			log.Printf("stream-sync: auto-sched perf-tune (%s): %v", tier, err)
		}
	}
}

// queueTune gives the deck scheduler sole ownership of live clock changes,
// including settings-only transitions that do not change the computed tier.
func (sc *autoScheduler) queueTune() bool {
	if sc == nil {
		return false
	}
	sc.mu.Lock()
	started := sc.started
	if started {
		sc.pendingTune = true
	}
	sc.mu.Unlock()
	// Settings copy can finish before the worker starts. Preserve its wake
	// without claiming ownership of the prestart runner.
	sc.notify()
	return started
}

func (sc *autoScheduler) start() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	if sc.started {
		sc.mu.Unlock()
		return
	}
	sc.started = true
	interval := sc.interval
	if interval <= 0 {
		interval = schedDefaultInterval
	}
	sc.wg.Add(1)
	sc.mu.Unlock()

	// Retire any short, pre-scheduler input boost before applying the first tier.
	if sc.s != nil {
		sc.s.inputBoost.close()
	}
	go func() {
		defer sc.wg.Done()
		// The initial sample sees any prestart edits. Only coalesce before
		// sampling: an edit during step must still cause a follow-up pass.
		select {
		case <-sc.wake:
		default:
		}
		sc.step()
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for {
			select {
			case <-sc.stop:
				return
			case <-sc.wake:
				sc.step()
			case <-tk.C:
				sc.step()
			}
		}
	}()
}

func (sc *autoScheduler) notify() {
	if sc == nil {
		return
	}
	select {
	case sc.wake <- struct{}{}:
	default:
	}
}

func (sc *autoScheduler) Close() {
	if sc == nil {
		return
	}
	sc.stopOnce.Do(func() { close(sc.stop) })
	sc.wg.Wait()

	sc.mu.Lock()
	wrote := sc.wroteSchedFile
	changedQuota := sc.changedQuota
	lastQuota := sc.sliceQuota
	runDir := sc.runDir
	canWriteDisk := sc.enableOS || (runDir != "" && runDir != "/run/enginex")
	sliceFn := sc.setSliceQuota
	sc.wroteSchedFile = false
	sc.changedQuota = false
	sc.mu.Unlock()

	if wrote && canWriteDisk && runDir != "" {
		_ = os.Remove(filepath.Join(runDir, "sched-mode"))
	}
	if changedQuota && lastQuota < schedSliceIdlePct && sliceFn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = sliceFn(ctx, schedSliceIdlePct)
		cancel()
	}
}

func (sc *autoScheduler) snapshot(perfProfile string, autoSched, safeMode bool) (tier string, sliceQuota, cpuPct int) {
	if sc == nil {
		if safeMode || !autoSched {
			return "off", schedSliceIdlePct, 0
		}
		if perfProfile != "" && perfProfile != "balanced" {
			return perfProfile, schedSliceIdlePct, 0
		}
		return "active", schedSliceIdlePct, 0
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	cpuPct = sc.cpu.pct
	sliceQuota = sc.sliceQuota
	if !sc.hasSliceQuota && sc.tier == "" {
		sliceQuota = schedSliceIdlePct
	}
	if safeMode || !autoSched {
		if !safeMode && perfProfile != "" && perfProfile != "balanced" {
			return perfProfile, sliceQuota, cpuPct
		}
		return "off", sliceQuota, cpuPct
	}
	if perfProfile != "" && perfProfile != "balanced" {
		return perfProfile, sliceQuota, cpuPct
	}
	if sc.tier != "" {
		return sc.tier, sliceQuota, cpuPct
	}
	return "active", sliceQuota, cpuPct
}

func (s *Server) notifyAutoSched() {
	if s != nil && s.sched != nil {
		s.sched.notify()
	}
}
