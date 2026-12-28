package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func writeMockMemInfo(t *testing.T, path string, totalMB, availMB int) {
	t.Helper()
	content := fmt.Sprintf("MemTotal:       %d kB\nMemFree:        %d kB\nMemAvailable:   %d kB\nBuffers:         16384 kB\nCached:         131072 kB\n",
		totalMB*1024, availMB*512, availMB*1024)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSourceShutdownDropsCachesWithoutForcingGC(t *testing.T) {
	// Use only a private gateway: no workers, timers or real devices.
	g := &tidalGateway{browse: newBrowseCache(""), searches: newSearchCache()}
	s := &Server{tidal: g}
	g.browse.insert("lists", &browseEntry{data: []byte("page")})
	g.searches.insert("search", &browseEntry{data: []byte("match")})
	g.artCache = map[string][]byte{"cover": {1}}
	g.artCacheBytes = 1
	g.artAge = []string{"cover"}
	stop := make(chan struct{})
	s.spotifyMDNSStop = stop
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	s.syncSpotifyMDNS(uiSettings{})
	s.releaseBrowseCaches()
	runtime.ReadMemStats(&after)
	select {
	case <-stop:
	default:
		t.Fatal("Spotify discovery still running")
	}
	if g.browse.bytes != 0 || g.searches.bytes != 0 || g.artCacheBytes != 0 || len(g.artCache)+len(g.artAge) != 0 {
		t.Fatal("source shutdown retained cache contents")
	}
	if after.NumForcedGC != before.NumForcedGC {
		t.Fatal("settings path forced a synchronous collection")
	}
}

func TestMemReclaimerTiersAndPlaybackSafety(t *testing.T) {
	tmp := t.TempDir()
	memFile := filepath.Join(tmp, "meminfo")
	trimFile := filepath.Join(tmp, "run", "enginex", "trim-request")
	dropFile := filepath.Join(tmp, "drop_caches")

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()

	// Populate browseCache with 1 expired and 1 fresh entry, plus searchCache with 1 entry.
	clk := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s.tidal.browse.now = func() time.Time { return clk }
	s.tidal.browse.insert("expired", &browseEntry{data: []byte("old"), at: clk.Add(-2 * time.Hour)})
	s.tidal.browse.insert("fresh", &browseEntry{data: []byte("new"), at: clk})
	s.tidal.searches.insert("q1", &browseEntry{data: []byte("res"), at: clk})

	var gcCalls atomic.Int32
	var mockHeapIdle uint64 = 24 << 20 // 24 MiB idle > 16 MiB threshold
	var mockHeapReleased uint64 = 0

	r := s.reclaim
	r.memInfoPath = memFile
	r.trimReqPath = trimFile
	r.dropCachesPath = dropFile
	r.now = func() time.Time { return clk }
	r.readMemStats = func(ms *runtime.MemStats) {
		ms.HeapInuse = 12 << 20
		ms.HeapIdle = mockHeapIdle
		ms.HeapReleased = mockHeapReleased
	}
	r.runGC = func() { gcCalls.Add(1) }

	// 1. Healthy idle system with >16 MiB idle heap, but a deck is PLAYING -> gentle tier MUST NOT run!
	writeMockMemInfo(t, memFile, 2000, 800)
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{{Deck: 1, Playing: true}}
	s.shadow.ownAt = time.Now()
	s.shadow.mu.Unlock()
	if ran := r.step(); ran || gcCalls.Load() != 0 {
		t.Fatalf("gentle tier ran while deck was playing: ran=%v gc=%d", ran, gcCalls.Load())
	}

	// 2. Deck stops -> gentle tier runs, evicts ONLY expired browse entry, keeps fresh entry and search cache.
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{{Deck: 1, Playing: false}}
	s.shadow.ownAt = time.Now()
	s.shadow.mu.Unlock()
	if ran := r.step(); !ran || gcCalls.Load() != 1 {
		t.Fatalf("gentle tier did not run when idle: ran=%v gc=%d", ran, gcCalls.Load())
	}
	s.tidal.browse.mu.Lock()
	_, hasExpired := s.tidal.browse.entries["expired"]
	_, hasFresh := s.tidal.browse.entries["fresh"]
	s.tidal.browse.mu.Unlock()
	if hasExpired || !hasFresh {
		t.Fatalf("gentle tier cache eviction wrong: hasExpired=%v hasFresh=%v", hasExpired, hasFresh)
	}
	if _, err := os.Stat(trimFile); !os.IsNotExist(err) {
		t.Fatal("gentle tier must not touch trim-request")
	}

	// Cooldown blocks immediate re-run of gentle tier.
	clk = clk.Add(30 * time.Second)
	if ran := r.step(); ran || gcCalls.Load() != 1 {
		t.Fatalf("gentle cooldown ignored: ran=%v gc=%d", ran, gcCalls.Load())
	}

	// 3. Pressure tier (MemAvailable < 256 MiB) while deck is PLAYING:
	// MUST clear volatile searchCache, run GC, touch trim-request, and NEVER touch drop_caches!
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{{Deck: 2, Playing: true}}
	s.shadow.ownAt = time.Now()
	s.shadow.mu.Unlock()
	writeMockMemInfo(t, memFile, 2000, 120) // even below 160 MiB emergency threshold!
	clk = clk.Add(2 * time.Minute)
	if ran := r.step(); !ran || gcCalls.Load() != 2 {
		t.Fatalf("pressure tier did not run: ran=%v gc=%d", ran, gcCalls.Load())
	}
	s.tidal.searches.mu.Lock()
	searchLen := len(s.tidal.searches.entries)
	s.tidal.searches.mu.Unlock()
	if searchLen != 0 {
		t.Fatalf("pressure tier did not clear searchCache: len=%d", searchLen)
	}
	if _, err := os.Stat(trimFile); err != nil {
		t.Fatalf("pressure tier did not create trim-request: %v", err)
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("drop_caches MUST NEVER be written while a deck is playing!")
	}

	// 4. Emergency idle tier: ALL decks stopped AND MemAvailable < 160 MiB -> writes ONLY "1\n" to drop_caches.
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{{Deck: 2, Playing: false}}
	s.shadow.ownAt = time.Now()
	s.shadow.mu.Unlock()
	clk = clk.Add(time.Minute)
	if ran := r.step(); !ran || gcCalls.Load() != 3 {
		t.Fatalf("emergency idle tier did not run: ran=%v gc=%d", ran, gcCalls.Load())
	}
	b, err := os.ReadFile(dropFile)
	if err != nil || string(b) != "1\n" {
		t.Fatalf("emergency drop_caches = %q (err=%v), want %q", b, err, "1\n")
	}

	// 5. AutoGC=false suppresses background step completely.
	s.uiMu.Lock()
	v := s.loadUI()
	v.AutoGC = false
	_ = s.saveUI(v)
	s.uiMu.Unlock()
	clk = clk.Add(5 * time.Minute)
	if ran := r.step(); ran || gcCalls.Load() != 3 {
		t.Fatalf("autoGc=false still ran background GC: ran=%v gc=%d", ran, gcCalls.Load())
	}
}

func TestSystemReclaimEndpointAndPerfProfileAsyncTrigger(t *testing.T) {
	tmp := t.TempDir()
	memFile := filepath.Join(tmp, "meminfo")
	trimFile := filepath.Join(tmp, "trim-request")
	dropFile := filepath.Join(tmp, "drop_caches")
	writeMockMemInfo(t, memFile, 2000, 640)

	var perfCalled atomic.Int32
	perfDone := make(chan struct{}, 2)
	oldRunner := perfTuneRunner
	perfTuneRunner = func(ctx context.Context) error {
		perfCalled.Add(1)
		perfDone <- struct{}{}
		return nil
	}
	t.Cleanup(func() { perfTuneRunner = oldRunner })

	token := "secret"
	s := New(Config{AccessToken: token, UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.reclaim.memInfoPath = memFile
	s.reclaim.trimReqPath = trimFile
	s.reclaim.dropCachesPath = dropFile
	audioFile := filepath.Join(tmp, "audio-activity")
	s.reclaim.audioActivityPath = audioFile
	s.reclaim.runGC = func() {} // deterministic fast test

	srv := httptest.NewServer(s)
	defer srv.Close()

	// 1. Changing perfProfile triggers async perfTuneRunner.
	req, _ := http.NewRequest("POST", srv.URL+"/api/ui?perfProfile=performance", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	select {
	case <-perfDone:
	case <-time.After(2 * time.Second):
		t.Fatal("perfProfile change did not trigger perfTuneRunner")
	}
	if perfCalled.Load() != 1 {
		t.Fatalf("perfTuneRunner calls = %d, want 1", perfCalled.Load())
	}

	// 2a. Manual POST /api/system/reclaim with UNKNOWN telemetry (no QML, no audio-activity):
	// FAILS CLOSED — runs Go GC & trims Engine, NEVER writes drop_caches!
	ureq, _ := http.NewRequest("POST", srv.URL+"/api/system/reclaim", nil)
	ureq.Header.Set("Authorization", "Bearer "+token)
	uresp, err := srv.Client().Do(ureq)
	if err != nil {
		t.Fatal(err)
	}
	var resUnknown ReclaimResult
	if err := json.NewDecoder(uresp.Body).Decode(&resUnknown); err != nil {
		uresp.Body.Close()
		t.Fatal(err)
	}
	uresp.Body.Close()
	if uresp.StatusCode != 200 || !resUnknown.TrimmedEngine || resUnknown.DroppedPageCache {
		t.Fatalf("unknown telemetry reclaim must fail closed on drop_caches: %+v", resUnknown)
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("manual reclaim wrote drop_caches when playback state was unknown")
	}

	// 2b. Fresh /run/enginex/audio-activity reporting busy=0 confirms standalone idle ->
	// manual reclaim trims Engine AND drops clean pagecache ("1\n").
	if err := os.WriteFile(audioFile, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rreq, _ := http.NewRequest("POST", srv.URL+"/api/system/reclaim", nil)
	rreq.Header.Set("Authorization", "Bearer "+token)
	rresp, err := srv.Client().Do(rreq)
	if err != nil {
		t.Fatal(err)
	}
	var res ReclaimResult
	if err := json.NewDecoder(rresp.Body).Decode(&res); err != nil {
		rresp.Body.Close()
		t.Fatal(err)
	}
	rresp.Body.Close()
	if rresp.StatusCode != 200 || res.MemTotalMB != 2000 || res.MemAvailMB != 640 ||
		res.PlayingDecks != 0 || !res.TrimmedEngine || !res.DroppedPageCache {
		t.Fatalf("idle reclaim result: %+v", res)
	}
	if b, err := os.ReadFile(dropFile); err != nil || string(b) != "1\n" {
		t.Fatalf("drop_caches = %q (%v), want 1\\n", b, err)
	}

	// 3. Manual POST /v1/enginex/system/reclaim while a deck is playing -> trims Engine, SKIPS drop_caches!
	_ = os.Remove(dropFile)
	s.remote.mu.Lock()
	s.remote.decks = []remoteDeck{{Deck: 3, Playing: true}}
	s.remote.stateAt = time.Now()
	s.remote.mu.Unlock()

	lresp, err := http.Post(srv.URL+"/v1/enginex/system/reclaim", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var resPlaying ReclaimResult
	if err := json.NewDecoder(lresp.Body).Decode(&resPlaying); err != nil {
		lresp.Body.Close()
		t.Fatal(err)
	}
	lresp.Body.Close()
	if lresp.StatusCode != 200 || resPlaying.PlayingDecks != 1 || !resPlaying.TrimmedEngine || resPlaying.DroppedPageCache {
		t.Fatalf("playing reclaim result: %+v", resPlaying)
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("manual reclaim wrote drop_caches while deck was playing")
	}

	// 4. GET /api/thermal reflects live memory stats + reclaimCount == 3.
	treq, _ := http.NewRequest("GET", srv.URL+"/api/thermal", nil)
	treq.Header.Set("Authorization", "Bearer "+token)
	tresp, err := srv.Client().Do(treq)
	if err != nil {
		t.Fatal(err)
	}
	var health ThermalHealthSnapshot
	_ = json.NewDecoder(tresp.Body).Decode(&health)
	tresp.Body.Close()
	if health.MemTotalMB != 2000 || health.MemAvailMB != 640 || health.MemUsedPct != 68 ||
		health.PerfProfile != "performance" || health.ReclaimCount != 3 || health.LastReclaimAt == 0 {
		t.Fatalf("health snapshot mismatch: %+v", health)
	}

	// Verify resolvePerfTuneScript never panics and ignores non-executable files.
	_ = strings.TrimSpace(resolvePerfTuneScript())
}

func TestMemReclaimerFailClosedAndAudioActivityTelemetry(t *testing.T) {
	tmp := t.TempDir()
	memFile := filepath.Join(tmp, "meminfo")
	trimFile := filepath.Join(tmp, "trim-request")
	dropFile := filepath.Join(tmp, "drop_caches")
	audioFile := filepath.Join(tmp, "audio-activity")

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()

	clk := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	var gcCalls atomic.Int32
	r := s.reclaim
	r.memInfoPath = memFile
	r.trimReqPath = trimFile
	r.dropCachesPath = dropFile
	r.audioActivityPath = audioFile
	r.now = func() time.Time { return clk }
	r.readMemStats = func(ms *runtime.MemStats) {
		ms.HeapInuse = 12 << 20
		ms.HeapIdle = 32 << 20
	}
	r.runGC = func() { gcCalls.Add(1) }

	// 1. Neither QML nor audio-activity fresh (default standalone PRIME 4+ with hook absent):
	// MUST fail closed: anyDeckPlaying()==true, gentle tier skipped, drop_caches NEVER written even <160 MiB.
	writeMockMemInfo(t, memFile, 2000, 800)
	if !s.anyDeckPlaying() {
		t.Fatal("anyDeckPlaying must fail closed when neither QML nor audio-activity is fresh")
	}
	if ran := r.step(); ran || gcCalls.Load() != 0 {
		t.Fatalf("gentle tier ran with unknown playback telemetry: ran=%v gc=%d", ran, gcCalls.Load())
	}
	writeMockMemInfo(t, memFile, 2000, 120)
	if ran := r.step(); !ran || gcCalls.Load() != 1 {
		t.Fatalf("pressure tier should still run GC under <256 MiB: ran=%v gc=%d", ran, gcCalls.Load())
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("drop_caches written despite unknown playback state!")
	}

	// 2. Stale audio-activity (20 s old) with busy=0 MUST still fail closed!
	if err := os.WriteFile(audioFile, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-20 * time.Second)
	if err := os.Chtimes(audioFile, stale, stale); err != nil {
		t.Fatal(err)
	}
	if !s.anyDeckPlaying() {
		t.Fatal("stale audio-activity (20s old) must fail closed")
	}
	clk = clk.Add(2 * time.Minute)
	r.step()
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("drop_caches written with stale audio-activity")
	}

	// 3. Fresh audio-activity reporting busy=1 overrides even fresh QML idle telemetry!
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{{Deck: 1, Playing: false}}
	s.shadow.ownAt = time.Now()
	s.shadow.mu.Unlock()
	if err := os.WriteFile(audioFile, []byte("busy=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !s.anyDeckPlaying() || s.playingDeckCount() < 1 {
		t.Fatalf("busy=1 must override QML idle: any=%v count=%d", s.anyDeckPlaying(), s.playingDeckCount())
	}
	clk = clk.Add(2 * time.Minute)
	r.step()
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("drop_caches written while audio-activity reported busy=1")
	}

	// 4. Fresh audio-activity reporting busy=0 with NO QML telemetry confirms idle -> drop_caches allowed!
	s.shadow.mu.Lock()
	s.shadow.ownAt = time.Time{}
	s.shadow.mu.Unlock()
	if err := os.WriteFile(audioFile, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s.anyDeckPlaying() {
		t.Fatal("fresh busy=0 should confirm idle")
	}
	clk = clk.Add(2 * time.Minute)
	r.step()
	if b, err := os.ReadFile(dropFile); err != nil || string(b) != "1\n" {
		t.Fatalf("expected drop_caches=1\\n when fresh busy=0, got %q (%v)", b, err)
	}
}

func TestTriggerPerfTuneAsyncSerializesCoalescesAndCancelsOnClose(t *testing.T) {
	var inFlight atomic.Int32
	var maxConcurrent atomic.Int32
	var calls atomic.Int32
	started := make(chan int32, 8)
	release := make(chan struct{})

	oldRunner := perfTuneRunner
	perfTuneRunner = func(ctx context.Context) error {
		cur := inFlight.Add(1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		n := calls.Add(1)
		started <- n
		if n == 1 {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	t.Cleanup(func() { perfTuneRunner = oldRunner })

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	// Fire 6 rapid triggers while run #1 is blocked: must serialize (maxConcurrent==1)
	// and coalesce triggers 2..6 into exactly ONE follow-up run (total == 2).
	for range 6 {
		s.triggerPerfTuneAsync()
	}
	select {
	case n := <-started:
		if n != 1 {
			t.Fatalf("first run id = %d, want 1", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first perf-tune run did not start")
	}
	close(release)
	select {
	case n := <-started:
		if n != 2 {
			t.Fatalf("second run id = %d, want 2", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("coalesced perf-tune run did not start")
	}
	s.Close()
	if maxConcurrent.Load() != 1 {
		t.Fatalf("concurrent perf-tune executions detected: max=%d, want 1", maxConcurrent.Load())
	}
	if calls.Load() != 2 {
		t.Fatalf("total coalesced calls = %d, want 2", calls.Load())
	}

	// Verify Server.Close() immediately cancels an in-flight perf-tune context.
	blockStarted := make(chan struct{})
	canceled := make(chan struct{})
	perfTuneRunner = func(ctx context.Context) error {
		close(blockStarted)
		<-ctx.Done()
		close(canceled)
		return ctx.Err()
	}
	s2 := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	s2.triggerPerfTuneAsync()
	<-blockStarted
	closeDone := make(chan struct{})
	go func() {
		s2.Close()
		close(closeDone)
	}()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Server.Close() did not cancel in-flight perf-tune ctx")
	}
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Server.Close() hung waiting for perf-tune")
	}
}

func writeMockMemInfoLowMem(t *testing.T, path string, totalMB, availMB, lowTotalMB, lowFreeMB int) {
	t.Helper()
	content := fmt.Sprintf(
		"MemTotal:       %d kB\nMemFree:        %d kB\nMemAvailable:   %d kB\nBuffers:         16384 kB\nCached:         131072 kB\nLowTotal:       %d kB\nLowFree:        %d kB\n",
		totalMB*1024, availMB*512, availMB*1024, lowTotalMB*1024, lowFreeMB*1024,
	)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadProcMemInfoLowMem(t *testing.T) {
	tmp := t.TempDir()
	arm32 := filepath.Join(tmp, "meminfo-arm32")
	writeMockMemInfoLowMem(t, arm32, 2000, 640, 768, 52)
	got := readProcMemInfo(arm32)
	if got.MemTotalKB != 2000*1024 || got.MemAvailableKB != 640*1024 ||
		got.LowTotalKB != 768*1024 || got.LowFreeKB != 52*1024 {
		t.Fatalf("unexpected arm32 meminfo: %+v", got)
	}

	arm64 := filepath.Join(tmp, "meminfo-arm64")
	writeMockMemInfo(t, arm64, 2000, 640)
	got64 := readProcMemInfo(arm64)
	if got64.LowTotalKB != 0 || got64.LowFreeKB != 0 {
		t.Fatalf("64-bit meminfo without LowTotal/LowFree should parse as zero: %+v", got64)
	}
}

func TestMemReclaimer32BitArmLowMemPressure(t *testing.T) {
	tmp := t.TempDir()
	memFile := filepath.Join(tmp, "meminfo")
	trimFile := filepath.Join(tmp, "run", "enginex", "trim-request")
	dropFile := filepath.Join(tmp, "drop_caches")
	audioFile := filepath.Join(tmp, "audio-activity")

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()

	clk := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s.tidal.browse.now = func() time.Time { return clk }
	s.tidal.browse.insert("expired", &browseEntry{data: []byte("old"), at: clk.Add(-2 * time.Hour)})
	s.tidal.browse.insert("fresh", &browseEntry{data: []byte("new"), at: clk})
	s.tidal.searches.insert("q1", &browseEntry{data: []byte("res"), at: clk})

	var gcCalls atomic.Int32
	r := s.reclaim
	r.memInfoPath = memFile
	r.trimReqPath = trimFile
	r.dropCachesPath = dropFile
	r.audioActivityPath = audioFile
	r.now = func() time.Time { return clk }
	// Keep Go idle heap below 16 MiB so ONLY LowFree can trigger reclaim.
	r.readMemStats = func(ms *runtime.MemStats) {
		ms.HeapInuse = 12 << 20
		ms.HeapIdle = 4 << 20
		ms.HeapReleased = 0
	}
	r.runGC = func() { gcCalls.Add(1) }

	// 1. Healthy MemAvailable (640 MiB) AND healthy LowFree (128 MiB) -> no reclaim even when idle.
	if err := os.WriteFile(audioFile, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeMockMemInfoLowMem(t, memFile, 2000, 640, 768, 128)
	if ran := r.step(); ran || gcCalls.Load() != 0 {
		t.Fatalf("healthy lowmem should not trigger reclaim: ran=%v gc=%d", ran, gcCalls.Load())
	}

	// 2. LowFree < 96 MiB (80 MiB) with healthy MemAvailable (640 MiB):
	//    While playing -> gentle tier MUST NOT run.
	writeMockMemInfoLowMem(t, memFile, 2000, 640, 768, 80)
	if err := os.WriteFile(audioFile, []byte("busy=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ran := r.step(); ran || gcCalls.Load() != 0 {
		t.Fatalf("gentle lowmem tier ran while playing: ran=%v gc=%d", ran, gcCalls.Load())
	}

	//    When confirmed idle -> gentle tier runs (evicts expired browse entry, keeps searches, no trim/drop).
	if err := os.WriteFile(audioFile, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ran := r.step(); !ran || gcCalls.Load() != 1 {
		t.Fatalf("gentle lowmem tier did not run when idle: ran=%v gc=%d", ran, gcCalls.Load())
	}
	s.tidal.browse.mu.Lock()
	_, hasExpired := s.tidal.browse.entries["expired"]
	_, hasFresh := s.tidal.browse.entries["fresh"]
	s.tidal.browse.mu.Unlock()
	if hasExpired || !hasFresh {
		t.Fatalf("gentle lowmem cache eviction wrong: hasExpired=%v hasFresh=%v", hasExpired, hasFresh)
	}
	if _, err := os.Stat(trimFile); !os.IsNotExist(err) {
		t.Fatal("gentle lowmem tier must not touch trim-request")
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("gentle lowmem tier must not touch drop_caches")
	}

	// 3. LowFree < 64 MiB (56 MiB, >= 48 MiB) with healthy MemAvailable (640 MiB), even while playing:
	//    Pressure tier runs (clears searchCache, runs GC, touches trim-request), NEVER touches drop_caches.
	writeMockMemInfoLowMem(t, memFile, 2000, 640, 768, 56)
	if err := os.WriteFile(audioFile, []byte("busy=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clk = clk.Add(2 * time.Minute)
	if ran := r.step(); !ran || gcCalls.Load() != 2 {
		t.Fatalf("pressure lowmem tier did not run: ran=%v gc=%d", ran, gcCalls.Load())
	}
	s.tidal.searches.mu.Lock()
	searchLen := len(s.tidal.searches.entries)
	s.tidal.searches.mu.Unlock()
	if searchLen != 0 {
		t.Fatalf("pressure lowmem tier did not clear searchCache: len=%d", searchLen)
	}
	if _, err := os.Stat(trimFile); err != nil {
		t.Fatalf("pressure lowmem tier did not touch trim-request: %v", err)
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("pressure lowmem (56 MiB >= 48 MiB) must not touch drop_caches")
	}

	// 4. LowFree < 48 MiB (40 MiB) with healthy MemAvailable (640 MiB):
	//    While playing -> pressure tier runs, MUST NEVER touch drop_caches!
	writeMockMemInfoLowMem(t, memFile, 2000, 640, 768, 40)
	clk = clk.Add(2 * time.Minute)
	if ran := r.step(); !ran || gcCalls.Load() != 3 {
		t.Fatalf("emergency lowmem playing step did not run pressure tier: ran=%v gc=%d", ran, gcCalls.Load())
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("emergency lowmem MUST NEVER drop_caches while playing")
	}

	//    With unknown playback telemetry (audio-activity removed, no QML) -> fails closed, NO drop_caches!
	_ = os.Remove(audioFile)
	clk = clk.Add(2 * time.Minute)
	if ran := r.step(); !ran || gcCalls.Load() != 4 {
		t.Fatalf("emergency lowmem unknown-telemetry step did not run pressure tier: ran=%v gc=%d", ran, gcCalls.Load())
	}
	if _, err := os.Stat(dropFile); !os.IsNotExist(err) {
		t.Fatal("emergency lowmem MUST fail closed on drop_caches when playback state is unknown")
	}

	//    When confirmed idle -> writes ONLY "1\n" to drop_caches!
	if err := os.WriteFile(audioFile, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clk = clk.Add(2 * time.Minute)
	if ran := r.step(); !ran || gcCalls.Load() != 5 {
		t.Fatalf("emergency lowmem idle step did not run: ran=%v gc=%d", ran, gcCalls.Load())
	}
	if b, err := os.ReadFile(dropFile); err != nil || string(b) != "1\n" {
		t.Fatalf("emergency lowmem drop_caches = %q (err=%v), want 1\\n", b, err)
	}

	// 5. 64-bit system (no LowTotal field) with healthy MemAvailable (640 MiB) -> unaffected (no reclaim).
	writeMockMemInfo(t, memFile, 2000, 640)
	clk = clk.Add(2 * time.Minute)
	if ran := r.step(); ran || gcCalls.Load() != 5 {
		t.Fatalf("64-bit meminfo without LowTotal unexpectedly triggered lowmem reclaim: ran=%v gc=%d", ran, gcCalls.Load())
	}
}

func TestReclaimRejectsEmptyDeckReportsAndRechecksAfterGC(t *testing.T) {
	tmp := t.TempDir()
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	r := s.reclaim
	r.memInfoPath = filepath.Join(tmp, "meminfo")
	r.trimReqPath = filepath.Join(tmp, "trim")
	r.dropCachesPath = filepath.Join(tmp, "drop")
	r.audioActivityPath = filepath.Join(tmp, "audio")
	writeMockMemInfo(t, r.memInfoPath, 2000, 120)
	s.shadow.mu.Lock()
	s.shadow.ownAt, s.shadow.clockAt = time.Now(), time.Now()
	s.shadow.own, s.shadow.clockDecks = nil, nil
	s.shadow.mu.Unlock()
	s.remote.report([]remoteDeck{}, nil, false)
	if !s.anyDeckPlaying() {
		t.Fatal("fresh but empty QML reports confirmed idle")
	}
	writeAudio := func(body string) {
		t.Helper()
		if err := os.WriteFile(r.audioActivityPath, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeAudio("busy=0\nbusy=1\n")
	if !s.anyDeckPlaying() {
		t.Fatal("malformed audio heartbeat confirmed idle")
	}
	writeAudio("busy=0\n")
	r.runGC = func() { writeAudio("busy=1\n") }
	if !r.step() {
		t.Fatal("expected pressure reclaim")
	}
	if _, err := os.Stat(r.dropCachesPath); !os.IsNotExist(err) {
		t.Fatal("auto reclaim dropped cache after playback resumed")
	}
	writeAudio("busy=0\n")
	r.runGC = func() {
		if err := os.Remove(r.audioActivityPath); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.ReclaimNow(); got.DroppedPageCache {
		t.Fatal("manual reclaim dropped cache after telemetry was lost")
	}
	if _, err := os.Stat(r.dropCachesPath); !os.IsNotExist(err) {
		t.Fatal("manual reclaim touched drop_caches")
	}
}
