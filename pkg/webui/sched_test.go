package webui

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAutoSchedDefaultPersistenceCopyAndValidation(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }

	// Default is true and omitted from settings.conf.
	if code, v := uiPost(t, srv.URL, ""); code != 200 || !v.AutoSched {
		t.Fatalf("default autoSched: code=%d autoSched=%v", code, v.AutoSched)
	}
	if strings.Contains(conf(), "auto_sched=") {
		t.Fatalf("default wrote auto_sched=:\n%s", conf())
	}

	// Disable -> persists auto_sched=0, reloads false, exports in settings copy.
	if code, v := uiPost(t, srv.URL, "autoSched=0"); code != 200 || v.AutoSched {
		t.Fatalf("disable autoSched: code=%d autoSched=%v", code, v.AutoSched)
	}
	if !strings.Contains(conf(), "auto_sched=0\n") {
		t.Fatalf("settings.conf missing auto_sched=0:\n%s", conf())
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	loaded := fresh.loadUI()
	fresh.Close()
	if loaded.AutoSched {
		t.Fatal("reloaded AutoSched want false")
	}
	if !copyUIAllowed("autoSched") {
		t.Fatal("autoSched missing from copyUIAllowed")
	}
	exported := copyUIExport(uiSettings{AutoSched: true})
	if string(exported["autoSched"]) != "true" {
		t.Fatalf("copy export autoSched=%s", exported["autoSched"])
	}
	merged, skipped, err := copyUIMerge(uiSettings{AutoSched: true}, map[string]json.RawMessage{"autoSched": json.RawMessage("false")}, "PRIME4PLUS")
	if err != nil || merged.AutoSched || slices.Contains(skipped, "autoSched") {
		t.Fatalf("copyUIMerge autoSched: merged=%v skipped=%v err=%v", merged.AutoSched, skipped, err)
	}

	// Invalid values rejected with 400.
	if code, _ := uiPost(t, srv.URL, "autoSched=maybe"); code != 400 {
		t.Fatalf("autoSched=maybe accepted with code=%d", code)
	}

	// Re-enable -> drops auto_sched= from settings.conf.
	if code, v := uiPost(t, srv.URL, "autoSched=1"); code != 200 || !v.AutoSched {
		t.Fatalf("re-enable autoSched: code=%d autoSched=%v", code, v.AutoSched)
	}
	if strings.Contains(conf(), "auto_sched=") {
		t.Fatalf("re-enable left auto_sched=:\n%s", conf())
	}
}

func TestAutoSchedulerTiersThermalSliceAndSafeMode(t *testing.T) {
	m := newMockThermalSys(t, true)
	oldSys := thermalSysRoot
	thermalSysRoot = m.root
	t.Cleanup(func() { thermalSysRoot = oldSys })

	tmp := t.TempDir()
	statPath := filepath.Join(tmp, "proc-stat")
	runDir := filepath.Join(tmp, "run")
	uiActPath := filepath.Join(tmp, "ui-activity")
	audioActPath := filepath.Join(tmp, "audio-activity")

	writeStat := func(busy, idle uint64) {
		line := "cpu  " +
			strconvU64(busy) + " 0 0 " + strconvU64(idle) + " 0 0 0 0 0 0\n"
		if err := os.WriteFile(statPath, []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	uiDir := t.TempDir()
	s := New(Config{AccessToken: "tok", UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.reclaim.audioActivityPath = audioActPath

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var applied []string
	var quotas []int

	sc := s.sched
	sc.mu.Lock()
	sc.procStatPath = statPath
	sc.runDir = runDir
	sc.uiActivityPath = uiActPath
	sc.now = func() time.Time { return now }
	sc.applyMode = func(_ context.Context, tier string) error {
		mu.Lock()
		applied = append(applied, tier)
		mu.Unlock()
		return nil
	}
	sc.setSliceQuota = func(_ context.Context, pct int) error {
		mu.Lock()
		quotas = append(quotas, pct)
		mu.Unlock()
		return nil
	}
	sc.mu.Unlock()

	// 1. Confirmed idle + low CPU -> idle tier, the first step establishes 75% exactly once.
	if err := os.WriteFile(audioActPath, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeStat(100, 900)
	sc.step()
	now = now.Add(3 * time.Second)
	writeStat(110, 990) // 10% CPU
	sc.step()

	modeBytes, err := os.ReadFile(filepath.Join(runDir, "sched-mode"))
	if err != nil || strings.TrimSpace(string(modeBytes)) != "idle" {
		t.Fatalf("idle sched-mode = %q (%v)", modeBytes, err)
	}
	if snap := s.thermalHealthSnapshot(); !snap.AutoSched || snap.SchedTier != "idle" || snap.SliceQuotaPct != 75 {
		t.Fatalf("idle thermal snapshot = %+v", snap)
	}

	if !slices.Equal(quotas, []int{75}) {
		t.Fatalf("boot/steady idle quotas = %v, want one 75%% apply", quotas)
	}

	// 2. Deck starts playing -> active tier, background slice throttled to 30%.
	s.remote.mu.Lock()
	s.remote.decks = []remoteDeck{{Deck: 1, Playing: true}}
	s.remote.stateAt = time.Now()
	s.remote.mu.Unlock()
	now = now.Add(3 * time.Second)
	writeStat(130, 1070) // 20% CPU
	sc.step()

	modeBytes, _ = os.ReadFile(filepath.Join(runDir, "sched-mode"))
	if strings.TrimSpace(string(modeBytes)) != "active" {
		t.Fatalf("playing sched-mode = %q, want active", modeBytes)
	}
	mu.Lock()
	lastQuota := quotas[len(quotas)-1]
	mu.Unlock()
	if lastQuota != 30 {
		t.Fatalf("playing slice quota = %d%%, want 30%%", lastQuota)
	}

	// 3. UI interaction / high CPU -> boost tier with 5s hold, keeps playing slice quota 30%.
	if err := os.WriteFile(uiActPath, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(uiActPath, now, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(1 * time.Second)
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "boost" || snap.SliceQuotaPct != 30 {
		t.Fatalf("boost snapshot = %+v", snap)
	}
	// Still inside 5s boost hold window after UI activity expires -> holds boost.
	now = now.Add(3 * time.Second)
	writeStat(140, 1160) // 10% CPU
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "boost" {
		t.Fatalf("expected boost hold, got %q", snap.SchedTier)
	}

	// 4. Two-stage thermal clamping + hysteresis:
	//    Stage 1 (>= 82 C, clears <= 79 C): clamps ceiling out of boost down to active!
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte("83500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now = now.Add(1 * time.Second)
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "active" {
		t.Fatalf("warm clamp @ 83.5C snapshot = %+v, want active (clamped from boost)", snap)
	}
	// Still above 79 C (80.5 C) with UI activity -> hysteresis keeps warm clamp (must not oscillate back into boost).
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte("80500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(uiActPath, now, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(1 * time.Second)
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "active" {
		t.Fatalf("warm hysteresis @ 80.5C snapshot = %+v, want active", snap)
	}
	// Dropping <= 79 C clears warm clamp and allows boost again.
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte("78500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now = now.Add(1 * time.Second)
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "boost" {
		t.Fatalf("warm clear @ 78.5C snapshot = %+v, want boost", snap)
	}

	// Stage 2 (>= 85 C, clears <= 80 C): full thermal (816 MHz) floor!
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte("85500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now = now.Add(1 * time.Second)
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "thermal" {
		t.Fatalf("thermal override @ 85.5C snapshot = %+v", snap)
	}
	// Holding at 81 C (> 80 C) stays in thermal; cooling to 52 C exits cleanly.
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte("81000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now = now.Add(1 * time.Second)
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "thermal" {
		t.Fatalf("thermal hysteresis @ 81C snapshot = %+v", snap)
	}
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte("52000\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 5. Manual perfProfile=cool removes sched-mode override and reports "cool".
	srv := httptest.NewServer(s)
	defer srv.Close()
	if code, _ := uiPost(t, srv.URL, "perfProfile=cool"); code != 200 {
		t.Fatalf("perfProfile=cool code=%d", code)
	}
	now = now.Add(6 * time.Second)
	sc.step()
	if _, err := os.Stat(filepath.Join(runDir, "sched-mode")); !os.IsNotExist(err) {
		t.Fatal("manual perfProfile left sched-mode behind")
	}
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "cool" {
		t.Fatalf("manual cool tier = %q", snap.SchedTier)
	}

	// 6. Back to balanced, then safe-mode forces "off" and restores 75% slice quota.
	if code, _ := uiPost(t, srv.URL, "perfProfile=balanced"); code != 200 {
		t.Fatalf("perfProfile=balanced code=%d", code)
	}
	sc.step()
	if err := os.WriteFile(filepath.Join(uiDir, "safe-mode"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sc.step()
	if snap := s.thermalHealthSnapshot(); snap.SchedTier != "off" || snap.SliceQuotaPct != 75 {
		t.Fatalf("safe-mode snapshot = %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(runDir, "sched-mode")); !os.IsNotExist(err) {
		t.Fatal("safe-mode left sched-mode behind")
	}
	mu.Lock()
	finalQuota := quotas[len(quotas)-1]
	appliedCopy := append([]string(nil), applied...)
	mu.Unlock()
	if finalQuota != 75 || len(appliedCopy) == 0 {
		t.Fatalf("finalQuota=%d applied=%v", finalQuota, appliedCopy)
	}
}

func TestActiveBackgroundJobsOnlyReportsWhetherAnyJobIsRunning(t *testing.T) {
	if hasActiveBackgroundJobs(nil) {
		t.Fatal("nil jobs reported active")
	}

	for _, tc := range []struct {
		name   string
		states []string
		want   bool
	}{
		{name: "empty"},
		{name: "finished jobs", states: []string{"done", "error"}},
		{name: "newest active", states: []string{"done", "queued"}, want: true},
		{name: "older active", states: []string{"analyzing", "done", "error"}, want: true},
		{name: "every active state", states: []string{"queued", "matching", "downloading", "analyzing", "importing"}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobs := &Jobs{items: make(map[string]Job), order: make([]string, 0, len(tc.states))}
			for i, state := range tc.states {
				id := string(rune('a' + i))
				jobs.items[id] = Job{ID: id, State: state}
				jobs.order = append(jobs.order, id)
			}
			if got := hasActiveBackgroundJobs(jobs); got != tc.want {
				t.Fatalf("hasActiveBackgroundJobs(%v) = %v, want %v", tc.states, got, tc.want)
			}
		})
	}
}

func strconvU64(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func TestAutoSchedulerOwnsUIBoostAndSettingsRefresh(t *testing.T) {
	m := newMockThermalSys(t, true)
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.fan = newFanController(m.root, func() string { return "auto" })
	sc := s.sched
	sc.interval = time.Hour
	sc.runDir, sc.procStatPath, sc.uiActivityPath = t.TempDir(), "", ""
	s.reclaim.audioActivityPath = filepath.Join(sc.runDir, "absent")
	modes := make(chan string, 8)
	sc.applyMode = func(ctx context.Context, mode string) error {
		select {
		case modes <- mode:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	wantMode := func(want string) {
		t.Helper()
		select {
		case got := <-modes:
			if got != want {
				t.Fatalf("applied tier = %s, want %s", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no scheduler wake for %s", want)
		}
	}
	sc.start()
	wantMode("active")     // unknown playback is not idle
	s.MarkUIBusy("browse") // the real QML path, without a synthetic ui-activity file
	wantMode("boost")
	// A settings-only refresh must run even when the calculated tier stays the same.
	s.triggerPerfTuneAsync()
	wantMode("boost")
	m.setTemps(t, 85500, 49000)
	sc.notify()
	wantMode("thermal")
	tier, quota, _ := sc.snapshot("balanced", true, false)
	if tier != "thermal" || quota != schedSlicePlayPct {
		t.Fatalf("thermal UI burst = %s/%d", tier, quota)
	}
}

func TestAutoSchedulerRetriesFailedPublishTuneAndQuota(t *testing.T) {
	m := newMockThermalSys(t, true)
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.fan = newFanController(m.root, func() string { return "auto" })
	sc := s.sched
	sc.runDir = filepath.Join(t.TempDir(), "not-a-directory")
	sc.procStatPath, sc.uiActivityPath = "", ""
	s.reclaim.audioActivityPath = filepath.Join(t.TempDir(), "unknown")
	if err := os.WriteFile(sc.runDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var quotas []int
	sc.setSliceQuota = func(_ context.Context, n int) error {
		quotas = append(quotas, n)
		if len(quotas) == 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	attempts := 0
	sc.applyMode = func(_ context.Context, tier string) error {
		got, err := os.ReadFile(filepath.Join(sc.runDir, "sched-mode"))
		if err != nil || strings.TrimSpace(string(got)) != tier {
			t.Fatalf("tune before tier published: %s %q %v", tier, got, err)
		}
		attempts++
		if attempts == 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	sc.step()
	if attempts != 0 || sc.hasSliceQuota {
		t.Fatal("failed publication or quota was treated as applied")
	}
	if err := os.Remove(sc.runDir); err != nil {
		t.Fatal(err)
	}
	sc.step()
	sc.step()
	sc.step()
	if attempts != 2 || !slices.Equal(quotas, []int{30, 30}) || !sc.hasSliceQuota || sc.sliceQuota != 30 {
		t.Fatalf("same-tier retries: tunes=%d quotas=%v snapshot=%d", attempts, quotas, sc.sliceQuota)
	}
}

func TestAutoSchedulerSensorLossDoesNotReleaseThermalClamp(t *testing.T) {
	in := schedInputs{autoSched: true, perfProfile: "balanced", uiBusy: true, prevThermal: "hot"}
	now := time.Now()
	for _, tt := range []struct {
		valid bool
		temp  float64
		tier  string
	}{{false, 0, "thermal"}, {true, 0, "thermal"}, {true, 81, "thermal"}, {true, 80, "active"}, {false, 0, "active"}, {true, 79, "boost"}} {
		in.tempValid, in.maxTempC = tt.valid, tt.temp
		tier, stage, _, _ := computeSchedTier(in, "", time.Time{}, now)
		if tier != tt.tier {
			t.Fatalf("prev=%s valid=%v temp=%v: got %s, want %s", in.prevThermal, tt.valid, tt.temp, tier, tt.tier)
		}
		in.prevThermal = stage
	}
	in.tempValid = false
	tier, _, _, _ := computeSchedTier(in, "boost", now.Add(time.Second), now)
	if tier == "boost" {
		t.Fatal("lost sensor left a held boost active")
	}
}

func TestFixedProfileThermalTransitions(t *testing.T) {
	for _, profile := range []string{"performance", "cool", "balanced"} {
		t.Run(profile, func(t *testing.T) {
			m := newMockThermalSys(t, true)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("perf_profile="+profile+"\nauto_sched=0\n"), 0600); err != nil {
				t.Fatal(err)
			}
			s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			defer s.Close()
			s.fan = newFanController(m.root, func() string { return "auto" })
			sc := s.sched
			sc.runDir, sc.procStatPath, sc.uiActivityPath = t.TempDir(), "", ""
			s.reclaim.audioActivityPath = filepath.Join(sc.runDir, "absent")
			expected := profile
			if expected == "balanced" {
				expected = "off"
			}
			calls := 0
			sc.applyMode = func(_ context.Context, tier string) error {
				if tier != expected {
					t.Errorf("tier %q, want %q", tier, expected)
				}
				calls++
				return nil
			}
			for _, tc := range []struct {
				temp  string
				calls int
			}{
				{"52000", 1}, {"52000", 1}, {"82000", 2}, {"81000", 2},
				{"85000", 3}, {"81000", 3}, {"80000", 4}, {"79000", 5}, {"52000", 5},
			} {
				if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte(tc.temp+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
				sc.step()
				if calls != tc.calls {
					t.Fatalf("at %s mC: %d tune calls, want %d", tc.temp, calls, tc.calls)
				}
				if _, err := os.Stat(filepath.Join(sc.runDir, "sched-mode")); !os.IsNotExist(err) {
					t.Fatalf("unexpected automatic tier file: %v", err)
				}
			}
		})
	}
}
