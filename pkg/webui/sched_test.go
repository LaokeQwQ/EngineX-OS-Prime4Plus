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

	// 1. Confirmed idle + low CPU -> idle tier, sliceQuota stays 75 (no unnecessary systemctl call).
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
