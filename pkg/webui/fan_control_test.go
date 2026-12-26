package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type mockThermalSys struct {
	root        string
	reserveZone string
	cpuZone     string
	gpuZone     string
	coolingDir  string
}

func newMockThermalSys(t *testing.T, withCoolingDevice bool) *mockThermalSys {
	t.Helper()
	root := t.TempDir()
	m := &mockThermalSys{
		root:        root,
		reserveZone: filepath.Join(root, "class", "thermal", "thermal_zone0"),
		cpuZone:     filepath.Join(root, "class", "thermal", "thermal_zone1"),
		gpuZone:     filepath.Join(root, "class", "thermal", "thermal_zone2"),
		coolingDir:  filepath.Join(root, "class", "thermal", "cooling_device0"),
	}
	write := func(path, val string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(val), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// thermal_zone0 = reserve-thermal (must be skipped even when bogus high temp!)
	write(filepath.Join(m.reserveZone, "type"), "reserve-thermal\n")
	write(filepath.Join(m.reserveZone, "temp"), "99000\n")
	write(filepath.Join(m.reserveZone, "policy"), "step_wise\n")
	write(filepath.Join(m.reserveZone, "mode"), "enabled\n")

	// thermal_zone1 = cpu-thermal, thermal_zone2 = gpu-thermal
	write(filepath.Join(m.cpuZone, "type"), "cpu-thermal\n")
	write(filepath.Join(m.cpuZone, "temp"), "52000\n")
	write(filepath.Join(m.cpuZone, "policy"), "step_wise\n")
	write(filepath.Join(m.cpuZone, "mode"), "enabled\n")

	write(filepath.Join(m.gpuZone, "type"), "gpu-thermal\n")
	write(filepath.Join(m.gpuZone, "temp"), "48000\n")
	write(filepath.Join(m.gpuZone, "policy"), "step_wise\n")
	write(filepath.Join(m.gpuZone, "mode"), "enabled\n")

	if withCoolingDevice {
		write(filepath.Join(m.coolingDir, "type"), "pwm-fan\n")
		write(filepath.Join(m.coolingDir, "max_state"), "6\n")
		write(filepath.Join(m.coolingDir, "cur_state"), "2\n")
	}
	return m
}

func (m *mockThermalSys) setTemps(t *testing.T, cpuMilliC, gpuMilliC int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte(strconv.Itoa(cpuMilliC)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.gpuZone, "temp"), []byte(strconv.Itoa(gpuMilliC)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFanControlDiscoverySkipsReserveThermalAndAppliesCurvesWithHysteresis(t *testing.T) {
	m := newMockThermalSys(t, true)
	mode := "cool"
	fc := newFanController(m.root, func() string { return mode })

	if !fc.hw.available || fc.hw.cpuZone != m.cpuZone || fc.hw.gpuZone != m.gpuZone || fc.hw.coolingDir != m.coolingDir || fc.hw.maxState != 6 {
		t.Fatalf("unexpected discovery: %+v", fc.hw)
	}

	// 1. Cool mode @ 66 C -> state 3 (65 C threshold). reserve-thermal @ 99 C MUST be ignored!
	m.setTemps(t, 66000, 55000)
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "3" {
		t.Fatalf("cool @ 66C cur_state = %q, want 3", got)
	}
	if got := readTrimmedFile(filepath.Join(m.cpuZone, "policy")); got != "user_space" {
		t.Fatalf("cpu policy = %q, want user_space", got)
	}
	if got := readTrimmedFile(filepath.Join(m.gpuZone, "policy")); got != "user_space" {
		t.Fatalf("gpu policy = %q, want user_space", got)
	}
	if got := readTrimmedFile(filepath.Join(m.reserveZone, "policy")); got != "step_wise" {
		t.Fatalf("reserve-thermal policy was touched: %q", got)
	}
	// NEVER disable thermal zones (keeps kernel 113 C cpu_crit active).
	for _, z := range []string{m.cpuZone, m.gpuZone, m.reserveZone} {
		if got := readTrimmedFile(filepath.Join(z, "mode")); got != "enabled" {
			t.Fatalf("%s mode changed to %q, must stay enabled", z, got)
		}
	}

	// 2. Hysteresis check: dropping from 66 C to 63 C (within 3 C of 65 C) MUST stay at state 3!
	m.setTemps(t, 63000, 55000)
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "3" {
		t.Fatalf("cool hysteresis @ 63C cur_state = %q, want 3", got)
	}
	// Dropping to 62 C (65 - 3 = 62) steps down to state 2.
	m.setTemps(t, 62000, 55000)
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "2" {
		t.Fatalf("cool step-down @ 62C cur_state = %q, want 2", got)
	}

	// 3. Quiet mode @ 60 C -> state 0; @ 86 C -> hardware safety override min state 5; @ 91 C -> state 6.
	mode = "quiet"
	m.setTemps(t, 60000, 55000)
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "0" {
		t.Fatalf("quiet @ 60C cur_state = %q, want 0", got)
	}
	m.setTemps(t, 86000, 70000)
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "5" {
		t.Fatalf("quiet safety override @ 86C cur_state = %q, want 5", got)
	}
	m.setTemps(t, 70000, 91000) // GPU hot triggers critical override too
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "6" {
		t.Fatalf("quiet safety override @ GPU 91C cur_state = %q, want 6", got)
	}

	// 4. Max mode -> always maxState (6) even at cool temps.
	mode = "max"
	m.setTemps(t, 40000, 38000)
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "6" {
		t.Fatalf("max @ 40C cur_state = %q, want 6", got)
	}

	// 5. Auto mode restores step_wise on cpu-thermal and gpu-thermal.
	mode = "auto"
	fc.step()
	if got := readTrimmedFile(filepath.Join(m.cpuZone, "policy")); got != "step_wise" {
		t.Fatalf("auto cpu policy = %q, want step_wise", got)
	}
	if got := readTrimmedFile(filepath.Join(m.gpuZone, "policy")); got != "step_wise" {
		t.Fatalf("auto gpu policy = %q, want step_wise", got)
	}
}

func TestFanControlHwmonPWMFallback(t *testing.T) {
	m := newMockThermalSys(t, false)
	pwmPath := filepath.Join(m.root, "class", "hwmon", "hwmon0", "pwm1")
	if err := os.MkdirAll(filepath.Dir(pwmPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pwmPath, []byte("77\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	fc := newFanController(m.root, func() string { return "max" })
	if !fc.hw.available || fc.hw.hwmonPWM != pwmPath {
		t.Fatalf("hwmon fallback not detected: %+v", fc.hw)
	}
	fc.step()
	if got := readTrimmedFile(pwmPath); got != "255" {
		t.Fatalf("hwmon max pwm1 = %q, want 255", got)
	}
	fc.Close()
	if got := readTrimmedFile(filepath.Join(m.cpuZone, "policy")); got != "step_wise" {
		t.Fatalf("Close() did not restore step_wise: %q", got)
	}
}

func TestThermalEndpointAndServerCloseRestoresStepWise(t *testing.T) {
	m := newMockThermalSys(t, true)
	oldSys := thermalSysRoot
	thermalSysRoot = m.root
	t.Cleanup(func() { thermalSysRoot = oldSys })

	token := "secret"
	s := New(Config{AccessToken: token, UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(s)
	defer srv.Close()

	// Switch to fanMode=max via /api/ui and wait briefly for wakeup goroutine to apply.
	req, _ := http.NewRequest("POST", srv.URL+"/api/ui?fanMode=max", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST fanMode=max = %d", resp.StatusCode)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")) == "6" &&
			readTrimmedFile(filepath.Join(m.cpuZone, "policy")) == "user_space" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "6" {
		t.Fatalf("fan wakeup did not set cur_state=6, got %q", got)
	}

	// Verify both GET /api/thermal (authenticated) and GET /v1/enginex/thermal (loopback).
	for _, tc := range []struct {
		path string
		auth bool
	}{
		{"/api/thermal", true},
		{"/v1/enginex/thermal", false},
		{"/api/system/health", true},
	} {
		greq, _ := http.NewRequest("GET", srv.URL+tc.path, nil)
		if tc.auth {
			greq.Header.Set("Authorization", "Bearer "+token)
		}
		gresp, err := srv.Client().Do(greq)
		if err != nil {
			t.Fatal(err)
		}
		var snap ThermalHealthSnapshot
		if err := json.NewDecoder(gresp.Body).Decode(&snap); err != nil {
			gresp.Body.Close()
			t.Fatalf("%s decode: %v", tc.path, err)
		}
		gresp.Body.Close()
		if gresp.StatusCode != 200 || !snap.Available || !snap.TempValid || snap.FanMode != "max" ||
			snap.CPUTempC != 52 || snap.GPUTempC != 48 || snap.FanState != 6 ||
			snap.FanMaxState != 6 || snap.FanPercent != 100 || snap.PerfProfile != "balanced" || !snap.AutoGC {
			t.Fatalf("%s unexpected snapshot: %+v", tc.path, snap)
		}
	}

	// Closing the Server MUST restore policy=step_wise on cpu-thermal and gpu-thermal!
	s.Close()
	for _, z := range []string{m.cpuZone, m.gpuZone} {
		if got := strings.TrimSpace(readTrimmedFile(filepath.Join(z, "policy"))); got != "step_wise" {
			t.Fatalf("Server.Close() did not restore step_wise on %s: got %q", z, got)
		}
	}
}

func TestFanControlSensorFailureFailsSafeToStepWiseAndMaxState(t *testing.T) {
	m := newMockThermalSys(t, true)
	// Simulate both cpu-thermal and gpu-thermal unreadable/empty (e.g. RK3288 TSADC fault).
	if err := os.WriteFile(filepath.Join(m.cpuZone, "temp"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(m.gpuZone, "temp")); err != nil {
		t.Fatal(err)
	}
	// Pre-set zones to user_space and fan to 0 to prove fail-safe restores step_wise AND maxState (6).
	_ = os.WriteFile(filepath.Join(m.cpuZone, "policy"), []byte("user_space\n"), 0o644)
	_ = os.WriteFile(filepath.Join(m.gpuZone, "policy"), []byte("user_space\n"), 0o644)
	_ = os.WriteFile(filepath.Join(m.coolingDir, "cur_state"), []byte("0\n"), 0o644)

	for _, mode := range []string{"cool", "quiet"} {
		fc := newFanController(m.root, func() string { return mode })
		fc.step()
		if got := readTrimmedFile(filepath.Join(m.coolingDir, "cur_state")); got != "6" {
			t.Fatalf("%s sensor fault drove cur_state=%q, want 6 (never 0!)", mode, got)
		}
		for _, z := range []string{m.cpuZone, m.gpuZone} {
			if got := readTrimmedFile(filepath.Join(z, "policy")); got != "step_wise" {
				t.Fatalf("%s sensor fault left %s policy=%q, want step_wise", mode, z, got)
			}
		}
		avail, tempValid, _, _, _, _, _ := fc.snapshot(mode)
		if !avail || tempValid {
			t.Fatalf("%s snapshot avail=%v tempValid=%v, want true/false", mode, avail, tempValid)
		}
	}
}

func TestFanControlHwmonPWMEnableAndNonSixMaxStateHysteresis(t *testing.T) {
	m := newMockThermalSys(t, false)
	pwmPath := filepath.Join(m.root, "class", "hwmon", "hwmon0", "pwm1")
	enablePath := filepath.Join(m.root, "class", "hwmon", "hwmon0", "pwm1_enable")
	if err := os.MkdirAll(filepath.Dir(pwmPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pwmPath, []byte("77\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Start with custom automatic mode "3" to verify original value restoration.
	if err := os.WriteFile(enablePath, []byte("3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mode := "cool"
	m.setTemps(t, 70000, 60000)
	fc := newFanController(m.root, func() string { return mode })
	fc.step()
	if got := readTrimmedFile(enablePath); got != "1" {
		t.Fatalf("hwmon manual mode did not set pwm1_enable=1, got %q", got)
	}
	mode = "auto"
	fc.step()
	if got := readTrimmedFile(enablePath); got != "3" {
		t.Fatalf("auto mode did not restore original pwm1_enable=3, got %q", got)
	}
	// Back to manual, then Close() must restore original pwm1_enable too.
	mode = "max"
	fc.step()
	if got := readTrimmedFile(enablePath); got != "1" {
		t.Fatalf("max mode did not set pwm1_enable=1, got %q", got)
	}
	fc.Close()
	if got := readTrimmedFile(enablePath); got != "3" {
		t.Fatalf("Close() did not restore pwm1_enable=3, got %q", got)
	}

	// Non-6 maxState (10): quiet @ 86 C hits 85 C safety floor -> state 9.
	// Dropping to 84.5 C (within 3 C of 85 C) MUST hold state 9 (no oscillation!),
	// and dropping to 82.0 C steps down cleanly to state 5.
	st86 := computeFanTargetState("quiet", 86.0, 0, false, 10)
	if st86 != 9 {
		t.Fatalf("quiet @ 86C maxState=10 = %d, want 9", st86)
	}
	st845 := computeFanTargetState("quiet", 84.5, st86, true, 10)
	if st845 != 9 {
		t.Fatalf("quiet hysteresis @ 84.5C maxState=10 = %d, want 9 (must not oscillate)", st845)
	}
	st82 := computeFanTargetState("quiet", 82.0, st845, true, 10)
	if st82 != 5 {
		t.Fatalf("quiet step-down @ 82.0C maxState=10 = %d, want 5", st82)
	}

	// Multi-step temp drop in cool (maxState=6): curState=4 (@ 73 C) drops to 64 C ->
	// must hold intermediate state 3 (64 > 65-3=62), not drop straight to 2!
	stMulti := computeFanTargetState("cool", 64.0, 4, true, 6)
	if stMulti != 3 {
		t.Fatalf("cool multi-step drop 4 -> @64C = %d, want 3", stMulti)
	}
}

func TestFanControlSafeModeForcesAutoAndHoldsStepWise(t *testing.T) {
	m := newMockThermalSys(t, true)
	oldSys := thermalSysRoot
	oldRunSafe := safeModeRunDir
	thermalSysRoot = m.root
	runSafe := t.TempDir()
	safeModeRunDir = runSafe
	t.Cleanup(func() {
		thermalSysRoot = oldSys
		safeModeRunDir = oldRunSafe
	})

	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("fan_mode=cool\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()

	// Normal mode: cool drives user_space.
	m.setTemps(t, 70000, 60000)
	s.fan.step()
	if got := readTrimmedFile(filepath.Join(m.cpuZone, "policy")); got != "user_space" {
		t.Fatalf("normal cool policy = %q, want user_space", got)
	}

	// Safe-mode marker in UIDir -> forces auto and restores step_wise!
	uiSafe := filepath.Join(uiDir, "safe-mode")
	if err := os.WriteFile(uiSafe, []byte("crash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.fan.step()
	if got := readTrimmedFile(filepath.Join(m.cpuZone, "policy")); got != "step_wise" {
		t.Fatalf("UIDir safe-mode policy = %q, want step_wise", got)
	}
	if snap := s.thermalHealthSnapshot(); snap.FanMode != "auto" {
		t.Fatalf("UIDir safe-mode snapshot FanMode = %q, want auto", snap.FanMode)
	}
	_ = os.Remove(uiSafe)

	// Re-enter user_space, then test /run/enginex/ui/safe-mode marker.
	s.fan.step()
	if got := readTrimmedFile(filepath.Join(m.cpuZone, "policy")); got != "user_space" {
		t.Fatalf("after removing UIDir safe-mode policy = %q, want user_space", got)
	}
	if err := os.WriteFile(filepath.Join(runSafe, "safe-mode"), []byte("guard\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.fan.step()
	if got := readTrimmedFile(filepath.Join(m.cpuZone, "policy")); got != "step_wise" {
		t.Fatalf("runDir safe-mode policy = %q, want step_wise", got)
	}
	if snap := s.thermalHealthSnapshot(); snap.FanMode != "auto" {
		t.Fatalf("runDir safe-mode snapshot FanMode = %q, want auto", snap.FanMode)
	}
}

func TestFanControlSkipsRedundantWritesAndBoostPreCools(t *testing.T) {
	m := newMockThermalSys(t, true)
	mode := "cool"
	tier := "idle"
	fc := newFanController(m.root, func() string { return mode })
	fc.mu.Lock()
	fc.getSchedTier = func() string { return tier }
	fc.mu.Unlock()

	curStatePath := filepath.Join(m.coolingDir, "cur_state")
	// 1. At 52 C under cool+idle, target state is 1 (50 C step).
	m.setTemps(t, 52000, 48000)
	fc.step()
	if got := readTrimmedFile(curStatePath); got != "1" {
		t.Fatalf("cool+idle @ 52C cur_state = %q, want 1", got)
	}
	if st := fanPollInterval(mode, tier, 52.0, true); st != fanControlInterval {
		t.Fatalf("cool+idle poll = %v, want %v", st, fanControlInterval)
	}

	// Sentinel in cur_state proves repeat step() at unchanged state skips redundant sysfs write.
	if err := os.WriteFile(curStatePath, []byte("99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fc.step()
	if got := readTrimmedFile(curStatePath); got != "99" {
		t.Fatalf("repeat step rewrote unchanged fan state (got %q, want untouched sentinel 99)", got)
	}

	// 2. Switching scheduler to boost pre-cools (+6 C lead): 52 C evaluates as 58 C -> state 2 and 1.5s poll!
	tier = "boost"
	fc.step()
	if got := readTrimmedFile(curStatePath); got != "2" {
		t.Fatalf("cool+boost @ 52C cur_state = %q, want 2", got)
	}
	if st := fanPollInterval(mode, tier, 52.0, true); st != fanControlHotInterval {
		t.Fatalf("cool+boost poll = %v, want %v", st, fanControlHotInterval)
	}
	if st := fanPollInterval("quiet", "idle", 52.0, true); st != fanControlQuietInterval {
		t.Fatalf("quiet+idle poll = %v, want %v", st, fanControlQuietInterval)
	}
}
