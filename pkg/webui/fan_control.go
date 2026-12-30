package webui

import (
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// thermalSysRoot is overridable in tests so fan control and thermal telemetry
// run deterministically against a temp mock /sys hierarchy.
var (
	thermalSysRoot = "/sys"
	safeModeRunDir = "/run/enginex/ui"
)

// Verified PRIME 4+ (rk3288-az01-jc11s.dtb) pwm-fan cooling-levels for states 0..6.
var jc11sFanPWMLevels = [7]int{0, 77, 95, 109, 125, 157, 255}

const (
	fanControlInterval      = 3 * time.Second
	fanControlHotInterval   = 1500 * time.Millisecond
	fanControlQuietInterval = 4 * time.Second
	fanHysteresisC          = 3.0
	fanBoostLeadTempC       = 6.0
	fanBoostPreCoolMinTempC = 48.0
	fanAdaptiveHotTempC     = 74.0
	fanSafetyWarnTempC      = 85.0
	fanSafetyCritTempC      = 90.0
	fanDefaultMaxState      = 6
)

type fanCurvePoint struct {
	tempC float64
	state int
}

// Step thresholds for PRIME 4+ 0..6 pwm-fan states (scaled proportionally if maxState != 6).
var (
	fanCurveCool = []fanCurvePoint{
		{50, 1},
		{58, 2},
		{65, 3},
		{72, 4},
		{78, 5},
		{85, 6},
	}
	fanCurveQuiet = []fanCurvePoint{
		{62, 1},
		{70, 2},
		{77, 3},
		{85, 5},
		{90, 6},
	}
)

// ThermalHealthSnapshot is returned by GET /api/thermal, GET /v1/enginex/thermal,
// GET /api/system/health, and GET /v1/enginex/system/health.
type ThermalHealthSnapshot struct {
	Available     bool    `json:"available"`
	TempValid     bool    `json:"tempValid"`
	FanMode       string  `json:"fanMode"`
	CPUTempC      float64 `json:"cpuTempC"`
	GPUTempC      float64 `json:"gpuTempC"`
	FanState      int     `json:"fanState"`
	FanMaxState   int     `json:"fanMaxState"`
	FanPercent    int     `json:"fanPercent"`
	PerfProfile   string  `json:"perfProfile"`
	AutoGC        bool    `json:"autoGc"`
	AutoSched     bool    `json:"autoSched"`
	SchedTier     string  `json:"schedTier,omitempty"`
	SliceQuotaPct int     `json:"sliceQuotaPct,omitempty"`
	MemTotalMB    int     `json:"memTotalMB"`
	MemAvailMB    int     `json:"memAvailMB"`
	MemUsedPct    int     `json:"memUsedPct"`
	GoHeapMB      int     `json:"goHeapMB"`
	LastReclaimAt int64   `json:"lastReclaimAt,omitempty"`
	ReclaimCount  int64   `json:"reclaimCount"`
}

type thermalHardware struct {
	cpuZone     string
	gpuZone     string
	extraZones  []string
	coolingDir  string // /sys/class/thermal/cooling_device* with type == "pwm-fan"
	hwmonPWM    string // optional fallback /sys/class/hwmon/hwmon*/pwm1
	hwmonEnable string // optional sibling /sys/class/hwmon/hwmon*/pwm1_enable
	maxState    int
	available   bool
}

type fanController struct {
	mu               sync.Mutex
	sysRoot          string
	hw               thermalHardware
	getMode          func() string
	getSchedTier     func() string
	curState         int
	hasState         bool
	lastMode         string
	lastWrittenState int
	hasWrittenState  bool
	nextPoll         time.Duration
	userMode         bool // true when we have switched thermal zones to user_space
	pwmManual        bool // true when we have switched hwmon pwm1_enable to 1 (manual)
	origPWMEnable    string
	interval         time.Duration
	wake             chan struct{}
	stop             chan struct{}
	stopOnce         sync.Once
	started          bool
	wg               sync.WaitGroup
}

func readTrimmedFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func discoverThermalHardware(sysRoot string) thermalHardware {
	hw := thermalHardware{maxState: fanDefaultMaxState}
	if sysRoot == "" {
		return hw
	}
	zones, _ := filepath.Glob(filepath.Join(sysRoot, "class", "thermal", "thermal_zone*"))
	slices.Sort(zones)
	for _, z := range zones {
		typ := strings.ToLower(readTrimmedFile(filepath.Join(z, "type")))
		if typ == "" || typ == "reserve-thermal" {
			// rk3288-az01-jc11s thermal_zone0 is reserve-thermal; never read or steer it.
			continue
		}
		switch typ {
		case "cpu-thermal":
			if hw.cpuZone == "" {
				hw.cpuZone = z
			}
		case "gpu-thermal":
			if hw.gpuZone == "" {
				hw.gpuZone = z
			}
		default:
			hw.extraZones = append(hw.extraZones, z)
		}
	}

	coolers, _ := filepath.Glob(filepath.Join(sysRoot, "class", "thermal", "cooling_device*"))
	slices.Sort(coolers)
	for _, c := range coolers {
		if strings.ToLower(readTrimmedFile(filepath.Join(c, "type"))) == "pwm-fan" {
			hw.coolingDir = c
			if ms, err := strconv.Atoi(readTrimmedFile(filepath.Join(c, "max_state"))); err == nil && ms > 0 {
				hw.maxState = ms
			}
			break
		}
	}

	pwms, _ := filepath.Glob(filepath.Join(sysRoot, "class", "hwmon", "hwmon*", "pwm1"))
	slices.Sort(pwms)
	for _, p := range pwms {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			hw.hwmonPWM = p
			en := filepath.Join(filepath.Dir(p), "pwm1_enable")
			if est, eerr := os.Stat(en); eerr == nil && !est.IsDir() {
				hw.hwmonEnable = en
			}
			break
		}
	}

	hw.available = hw.coolingDir != "" || hw.hwmonPWM != ""
	return hw
}

func readZoneTempC(zoneDir string) (float64, bool) {
	if zoneDir == "" {
		return 0, false
	}
	raw := readTrimmedFile(filepath.Join(zoneDir, "temp"))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	// Linux thermal sysfs reports millidegrees Celsius (e.g. 52300 == 52.3 C).
	if math.Abs(n) > 1000 {
		n /= 1000.0
	}
	return math.Round(n*10) / 10, true
}

func fanStatePercent(state, maxState int) int {
	if maxState <= 0 || state <= 0 {
		return 0
	}
	if state >= maxState {
		return 100
	}
	if maxState == fanDefaultMaxState && state < len(jc11sFanPWMLevels) {
		return int(math.Round(float64(jc11sFanPWMLevels[state]) * 100.0 / 255.0))
	}
	return int(math.Round(float64(state) * 100.0 / float64(maxState)))
}

func fanStateToPWM(state, maxState int) int {
	if maxState <= 0 || state <= 0 {
		return 0
	}
	if state >= maxState {
		return 255
	}
	if maxState == fanDefaultMaxState && state < len(jc11sFanPWMLevels) {
		return jc11sFanPWMLevels[state]
	}
	return int(math.Round(float64(state) * 255.0 / float64(maxState)))
}

func scaleCurveState(state, maxState int) int {
	if maxState <= 0 {
		return 0
	}
	if maxState == fanDefaultMaxState {
		return min(max(state, 0), maxState)
	}
	if state <= 0 {
		return 0
	}
	if state >= fanDefaultMaxState {
		return maxState
	}
	scaled := int(math.Round(float64(state) * float64(maxState) / float64(fanDefaultMaxState)))
	return min(max(scaled, 1), maxState)
}

// effectiveFanCurve scales curve steps proportionally to maxState and appends
// the 85 C / 90 C thermal safety floors so both upward transitions and step-down
// hysteresis evaluate them consistently without oscillating around 85 C / 90 C.
func effectiveFanCurve(curve []fanCurvePoint, maxState int) []fanCurvePoint {
	eff := make([]fanCurvePoint, 0, len(curve)+2)
	for _, pt := range curve {
		eff = append(eff, fanCurvePoint{
			tempC: pt.tempC,
			state: scaleCurveState(pt.state, maxState),
		})
	}
	eff = append(eff,
		fanCurvePoint{tempC: fanSafetyWarnTempC, state: max(maxState-1, 1)},
		fanCurvePoint{tempC: fanSafetyCritTempC, state: maxState},
	)
	return eff
}

func evalCurveWithHysteresis(curve []fanCurvePoint, tempC float64, curState int, hasState bool, maxState int) int {
	eff := effectiveFanCurve(curve, maxState)
	upState := 0
	for _, pt := range eff {
		if tempC >= pt.tempC && pt.state > upState {
			upState = pt.state
		}
	}
	if !hasState || upState >= curState {
		return min(max(upState, 0), maxState)
	}
	// Step-down hysteresis: evaluate across every intermediate/current state
	// target < s <= curState (including 85 C / 90 C safety floors) so multi-step
	// drops and non-6 maxState coolers never oscillate.
	holdState := upState
	for _, pt := range eff {
		if pt.state > upState && pt.state <= curState && tempC > pt.tempC-fanHysteresisC {
			if pt.state > holdState {
				holdState = pt.state
			}
		}
	}
	return min(max(holdState, 0), curState)
}

// computeFanTargetState computes the safe cooling state 0..maxState with 3 C
// step-down hysteresis and unconditional >=85 C / >=90 C thermal safety overrides.
func computeFanTargetState(mode string, tempC float64, curState int, hasState bool, maxState int) int {
	return computeFanTargetStateWithSched(mode, "", tempC, curState, hasState, maxState)
}

func computeFanTargetStateWithSched(mode, schedTier string, tempC float64, curState int, hasState bool, maxState int) int {
	if maxState <= 0 {
		maxState = fanDefaultMaxState
	}
	var target int
	switch mode {
	case "max":
		target = maxState
	case "cool":
		evalTemp := tempC
		if schedTier == "boost" && tempC >= fanBoostPreCoolMinTempC {
			evalTemp = tempC + fanBoostLeadTempC
		}
		target = evalCurveWithHysteresis(fanCurveCool, evalTemp, curState, hasState, maxState)
	case "quiet":
		target = evalCurveWithHysteresis(fanCurveQuiet, tempC, curState, hasState, maxState)
	default:
		return 0
	}
	// Unconditional hardware thermal safety override regardless of profile or hysteresis.
	if tempC >= fanSafetyCritTempC {
		target = maxState
	} else if tempC >= fanSafetyWarnTempC {
		minSafe := max(maxState-1, 1)
		if target < minSafe {
			target = minSafe
		}
	}
	return min(max(target, 0), maxState)
}

func fanPollInterval(mode, schedTier string, maxC float64, tempValid bool) time.Duration {
	if !tempValid || mode == "max" || schedTier == "boost" || maxC >= fanAdaptiveHotTempC {
		return fanControlHotInterval
	}
	if mode == "cool" {
		return fanControlInterval
	}
	return fanControlQuietInterval
}

func newFanController(sysRoot string, getMode func() string) *fanController {
	return &fanController{
		sysRoot:  sysRoot,
		hw:       discoverThermalHardware(sysRoot),
		getMode:  getMode,
		interval: fanControlInterval,
		nextPoll: fanControlInterval,
		wake:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
	}
}

func (fc *fanController) controlZones() []string {
	var zones []string
	if fc.hw.cpuZone != "" {
		zones = append(zones, fc.hw.cpuZone)
	}
	if fc.hw.gpuZone != "" {
		zones = append(zones, fc.hw.gpuZone)
	}
	zones = append(zones, fc.hw.extraZones...)
	return zones
}

// setZonesPolicy writes ONLY "step_wise" or "user_space" to non-reserve thermal zone
// policy files. It NEVER writes "disabled" to thermal_zone*/mode so kernel cpu_crit
// (113 C) hardware shutdown protection always remains active.
func (fc *fanController) setZonesPolicy(policy string) {
	if policy != "step_wise" && policy != "user_space" {
		return
	}
	for _, z := range fc.controlZones() {
		p := filepath.Join(z, "policy")
		if readTrimmedFile(p) == policy {
			continue
		}
		_ = os.WriteFile(p, []byte(policy+"\n"), 0o644)
	}
}

// setHwmonManual switches hwmon pwm1_enable to manual ("1") when driving hwmonPWM
// directly and restores the original setting (defaulting to "2" automatic) on auto/Close().
func (fc *fanController) setHwmonManual(manual bool) {
	if fc.hw.coolingDir != "" || fc.hw.hwmonEnable == "" {
		return
	}
	if manual {
		if !fc.pwmManual {
			orig := readTrimmedFile(fc.hw.hwmonEnable)
			if orig == "" || orig == "1" {
				orig = "2"
			}
			fc.origPWMEnable = orig
		}
		if readTrimmedFile(fc.hw.hwmonEnable) != "1" {
			_ = os.WriteFile(fc.hw.hwmonEnable, []byte("1\n"), 0o644)
		}
		fc.pwmManual = true
		return
	}
	restore := fc.origPWMEnable
	if restore == "" {
		restore = "2"
	}
	if fc.pwmManual || readTrimmedFile(fc.hw.hwmonEnable) == "1" {
		_ = os.WriteFile(fc.hw.hwmonEnable, []byte(restore+"\n"), 0o644)
	}
	fc.pwmManual = false
}

func (fc *fanController) writeFanState(state int) {
	if fc.hasWrittenState && fc.lastWrittenState == state {
		return
	}
	if fc.hw.coolingDir != "" {
		if err := os.WriteFile(filepath.Join(fc.hw.coolingDir, "cur_state"), []byte(strconv.Itoa(state)+"\n"), 0o644); err == nil {
			fc.lastWrittenState = state
			fc.hasWrittenState = true
		}
		return
	}
	if fc.hw.hwmonPWM != "" {
		if err := os.WriteFile(fc.hw.hwmonPWM, []byte(strconv.Itoa(fanStateToPWM(state, fc.hw.maxState))+"\n"), 0o644); err == nil {
			fc.lastWrittenState = state
			fc.hasWrittenState = true
		}
	}
}

func (fc *fanController) readLiveFanState() (state int, pct int) {
	if fc.hw.coolingDir != "" {
		if n, err := strconv.Atoi(readTrimmedFile(filepath.Join(fc.hw.coolingDir, "cur_state"))); err == nil && n >= 0 {
			state = min(n, fc.hw.maxState)
			return state, fanStatePercent(state, fc.hw.maxState)
		}
	}
	if fc.hw.hwmonPWM != "" {
		if pwm, err := strconv.Atoi(readTrimmedFile(fc.hw.hwmonPWM)); err == nil && pwm >= 0 {
			if pwm > 255 {
				pwm = 255
			}
			pct = int(math.Round(float64(pwm) * 100.0 / 255.0))
			if fc.hw.maxState > 0 {
				state = int(math.Round(float64(pwm) * float64(fc.hw.maxState) / 255.0))
			}
			return state, pct
		}
	}
	return 0, 0
}

func (fc *fanController) readTemps() (cpuC, gpuC, maxC float64, valid bool) {
	var okCPU, okGPU bool
	cpuC, okCPU = readZoneTempC(fc.hw.cpuZone)
	gpuC, okGPU = readZoneTempC(fc.hw.gpuZone)
	switch {
	case okCPU && okGPU:
		maxC = max(cpuC, gpuC)
		valid = true
	case okCPU:
		maxC = cpuC
		valid = true
	case okGPU:
		maxC = gpuC
		valid = true
	default:
		for _, z := range fc.hw.extraZones {
			if t, ok := readZoneTempC(z); ok {
				if !valid || t > maxC {
					maxC = t
					valid = true
				}
			}
		}
	}
	return cpuC, gpuC, maxC, valid
}

// schedulerTemp needs no fan tachometer/state read. Use readTemps' maximum
// directly: when the named zones are missing, only the fallback zones have a
// reading, so max(cpuC, gpuC) would miss a real thermal clamp.
func (fc *fanController) schedulerTemp() (float64, bool) {
	if fc == nil {
		return 0, false
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	_, _, maxC, valid := fc.readTemps()
	return maxC, valid
}

// step runs one control cycle (safe to call directly in unit tests).
func (fc *fanController) step() {
	fc.mu.Lock()
	available := fc.hw.available
	getMode := fc.getMode
	getSchedTier := fc.getSchedTier
	fc.mu.Unlock()
	if !available {
		return
	}

	mode := "auto"
	if getMode != nil {
		if m := getMode(); slices.Contains(uiFanModes, m) {
			mode = m
		}
	}
	schedTier := ""
	// Auto and Max never evaluate a fan curve or need a second settings read.
	if getSchedTier != nil && (mode == "cool" || mode == "quiet") {
		schedTier = getSchedTier()
	}

	fc.mu.Lock()
	defer fc.mu.Unlock()
	if !fc.hw.available {
		return
	}
	if mode != fc.lastMode {
		fc.hasState = false
		fc.lastMode = mode
	}
	if mode == "auto" {
		// Ensure zones are on step_wise (even if left in user_space from a prior run)
		// and restore hwmon pwm1_enable to its original automatic mode.
		fc.setZonesPolicy("step_wise")
		fc.setHwmonManual(false)
		fc.userMode = false
		fc.hasState = false
		fc.hasWrittenState = false
		fc.nextPoll = fanControlQuietInterval
		return
	}
	if mode == "max" {
		fc.setZonesPolicy("user_space")
		fc.setHwmonManual(true)
		fc.userMode = true
		fc.curState = fc.hw.maxState
		fc.hasState = true
		fc.writeFanState(fc.hw.maxState)
		fc.nextPoll = fanControlHotInterval
		return
	}
	// cool / quiet require at least one valid thermal sensor reading. Whenever no
	// sensor reads validly, fail safe immediately: restore step_wise on all zones
	// and drive the fan to maxState (never 0!).
	_, _, maxC, valid := fc.readTemps()
	if !valid {
		fc.setZonesPolicy("step_wise")
		fc.userMode = false
		fc.setHwmonManual(true)
		fc.curState = fc.hw.maxState
		fc.hasState = true
		fc.writeFanState(fc.hw.maxState)
		fc.nextPoll = fanControlHotInterval
		return
	}
	fc.setZonesPolicy("user_space")
	fc.setHwmonManual(true)
	fc.userMode = true
	target := computeFanTargetStateWithSched(mode, schedTier, maxC, fc.curState, fc.hasState, fc.hw.maxState)
	fc.curState = target
	fc.hasState = true
	fc.writeFanState(target)
	fc.nextPoll = fanPollInterval(mode, schedTier, maxC, true)
}

func (fc *fanController) currentPollInterval(fallback time.Duration) time.Duration {
	fc.mu.Lock()
	next := fc.nextPoll
	override := fc.interval
	fc.mu.Unlock()
	if override > 0 && override != fanControlInterval {
		return override
	}
	if next > 0 {
		return next
	}
	return fallback
}

func (fc *fanController) start() {
	fc.mu.Lock()
	if fc.started || !fc.hw.available {
		fc.mu.Unlock()
		return
	}
	fc.started = true
	interval := fc.interval
	if interval <= 0 {
		interval = fanControlInterval
	}
	fc.wg.Add(1)
	fc.mu.Unlock()

	go func() {
		defer fc.wg.Done()
		fc.step()
		curPoll := fc.currentPollInterval(interval)
		tk := time.NewTicker(curPoll)
		defer tk.Stop()
		syncTicker := func() {
			if next := fc.currentPollInterval(interval); next != curPoll && next > 0 {
				curPoll = next
				tk.Reset(curPoll)
			}
		}
		for {
			select {
			case <-fc.stop:
				return
			case <-fc.wake:
				fc.step()
				syncTicker()
			case <-tk.C:
				fc.step()
				syncTicker()
			}
		}
	}()
}

func (fc *fanController) notify() {
	if fc == nil {
		return
	}
	select {
	case fc.wake <- struct{}{}:
	default:
	}
}

func (fc *fanController) Close() {
	if fc == nil {
		return
	}
	fc.stopOnce.Do(func() { close(fc.stop) })
	fc.wg.Wait()
	fc.mu.Lock()
	if fc.hw.available {
		fc.setZonesPolicy("step_wise")
		fc.setHwmonManual(false)
		fc.userMode = false
		fc.hasWrittenState = false
	}
	fc.mu.Unlock()
}

func (fc *fanController) snapshot(mode string) (available, tempValid bool, cpuC, gpuC float64, state, maxState, pct int) {
	if fc == nil {
		return false, false, 0, 0, 0, fanDefaultMaxState, 0
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	cpuC, gpuC, _, tempValid = fc.readTemps()
	state, pct = fc.readLiveFanState()
	return fc.hw.available, tempValid, cpuC, gpuC, state, fc.hw.maxState, pct
}

func (s *Server) inSafeMode() bool {
	if s == nil {
		return false
	}
	if bootMarker(s.uiDir(), "safe-mode") {
		return true
	}
	if safeModeRunDir != "" && safeModeRunDir != s.uiDir() {
		_, err := os.Lstat(filepath.Join(safeModeRunDir, "safe-mode"))
		if !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func (s *Server) notifyFanMode() {
	if s.fan != nil {
		s.fan.notify()
	}
}

func (s *Server) thermalHealthSnapshot() ThermalHealthSnapshot {
	s.uiMu.Lock()
	v := s.loadRuntimeTuning()
	s.uiMu.Unlock()

	fanMode := v.FanMode
	safeMode := s.inSafeMode()
	if safeMode {
		fanMode = "auto"
	}
	avail, tempValid, cpuC, gpuC, state, maxState, pct := s.fan.snapshot(fanMode)
	mem := s.reclaim.memorySnapshot()
	schedTier, sliceQuota, _ := s.sched.snapshot(v.PerfProfile, v.AutoSched, safeMode)
	return ThermalHealthSnapshot{
		Available:     avail,
		TempValid:     tempValid,
		FanMode:       fanMode,
		CPUTempC:      cpuC,
		GPUTempC:      gpuC,
		FanState:      state,
		FanMaxState:   maxState,
		FanPercent:    pct,
		PerfProfile:   v.PerfProfile,
		AutoGC:        v.AutoGC,
		AutoSched:     v.AutoSched,
		SchedTier:     schedTier,
		SliceQuotaPct: sliceQuota,
		MemTotalMB:    mem.MemTotalMB,
		MemAvailMB:    mem.MemAvailMB,
		MemUsedPct:    mem.MemUsedPct,
		GoHeapMB:      mem.GoHeapMB,
		LastReclaimAt: mem.LastReclaimAt,
		ReclaimCount:  mem.ReclaimCount,
	}
}

func (s *Server) handleThermalGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, s.thermalHealthSnapshot())
}
