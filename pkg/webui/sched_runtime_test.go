package webui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRuntimeTuningTracksEffectiveSettings(t *testing.T) {
	ui, run := t.TempDir(), t.TempDir()
	t.Setenv("ENGINEX_GUARD_RUN_DIR", run)
	s := &Server{cfg: Config{UIDir: ui, StateDir: t.TempDir(), MediaRoot: t.TempDir()}}
	check := func(want runtimeTuning) {
		t.Helper()
		s.uiMu.Lock()
		got := s.loadRuntimeTuning()
		full := s.loadUI()
		s.uiMu.Unlock()
		if got != want || full.FanMode != got.FanMode || full.PerfProfile != got.PerfProfile || full.AutoGC != got.AutoGC || full.AutoSched != got.AutoSched {
			t.Fatalf("tuning %+v want %+v, full UI %s/%s/GC=%v/sched=%v", got, want, full.FanMode, full.PerfProfile, full.AutoGC, full.AutoSched)
		}
	}
	write := func(dir, data string, stamp time.Time) {
		t.Helper()
		path := filepath.Join(dir, "settings.conf")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	def := runtimeTuning{FanMode: "auto", PerfProfile: "balanced", AutoGC: true, AutoSched: true}
	check(def)
	old := time.Now().Add(-time.Hour)
	write(ui, "lang=en\nfan_mode=quiet\r\nperf_profile=cool\n auto_gc=FALSE \r\nauto_sched=0\nfan_mode=bad\nperf_profile=bad", old)
	cool := runtimeTuning{FanMode: "quiet", PerfProfile: "cool"}
	check(cool)
	write(run, "fan_mode=max\nperf_profile=performance\nauto_sched=fAlSe", old.Add(-time.Minute))
	check(cool)
	write(run, "fan_mode=max\nperf_profile=performance\nauto_sched=fAlSe", old.Add(time.Minute))
	check(runtimeTuning{FanMode: "max", PerfProfile: "performance", AutoGC: true})
	if err := os.Remove(filepath.Join(run, "settings.conf")); err != nil {
		t.Fatal(err)
	}
	check(cool)
	write(ui, "# externally imported\nunknown=x\n", old)
	check(def)
}

func TestAutoSchedulerCoalescesPrestartWake(t *testing.T) {
	sc := &autoScheduler{wake: make(chan struct{}, 1)}
	for range 3 {
		if sc.queueTune() {
			t.Fatal("prestart wake claimed the live runner")
		}
	}
	if len(sc.wake) != 1 || sc.pendingTune {
		t.Fatalf("before start: wakes=%d pending=%v", len(sc.wake), sc.pendingTune)
	}
	<-sc.wake
	// No worker is attached: check the handoff without timing assumptions.
	sc.started = true
	for range 3 {
		if !sc.queueTune() {
			t.Fatal("started scheduler did not take the request")
		}
	}
	if len(sc.wake) != 1 || !sc.pendingTune {
		t.Fatalf("after start: wakes=%d pending=%v", len(sc.wake), sc.pendingTune)
	}
}

func TestAutoSchedulerUsesFallbackThermalZone(t *testing.T) {
	m := newMockThermalSys(t, true)
	for _, z := range []string{m.cpuZone, m.gpuZone} {
		if err := os.WriteFile(filepath.Join(z, "type"), []byte("soc-thermal\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.fan = newFanController(m.root, nil)
	sc := s.sched
	sc.runDir, sc.procStatPath, sc.uiActivityPath = t.TempDir(), "", ""
	s.reclaim.audioActivityPath = filepath.Join(sc.runDir, "unavailable")
	for _, tt := range []struct {
		temp string
		want string
	}{
		{"86500", "thermal"}, {"81000", "thermal"}, {"70000", "active"},
	} {
		if err := os.WriteFile(filepath.Join(m.gpuZone, "temp"), []byte(tt.temp+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		sc.step()
		if tier, quota, _ := sc.snapshot("balanced", true, false); tier != tt.want || quota != schedSlicePlayPct {
			t.Fatalf("fallback sensor %s mC: tier=%s quota=%d, want %s with playback protection", tt.temp, tier, quota, tt.want)
		}
	}
}

func TestFanOnlyQueriesSchedForCurves(t *testing.T) {
	m := newMockThermalSys(t, true)
	mode := "auto"
	fc := newFanController(m.root, func() string { return mode })
	reads := 0
	fc.getSchedTier = func() string { reads++; return "boost" }
	for _, tt := range []struct {
		mode  string
		reads int
	}{{"auto", 0}, {"max", 0}, {"quiet", 1}, {"cool", 2}} {
		mode = tt.mode
		fc.step()
		if reads != tt.reads {
			t.Fatalf("%s: scheduler reads=%d, want %d", mode, reads, tt.reads)
		}
	}
}

func TestReclaimSkipsUnneededHeapSamples(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ENGINEX_GUARD_RUN_DIR", t.TempDir())
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	r := s.reclaim
	r.memInfoPath = filepath.Join(dir, "meminfo")
	r.audioActivityPath = filepath.Join(dir, "audio")
	r.trimReqPath = filepath.Join(dir, "trim")
	r.dropCachesPath = filepath.Join(dir, "drop")
	setBusy := func(state string) {
		t.Helper()
		if err := os.WriteFile(r.audioActivityPath, []byte("busy="+state+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	samples := 0
	r.readMemStats = func(ms *runtime.MemStats) {
		samples++
		ms.HeapIdle = 17 << 20
		if samples == 1 {
			setBusy("1") // PLAY during heap sampling
		}
	}
	r.runGC = func() {}
	check := func(wantRan bool, wantSamples int) {
		t.Helper()
		if ran := r.step(); ran != wantRan || samples != wantSamples {
			t.Fatalf("ran=%v samples=%d, want %v/%d", ran, samples, wantRan, wantSamples)
		}
	}
	writeMockMemInfo(t, r.memInfoPath, 2000, 800)
	setBusy("1")
	check(false, 0)
	setBusy("0")
	check(false, 1)
	setBusy("0")
	check(true, 2)
	check(false, 2) // cooldown
	setBusy("1")
	writeMockMemInfo(t, r.memInfoPath, 2000, 120)
	check(true, 2) // pressure still preempts gentle cooldown
	if _, err := os.Stat(r.dropCachesPath); !os.IsNotExist(err) {
		t.Fatalf("page cache touched during playback: %v", err)
	}
}

func TestSchedulerProcStatAggregate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stat")
	for _, tt := range []struct {
		raw         string
		busy, total uint64
		valid       bool
	}{
		{"cpu  10 2 3 40 4 5 6 7 10 2\ncpu0  0 0 0 0\nintr " + strings.Repeat("123 ", 4096), 33, 77, true},
		{"cpu  10 0 7 70", 17, 87, true},
		{"cpu0  1 1 1 1\n", 0, 0, false},
		{"cpu  2 -2 3 4\n", 0, 0, false},
		{"cpu  1 2 3\n", 0, 0, false},
		{"cpu  18446744073709551615 8 0 1\n", 0, 0, false},
	} {
		if err := os.WriteFile(path, []byte(tt.raw), 0600); err != nil {
			t.Fatal(err)
		}
		if busy, total, ok := readProcStatCPUCounters(path); ok != tt.valid || busy != tt.busy || total != tt.total {
			t.Fatalf("%.48q: got (%d,%d,%v), want (%d,%d,%v)", tt.raw, busy, total, ok, tt.busy, tt.total, tt.valid)
		}
	}
}

// Compare the same settings file on the same runner, including UI lock hold time.
func BenchmarkRuntimeTuning(b *testing.B) {
	s := &Server{cfg: Config{UIDir: b.TempDir(), StateDir: b.TempDir(), MediaRoot: b.TempDir()}}
	b.Setenv("ENGINEX_GUARD_RUN_DIR", b.TempDir())
	if err := os.WriteFile(filepath.Join(s.uiDir(), "settings.conf"), []byte("lang=zh-Hans\nfan_mode=cool\nperf_profile=balanced\nauto_sched=1\nauto_gc=1\n"), 0600); err != nil {
		b.Fatal(err)
	}
	b.Run("fullUI", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.uiMu.Lock()
			s.loadUI()
			s.uiMu.Unlock()
		}
	})
	b.Run("scheduler", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.uiMu.Lock()
			s.loadRuntimeTuning()
			s.uiMu.Unlock()
		}
	})
}
