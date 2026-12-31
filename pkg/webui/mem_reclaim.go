package webui

import (
	"bufio"
	"context"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Overridable paths/hooks for deterministic off-deck unit testing.
var (
	reclaimMemInfoPath       = "/proc/meminfo"
	reclaimTrimReqPath       = "/run/enginex/trim-request"
	reclaimDropCachesPath    = "/proc/sys/vm/drop_caches"
	reclaimAudioActivityPath = "/run/enginex/audio-activity"
	perfTuneExecutable       = os.Executable
	perfTuneBundlePath       = "/data/enginex/bundle/bin/enginex-perf-tune"
	perfTuneSystemPath       = "/usr/local/bin/enginex-perf-tune"
	perfTuneRunner           func(ctx context.Context) error
)

const (
	reclaimInterval           = 15 * time.Second
	reclaimGentleCooldown     = 60 * time.Second
	reclaimPressureCooldown   = 45 * time.Second
	reclaimHeapIdleBytes      = 16 << 20 // 16 MiB reclaimable Go heap
	reclaimGentleAvailMB      = 384      // Gentle tier threshold
	reclaimPressureAvailMB    = 256      // Pressure tier threshold
	reclaimEmergencyAvailMB   = 160      // Idle-only clean pagecache drop threshold
	reclaimGentleLowFreeMB    = 96       // 32-bit ARM ZONE_NORMAL lowmem gentle threshold
	reclaimPressureLowFreeMB  = 64       // 32-bit ARM ZONE_NORMAL lowmem pressure threshold
	reclaimEmergencyLowFreeMB = 48       // 32-bit ARM ZONE_NORMAL idle-only clean pagecache drop threshold
	playingDeckFreshness      = 10 * time.Second
	audioActivityFreshness    = 15 * time.Second
)

type procMemInfo struct {
	MemTotalKB     int64
	MemAvailableKB int64
	MemFreeKB      int64
	BuffersKB      int64
	CachedKB       int64
	LowTotalKB     int64
	LowFreeKB      int64
}

func readProcMemInfo(path string) procMemInfo {
	var m procMemInfo
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || val < 0 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			m.MemTotalKB = val
		case "MemAvailable:":
			m.MemAvailableKB = val
		case "MemFree:":
			m.MemFreeKB = val
		case "Buffers:":
			m.BuffersKB = val
		case "Cached:":
			m.CachedKB = val
		case "LowTotal:":
			m.LowTotalKB = val
		case "LowFree:":
			m.LowFreeKB = val
		}
	}
	if m.MemAvailableKB == 0 && (m.MemFreeKB > 0 || m.BuffersKB > 0 || m.CachedKB > 0) {
		m.MemAvailableKB = m.MemFreeKB + m.BuffersKB + m.CachedKB
	}
	return m
}

type memoryHealthStats struct {
	MemTotalMB    int
	MemAvailMB    int
	MemUsedPct    int
	GoHeapMB      int
	LastReclaimAt int64
	ReclaimCount  int64
}

// ReclaimResult is returned by POST /api/system/reclaim and POST /v1/enginex/system/reclaim.
type ReclaimResult struct {
	ReclaimedMB      int  `json:"reclaimedMB"`
	MemAvailMB       int  `json:"memAvailMB"`
	MemTotalMB       int  `json:"memTotalMB"`
	GoHeapMB         int  `json:"goHeapMB"`
	PlayingDecks     int  `json:"playingDecks"`
	TrimmedEngine    bool `json:"trimmedEngine"`
	DroppedPageCache bool `json:"droppedPageCache"`
}

type memReclaimer struct {
	mu                sync.Mutex
	s                 *Server
	memInfoPath       string
	trimReqPath       string
	dropCachesPath    string
	audioActivityPath string
	now               func() time.Time
	readMemStats      func(*runtime.MemStats)
	runGC             func()
	interval          time.Duration
	lastGentle        time.Time
	lastPressure      time.Time
	lastReclaimAt     int64
	reclaimCount      int64
	started           bool
	stop              chan struct{}
	stopOnce          sync.Once
	wg                sync.WaitGroup
}

func newMemReclaimer(s *Server) *memReclaimer {
	return &memReclaimer{
		s:                 s,
		memInfoPath:       reclaimMemInfoPath,
		trimReqPath:       reclaimTrimReqPath,
		dropCachesPath:    reclaimDropCachesPath,
		audioActivityPath: reclaimAudioActivityPath,
		now:               time.Now,
		readMemStats:      runtime.ReadMemStats,
		// FreeOSMemory already performs a collection before scavenging.
		runGC:    debug.FreeOSMemory,
		interval: reclaimInterval,
		stop:     make(chan struct{}),
	}
}

func (r *memReclaimer) memorySnapshot() memoryHealthStats {
	if r == nil {
		return memoryHealthStats{}
	}
	r.mu.Lock()
	memPath := r.memInfoPath
	readMS := r.readMemStats
	lastAt := r.lastReclaimAt
	count := r.reclaimCount
	r.mu.Unlock()

	info := readProcMemInfo(memPath)
	totalMB := int(info.MemTotalKB / 1024)
	availMB := int(info.MemAvailableKB / 1024)
	usedPct := 0
	if totalMB > 0 {
		used := totalMB - availMB
		if used < 0 {
			used = 0
		}
		usedPct = int(math.Round(float64(used) * 100.0 / float64(totalMB)))
		usedPct = min(max(usedPct, 0), 100)
	}
	var ms runtime.MemStats
	if readMS != nil {
		readMS(&ms)
	}
	goHeapMB := int(math.Round(float64(ms.HeapInuse) / (1024 * 1024)))
	return memoryHealthStats{
		MemTotalMB:    totalMB,
		MemAvailMB:    availMB,
		MemUsedPct:    usedPct,
		GoHeapMB:      goHeapMB,
		LastReclaimAt: lastAt,
		ReclaimCount:  count,
	}
}

// readAudioActivity parses /run/enginex/audio-activity ("busy=0\n" or "busy=1\n"),
// published by engine_ui_hook.c. Fresh is true only when the file exists, parses
// cleanly, and its mtime is within audioActivityFreshness (15 s) of now.
func readAudioActivity(path string, now time.Time) (busy, fresh bool) {
	if path == "" {
		return false, false
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false, false
	}
	age := now.Sub(st.ModTime())
	if age > audioActivityFreshness || age < -audioActivityFreshness {
		return false, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	// The producer writes a single record atomically. Conflicting, partial or
	// otherwise malformed heartbeats cannot confirm idle playback.
	switch strings.TrimSpace(string(b)) {
	case "busy=0":
		return false, true
	case "busy=1":
		return true, true
	}
	return false, false
}

func (s *Server) audioActivityPath() string {
	if s != nil && s.reclaim != nil {
		s.reclaim.mu.Lock()
		p := s.reclaim.audioActivityPath
		s.reclaim.mu.Unlock()
		if p != "" {
			return p
		}
	}
	return reclaimAudioActivityPath
}

// playbackTelemetry inspects both QML deck telemetry (shadow/remote/mergedDevices)
// and engine_ui_hook.c's /run/enginex/audio-activity heartbeat.
//
// It FAILS CLOSED: confirmedIdle is true ONLY when
//
//	(a) fresh QML telemetry explicitly confirms 0 playing decks AND audio-activity
//	    does not report busy=1, OR
//	(b) audio-activity is fresh and explicitly reports busy=0 (and QML telemetry
//	    does not report any playing deck).
//
// Fresh local load/scratch activity also rules out idle, without counting as PLAY.
// If neither source is fresh, confirmedIdle is false so drop_caches and live SD
// rebinds never fire during unmonitored standalone playback.
func (s *Server) playbackTelemetry() (playingDecks int, confirmedIdle bool) {
	return s.samplePlayback(time.Now(), nil)
}

// Only a scheduler poll arms a wake. Do it under the same lock as the
// screen snapshot: a new PLAY is either already visible here, or its
// noteDeckPriority call will wake the worker without waiting for a tick.
func (s *Server) samplePlayback(now time.Time, watch *autoScheduler) (playingDecks int, confirmedIdle bool) {
	if s == nil {
		return 0, false
	}
	playing := map[int]bool{}
	qmlFresh, interacting, peerPlaying := false, false, false
	if s.shadow != nil {
		scan := func(decks []deckState, at time.Time) {
			if at.IsZero() || now.Sub(at) > playingDeckFreshness {
				return
			}
			for i := range decks {
				d := &decks[i]
				if d.Deck >= 1 && d.Deck <= 4 {
					qmlFresh = true
				}
				if d.Playing || d.Cue {
					playing[d.Deck] = true
				}
				// A loading or scratched deck isn't necessarily in PLAY, but
				// it must not authorize a cache drop or the idle CPU quota.
				interacting = interacting || d.Scratch || d.Loading || d.SongLoading
			}
		}
		s.shadow.mu.Lock()
		scan(s.shadow.own, s.shadow.ownAt)
		scan(s.shadow.clockDecks, s.shadow.clockAt)
		for _, p := range s.shadow.peerDecks {
			if !p.Stale && now.Sub(p.at) <= playingDeckFreshness && (p.Playing || p.Cue) {
				peerPlaying = true
				break
			}
		}
		if watch != nil {
			watch.wakeOnDeck.Store(len(playing) == 0 && !interacting && !peerPlaying)
		}
		s.shadow.mu.Unlock()
	}
	if s.remote != nil {
		s.remote.mu.Lock()
		if !s.remote.stateAt.IsZero() && now.Sub(s.remote.stateAt) <= playingDeckFreshness {
			for _, d := range s.remote.decks {
				if d.Deck >= 1 && d.Deck <= 4 {
					qmlFresh = true
				}
				if d.Playing {
					playing[d.Deck] = true
				}
			}
		}
		s.remote.mu.Unlock()
	}

	// All numbered local reports have been combined. Neither the hook
	// heartbeat nor Pro Link can add another numbered deck to that count.
	if len(playing) > 0 {
		return len(playing), false
	}
	if peerPlaying {
		return 1, false
	}
	// For a scheduling decision a foreground load/scratch already rules
	// out idle. Avoid file I/O precisely when the track reader needs it.
	if watch != nil && interacting {
		return 0, false
	}
	// Cache reclamation and SD rebind keep their last heartbeat check
	// *after* the potentially slow Pro Link reads. The scheduler can
	// short-circuit a busy standalone audio heartbeat before those reads.
	if watch == nil && s.prolinkPlaybackBusy(now) {
		return 1, false
	}
	audioBusy, audioFresh := readAudioActivity(s.audioActivityPath(), now)
	if audioFresh && audioBusy {
		return 1, false
	}
	if watch != nil {
		if s.prolinkPlaybackBusy(now) {
			return 1, false
		}
		// Don't relax the quota if a PLAY arrived during the file reads.
		if s.shadow != nil && !watch.wakeOnDeck.Load() {
			return 0, false
		}
	}
	return 0, !interacting && (qmlFresh || audioFresh)
}

func (s *Server) prolinkPlaybackBusy(now time.Time) bool {
	for _, dev := range s.mergedDevices() {
		if dev.Number < 1 || dev.Number > 4 || strings.HasPrefix(dev.Name, "EngineX") || now.Sub(dev.LastSeen) >= 2*time.Second {
			continue
		}
		if dev.Playing || dev.PlayState1 == cdjCuePlay {
			return true
		}
	}
	return false
}

// playingDeckCount counts currently playing decks across shadow, remote-load, and audio-activity telemetry.
func (s *Server) playingDeckCount() int {
	count, _ := s.playbackTelemetry()
	return count
}

func touchTrimRequest(path string, now time.Time) bool {
	if path == "" {
		return false
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	payload := []byte(strconv.FormatInt(now.UnixNano(), 10) + "\n")
	return writeAtomic(dir, filepath.Base(path), payload) == nil
}

// dropCleanPageCache writes ONLY "1\n" (clean pagecache) to drop_caches.
// It NEVER writes "3" and must ONLY be called when idle playback state is confirmed.
func dropCleanPageCache(path string) bool {
	if path == "" {
		return false
	}
	return os.WriteFile(path, []byte("1\n"), 0o644) == nil
}

func (r *memReclaimer) evictCaches(clearSearches bool) {
	if r.s == nil || r.s.tidal == nil {
		return
	}
	if r.s.tidal.browse != nil {
		r.s.tidal.browse.evictExpired()
	}
	if r.s.tidal.searches != nil {
		if clearSearches {
			r.s.tidal.searches.clear()
		} else {
			r.s.tidal.searches.evictExpired()
		}
	}
}

// step evaluates current memory & playback state and runs playback-safe auto-GC tiers.
func (r *memReclaimer) step() (ran bool) {
	if r == nil || r.s == nil {
		return false
	}
	r.s.uiMu.Lock()
	autoGC := r.s.loadRuntimeTuning().AutoGC
	r.s.uiMu.Unlock()
	if !autoGC {
		return false
	}

	r.mu.Lock()
	now := r.now()
	memPath := r.memInfoPath
	trimPath := r.trimReqPath
	dropPath := r.dropCachesPath
	readMS := r.readMemStats
	runGC := r.runGC
	lastGentle := r.lastGentle
	lastPressure := r.lastPressure
	r.mu.Unlock()

	info := readProcMemInfo(memPath)
	availMB := int(info.MemAvailableKB / 1024)
	hasMemInfo := info.MemTotalKB > 0
	hasLowMem := info.LowTotalKB > 0
	lowFreeMB := int(info.LowFreeKB / 1024)

	pressureMem := (hasMemInfo && availMB < reclaimPressureAvailMB) || (hasLowMem && lowFreeMB < reclaimPressureLowFreeMB)
	emergencyMem := (hasMemInfo && availMB < reclaimEmergencyAvailMB) || (hasLowMem && lowFreeMB < reclaimEmergencyLowFreeMB)

	// Pressure tier: MemAvailable < 256 MiB OR 32-bit ARM ZONE_NORMAL LowFree < 64 MiB (cooldown >= 45s).
	if pressureMem && (lastPressure.IsZero() || now.Sub(lastPressure) >= reclaimPressureCooldown) {
		confirmedIdle := false
		if emergencyMem {
			_, confirmedIdle = r.s.playbackTelemetry()
		}
		r.evictCaches(true)
		if runGC != nil {
			runGC()
		}
		_ = touchTrimRequest(trimPath, now)
		// Emergency idle tier: ONLY when fresh telemetry explicitly confirms idle and
		// (MemAvailable < 160 MiB OR 32-bit ARM ZONE_NORMAL LowFree < 48 MiB), drop clean pagecache ("1\n").
		// GC and trimming can outlast the idle heartbeat or a new PLAY.
		if confirmedIdle && emergencyMem && !r.s.inSafeMode() && !r.s.anyDeckPlaying() {
			_ = dropCleanPageCache(dropPath)
		}
		r.mu.Lock()
		r.lastPressure = now
		r.lastGentle = now
		r.lastReclaimAt = now.Unix()
		r.reclaimCount++
		r.mu.Unlock()
		return true
	}

	// Gentle tier: HeapIdle-HeapReleased > 16 MiB OR MemAvailable < 384 MiB OR
	// 32-bit ARM ZONE_NORMAL LowFree < 96 MiB (cooldown >= 60s),
	// only when confirmed idle OR under memory pressure.
	if !lastGentle.IsZero() && now.Sub(lastGentle) < reclaimGentleCooldown {
		return false
	}
	if !pressureMem && r.s.anyDeckPlaying() {
		return false
	}
	// ReadMemStats stops the world. Don't sample it when playback, cooldown
	// or system memory already determines the action for this tick.
	systemLow := (hasMemInfo && availMB < reclaimGentleAvailMB) || (hasLowMem && lowFreeMB < reclaimGentleLowFreeMB)
	if !systemLow {
		if readMS == nil {
			return false
		}
		var ms runtime.MemStats
		readMS(&ms)
		if ms.HeapIdle <= ms.HeapReleased || ms.HeapIdle-ms.HeapReleased <= reclaimHeapIdleBytes {
			return false
		}
		// A PLAY may have arrived while we sampled the heap.
		if r.s.anyDeckPlaying() {
			return false
		}
	}
	r.evictCaches(false)
	if runGC != nil {
		runGC()
	}
	r.mu.Lock()
	r.lastGentle = now
	r.lastReclaimAt = now.Unix()
	r.reclaimCount++
	r.mu.Unlock()
	return true
}

// ReclaimNow runs an immediate playback-safe memory reclamation.
func (r *memReclaimer) ReclaimNow() ReclaimResult {
	r.mu.Lock()
	now := r.now()
	memPath := r.memInfoPath
	trimPath := r.trimReqPath
	dropPath := r.dropCachesPath
	readMS := r.readMemStats
	runGC := r.runGC
	r.mu.Unlock()

	beforeMem := readProcMemInfo(memPath)
	var beforeMS runtime.MemStats
	if readMS != nil {
		readMS(&beforeMS)
	}

	playingDecks, confirmedIdle := r.s.playbackTelemetry()
	r.evictCaches(true)
	if runGC != nil {
		runGC()
	}
	trimmed := touchTrimRequest(trimPath, now)
	dropped := false
	if confirmedIdle && !r.s.inSafeMode() {
		playingDecks, confirmedIdle = r.s.playbackTelemetry()
		if confirmedIdle {
			dropped = dropCleanPageCache(dropPath)
		}
	}

	afterMem := readProcMemInfo(memPath)
	var afterMS runtime.MemStats
	if readMS != nil {
		readMS(&afterMS)
	}

	r.mu.Lock()
	r.lastGentle = now
	r.lastPressure = now
	r.lastReclaimAt = now.Unix()
	r.reclaimCount++
	r.mu.Unlock()

	reclaimedMB := 0
	if afterMem.MemAvailableKB > beforeMem.MemAvailableKB {
		reclaimedMB = int((afterMem.MemAvailableKB - beforeMem.MemAvailableKB) / 1024)
	} else if beforeMS.HeapInuse > afterMS.HeapInuse {
		reclaimedMB = int((beforeMS.HeapInuse - afterMS.HeapInuse) / (1024 * 1024))
	}
	return ReclaimResult{
		ReclaimedMB:      reclaimedMB,
		MemAvailMB:       int(afterMem.MemAvailableKB / 1024),
		MemTotalMB:       int(afterMem.MemTotalKB / 1024),
		GoHeapMB:         int(math.Round(float64(afterMS.HeapInuse) / (1024 * 1024))),
		PlayingDecks:     playingDecks,
		TrimmedEngine:    trimmed,
		DroppedPageCache: dropped,
	}
}

func (r *memReclaimer) Start() {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return
	}
	r.started = true
	interval := r.interval
	if interval <= 0 {
		interval = reclaimInterval
	}
	r.wg.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.wg.Done()
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-tk.C:
				r.step()
			}
		}
	}()
}

func (r *memReclaimer) Close() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() { close(r.stop) })
	r.wg.Wait()
}

func (s *Server) handleSystemReclaim(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, s.reclaim.ReclaimNow())
}

func resolvePerfTuneScript() string {
	var candidates []string
	if override := os.Getenv("ENGINEX_PERF_TUNE"); filepath.IsAbs(override) {
		candidates = append(candidates, override)
	}
	if exe, err := perfTuneExecutable(); err == nil && exe != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "enginex-perf-tune"))
	}
	candidates = append(candidates, perfTuneBundlePath, perfTuneSystemPath)
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return c
		}
	}
	return ""
}

// triggerPerfTuneAsync applies the updated perf_profile asynchronously via
// enginex-perf-tune with serialized/coalesced execution and a bounded timeout
// canceled immediately when s.closed closes. No-op in unit tests unless
// perfTuneRunner is explicitly injected.
func (s *Server) triggerPerfTuneAsync() {
	if s.sched.queueTune() || s.inSafeMode() {
		return
	}
	runner := perfTuneRunner
	if runner == nil && !isDeckStateDir(s.cfg.StateDir) {
		return
	}
	s.closeMu.Lock()
	if s.isClosed {
		s.closeMu.Unlock()
		return
	}
	s.perfTuneMu.Lock()
	if s.perfTuneRunning {
		s.perfTunePending = true
		s.perfTuneMu.Unlock()
		s.closeMu.Unlock()
		return
	}
	s.perfTuneRunning = true
	s.perfTunePending = false
	s.perfTuneWG.Add(1)
	s.perfTuneMu.Unlock()
	s.closeMu.Unlock()

	go func() {
		defer s.perfTuneWG.Done()
		for {
			select {
			case <-s.closed:
				s.perfTuneMu.Lock()
				s.perfTuneRunning = false
				s.perfTunePending = false
				s.perfTuneMu.Unlock()
				return
			default:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			stopCancel := make(chan struct{})
			go func() {
				select {
				case <-s.closed:
					cancel()
				case <-stopCancel:
				}
			}()
			if runner != nil {
				if err := runner(ctx); err != nil && ctx.Err() == nil {
					log.Printf("stream-sync: perf-tune failed: %v", err)
				}
			} else if script := resolvePerfTuneScript(); script != "" {
				cmd := exec.CommandContext(ctx, script, "--if-changed")
				if out, err := cmd.CombinedOutput(); err != nil && ctx.Err() == nil {
					log.Printf("stream-sync: enginex-perf-tune failed: %v (%s)", err, strings.TrimSpace(string(out)))
				}
			}
			close(stopCancel)
			cancel()

			s.perfTuneMu.Lock()
			if !s.perfTunePending {
				s.perfTuneRunning = false
				s.perfTuneMu.Unlock()
				return
			}
			s.perfTunePending = false
			s.perfTuneMu.Unlock()
		}
	}()
}
