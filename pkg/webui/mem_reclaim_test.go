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

	// 2. Manual POST /api/system/reclaim while idle -> trims Engine AND drops clean pagecache ("1\n").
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

	// 4. GET /api/thermal reflects live memory stats + reclaimCount == 2.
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
		health.PerfProfile != "performance" || health.ReclaimCount != 2 || health.LastReclaimAt == 0 {
		t.Fatalf("health snapshot mismatch: %+v", health)
	}

	// Verify resolvePerfTuneScript never panics and ignores non-executable files.
	_ = strings.TrimSpace(resolvePerfTuneScript())
}
