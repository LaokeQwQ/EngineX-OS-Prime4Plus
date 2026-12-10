package webui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	schedDefaultInterval  = 2500 * time.Millisecond
	schedBoostHold        = 5 * time.Second
	schedUIActivityWindow = 2500 * time.Millisecond
	schedThermalLimitC    = 82.0
	schedCPUHighPct       = 65
	schedSlicePlayPct     = 30
	schedSliceBoostIdle   = 60
	schedSliceIdlePct     = 75
)

type schedInputs struct {
	autoSched     bool
	perfProfile   string
	safeMode      bool
	cpuPct        int
	hasCPU        bool
	maxTempC      float64
	tempValid     bool
	playingDecks  int
	confirmedIdle bool
	uiBusy        bool
	activeJobs    int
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
	hasPrevCPU     bool
	prevBusy       uint64
	prevTotal      uint64
	cpuPct         int
	tier           string
	sliceQuota     int
	hasSliceQuota  bool
	boostUntil     time.Time
	wroteSchedFile bool
	changedQuota   bool

	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
	started  bool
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
		return nil
	}
	cmd := exec.CommandContext(ctx, script, "--if-changed")
	if out, err := cmd.CombinedOutput(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (sc *autoScheduler) defaultSetSliceQuota(ctx context.Context, pct int) error {
	if !sc.enableOS {
		return nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	arg := fmt.Sprintf("CPUQuota=%d%%", pct)
	cmd := exec.CommandContext(ctx, "systemctl", "set-property", "--runtime", "enginex-background.slice", arg)
	if out, err := cmd.CombinedOutput(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func readProcStatCPUCounters(path string) (busy, total uint64, ok bool) {
	if path == "" {
		return 0, 0, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return 0, 0, false
		}
		var vals [8]uint64
		n := min(len(fields)-1, len(vals))
		for i := 0; i < n; i++ {
			v, err := strconv.ParseUint(fields[i+1], 10, 64)
			if err != nil {
				return 0, 0, false
			}
			vals[i] = v
		}
		// user(0) + nice(1) + system(2) + irq(5) + softirq(6) + steal(7); idle(3) + iowait(4)
		var sum uint64
		for i := 0; i < n; i++ {
			sum += vals[i]
		}
		idleAll := vals[3] + vals[4]
		if sum < idleAll {
			return 0, 0, false
		}
		return sum - idleAll, sum, true
	}
	return 0, 0, false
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

func activeBackgroundJobs(jobs *Jobs) int {
	if jobs == nil {
		return 0
	}
	n := 0
	for _, j := range jobs.List() {
		switch j.State {
		case "queued", "matching", "downloading", "analyzing", "importing":
			n++
		}
	}
	return n
}

func computeSchedTier(in schedInputs, prevTier string, boostUntil, now time.Time) (tier string, nextBoostUntil time.Time, sliceQuota int) {
	liveBusy := in.playingDecks > 0 || !in.confirmedIdle
	if in.safeMode || !in.autoSched {
		if !in.safeMode && in.perfProfile != "balanced" {
			if liveBusy {
				return in.perfProfile, time.Time{}, schedSlicePlayPct
			}
			return in.perfProfile, time.Time{}, schedSliceIdlePct
		}
		return "off", time.Time{}, schedSliceIdlePct
	}
	if in.perfProfile != "balanced" {
		if liveBusy {
			return in.perfProfile, time.Time{}, schedSlicePlayPct
		}
		return in.perfProfile, time.Time{}, schedSliceIdlePct
	}
	if in.tempValid && in.maxTempC >= schedThermalLimitC {
		return "thermal", time.Time{}, schedSlicePlayPct
	}
	if in.uiBusy || in.activeJobs > 0 || (in.hasCPU && in.cpuPct >= schedCPUHighPct) {
		quota := schedSliceBoostIdle
		if liveBusy {
			quota = schedSlicePlayPct
		}
		return "boost", now.Add(schedBoostHold), quota
	}
	if prevTier == "boost" && !boostUntil.IsZero() && now.Before(boostUntil) {
		quota := schedSliceBoostIdle
		if liveBusy {
			quota = schedSlicePlayPct
		}
		return "boost", boostUntil, quota
	}
	if liveBusy {
		return "active", time.Time{}, schedSlicePlayPct
	}
	return "idle", time.Time{}, schedSliceIdlePct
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
	sc.s.uiMu.Lock()
	ui := sc.s.loadUI()
	sc.s.uiMu.Unlock()

	safeMode := sc.s.inSafeMode()
	playingDecks, confirmedIdle := sc.s.playbackTelemetry()
	_, tempValid, cpuC, gpuC, _, _, _ := sc.s.fan.snapshot(ui.FanMode)
	maxTemp := max(cpuC, gpuC)

	sc.mu.Lock()
	now := sc.now()
	statPath := sc.procStatPath
	runDir := sc.runDir
	uiActPath := sc.uiActivityPath
	hasPrev := sc.hasPrevCPU
	prevBusy, prevTotal := sc.prevBusy, sc.prevTotal
	prevTier := sc.tier
	prevQuota := sc.sliceQuota
	hasPrevQuota := sc.hasSliceQuota
	boostUntil := sc.boostUntil
	applyFn := sc.applyMode
	sliceFn := sc.setSliceQuota
	canWriteDisk := sc.enableOS || (runDir != "" && runDir != "/run/enginex")
	sc.mu.Unlock()

	busy, total, ok := readProcStatCPUCounters(statPath)
	cpuPct := 0
	hasCPU := false
	if ok && hasPrev && total > prevTotal && busy >= prevBusy {
		cpuPct = int((busy - prevBusy) * 100 / (total - prevTotal))
		if cpuPct > 100 {
			cpuPct = 100
		}
		hasCPU = true
	}

	in := schedInputs{
		autoSched:     ui.AutoSched,
		perfProfile:   ui.PerfProfile,
		safeMode:      safeMode,
		cpuPct:        cpuPct,
		hasCPU:        hasCPU,
		maxTempC:      maxTemp,
		tempValid:     tempValid,
		playingDecks:  playingDecks,
		confirmedIdle: confirmedIdle,
		uiBusy:        uiActivityRecent(uiActPath, now),
		activeJobs:    activeBackgroundJobs(sc.s.jobs),
	}
	tier, nextBoost, sliceQuota := computeSchedTier(in, prevTier, boostUntil, now)

	sc.mu.Lock()
	if ok {
		sc.prevBusy = busy
		sc.prevTotal = total
		sc.hasPrevCPU = true
	}
	if hasCPU {
		sc.cpuPct = cpuPct
	}
	sc.tier = tier
	sc.boostUntil = nextBoost
	sc.sliceQuota = sliceQuota
	sc.hasSliceQuota = true
	tierChanged := prevTier != tier
	quotaChanged := !hasPrevQuota || prevQuota != sliceQuota
	wrotePrev := sc.wroteSchedFile
	sc.mu.Unlock()

	if canWriteDisk && runDir != "" {
		schedFile := filepath.Join(runDir, "sched-mode")
		if isAutoSchedTier(tier) {
			if tierChanged || !wrotePrev {
				if err := os.MkdirAll(runDir, 0o755); err == nil {
					if err := writeAtomic(runDir, "sched-mode", []byte(tier+"\n")); err == nil {
						sc.mu.Lock()
						sc.wroteSchedFile = true
						sc.mu.Unlock()
					}
				}
			}
		} else if wrotePrev || tierChanged {
			if err := os.Remove(schedFile); err == nil || errors.Is(err, os.ErrNotExist) {
				sc.mu.Lock()
				sc.wroteSchedFile = false
				sc.mu.Unlock()
			}
		}
	}

	if tierChanged && (isAutoSchedTier(tier) || isAutoSchedTier(prevTier)) && applyFn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := applyFn(ctx, tier); err != nil && sc.s != nil && isDeckStateDir(sc.s.cfg.StateDir) {
			log.Printf("stream-sync: auto-sched perf-tune (%s): %v", tier, err)
		}
		cancel()
	}

	if quotaChanged && sliceFn != nil {
		// On boot before any throttling, don't run systemctl just to confirm default 75%.
		if hasPrevQuota || sliceQuota != schedSliceIdlePct {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := sliceFn(ctx, sliceQuota); err != nil && sc.s != nil && isDeckStateDir(sc.s.cfg.StateDir) {
				log.Printf("stream-sync: auto-sched slice CPUQuota=%d%%: %v", sliceQuota, err)
			} else {
				sc.mu.Lock()
				sc.changedQuota = sliceQuota < schedSliceIdlePct
				sc.mu.Unlock()
			}
			cancel()
		}
	}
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

	go func() {
		defer sc.wg.Done()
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
	cpuPct = sc.cpuPct
	sliceQuota = sc.sliceQuota
	if !sc.hasSliceQuota {
		sliceQuota = schedSliceIdlePct
	}
	if safeMode || !autoSched {
		if !safeMode && perfProfile != "" && perfProfile != "balanced" {
			return perfProfile, sliceQuota, cpuPct
		}
		return "off", schedSliceIdlePct, cpuPct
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
