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
	reclaimMemInfoPath    = "/proc/meminfo"
	reclaimTrimReqPath    = "/run/enginex/trim-request"
	reclaimDropCachesPath = "/proc/sys/vm/drop_caches"
	perfTuneExecutable    = os.Executable
	perfTuneBundlePath    = "/data/enginex/bundle/bin/enginex-perf-tune"
	perfTuneSystemPath    = "/usr/local/bin/enginex-perf-tune"
	perfTuneRunner        func(ctx context.Context) error
)

const (
	reclaimInterval         = 15 * time.Second
	reclaimGentleCooldown   = 60 * time.Second
	reclaimPressureCooldown = 45 * time.Second
	reclaimHeapIdleBytes    = 16 << 20 // 16 MiB reclaimable Go heap
	reclaimGentleAvailMB    = 384      // Gentle tier threshold
	reclaimPressureAvailMB  = 256      // Pressure tier threshold
	reclaimEmergencyAvailMB = 160      // Idle-only clean pagecache drop threshold
	playingDeckFreshness    = 10 * time.Second
)

type procMemInfo struct {
	MemTotalKB     int64
	MemAvailableKB int64
	MemFreeKB      int64
	BuffersKB      int64
	CachedKB       int64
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
	mu             sync.Mutex
	s              *Server
	memInfoPath    string
	trimReqPath    string
	dropCachesPath string
	now            func() time.Time
	readMemStats   func(*runtime.MemStats)
	runGC          func()
	interval       time.Duration
	lastGentle     time.Time
	lastPressure   time.Time
	lastReclaimAt  int64
	reclaimCount   int64
	started        bool
	stop           chan struct{}
	stopOnce       sync.Once
	wg             sync.WaitGroup
}

func newMemReclaimer(s *Server) *memReclaimer {
	return &memReclaimer{
		s:              s,
		memInfoPath:    reclaimMemInfoPath,
		trimReqPath:    reclaimTrimReqPath,
		dropCachesPath: reclaimDropCachesPath,
		now:            time.Now,
		readMemStats:   runtime.ReadMemStats,
		runGC: func() {
			runtime.GC()
			debug.FreeOSMemory()
		},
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

// playingDeckCount counts currently playing decks across shadow and remote-load state.
func (s *Server) playingDeckCount() int {
	if s == nil {
		return 0
	}
	now := time.Now()
	playing := map[int]bool{}
	if s.shadow != nil {
		s.shadow.mu.Lock()
		if !s.shadow.ownAt.IsZero() && now.Sub(s.shadow.ownAt) <= playingDeckFreshness {
			for _, d := range s.shadow.own {
				if d.Playing || d.Cue {
					playing[d.Deck] = true
				}
			}
		}
		if !s.shadow.clockAt.IsZero() && now.Sub(s.shadow.clockAt) <= playingDeckFreshness {
			for _, d := range s.shadow.clockDecks {
				if d.Playing || d.Cue {
					playing[d.Deck] = true
				}
			}
		}
		s.shadow.mu.Unlock()
	}
	if s.remote != nil {
		s.remote.mu.Lock()
		if !s.remote.stateAt.IsZero() && now.Sub(s.remote.stateAt) <= playingDeckFreshness {
			for _, d := range s.remote.decks {
				if d.Playing {
					playing[d.Deck] = true
				}
			}
		}
		s.remote.mu.Unlock()
	}
	if len(playing) == 0 && s.anyDeckPlaying() {
		return 1
	}
	return len(playing)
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
// It NEVER writes "3" and must ONLY be called when zero decks are playing.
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
	autoGC := r.s.loadUI().AutoGC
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

	var ms runtime.MemStats
	if readMS != nil {
		readMS(&ms)
	}
	reclaimableIdle := uint64(0)
	if ms.HeapIdle > ms.HeapReleased {
		reclaimableIdle = ms.HeapIdle - ms.HeapReleased
	}
	playing := r.s.playingDeckCount() > 0

	// Pressure tier: MemAvailable < 256 MiB (cooldown >= 45s).
	if hasMemInfo && availMB < reclaimPressureAvailMB && (lastPressure.IsZero() || now.Sub(lastPressure) >= reclaimPressureCooldown) {
		r.evictCaches(true)
		if runGC != nil {
			runGC()
		}
		_ = touchTrimRequest(trimPath, now)
		// Emergency idle tier: ONLY when ALL decks are stopped and MemAvailable < 160 MiB, drop clean pagecache ("1\n").
		if !playing && availMB < reclaimEmergencyAvailMB {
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

	// Gentle tier: HeapIdle-HeapReleased > 16 MiB OR MemAvailable < 384 MiB (cooldown >= 60s),
	// only when NOT playing OR MemAvailable < 256 MiB.
	gentleNeeded := reclaimableIdle > reclaimHeapIdleBytes || (hasMemInfo && availMB < reclaimGentleAvailMB)
	gentleAllowed := !playing || (hasMemInfo && availMB < reclaimPressureAvailMB)
	if gentleNeeded && gentleAllowed && (lastGentle.IsZero() || now.Sub(lastGentle) >= reclaimGentleCooldown) {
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
	return false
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

	playingDecks := r.s.playingDeckCount()
	r.evictCaches(true)
	if runGC != nil {
		runGC()
	}
	trimmed := touchTrimRequest(trimPath, now)
	dropped := false
	if playingDecks == 0 {
		dropped = dropCleanPageCache(dropPath)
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
// enginex-perf-tune with a bounded timeout. No-op in unit tests unless
// perfTuneRunner is explicitly injected.
func (s *Server) triggerPerfTuneAsync() {
	runner := perfTuneRunner
	if runner == nil && !isDeckStateDir(s.cfg.StateDir) {
		return
	}
	s.closeMu.Lock()
	if s.isClosed {
		s.closeMu.Unlock()
		return
	}
	s.perfTuneWG.Add(1)
	s.closeMu.Unlock()
	go func() {
		defer s.perfTuneWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		go func() {
			select {
			case <-s.closed:
				cancel()
			case <-ctx.Done():
			}
		}()
		if runner != nil {
			if err := runner(ctx); err != nil {
				log.Printf("stream-sync: perf-tune failed: %v", err)
			}
			return
		}
		script := resolvePerfTuneScript()
		if script == "" {
			return
		}
		cmd := exec.CommandContext(ctx, script, "--if-changed")
		if out, err := cmd.CombinedOutput(); err != nil && ctx.Err() == nil {
			log.Printf("stream-sync: enginex-perf-tune failed: %v (%s)", err, strings.TrimSpace(string(out)))
		}
	}()
}
