// Package usb4ch implements the EngineX Official Mod for exporting dual-layer
// SC5000 audio (Layer A + Layer B) as an 8-channel, 48 kHz, packed 24-bit
// (S24_3LE) USB audio stream to the MixerX-450 (Pioneer DJM-450 USB 4-track
// mode 102) rear USB-B port in exact group order: Left A, Right A, Left B, Right B.
package usb4ch

import (
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

type object = map[string]any

const (
	RoleAuto        = "auto"
	RoleLeftHost    = "left-host"
	RoleRightHost   = "right-host"
	RoleRightSender = "right-sender"
	RoleLeftSender  = "left-sender"

	RightSourceLANPeer    = "lan-peer"
	RightSourceUSBCapture = "usb-capture"
	RightSourceOff        = "off"

	LinkModeAuto     = "auto"
	LinkModeEthernet = "ethernet"
	LinkModeWiFi     = "wifi"
)

type savedConfig struct {
	Enabled       bool   `json:"enabled"`
	Role          string `json:"role"`
	RightSource   string `json:"rightSource"`
	LinkMode      string `json:"linkMode,omitempty"`
	MixerDevice   string `json:"mixerDevice"`
	CaptureDevice string `json:"captureDevice"`
	PeerHost      string `json:"peerHost"`
	TestTone      string `json:"testTone"`
}

type mixerMod struct {
	env modkit.Env

	mu            sync.Mutex
	lifecycle     sync.Mutex
	enabled       bool
	role          string
	rightSource   string
	linkMode      string
	mixerDevice   string
	captureDevice string
	peerHost      string
	testTone      string

	// Live telemetry (updated by workers, read by Status).
	mixerConnected bool
	mixerCard      int
	mixerName      string
	mixerUSBID     string
	mixerFormat    string
	periodFrames   int
	bufferFrames   int
	mixerErr       string

	rightConnected bool
	rightPeerAddr  string
	rightTransport string
	rightCapName   string
	rightErr       string
	rightFill      float64
	rightDriftPPM  float64
	leftFill       float64
	leftDriftPPM   float64

	tap4Status        Tap4Status
	activeToneChannel string
	devices           []PCMDevice
	activeRole        string
	activeHost        bool
	hostSide          string

	framesWritten atomic.Uint64
	mixerXruns    atomic.Uint64
	mixerActive   atomic.Bool
	rightPackets  atomic.Uint64
	rightLost     atomic.Uint64
	rightTxPkts   atomic.Uint64
	rightLastRxNs atomic.Int64
	rightLastTxNs atomic.Int64
	testToneState atomic.Value // string
	linkModeState atomic.Value // string

	// Peak meters (linear 0..1 encoded as uint32 bits) for [LeftA, RightA, LeftB, RightB].
	meterBits [4]atomic.Uint32

	leftQueue  *DriftQueue
	rightQueue *DriftQueue
	quantize   *quantizeController

	stop chan struct{}
	done chan struct{}

	// Hooks for unit testing without real ALSA/SHM/network hardware.
	tap4Path          string
	webUIURL          string
	quantizeTarget    string
	quantizeLANPort   int
	autoProbeInterval time.Duration
	readDeckSide      func() string
	clockPollFunc     func() *engineClockDeck
	discoverDevices   func() []PCMDevice
	openPlaybackFunc  func(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (*PCMStream, error)
	openCaptureFunc   func(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (*PCMStream, error)
}

// New constructs the usb-4ch-mixer Mod feature and restores its saved enabled state.
func New(env modkit.Env) (modkit.Feature, error) {
	boostProcessNice(-15)
	f, err := newMixerMod(env)
	if err != nil {
		return nil, err
	}
	f.lifecycle.Lock()
	f.mu.Lock()
	if f.enabled {
		f.startLocked()
	}
	f.mu.Unlock()
	f.lifecycle.Unlock()
	return f, nil
}

func newMixerMod(env modkit.Env) (*mixerMod, error) {
	if err := os.MkdirAll(env.State, 0o755); err != nil {
		return nil, err
	}
	f := &mixerMod{
		env:               env,
		role:              RoleAuto,
		rightSource:       RightSourceLANPeer,
		linkMode:          LinkModeAuto,
		mixerDevice:       "auto",
		captureDevice:     "auto",
		testTone:          "off",
		mixerCard:         -1,
		activeToneChannel: "off",
		activeRole:        "standby",
		leftQueue:         NewDriftQueue(driftTargetFill),
		rightQueue:        NewDriftQueue(driftTargetFillEthernet),
		tap4Path:          tap4DefaultPath,
		webUIURL:          envEngineWebUIURL(),
		quantizeTarget:    envQuantizeTarget(),
		quantizeLANPort:   LANQuantizeMetaPort,
		autoProbeInterval: 1 * time.Second,
		readDeckSide:      detectDeckSide,
		discoverDevices:   DiscoverUSBDevices,
		openPlaybackFunc:  OpenPCMPlayback,
		openCaptureFunc:   OpenPCMCapture,
	}
	f.testToneState.Store("off")
	f.linkModeState.Store(LinkModeAuto)

	var cfg savedConfig
	if modkit.LoadJSON(filepath.Join(env.State, "config.json"), &cfg) == nil {
		f.enabled = cfg.Enabled
		if validRole(cfg.Role) {
			f.role = cfg.Role
		}
		if validRightSource(cfg.RightSource) {
			f.rightSource = cfg.RightSource
		}
		if validLinkMode(cfg.LinkMode) {
			f.linkMode = cfg.LinkMode
			f.linkModeState.Store(cfg.LinkMode)
		}
		if s := strings.TrimSpace(cfg.MixerDevice); s != "" {
			f.mixerDevice = s
		}
		if s := strings.TrimSpace(cfg.CaptureDevice); s != "" {
			f.captureDevice = s
		}
		f.peerHost = strings.TrimSpace(cfg.PeerHost)
		if ValidTestTone(cfg.TestTone) {
			f.testTone = cfg.TestTone
			f.testToneState.Store(cfg.TestTone)
		}
	}
	endpointDoc := fmt.Sprintf("%s (control) · udp://:%d (lan-peer)", f.quantizeTarget, f.quantizeLANPort)
	// Quantize arm state is intentionally never loaded from config.json and always defaults false on process start.
	f.quantize = newQuantizeController(f.role, f.rightSource, endpointDoc, nil)
	f.devices = f.discoverDevices()
	f.probeTap4Locked()
	return f, nil
}

func parseDeckSide(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "24", "42", "2", "4", "right", RoleRightHost, RoleRightSender:
		return "right"
	default:
		return "left"
	}
}

func detectDeckSide() string {
	for _, p := range []string{"/run/enginex-assignments/role", "/run/sc5000-assignments/role"} {
		if b, err := os.ReadFile(p); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				return parseDeckSide(s)
			}
		}
	}
	return "left"
}

func (f *mixerMod) localSide() string {
	if f.readDeckSide != nil {
		if s := f.readDeckSide(); s == "right" || s == "left" {
			return s
		}
	}
	return "left"
}

func (f *mixerMod) effectiveHostLocked() bool {
	if f.role == RoleAuto {
		return f.activeHost
	}
	return f.role == RoleLeftHost || f.role == RoleRightHost
}

func (f *mixerMod) effectiveQuantizeRoleLocked() string {
	if f.effectiveHostLocked() {
		return RoleLeftHost
	}
	return RoleRightSender
}

func (f *mixerMod) currentHostSide() string {
	f.mu.Lock()
	hs := f.hostSide
	f.mu.Unlock()
	if hs == "right" {
		return "right"
	}
	return "left"
}

func (f *mixerMod) usbModeActiveLocked() bool {
	return f.enabled && f.effectiveHostLocked() && f.mixerConnected
}

func validRole(r string) bool {
	return r == RoleAuto || r == RoleLeftHost || r == RoleRightHost || r == RoleRightSender || r == RoleLeftSender
}

func validRightSource(s string) bool {
	return s == RightSourceLANPeer || s == RightSourceUSBCapture || s == RightSourceOff
}

func validLinkMode(m string) bool {
	return m == LinkModeAuto || m == LinkModeEthernet || m == LinkModeWiFi
}

func (f *mixerMod) saveConfigLocked() error {
	return modkit.SaveJSON(filepath.Join(f.env.State, "config.json"), savedConfig{
		Enabled:       f.enabled,
		Role:          f.role,
		RightSource:   f.rightSource,
		LinkMode:      f.linkMode,
		MixerDevice:   f.mixerDevice,
		CaptureDevice: f.captureDevice,
		PeerHost:      f.peerHost,
		TestTone:      f.testTone,
	})
}

func (f *mixerMod) probeTap4Locked() {
	r, err := OpenTap4(f.tap4Path)
	if err != nil {
		f.tap4Status = Tap4Status{
			Available: false,
			Hint:      "4ch Engine SHM tap (/dev/shm/enginex-tap4.shm) not detected; update libengine-ui-hook.so for live Layer A+B export (4-Tone Test works standalone).",
		}
		return
	}
	f.tap4Status = r.Status()
	r.Close()
}

func (f *mixerMod) Status() (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.enabled {
		f.devices = f.discoverDevices()
		f.probeTap4Locked()
	}
	return f.statusLocked(), nil
}

func (f *mixerMod) statusLocked() object {
	nowNs := time.Now().UnixNano()
	isHost := f.effectiveHostLocked()
	rightLive := false
	switch {
	case isHost && f.rightSource == RightSourceLANPeer:
		last := f.rightLastRxNs.Load()
		rightLive = last > 0 && nowNs-last < int64(2*time.Second)
	case isHost && f.rightSource == RightSourceUSBCapture:
		rightLive = f.rightConnected
	case !isHost:
		last := f.rightLastTxNs.Load()
		rightLive = last > 0 && nowNs-last < int64(2*time.Second)
	}

	running := false
	if f.enabled {
		if isHost {
			running = f.mixerConnected
		} else {
			running = rightLive || f.tap4Status.Available
		}
	}

	activeRole := f.activeRole
	if !f.enabled || activeRole == "" {
		if f.role == RoleAuto {
			activeRole = "standby"
		} else {
			activeRole = f.role
		}
	}

	meterObj := func(idx int, label string, freqHz float64) object {
		lin := math.Float32frombits(f.meterBits[idx].Load())
		db := -96.0
		if lin > 1e-5 {
			db = 20.0 * math.Log10(float64(lin))
			if db < -96.0 {
				db = -96.0
			}
		}
		return object{
			"label":  label,
			"freqHz": freqHz,
			"peak":   math.Round(float64(lin)*1000) / 1000,
			"dbfs":   math.Round(db*10) / 10,
		}
	}

	errText := f.mixerErr
	if errText == "" && f.rightErr != "" && (!isHost || f.rightSource != RightSourceOff) {
		errText = f.rightErr
	}

	lOver, lUnder := f.leftQueue.Stats()
	rOver, rUnder := f.rightQueue.Stats()
	alsaAvgFrames := float64(f.bufferFrames) * 0.75
	localLatencyMs := 0.0
	if f.mixerConnected && f.leftFill > 0 {
		localLatencyMs = math.Round(((f.leftFill+alsaAvgFrames)/SampleRate)*10000) / 10
	}
	rightLatencyMs := 0.0
	if f.mixerConnected && rightLive && f.rightFill > 0 {
		wireExtra := 0.35
		if f.rightTransport == "wifi" {
			wireExtra = 4.0
		}
		rightLatencyMs = math.Round((((f.rightFill+alsaAvgFrames)/SampleRate)*1000+wireExtra)*10) / 10
	}
	f.quantize.SetControlContext(f.usbModeActiveLocked(), f.effectiveQuantizeRoleLocked(), f.rightSource)
	qSnap := f.quantize.Snapshot()
	return object{
		"enabled":           f.enabled,
		"running":           running,
		"role":              f.role,
		"activeRole":        activeRole,
		"deckSide":          f.localSide(),
		"hostSide":          f.hostSide,
		"rightSource":       f.rightSource,
		"linkMode":          f.linkMode,
		"mixerDevice":       f.mixerDevice,
		"captureDevice":     f.captureDevice,
		"peerHost":          f.peerHost,
		"testTone":          f.testTone,
		"activeToneChannel": f.activeToneChannel,
		"channelOrder":      []string{"Left A (CH1)", "Right A (CH2)", "Left B (CH3/AUX)", "Right B (CH4/MIC)"},
		"streamFormat":      "8ch · 48 kHz · S24_3LE (packed 24-bit)",
		"mixer": object{
			"connected":     f.mixerConnected,
			"card":          f.mixerCard,
			"name":          f.mixerName,
			"usbId":         f.mixerUSBID,
			"format":        f.mixerFormat,
			"periodFrames":  f.periodFrames,
			"bufferFrames":  f.bufferFrames,
			"xruns":         f.mixerXruns.Load(),
			"framesWritten": f.framesWritten.Load(),
			"error":         f.mixerErr,
		},
		"tap4": f.tap4Status,
		"localClock": object{
			"targetFrames": math.Round(f.leftQueue.TargetFill()*10) / 10,
			"bufferFrames": math.Round(f.leftFill*10) / 10,
			"latencyMs":    localLatencyMs,
			"driftPpm":     math.Round(f.leftDriftPPM*10) / 10,
			"overruns":     lOver,
			"underruns":    lUnder,
		},
		"rightInput": object{
			"mode":         f.rightSource,
			"connected":    rightLive,
			"transport":    f.rightTransport,
			"peerAddr":     f.rightPeerAddr,
			"captureName":  f.rightCapName,
			"packetsRx":    f.rightPackets.Load(),
			"packetsTx":    f.rightTxPkts.Load(),
			"seqLost":      f.rightLost.Load(),
			"targetFrames": math.Round(f.rightQueue.TargetFill()*10) / 10,
			"bufferFrames": math.Round(f.rightFill*10) / 10,
			"latencyMs":    rightLatencyMs,
			"driftPpm":     math.Round(f.rightDriftPPM*10) / 10,
			"overruns":     rOver,
			"underruns":    rUnder,
			"error":        f.rightErr,
		},
		"meters": object{
			"ch1LeftA":  meterObj(0, "CH1 · Left A", FreqLeftA),
			"ch2RightA": meterObj(1, "CH2 · Right A", FreqRightA),
			"ch3LeftB":  meterObj(2, "CH3 · Left B (AUX)", FreqLeftB),
			"ch4RightB": meterObj(3, "CH4 · Right B (MIC)", FreqRightB),
		},
		"quantize": qSnap,
		"devices":  f.devices,
		"error":    errText,
	}
}

func (f *mixerMod) Action(req map[string]any) (any, error) {
	act, _ := req["action"].(string)
	if act == "" {
		return nil, modkit.Bad("missing action")
	}

	f.lifecycle.Lock()
	defer f.lifecycle.Unlock()

	f.mu.Lock()
	restartNeeded := false
	switch act {
	case "enable":
		if !f.enabled {
			f.enabled = true
			restartNeeded = true
		}
	case "disable":
		if f.enabled {
			f.enabled = false
			f.testTone = "off"
			f.testToneState.Store("off")
			f.activeToneChannel = "off"
			restartNeeded = true
		}
	case "set_role":
		r, _ := req["role"].(string)
		if !validRole(r) {
			f.mu.Unlock()
			return nil, modkit.Bad("role must be 'auto', 'left-host', 'right-host', 'right-sender', or 'left-sender'")
		}
		if f.role != r {
			f.role = r
			restartNeeded = f.enabled
		}
	case "set_right_source":
		s, _ := req["rightSource"].(string)
		if !validRightSource(s) {
			f.mu.Unlock()
			return nil, modkit.Bad("rightSource must be 'lan-peer', 'usb-capture', or 'off'")
		}
		if f.rightSource != s {
			f.rightSource = s
			restartNeeded = f.enabled
		}
	case "set_link_mode":
		m, _ := req["linkMode"].(string)
		if !validLinkMode(m) {
			f.mu.Unlock()
			return nil, modkit.Bad("linkMode must be 'auto', 'ethernet', or 'wifi'")
		}
		f.linkMode = m
		f.linkModeState.Store(m)
	case "set_peer_host":
		host, _ := req["peerHost"].(string)
		host = strings.TrimSpace(host)
		if host != "" && net.ParseIP(host) == nil {
			f.mu.Unlock()
			return nil, modkit.Bad("peerHost must be empty (auto-discover) or a valid IPv4 address")
		}
		if f.peerHost != host {
			f.peerHost = host
			restartNeeded = f.enabled && (f.role == RoleRightSender || f.role == RoleLeftSender || f.role == RoleAuto)
		}
	case "set_mixer_device":
		dev, _ := req["device"].(string)
		dev = strings.TrimSpace(dev)
		if dev == "" {
			dev = "auto"
		}
		if dev != "auto" && parseHwCard(dev) < 0 {
			f.mu.Unlock()
			return nil, modkit.Bad("device must be 'auto' or 'hw:<card>,0'")
		}
		if f.mixerDevice != dev {
			f.mixerDevice = dev
			restartNeeded = f.enabled && (f.role == RoleLeftHost || f.role == RoleRightHost || f.role == RoleAuto)
		}
	case "set_capture_device":
		dev, _ := req["device"].(string)
		dev = strings.TrimSpace(dev)
		if dev == "" {
			dev = "auto"
		}
		if dev != "auto" && parseHwCard(dev) < 0 {
			f.mu.Unlock()
			return nil, modkit.Bad("device must be 'auto' or 'hw:<card>,0'")
		}
		if f.captureDevice != dev {
			f.captureDevice = dev
			restartNeeded = f.enabled && (f.role == RoleLeftHost || f.role == RoleRightHost || f.role == RoleAuto) && f.rightSource == RightSourceUSBCapture
		}
	case "set_test_tone":
		mode, _ := req["mode"].(string)
		if !ValidTestTone(mode) {
			f.mu.Unlock()
			return nil, modkit.Bad("mode must be off, all, cycle, ch1, ch2, ch3, or ch4")
		}
		f.testTone = mode
		f.testToneState.Store(mode)
		if mode != "off" && !f.enabled {
			// Starting a test tone enables the stream automatically so a single tap verifies DJM-450.
			f.enabled = true
			restartNeeded = true
		}
		if mode == "off" {
			f.activeToneChannel = "off"
		}
	case "refresh_devices":
		f.devices = f.discoverDevices()
		f.probeTap4Locked()
	case "set_quantize_enabled":
		want, ok := req["enabled"].(bool)
		if !ok {
			f.mu.Unlock()
			return nil, modkit.Bad("enabled must be boolean")
		}
		f.quantize.SetControlContext(f.usbModeActiveLocked(), f.effectiveQuantizeRoleLocked(), f.rightSource)
		if err := f.quantize.SetEnabled(want); err != nil {
			f.mu.Unlock()
			return nil, err
		}
		// Armed state is control-plane only and intentionally never persisted to config.json.
		st := f.statusLocked()
		f.mu.Unlock()
		return st, nil
	default:
		f.mu.Unlock()
		return nil, modkit.Bad("unknown action: %s", act)
	}

	f.quantize.SetControlContext(f.usbModeActiveLocked(), f.effectiveQuantizeRoleLocked(), f.rightSource)
	if err := f.saveConfigLocked(); err != nil {
		f.mu.Unlock()
		return nil, err
	}
	f.mu.Unlock()

	if restartNeeded {
		f.stopWorkers()
		f.mu.Lock()
		if f.enabled {
			f.startLocked()
		}
		f.mu.Unlock()
	}

	f.mu.Lock()
	st := f.statusLocked()
	f.mu.Unlock()
	return st, nil
}

func (f *mixerMod) Close() {
	f.lifecycle.Lock()
	defer f.lifecycle.Unlock()
	f.stopWorkers()
}

func (f *mixerMod) startLocked() {
	if f.stop != nil {
		return
	}
	f.leftQueue.Reset()
	f.rightQueue.Reset()
	f.rightQueue.SetTargetFill(driftTargetFillEthernet)
	f.rightTransport = ""
	f.mixerErr = ""
	f.rightErr = ""
	f.framesWritten.Store(0)
	f.mixerXruns.Store(0)
	f.rightPackets.Store(0)
	f.rightLost.Store(0)
	f.rightTxPkts.Store(0)
	for i := range f.meterBits {
		f.meterBits[i].Store(0)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	f.stop = stop
	f.done = done
	role := f.role
	rightSrc := f.rightSource
	go func() {
		defer close(done)
		switch role {
		case RoleAuto:
			f.runAuto(stop, rightSrc)
		case RoleLeftHost:
			f.runHost(stop, rightSrc, "left", false)
		case RoleRightHost:
			f.runHost(stop, rightSrc, "right", false)
		case RoleLeftSender:
			f.runSender(stop, "left", false)
		default:
			f.runSender(stop, "right", false)
		}
	}()
}

func (f *mixerMod) stopWorkers() {
	f.mu.Lock()
	stop := f.stop
	done := f.done
	f.stop = nil
	f.done = nil
	f.mu.Unlock()

	if stop != nil {
		close(stop)
		<-done
	}
	f.mu.Lock()
	f.mixerConnected = false
	f.rightConnected = false
	f.activeHost = false
	f.hostSide = ""
	f.activeRole = "standby"
	f.activeToneChannel = "off"
	for i := range f.meterBits {
		f.meterBits[i].Store(0)
	}
	f.quantize.SetControlContext(false, f.effectiveQuantizeRoleLocked(), f.rightSource)
	f.mu.Unlock()
}

func (f *mixerMod) setRightErr(msg string) {
	f.mu.Lock()
	f.rightErr = msg
	f.mu.Unlock()
}

func parseHwCard(dev string) int {
	dev = strings.TrimSpace(dev)
	if !strings.HasPrefix(dev, "hw:") {
		return -1
	}
	body := strings.TrimPrefix(dev, "hw:")
	cardPart, _, _ := strings.Cut(body, ",")
	n, err := strconv.Atoi(cardPart)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

func (f *mixerMod) pickMixerDevice() (PCMDevice, bool) {
	devs := f.discoverDevices()
	f.mu.Lock()
	f.devices = devs
	want := f.mixerDevice
	f.mu.Unlock()

	if want != "" && want != "auto" {
		wantCard := parseHwCard(want)
		for _, d := range devs {
			if d.Card == wantCard && d.HasPlayback {
				return d, true
			}
		}
		if wantCard >= 0 {
			return PCMDevice{Card: wantCard, Device: want, Name: want, HasPlayback: true, PlayChans: 8}, true
		}
		return PCMDevice{}, false
	}
	// Prefer Pioneer DJM-450 (2b73:0013), then any 8ch USB playback card.
	for _, d := range devs {
		if d.IsDJM450 && d.HasPlayback {
			return d, true
		}
	}
	for _, d := range devs {
		if d.HasPlayback && d.PlayChans >= 8 {
			return d, true
		}
	}
	return PCMDevice{}, false
}

func (f *mixerMod) pickCaptureDevice(mixerCard int) (PCMDevice, bool) {
	devs := f.discoverDevices()
	f.mu.Lock()
	want := f.captureDevice
	f.mu.Unlock()

	if want != "" && want != "auto" {
		wantCard := parseHwCard(want)
		for _, d := range devs {
			if d.Card == wantCard && d.HasCapture {
				return d, true
			}
		}
		return PCMDevice{}, false
	}
	// Pick any external USB capture card other than the DJM-450 mixer itself; prefer 4ch.
	for _, d := range devs {
		if d.Card != mixerCard && d.HasCapture && d.CapChans >= 4 {
			return d, true
		}
	}
	for _, d := range devs {
		if d.Card != mixerCard && d.HasCapture && d.CapChans >= 2 {
			return d, true
		}
	}
	return PCMDevice{}, false
}

// localTap4Drainer drains local Engine Layer A + Layer B SHM directly on the
// ALSA playback goroutine (zero extra goroutine, zero timer jitter, zero mutex contention).
type localTap4Drainer struct {
	mod         *mixerMod
	reader      *Tap4Reader
	buf         []float32
	lastHB      time.Time
	lastOpenTry time.Time
}

func newLocalTap4Drainer(m *mixerMod) *localTap4Drainer {
	return &localTap4Drainer{
		mod: m,
		buf: make([]float32, 512*4),
	}
}

func (d *localTap4Drainer) Close() {
	if d.reader != nil {
		d.reader.Close()
		d.reader = nil
	}
}

func (d *localTap4Drainer) Disarm() {
	if d.reader != nil {
		d.reader.Disarm()
	}
}

func (d *localTap4Drainer) Drain(now time.Time) {
	if d.reader == nil {
		if !d.lastOpenTry.IsZero() && now.Sub(d.lastOpenTry) < 1*time.Second {
			return
		}
		d.lastOpenTry = now
		r, err := OpenTap4(d.mod.tap4Path)
		if err != nil {
			d.mod.mu.Lock()
			d.mod.tap4Status = Tap4Status{
				Available: false,
				Hint:      "4ch Engine SHM tap not found; update libengine-ui-hook.so (4-Tone Test works without it).",
			}
			d.mod.mu.Unlock()
			return
		}
		d.reader = r
		d.reader.Arm()
		d.lastHB = now
	}
	for {
		n := d.reader.ReadAvailable(d.buf, 512)
		if n <= 0 {
			break
		}
		d.mod.leftQueue.Push(d.buf[:n*4])
		if n < 512 {
			break
		}
	}
	if now.Sub(d.lastHB) >= 400*time.Millisecond {
		d.reader.Heartbeat()
		st := d.reader.Status()
		d.mod.mu.Lock()
		d.mod.tap4Status = st
		d.mod.mu.Unlock()
		d.lastHB = now
		if !st.WriterAlive {
			// Engine restarted and recreated the shm inode: reopen cleanly.
			d.reader.Close()
			d.reader = nil
			d.lastOpenTry = time.Time{}
		}
	}
}

// runUSBCapture reads 4ch (or 2ch) external USB audio into f.rightQueue (strict zero-LAN-PCM path).
func (f *mixerMod) runUSBCapture(stop <-chan struct{}, mixerCard int) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		dev, ok := f.pickCaptureDevice(mixerCard)
		if !ok {
			f.mu.Lock()
			f.rightConnected = false
			f.rightCapName = ""
			f.rightErr = "Waiting for external USB capture device (4ch/2ch) on USB-A..."
			f.mu.Unlock()
			select {
			case <-stop:
				return
			case <-time.After(1 * time.Second):
				continue
			}
		}
		chans := 4
		if dev.CapChans > 0 && dev.CapChans < 4 {
			chans = 2
		}
		stream, err := f.openCaptureFunc(dev.Card, 0, chans, SampleRate, 0, 128, 4)
		if err != nil && chans == 4 {
			chans = 2
			stream, err = f.openCaptureFunc(dev.Card, 0, chans, SampleRate, 0, 128, 4)
		}
		if err != nil {
			f.setRightErr(fmt.Sprintf("open capture %s: %v", dev.Device, err))
			select {
			case <-stop:
				return
			case <-time.After(1 * time.Second):
				continue
			}
		}

		f.rightQueue.SetTargetFill(driftTargetFill)
		f.mu.Lock()
		f.rightConnected = true
		f.rightTransport = "usb-capture"
		f.rightCapName = fmt.Sprintf("%s (%dch %s)", dev.Name, chans, FormatName(stream.Format()))
		f.rightErr = ""
		f.mu.Unlock()

		pFrames := stream.PeriodFrames()
		if pFrames < 32 {
			pFrames = 128
		}
		raw := make([]byte, pFrames*chans*4)
		tmp := make([]float32, pFrames*chans)
		out4 := make([]float32, pFrames*4)

		for {
			n, err := stream.ReadFrames(raw, pFrames, stop)
			if err != nil {
				f.setRightErr("USB capture error: " + err.Error())
				break
			}
			select {
			case <-stop:
				stream.Close()
				return
			default:
			}
			if n <= 0 {
				continue
			}
			switch stream.Format() {
			case sndPcmFormatS24_3LE:
				S24_3LEToFloat32(raw[:n*chans*3], tmp[:n*chans])
			case sndPcmFormatS32LE:
				S32LEToFloat32(raw[:n*chans*4], tmp[:n*chans])
			default:
				S16LEToFloat32(raw[:n*chans*2], tmp[:n*chans])
			}
			if chans == 4 {
				f.rightQueue.Push(tmp[:n*4])
			} else {
				for i := 0; i < n; i++ {
					out4[i*4+0] = tmp[i*2+0]
					out4[i*4+1] = tmp[i*2+1]
					out4[i*4+2] = 0
					out4[i*4+3] = 0
				}
				f.rightQueue.Push(out4[:n*4])
			}
			f.rightPackets.Add(1)
		}
		stream.Close()
		f.mu.Lock()
		f.rightConnected = false
		f.mu.Unlock()
		select {
		case <-stop:
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (f *mixerMod) updateMeters8(buf8 []float32, frames int) {
	var peaks [4]float32
	for i := 0; i < frames; i++ {
		o := i * 8
		for p := 0; p < 4; p++ {
			a := buf8[o+p*2]
			if a < 0 {
				a = -a
			}
			b := buf8[o+p*2+1]
			if b < 0 {
				b = -b
			}
			if a > peaks[p] {
				peaks[p] = a
			}
			if b > peaks[p] {
				peaks[p] = b
			}
		}
	}
	for p := 0; p < 4; p++ {
		prev := math.Float32frombits(f.meterBits[p].Load())
		// Smooth meter decay so UI readouts stay readable.
		v := peaks[p]
		if prev*0.85 > v {
			v = prev * 0.85
		}
		f.meterBits[p].Store(math.Float32bits(v))
	}
}

func (f *mixerMod) updateMetersSender4(buf4 []float32, frames int, senderSide string) {
	var pA, pB float32
	for i := 0; i < frames; i++ {
		o := i * 4
		for _, v := range buf4[o : o+2] {
			if v < 0 {
				v = -v
			}
			if v > pA {
				pA = v
			}
		}
		for _, v := range buf4[o+2 : o+4] {
			if v < 0 {
				v = -v
			}
			if v > pB {
				pB = v
			}
		}
	}
	slots := [2]int{1, 3}
	zeroSlots := [2]int{0, 2}
	if senderSide == "left" {
		slots = [2]int{0, 2}
		zeroSlots = [2]int{1, 3}
	}
	f.meterBits[zeroSlots[0]].Store(0)
	f.meterBits[zeroSlots[1]].Store(0)
	for _, pk := range [2]struct {
		slot int
		val  float32
	}{{slots[0], pA}, {slots[1], pB}} {
		prev := math.Float32frombits(f.meterBits[pk.slot].Load())
		v := pk.val
		if prev*0.85 > v {
			v = prev * 0.85
		}
		f.meterBits[pk.slot].Store(math.Float32bits(v))
	}
}

func mixHost8(hostSide string, local4, peer4, mix8 []float32, frames int) {
	if hostSide == "right" {
		Interleave8(peer4, local4, mix8, frames)
		return
	}
	Interleave8(local4, peer4, mix8, frames)
}

func wiredTargetForPeriod(period int) float64 {
	if period <= 0 {
		return driftTargetFill
	}
	t := float64(period)*2.0 + 256.0
	if t < driftTargetFill {
		t = driftTargetFill
	}
	return t
}

func wiredRightTargetForPeriod(period int) float64 {
	t := wiredTargetForPeriod(period) + 192.0
	if t < driftTargetFillEthernet {
		t = driftTargetFillEthernet
	}
	return t
}

func (f *mixerMod) currentWiredTarget() float64 {
	f.mu.Lock()
	p := f.periodFrames
	f.mu.Unlock()
	return wiredRightTargetForPeriod(p)
}

func (f *mixerMod) runAuto(stop <-chan struct{}, rightSrc string) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		if _, ok := f.pickMixerDevice(); ok {
			f.runHost(stop, rightSrc, f.localSide(), true)
		} else {
			f.runSender(stop, f.localSide(), true)
		}
	}
}

func (f *mixerMod) runHost(stop <-chan struct{}, rightSrc, hostSide string, exitOnDisconnect bool) {
	boostProcessNice(-15)
	debug.SetGCPercent(200)
	if hostSide != "right" {
		hostSide = "left"
	}
	f.rightLastRxNs.Store(0)
	f.rightLastTxNs.Store(0)
	f.mu.Lock()
	f.activeHost = true
	f.hostSide = hostSide
	f.activeRole = hostSide + "-host"
	f.rightPeerAddr = ""
	f.rightTransport = ""
	f.rightErr = ""
	f.quantize.SetControlContext(false, RoleLeftHost, rightSrc)
	f.mu.Unlock()

	var subWG sync.WaitGroup
	subStop := make(chan struct{})
	defer func() {
		close(subStop)
		subWG.Wait()
	}()

	tapDrainer := newLocalTap4Drainer(f)
	defer tapDrainer.Close()

	// Optional LAN UDP receiver (only when rightSrc == "lan-peer").
	if rightSrc == RightSourceLANPeer {
		subWG.Add(1)
		go func() {
			defer subWG.Done()
			f.runLANReceiver(subStop)
		}()
	}

	// Independent low-rate beat metadata publisher + optional LAN peer metadata receiver.
	subWG.Add(1)
	go func() {
		defer subWG.Done()
		f.runQuantizeLeftHost(subStop, rightSrc)
	}()

	var toneGen ToneGen
	var usbCapStarted bool

	for {
		select {
		case <-stop:
			return
		default:
		}
		dev, ok := f.pickMixerDevice()
		if !ok {
			f.mixerActive.Store(false)
			tapDrainer.Disarm()
			f.mu.Lock()
			f.mixerConnected = false
			f.mixerCard = -1
			f.mixerName = ""
			f.mixerUSBID = ""
			f.mixerErr = "Waiting for DJM-450 (2b73:0013) on rear USB-A port..."
			f.probeTap4Locked()
			f.quantize.SetUSBMode(false)
			f.mu.Unlock()
			if exitOnDisconnect {
				return
			}
			select {
			case <-stop:
				return
			case <-time.After(1 * time.Second):
				continue
			}
		}

		// Start optional USB capture once we know mixerCard so we never open DJM-450's own capture.
		if rightSrc == RightSourceUSBCapture && !usbCapStarted {
			usbCapStarted = true
			mc := dev.Card
			subWG.Add(1)
			go func() {
				defer subWG.Done()
				f.runUSBCapture(subStop, mc)
			}()
		}

		// Negotiate 256-frame (5.33 ms) x 4 periods (21.3 ms ALSA ring):
		// cuts syscalls 4x vs 64f and absorbs simultaneous dual-deck Play/Load/shadow/GC spikes with 0 xruns.
		var pcm *PCMStream
		var err error
		for _, cfg := range [][2]int{{256, 4}, {192, 5}, {128, 6}, {128, 4}} {
			pcm, err = f.openPlaybackFunc(dev.Card, 0, 8, SampleRate, sndPcmFormatS24_3LE, cfg[0], cfg[1])
			if err == nil {
				break
			}
		}
		if err != nil {
			f.mu.Lock()
			f.mixerConnected = false
			f.mixerErr = fmt.Sprintf("open %s (8ch 48kHz S24_3LE): %v", dev.Device, err)
			f.quantize.SetUSBMode(false)
			f.mu.Unlock()
			retryWait := 1 * time.Second
			if exitOnDisconnect {
				if _, still := f.pickMixerDevice(); !still {
					return
				}
				if f.autoProbeInterval > 0 && f.autoProbeInterval < retryWait {
					retryWait = f.autoProbeInterval
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(retryWait):
				continue
			}
		}

		period := pcm.PeriodFrames()
		if period < 16 {
			period = 48
		}
		wiredTarget := wiredTargetForPeriod(period)
		f.leftQueue.SetTargetFill(wiredTarget)
		f.leftQueue.Reset()
		f.mu.Lock()
		isWiFi := f.rightTransport == "wifi"
		f.mixerConnected = true
		f.mixerCard = dev.Card
		f.mixerName = dev.Name
		f.mixerUSBID = dev.USBID
		f.mixerFormat = fmt.Sprintf("8ch %dHz %s", SampleRate, FormatName(pcm.Format()))
		f.periodFrames = period
		f.bufferFrames = pcm.BufferFrames()
		f.mixerErr = ""
		f.quantize.SetUSBMode(f.usbModeActiveLocked())
		f.mu.Unlock()
		if isWiFi {
			f.rightQueue.SetTargetFill(driftTargetFillWiFi)
		} else {
			f.rightQueue.SetTargetFill(wiredRightTargetForPeriod(period))
		}
		f.rightQueue.Reset()
		f.mixerActive.Store(true)
		tapDrainer.Drain(time.Now())

		left4 := make([]float32, period*4)
		right4 := make([]float32, period*4)
		mix8 := make([]float32, period*8)
		pcmBytes := make([]byte, period*8*3)

		var prevTone string
		statTick := 0
		for {
			select {
			case <-stop:
				f.mixerActive.Store(false)
				pcm.Close()
				return
			default:
			}
			toneMode, _ := f.testToneState.Load().(string)
			if toneMode == "" {
				toneMode = "off"
			}
			if toneMode != prevTone {
				toneGen.Reset()
				prevTone = toneMode
			}

			// Drain local Engine tap4 SHM directly on the playback cadence (0 timer jitter).
			tapDrainer.Drain(time.Now())

			var activeTone string
			var lFill, lPPM, rFill, rPPM float64
			if toneMode != "off" {
				activeTone = toneGen.Fill8(toneMode, mix8, period)
				// Drain queues silently so they stay fresh when returning from test mode.
				_, lFill, lPPM = f.leftQueue.Pop(left4, period)
				if rightSrc != RightSourceOff {
					_, rFill, rPPM = f.rightQueue.Pop(right4, period)
				}
			} else {
				activeTone = "off"
				_, lFill, lPPM = f.leftQueue.Pop(left4, period)
				if rightSrc != RightSourceOff {
					_, rFill, rPPM = f.rightQueue.Pop(right4, period)
				} else {
					for i := range right4 {
						right4[i] = 0
					}
				}
				mixHost8(hostSide, left4, right4, mix8, period)
			}

			f.updateMeters8(mix8, period)
			Float32ToS24_3LE(mix8, pcmBytes)
			n, err := pcm.WriteFrames(pcmBytes, period, stop)
			if n > 0 {
				f.framesWritten.Add(uint64(n))
			}
			f.mixerXruns.Store(pcm.Xruns())
			if err != nil {
				f.mixerActive.Store(false)
				f.mu.Lock()
				f.mixerConnected = false
				f.mixerErr = "DJM-450 stream stopped: " + err.Error()
				f.quantize.SetUSBMode(false)
				f.mu.Unlock()
				break
			}
			statTick += period
			if statTick >= 2048 {
				statTick = 0
				f.mu.Lock()
				f.activeToneChannel = activeTone
				f.leftFill = lFill
				f.leftDriftPPM = lPPM
				f.rightFill = rFill
				f.rightDriftPPM = rPPM
				f.mu.Unlock()
			}
		}
		f.mixerActive.Store(false)
		pcm.Close()
		if exitOnDisconnect {
			select {
			case <-stop:
				return
			case <-time.After(300 * time.Millisecond):
			}
			if _, ok := f.pickMixerDevice(); !ok {
				return
			}
			continue
		}
		select {
		case <-stop:
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// runSender captures local SC5000 Layer A + Layer B from /dev/shm/enginex-tap4.shm
// (or generates 2-tone verification signals) and streams packed 24-bit 4ch UDP packets to the peer USB Host.
// Automatically prefers wired Ethernet/USB links over Wi-Fi and binds the sender socket to the matching interface.
func (f *mixerMod) runSender(stop <-chan struct{}, senderSide string, exitOnMixerPlugged bool) {
	boostProcessNice(-15)
	debug.SetGCPercent(200)
	if senderSide != "left" {
		senderSide = "right"
	}
	f.rightLastRxNs.Store(0)
	f.rightLastTxNs.Store(0)
	f.mu.Lock()
	f.activeHost = false
	f.hostSide = ""
	f.activeRole = senderSide + "-sender"
	f.mixerConnected = false
	f.mixerCard = -1
	f.mixerName = ""
	f.mixerUSBID = ""
	f.mixerErr = ""
	f.rightPeerAddr = ""
	f.rightTransport = ""
	f.rightErr = ""
	f.quantize.SetControlContext(false, RoleRightSender, f.rightSource)
	f.mu.Unlock()

	localStop := make(chan struct{})
	var closeOnce sync.Once
	closeLocal := func() {
		closeOnce.Do(func() { close(localStop) })
	}
	var watchWG sync.WaitGroup
	watchWG.Add(1)
	go func() {
		defer watchWG.Done()
		if !exitOnMixerPlugged {
			select {
			case <-stop:
				closeLocal()
			case <-localStop:
			}
			return
		}
		probeInterval := f.autoProbeInterval
		if probeInterval <= 0 {
			probeInterval = 1 * time.Second
		}
		t := time.NewTicker(probeInterval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				closeLocal()
				return
			case <-localStop:
				return
			case <-t.C:
				if _, ok := f.pickMixerDevice(); ok {
					closeLocal()
					return
				}
			}
		}
	}()
	defer func() {
		closeLocal()
		watchWG.Wait()
	}()

	var discoveredRoute atomic.Value
	discoveredRoute.Store(peerRoute{})

	f.mu.Lock()
	manualPeer := f.peerHost
	f.mu.Unlock()

	discStop := make(chan struct{})
	discDone := make(chan struct{})
	go func() {
		defer close(discDone)
		discoverLeftHost(discStop, func() string {
			if m, _ := f.linkModeState.Load().(string); validLinkMode(m) {
				return m
			}
			return LinkModeAuto
		}, func(r peerRoute) {
			discoveredRoute.Store(r)
		})
	}()
	quantDone := make(chan struct{})
	go func() {
		defer close(quantDone)
		f.runQuantizeRightSender(discStop, &discoveredRoute, manualPeer)
	}()
	defer func() {
		close(discStop)
		<-discDone
		<-quantDone
	}()

	openSenderConn := func(localIP string) (*net.UDPConn, error) {
		var laddr *net.UDPAddr
		if ip := net.ParseIP(localIP); ip != nil {
			laddr = &net.UDPAddr{IP: ip, Port: 0}
		} else {
			laddr = &net.UDPAddr{Port: 0}
		}
		c, err := net.ListenUDP("udp4", laddr)
		if err != nil && laddr.IP != nil {
			c, err = net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
		}
		if err != nil {
			return nil, err
		}
		_ = c.SetWriteBuffer(262144)
		setUDPAudioQoS(c)
		return c, nil
	}

	conn, err := openSenderConn("")
	if err != nil {
		f.setRightErr("UDP sender init failed: " + err.Error())
		return
	}
	boundLocalIP := ""
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	var reader *Tap4Reader
	defer func() {
		if reader != nil {
			reader.Close()
		}
	}()

	var toneGen ToneGen
	var seq uint32
	var acc []float32
	readBuf := make([]float32, 512*4)
	toneBuf := make([]float32, lanChunkFrames*4)
	pktBuf := make([]byte, lanHeaderBytes+lanMaxPayload)
	lastHB := time.Time{}
	lastOpenTry := time.Time{}
	lastManualCheck := time.Time{}
	prevTone := ""
	prevPeerIP := ""
	prevTransport := ""
	var manualRoute peerRoute
	var dstAddrPort netip.AddrPort
	nextToneTick := time.Now()

	// 1.5 ms SHM poll (~0.75 ms avg wake, 3x fewer wakeups than 500 us): wired Ethernet flushes
	// every Engine 225f burst immediately in <=113f non-fragmented packets; Wi-Fi packs 96f (2 ms).
	const toneDuration = 2 * time.Millisecond
	tick := time.NewTicker(1500 * time.Microsecond)
	defer tick.Stop()

	for {
		select {
		case <-localStop:
			return
		case now := <-tick.C:
			var route peerRoute
			if manualPeer != "" {
				if manualRoute.PeerIP != manualPeer || now.Sub(lastManualCheck) >= 2*time.Second {
					lastManualCheck = now
					if ip := net.ParseIP(manualPeer); ip != nil {
						lip, tr, wired := matchLocalIface(ip, true)
						manualRoute = peerRoute{PeerIP: manualPeer, LocalIP: lip, Transport: tr, Wired: wired}
					}
				}
				route = manualRoute
			} else {
				route, _ = discoveredRoute.Load().(peerRoute)
			}

			var pktFlags uint16
			if route.PeerIP != "" {
				if route.Wired {
					pktFlags = lanFlagSenderWired
				} else {
					pktFlags = lanFlagSenderWiFi
				}
				if route.LocalIP != boundLocalIP {
					if newConn, err := openSenderConn(route.LocalIP); err == nil {
						_ = conn.Close()
						conn = newConn
						boundLocalIP = route.LocalIP
					}
				}
				if route.PeerIP != prevPeerIP || route.Transport != prevTransport {
					if addr, err := netip.ParseAddr(route.PeerIP); err == nil {
						dstAddrPort = netip.AddrPortFrom(addr.Unmap(), LANAudioPort)
					} else {
						dstAddrPort = netip.AddrPort{}
					}
					prevPeerIP = route.PeerIP
					prevTransport = route.Transport
					f.mu.Lock()
					f.rightPeerAddr = route.PeerIP
					f.rightTransport = route.Transport
					f.rightErr = ""
					f.mu.Unlock()
				}
			} else if prevPeerIP != "" || prevTransport != "waiting" {
				dstAddrPort = netip.AddrPort{}
				prevPeerIP = ""
				prevTransport = "waiting"
				waitMsg := "Waiting for Left Host SC5000 beacon on Ethernet/Wi-Fi (or set Peer IP)..."
				if exitOnMixerPlugged {
					waitMsg = "Waiting for DJM-450 USB or peer host on Ethernet/Wi-Fi..."
				}
				f.mu.Lock()
				f.rightPeerAddr = ""
				f.rightTransport = ""
				f.rightErr = waitMsg
				f.mu.Unlock()
			}

			if reader == nil && now.Sub(lastOpenTry) >= 1*time.Second {
				lastOpenTry = now
				if r, err := OpenTap4(f.tap4Path); err == nil {
					reader = r
					reader.Arm()
					lastHB = now
				} else {
					f.mu.Lock()
					f.tap4Status = Tap4Status{
						Available: false,
						Hint:      "4ch Engine SHM tap not found; update libengine-ui-hook.so (2-Tone Test works standalone).",
					}
					f.mu.Unlock()
				}
			}
			if reader != nil && now.Sub(lastHB) >= 400*time.Millisecond {
				reader.Heartbeat()
				st := reader.Status()
				f.mu.Lock()
				f.tap4Status = st
				f.mu.Unlock()
				lastHB = now
				if !st.WriterAlive {
					reader.Close()
					reader = nil
					lastOpenTry = time.Time{}
				}
			}

			toneMode, _ := f.testToneState.Load().(string)
			if toneMode == "" {
				toneMode = "off"
			}
			if toneMode != prevTone {
				toneGen.Reset()
				prevTone = toneMode
				nextToneTick = now
				acc = acc[:0]
			}

			if toneMode != "off" {
				// Drain live tap silently while sending test tones.
				if reader != nil {
					for reader.ReadAvailable(readBuf, 512) > 0 {
					}
				}
				// Pace 96 frames every 2.0 ms (48,000 Hz).
				for !now.Before(nextToneTick) {
					var active string
					if senderSide == "left" {
						active = toneGen.FillLeft4(toneMode, toneBuf, lanChunkFrames)
					} else {
						active = toneGen.FillRight4(toneMode, toneBuf, lanChunkFrames)
					}
					f.updateMetersSender4(toneBuf, lanChunkFrames, senderSide)
					if dstAddrPort.IsValid() {
						seq++
						if n, err := EncodeLANPacketWithFlags(seq, pktFlags, toneBuf, pktBuf); err == nil {
							if _, err := conn.WriteToUDPAddrPort(pktBuf[:n], dstAddrPort); err == nil {
								f.rightTxPkts.Add(1)
								f.rightLastTxNs.Store(now.UnixNano())
							}
						}
					}
					f.mu.Lock()
					f.activeToneChannel = active
					f.mu.Unlock()
					nextToneTick = nextToneTick.Add(toneDuration)
					if now.Sub(nextToneTick) > 20*time.Millisecond {
						nextToneTick = now.Add(toneDuration)
						break
					}
				}
				continue
			}

			if reader == nil {
				continue
			}
			for {
				n := reader.ReadAvailable(readBuf, 512)
				if n <= 0 {
					break
				}
				acc = append(acc, readBuf[:n*4]...)
				if n < 512 {
					break
				}
			}
			if route.Wired {
				// Wired Ethernet/USB fast path: flush all available frames immediately in <=113-frame
				// non-fragmented packets with zero accumulator remainder (<1 ms relative to Host deck).
				for len(acc) >= 4 {
					frames := len(acc) / 4
					if frames > lanWiredMaxChunk {
						// Split e.g. 225 frames evenly into 113 + 112 instead of 113 + 112.
						frames = (frames + 1) / 2
						if frames > lanWiredMaxChunk {
							frames = lanWiredMaxChunk
						}
					}
					chunk := acc[:frames*4]
					f.updateMetersSender4(chunk, frames, senderSide)
					if dstAddrPort.IsValid() {
						seq++
						if n, err := EncodeLANPacketWithFlags(seq, pktFlags, chunk, pktBuf); err == nil {
							if _, err := conn.WriteToUDPAddrPort(pktBuf[:n], dstAddrPort); err == nil {
								f.rightTxPkts.Add(1)
								f.rightLastTxNs.Store(now.UnixNano())
							}
						}
					}
					copy(acc, acc[frames*4:])
					acc = acc[:len(acc)-frames*4]
				}
			} else {
				// Wi-Fi path: pack fixed 96-frame (2.0 ms, 1168 B) packets to minimize airtime contention.
				for len(acc) >= lanChunkFrames*4 {
					chunk := acc[:lanChunkFrames*4]
					f.updateMetersSender4(chunk, lanChunkFrames, senderSide)
					if dstAddrPort.IsValid() {
						seq++
						if n, err := EncodeLANPacketWithFlags(seq, pktFlags, chunk, pktBuf); err == nil {
							if _, err := conn.WriteToUDPAddrPort(pktBuf[:n], dstAddrPort); err == nil {
								f.rightTxPkts.Add(1)
								f.rightLastTxNs.Store(now.UnixNano())
							}
						}
					}
					copy(acc, acc[lanChunkFrames*4:])
					acc = acc[:len(acc)-lanChunkFrames*4]
				}
			}
		}
	}
}
