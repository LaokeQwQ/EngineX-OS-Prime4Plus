package usb4ch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

const (
	// Dedicated low-rate beat metadata transport ports, strictly isolated from
	// PCM audio UDP (:17842), LAN discovery (:17843), and helper HTTP (:17844).
	LANQuantizeMetaPort = 17845
	QuantizeControlPort = 17846

	// Fixed-size network-byte-order metadata packet contract ("EXQM" v1).
	QuantizePacketMagic   = "EXQM"
	QuantizePacketVersion = 1
	QuantizePacketBytes   = 36

	// Publish cadence (25 Hz, within 20..50 Hz) and staleness / firmware disarm thresholds.
	QuantizePublishInterval           = 40 * time.Millisecond
	QuantizeStaleTimeout              = 250 * time.Millisecond
	QuantizeFirmwareAutoDisarmTimeout = 500 * time.Millisecond

	// Metadata source labels.
	QuantizeSourceNone    = "none"
	QuantizeSourceEngineX = "enginex"
	QuantizeSourceLANPeer = "lan-peer"

	// BPM validation bounds (Q16.16 gives ~0.000015 BPM resolution, well under 0.01 BPM).
	quantizeMaxBPM   = 999.99
	quantizeBPMScale = 65536.0
	quantizePhaseMax = 4294967296.0 // 2^32

	// Wire flags bitmask (uint16, big-endian).
	QuantizeFlagSourceMask     uint16 = 0x0003 // 0=none, 1=enginex, 2=lan-peer, 3=invalid
	QuantizeFlagSourceNone     uint16 = 0
	QuantizeFlagSourceEngineX  uint16 = 1
	QuantizeFlagSourceLANPeer  uint16 = 2
	QuantizeFlagValid          uint16 = 1 << 2
	QuantizeFlagPlaying        uint16 = 1 << 3
	QuantizeFlagBeatIndexValid uint16 = 1 << 4
	QuantizeFlagUSBMode        uint16 = 1 << 5
	QuantizeFlagArmed          uint16 = 1 << 6
	QuantizeFlagPhaseReset     uint16 = 1 << 7
	QuantizeFlagMaster         uint16 = 1 << 8
	QuantizeFlagReservedMask   uint16 = 0xFE00

	// Phase / seek jump thresholds for immediate update triggers.
	quantizeSeekJumpMS    = 120.0
	quantizePhaseJumpBeat = 0.08
	quantizeBarBeats      = 4.0
)

// QuantizePacket is the decoded representation of the fixed 36-byte EXQM v1 packet.
//
// Wire layout (all integers in network byte order / big-endian):
//
//	Offset  Size  Field
//	0       4     magic       "EXQM"
//	4       2     version     uint16 (= 1)
//	6       2     flags       uint16 (source & validity bits)
//	8       4     seq         uint32 (monotonic sender sequence number)
//	12      8     timestampNs uint64 (monotonic sender timestamp in nanoseconds)
//	20      4     bpmQ16_16   uint32 (unsigned Q16.16 fixed-point BPM)
//	24      4     phaseQ0_32  uint32 (unsigned Q0.32 fractional beat phase in [0, 1))
//	28      8     beatIndex   uint64 (monotonically increasing beat counter when available)
type QuantizePacket struct {
	Version     uint16
	Flags       uint16
	Seq         uint32
	TimestampNs uint64
	BPMQ16_16   uint32
	PhaseQ0_32  uint32
	BeatIndex   uint64

	// Decoded convenience values derived from / validated against wire fields.
	BPM       float64
	BeatPhase float64
	Source    string
}

func sourceToFlagBits(source string) (uint16, bool) {
	switch source {
	case QuantizeSourceNone, "":
		return QuantizeFlagSourceNone, true
	case QuantizeSourceEngineX:
		return QuantizeFlagSourceEngineX, true
	case QuantizeSourceLANPeer:
		return QuantizeFlagSourceLANPeer, true
	default:
		return 0, false
	}
}

func flagBitsToSource(flags uint16) (string, bool) {
	switch flags & QuantizeFlagSourceMask {
	case QuantizeFlagSourceNone:
		return QuantizeSourceNone, true
	case QuantizeFlagSourceEngineX:
		return QuantizeSourceEngineX, true
	case QuantizeFlagSourceLANPeer:
		return QuantizeSourceLANPeer, true
	default:
		return "", false
	}
}

// BPMToQ16_16 converts a finite BPM in [0, 999.99] into unsigned Q16.16 fixed-point.
func BPMToQ16_16(bpm float64) (uint32, error) {
	if math.IsNaN(bpm) || math.IsInf(bpm, 0) || bpm < 0 || bpm > quantizeMaxBPM {
		return 0, fmt.Errorf("invalid BPM: %v", bpm)
	}
	v := math.Round(bpm * quantizeBPMScale)
	if v < 0 || v > math.MaxUint32 {
		return 0, fmt.Errorf("BPM out of Q16.16 range: %v", bpm)
	}
	return uint32(v), nil
}

// Q16_16ToBPM decodes unsigned Q16.16 fixed-point BPM into float64.
func Q16_16ToBPM(q uint32) float64 {
	return float64(q) / quantizeBPMScale
}

// PhaseToQ0_32 converts a finite beat phase strictly in [0, 1) into unsigned Q0.32.
func PhaseToQ0_32(phase float64) (uint32, error) {
	if math.IsNaN(phase) || math.IsInf(phase, 0) || phase < 0 || phase >= 1.0 {
		return 0, fmt.Errorf("beatPhase out of [0, 1): %v", phase)
	}
	v := math.Floor(phase * quantizePhaseMax)
	if v < 0 {
		v = 0
	}
	if v >= quantizePhaseMax {
		v = quantizePhaseMax - 1
	}
	return uint32(v), nil
}

// Q0_32ToPhase decodes unsigned Q0.32 fractional phase strictly into [0, 1).
func Q0_32ToPhase(q uint32) float64 {
	p := float64(q) / quantizePhaseMax
	if p >= 1.0 {
		p = math.Nextafter(1.0, 0.0)
	}
	return p
}

// EncodeQuantizePacket validates and encodes a fixed 36-byte big-endian EXQM v1 packet.
func EncodeQuantizePacket(p QuantizePacket, dst []byte) (int, error) {
	if len(dst) < QuantizePacketBytes {
		return 0, errors.New("quantize packet buffer too small")
	}
	if p.Version == 0 {
		p.Version = QuantizePacketVersion
	}
	if p.Version != QuantizePacketVersion {
		return 0, fmt.Errorf("unsupported quantize packet version: %d", p.Version)
	}
	if p.Flags&QuantizeFlagReservedMask != 0 {
		return 0, fmt.Errorf("reserved quantize flags set: 0x%04x", p.Flags)
	}
	flags := p.Flags
	if p.Source != "" {
		srcBits, ok := sourceToFlagBits(p.Source)
		if !ok {
			return 0, fmt.Errorf("invalid quantize source: %q", p.Source)
		}
		flags = (flags &^ QuantizeFlagSourceMask) | srcBits
	}
	srcName, ok := flagBitsToSource(flags)
	if !ok {
		return 0, fmt.Errorf("invalid quantize source bits: 0x%x", flags&QuantizeFlagSourceMask)
	}

	bpmQ, err := BPMToQ16_16(p.BPM)
	if err != nil {
		return 0, err
	}
	phaseQ, err := PhaseToQ0_32(p.BeatPhase)
	if err != nil {
		return 0, err
	}
	if flags&QuantizeFlagValid != 0 {
		if srcName == QuantizeSourceNone {
			return 0, errors.New("valid quantize packet must specify a source")
		}
		if bpmQ == 0 {
			return 0, errors.New("valid quantize packet must have positive BPM")
		}
	}
	if flags&QuantizeFlagArmed != 0 && (flags&QuantizeFlagValid == 0 || flags&QuantizeFlagUSBMode == 0) {
		return 0, errors.New("quantize arm flag requires valid metadata and active USB mode")
	}

	copy(dst[0:4], QuantizePacketMagic)
	binary.BigEndian.PutUint16(dst[4:6], p.Version)
	binary.BigEndian.PutUint16(dst[6:8], flags)
	binary.BigEndian.PutUint32(dst[8:12], p.Seq)
	binary.BigEndian.PutUint64(dst[12:20], p.TimestampNs)
	binary.BigEndian.PutUint32(dst[20:24], bpmQ)
	binary.BigEndian.PutUint32(dst[24:28], phaseQ)
	binary.BigEndian.PutUint64(dst[28:36], p.BeatIndex)
	return QuantizePacketBytes, nil
}

// DecodeQuantizePacket strictly validates and decodes a fixed 36-byte big-endian EXQM v1 packet.
func DecodeQuantizePacket(pkt []byte) (QuantizePacket, error) {
	if len(pkt) != QuantizePacketBytes {
		return QuantizePacket{}, fmt.Errorf("invalid quantize packet length: %d (want %d)", len(pkt), QuantizePacketBytes)
	}
	if string(pkt[0:4]) != QuantizePacketMagic {
		return QuantizePacket{}, errors.New("bad quantize packet magic")
	}
	ver := binary.BigEndian.Uint16(pkt[4:6])
	if ver != QuantizePacketVersion {
		return QuantizePacket{}, fmt.Errorf("unsupported quantize packet version: %d", ver)
	}
	flags := binary.BigEndian.Uint16(pkt[6:8])
	if flags&QuantizeFlagReservedMask != 0 {
		return QuantizePacket{}, fmt.Errorf("reserved quantize flags set: 0x%04x", flags)
	}
	srcName, ok := flagBitsToSource(flags)
	if !ok {
		return QuantizePacket{}, fmt.Errorf("invalid quantize source bits: 0x%x", flags&QuantizeFlagSourceMask)
	}
	seq := binary.BigEndian.Uint32(pkt[8:12])
	tsNs := binary.BigEndian.Uint64(pkt[12:20])
	bpmQ := binary.BigEndian.Uint32(pkt[20:24])
	phaseQ := binary.BigEndian.Uint32(pkt[24:28])
	beatIdx := binary.BigEndian.Uint64(pkt[28:36])

	bpm := Q16_16ToBPM(bpmQ)
	if math.IsNaN(bpm) || math.IsInf(bpm, 0) || bpm > quantizeMaxBPM {
		return QuantizePacket{}, fmt.Errorf("quantize BPM out of bounds: %v", bpm)
	}
	phase := Q0_32ToPhase(phaseQ)
	if math.IsNaN(phase) || math.IsInf(phase, 0) || phase < 0 || phase >= 1.0 {
		return QuantizePacket{}, fmt.Errorf("quantize beatPhase out of [0, 1): %v", phase)
	}
	if flags&QuantizeFlagValid != 0 {
		if srcName == QuantizeSourceNone {
			return QuantizePacket{}, errors.New("valid quantize packet missing source")
		}
		if bpmQ == 0 {
			return QuantizePacket{}, errors.New("valid quantize packet has zero BPM")
		}
	}
	if flags&QuantizeFlagArmed != 0 && (flags&QuantizeFlagValid == 0 || flags&QuantizeFlagUSBMode == 0) {
		return QuantizePacket{}, errors.New("quantize arm flag set without valid metadata and USB mode")
	}

	return QuantizePacket{
		Version:     ver,
		Flags:       flags,
		Seq:         seq,
		TimestampNs: tsNs,
		BPMQ16_16:   bpmQ,
		PhaseQ0_32:  phaseQ,
		BeatIndex:   beatIdx,
		BPM:         bpm,
		BeatPhase:   phase,
		Source:      srcName,
	}, nil
}

// engineClockDeck mirrors the fields served by EngineX's /v1/enginex/clock endpoint.
type engineClockDeck struct {
	Deck          int     `json:"deck"`
	Source        string  `json:"source"`
	SourceID      string  `json:"sourceId"`
	Master        bool    `json:"master"`
	Lead          bool    `json:"lead"`
	Playing       bool    `json:"playing"`
	Cue           bool    `json:"cue"`
	BPM           float64 `json:"bpm"`
	CurrentBPM    float64 `json:"currentBpm"`
	Pitch         float64 `json:"pitch"`
	Beat          float64 `json:"beat"`
	PositionMS    float64 `json:"positionMs"`
	Stale         bool    `json:"stale"`
	At            int64   `json:"at"`
	Sent          int64   `json:"sent"`
	ObservedAt    int64   `json:"observedAt"`
	ObservedAgeMs *int64  `json:"observedAgeMs"`
}

func (d engineClockDeck) effectiveBPM() float64 {
	if !math.IsNaN(d.CurrentBPM) && !math.IsInf(d.CurrentBPM, 0) && d.CurrentBPM > 0 && d.CurrentBPM <= quantizeMaxBPM {
		return d.CurrentBPM
	}
	if !math.IsNaN(d.BPM) && !math.IsInf(d.BPM, 0) && d.BPM > 0 && !math.IsNaN(d.Pitch) && !math.IsInf(d.Pitch, 0) {
		b := d.BPM * (1.0 + d.Pitch/100.0)
		if b > 0 && b <= quantizeMaxBPM {
			return b
		}
	}
	return 0
}

func selectLocalEngineDeck(decks []engineClockDeck) *engineClockDeck {
	var best *engineClockDeck
	bestTier := 0
	for i := range decks {
		d := decks[i]
		// Only select local EngineX decks on this player; peer decks come over the dedicated LAN EXQM path
		// when rightSource == lan-peer (or fallback if local clock reports them as local).
		if d.Source != "" && d.Source != "local" {
			continue
		}
		if d.Deck < 1 || d.Deck > 4 || d.Stale {
			continue
		}
		if math.IsNaN(d.Beat) || math.IsInf(d.Beat, 0) || d.Beat < 0 {
			continue
		}
		bpm := d.effectiveBPM()
		if bpm <= 0 {
			continue
		}
		isMaster := d.Lead || d.Master
		isPlaying := d.Playing || d.Cue
		tier := 0
		switch {
		case isPlaying && isMaster:
			tier = 3
		case isPlaying:
			tier = 2
		case isMaster:
			tier = 1
		default:
			// A paused loaded deck with valid beatgrid still provides valid beat metadata when no other deck is active.
			tier = 0
		}
		if best == nil || tier > bestTier || (tier == bestTier && d.Deck < best.Deck) {
			cp := d
			best = &cp
			bestTier = tier
		}
	}
	return best
}

// quantizeLogger provides rate-limited, credential-free structured diagnostic logging.
type quantizeLogger struct {
	mu       sync.Mutex
	out      io.Writer
	minGapNs int64
	lastNs   map[string]int64
	dropped  map[string]uint64
}

func newQuantizeLogger(out io.Writer) *quantizeLogger {
	if out == nil {
		out = os.Stderr
	}
	return &quantizeLogger{
		out:      out,
		minGapNs: int64(500 * time.Millisecond),
		lastNs:   make(map[string]int64),
		dropped:  make(map[string]uint64),
	}
}

func (l *quantizeLogger) Logf(nowNs int64, category, format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if prev, ok := l.lastNs[category]; ok && nowNs-prev < l.minGapNs {
		l.dropped[category]++
		return
	}
	suppressed := l.dropped[category]
	l.dropped[category] = 0
	l.lastNs[category] = nowNs
	msg := fmt.Sprintf(format, args...)
	if suppressed > 0 {
		fmt.Fprintf(l.out, "[usb-4ch-mixer/quantize] %s (suppressed=%d)\n", msg, suppressed)
	} else {
		fmt.Fprintf(l.out, "[usb-4ch-mixer/quantize] %s\n", msg)
	}
}

// beatSourceTrack maintains monotonic beatPhase and beatIndex state for one source.
type beatSourceTrack struct {
	valid          bool
	playing        bool
	master         bool
	bpm            float64
	anchorPhase    float64 // fractional phase in [0, 1) at anchorNs
	anchorBeatIdx  uint64  // monotonic beatIndex at anchorNs
	anchorNs       int64
	lastUpdateNs   int64
	beatIndexValid bool
	phaseReset     bool

	// EngineX deck continuity fields.
	deckID         int
	sourceID       string
	lastObservedAt int64
	lastBarBeat    float64 // EngineX BeatNumber in [0, 4)
	lastPosMS      float64
	hasPosMS       bool
	hasBarBeat     bool
}

func wrapUnitPhase(x float64) (whole int64, frac float64) {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, 0
	}
	fl := math.Floor(x)
	frac = x - fl
	if frac < 0 {
		frac = 0
	}
	if frac >= 1.0 {
		fl += 1.0
		frac = 0
	}
	return int64(fl), frac
}

func wrapBarDelta(d float64) float64 {
	d = math.Mod(d+quantizeBarBeats/2, quantizeBarBeats)
	if d < 0 {
		d += quantizeBarBeats
	}
	return d - quantizeBarBeats/2
}

func (s *beatSourceTrack) eval(nowNs int64) (bpm, phase float64, beatIdx uint64) {
	if !s.valid {
		return 0, 0, 0
	}
	bpm = s.bpm
	phase = s.anchorPhase
	beatIdx = s.anchorBeatIdx
	if s.playing && bpm > 0 && nowNs > s.anchorNs {
		dtSec := float64(nowNs-s.anchorNs) / 1e9
		deltaBeats := dtSec * bpm / 60.0
		whole, frac := wrapUnitPhase(s.anchorPhase + deltaBeats)
		phase = frac
		if whole > 0 {
			beatIdx += uint64(whole)
		}
	}
	if phase < 0 || phase >= 1.0 || math.IsNaN(phase) || math.IsInf(phase, 0) {
		phase = 0
	}
	return bpm, phase, beatIdx
}

// QuantizeSnapshot is an immutable, thread-safe view of the control-plane beat metadata state.
type QuantizeSnapshot struct {
	Enabled              bool    `json:"enabled"`
	Armed                bool    `json:"armed"`
	BPM                  float64 `json:"bpm"`
	BeatPhase            float64 `json:"beatPhase"`
	BeatIndex            uint64  `json:"beatIndex"`
	Source               string  `json:"source"`
	LastUpdateNs         int64   `json:"lastUpdateNs"`
	Stale                bool    `json:"stale"`
	USBMode              bool    `json:"usbMode"`
	RightSource          string  `json:"rightSource"`
	Playing              bool    `json:"playing"`
	StaleTimeoutMs       int64   `json:"staleTimeoutMs"`
	FirmwareAutoDisarmMs int64   `json:"firmwareAutoDisarmMs"`
	FirmwareAutoDisarmed bool    `json:"firmwareAutoDisarmed"`
	AgeMs                int64   `json:"ageMs"`
	Endpoint             string  `json:"endpoint"`
	TxPackets            uint64  `json:"txPackets"`
	RxPackets            uint64  `json:"rxPackets"`
	SeqGaps              uint64  `json:"seqGaps"`
	MalformedPackets     uint64  `json:"malformedPackets"`
	RejectedArms         uint64  `json:"rejectedArms"`
}

// quantizeController owns the thread-safe Beat FX quantization control-plane state,
// monotonic clock tracking, sequence filtering, and stale/auto-disarm enforcement.
// It is never called from the ALSA PCM playback or LAN PCM receive hot loops.
type quantizeController struct {
	mu sync.Mutex

	nowFn    func() int64
	logger   *quantizeLogger
	notifyCh chan struct{}

	// Control-plane inputs (never persisted across restart).
	enabled     bool
	usbMode     bool
	rightSource string
	role        string
	endpointDoc string

	// Separate source tracks: local EngineX host clock vs LAN peer EXQM receiver.
	localTrack beatSourceTrack
	lanTrack   beatSourceTrack

	// LAN peer EXQM sequence and monotonic capture-timestamp tracking.
	lanHaveSeq   bool
	lanLastSeq   uint32
	lanHaveSrcTs bool
	lanLastSrcTs uint64

	// Outgoing sequence numbers (separate per direction so LAN peer and local sink stay strictly monotonic).
	txLocalSeq uint32
	txLANSeq   uint32

	// Last observed state for transition logging and stale tracking.
	activeSource        string
	everHadValid        bool
	lastValidNs         int64
	lastReportedStale   bool
	lastFirmwareAutoDis bool
	lastValidBPM        float64
	lastValidPhase      float64
	lastValidBeatIndex  uint64
	lastValidPlaying    bool
	monotonicBeatFloor  uint64

	// Observability counters.
	txPackets        uint64
	rxPackets        uint64
	seqGaps          uint64
	malformedPackets uint64
	rejectedArms     uint64
}

func newQuantizeController(role, rightSource, endpointDoc string, logger *quantizeLogger) *quantizeController {
	if logger == nil {
		logger = newQuantizeLogger(os.Stderr)
	}
	return &quantizeController{
		nowFn:             monoNowNs,
		logger:            logger,
		notifyCh:          make(chan struct{}, 1),
		enabled:           false, // MUST default false after process start; never persisted.
		usbMode:           false,
		rightSource:       rightSource,
		role:              role,
		endpointDoc:       endpointDoc,
		activeSource:      QuantizeSourceNone,
		lastReportedStale: true,
	}
}

func (q *quantizeController) nowNs() int64 {
	if q.nowFn != nil {
		return q.nowFn()
	}
	return monoNowNs()
}

func (q *quantizeController) signalImmediate() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}

// SetControlContext updates usbMode, role, and rightSource from control-plane state.
// Leaving USB mode immediately forces enabled (armed) to false.
func (q *quantizeController) SetControlContext(usbMode bool, role, rightSource string) {
	now := q.nowNs()
	q.mu.Lock()
	wasArmed := q.enabled
	wasUSB := q.usbMode
	q.usbMode = usbMode
	if role != "" {
		q.role = role
	}
	if rightSource != "" {
		if q.rightSource != rightSource && rightSource != RightSourceLANPeer {
			// Clear LAN peer metadata track when leaving lan-peer mode.
			q.lanTrack = beatSourceTrack{}
			q.lanHaveSeq = false
			q.lanLastSeq = 0
			q.lanHaveSrcTs = false
			q.lanLastSrcTs = 0
		}
		q.rightSource = rightSource
	}
	disarmed := false
	if !usbMode && q.enabled {
		q.enabled = false
		disarmed = true
	}
	isArmed := q.enabled
	q.mu.Unlock()

	if disarmed {
		q.logger.Logf(now, "usb_disarm", "quantize forced disarmed: USB 4-track mode inactive")
		q.signalImmediate()
	} else if wasUSB != usbMode || wasArmed != isArmed {
		q.signalImmediate()
	}
}

// SetUSBMode updates only the USB 4-track active flag, forcing disarmed when false.
func (q *quantizeController) SetUSBMode(usbMode bool) {
	q.SetControlContext(usbMode, "", "")
}

// SetEnabled handles POST /action {"action":"set_quantize_enabled","enabled":bool}.
// Rejects and forces false when USB 4-track mode is inactive or metadata is stale.
func (q *quantizeController) SetEnabled(want bool) error {
	now := q.nowNs()
	q.mu.Lock()
	snap := q.evaluateLocked(now)
	if !want {
		changed := q.enabled
		q.enabled = false
		q.mu.Unlock()
		if changed {
			q.logger.Logf(now, "arm_state", "quantize disarmed by control endpoint")
			q.signalImmediate()
		}
		return nil
	}
	if !q.usbMode {
		q.enabled = false
		q.rejectedArms++
		rej := q.rejectedArms
		q.mu.Unlock()
		q.logger.Logf(now, "arm_rejected", "rejected arm request (count=%d): DJM-450 USB 4-track mode not active", rej)
		return modkit.Bad("quantize arm rejected: DJM-450 USB 4-track mode is not active")
	}
	if snap.Stale || snap.Source == QuantizeSourceNone {
		q.enabled = false
		q.rejectedArms++
		rej := q.rejectedArms
		q.mu.Unlock()
		q.logger.Logf(now, "arm_rejected", "rejected arm request (count=%d): beat metadata is stale or unavailable", rej)
		return modkit.Bad("quantize arm rejected: beat metadata is stale or unavailable")
	}
	q.enabled = true
	q.mu.Unlock()
	q.logger.Logf(now, "arm_state", "quantize armed (source=%s bpm=%.2f)", snap.Source, snap.BPM)
	q.signalImmediate()
	return nil
}

// ObserveEngineDeck ingests one EngineX playback/beatgrid clock sample from /v1/enginex/clock.
// Passing d == nil indicates no valid EngineX deck is currently available.
// Returns true if an immediate metadata packet should be emitted (play, pause, seek,
// deck-layer change, or beatgrid phase reset).
func (q *quantizeController) ObserveEngineDeck(d *engineClockDeck) bool {
	return q.ObserveEngineDeckAt(q.nowNs(), d)
}

func (q *quantizeController) ObserveEngineDeckAt(nowNs int64, d *engineClockDeck) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	if d == nil || d.Stale || math.IsNaN(d.Beat) || math.IsInf(d.Beat, 0) || d.Beat < 0 {
		// Do not clear lastUpdateNs abruptly; allow the 250 ms stale window to expire cleanly,
		// or if local track was playing, note loss of valid deck source.
		q.evaluateLocked(nowNs)
		return false
	}
	bpm := d.effectiveBPM()
	if bpm <= 0 {
		q.evaluateLocked(nowNs)
		return false
	}

	// Task 44 provenance & freshness guard: reject samples already aged past the
	// 250 ms stale window, and never let a repeated cached GET /v1/enginex/clock
	// with an unchanged observedAt extend observation lifetime.
	var obsAgeNs int64
	if d.ObservedAgeMs != nil {
		if *d.ObservedAgeMs > 0 {
			obsAgeNs = *d.ObservedAgeMs * 1_000_000
		}
		if obsAgeNs >= int64(QuantizeStaleTimeout) {
			q.evaluateLocked(nowNs)
			return false
		}
	}
	obsNs := nowNs
	if obsAgeNs > 0 && nowNs > obsAgeNs {
		obsNs = nowNs - obsAgeNs
	}

	playing := d.Playing || d.Cue
	master := d.Master || d.Lead
	barBeat := math.Mod(d.Beat, quantizeBarBeats)
	if barBeat < 0 {
		barBeat += quantizeBarBeats
	}
	_, obsPhase := wrapUnitPhase(barBeat)
	srcID := d.SourceID
	if srcID == "" {
		srcID = fmt.Sprintf("local:%d", d.Deck)
	}

	t := &q.localTrack
	if t.valid && t.deckID == d.Deck && t.sourceID == srcID && d.ObservedAt > 0 && t.lastObservedAt > 0 && d.ObservedAt <= t.lastObservedAt {
		q.evaluateLocked(nowNs)
		return false
	}
	immediate := false
	phaseReset := false

	if !t.valid {
		// First valid EngineX deck observation.
		t.valid = true
		t.playing = playing
		t.master = master
		t.bpm = bpm
		t.anchorPhase = obsPhase
		t.anchorBeatIdx = q.monotonicBeatFloor
		t.anchorNs = nowNs
		t.lastUpdateNs = obsNs
		t.beatIndexValid = true
		t.deckID = d.Deck
		t.sourceID = srcID
		t.lastObservedAt = d.ObservedAt
		t.lastBarBeat = barBeat
		t.lastPosMS = d.PositionMS
		t.hasPosMS = d.PositionMS > 0
		t.hasBarBeat = true
		t.phaseReset = true
		immediate = true
	} else {
		_, predPhase, predBeatIdx := t.eval(nowNs)
		sameLayer := t.deckID == d.Deck && t.sourceID == srcID
		dtSec := float64(nowNs-t.anchorNs) / 1e9
		if dtSec < 0 {
			dtSec = 0
		}

		// Detect play / pause transition.
		if playing != t.playing {
			immediate = true
		}

		// Detect deck-layer change.
		if !sameLayer {
			immediate = true
			phaseReset = true
		}

		// Detect seek via TrackPosition discontinuity on same layer.
		if sameLayer && t.hasPosMS && d.PositionMS > 0 && !math.IsNaN(d.PositionMS) && !math.IsInf(d.PositionMS, 0) {
			expectedPos := t.lastPosMS
			if t.playing {
				rate := 1.0 + d.Pitch/100.0
				if d.Pitch == 0 && d.BPM > 0 && bpm > 0 {
					rate = bpm / d.BPM
				}
				if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
					rate = 1.0
				}
				expectedPos += dtSec * 1000.0 * rate
			}
			if math.Abs(d.PositionMS-expectedPos) > quantizeSeekJumpMS {
				immediate = true
				phaseReset = true
			}
		}

		// Detect beatgrid phase reset (observed bar-beat diverges from predicted bar-beat).
		if sameLayer && t.hasBarBeat {
			predBarBeat := math.Mod(t.lastBarBeat+func() float64 {
				if t.playing {
					return dtSec * t.bpm / 60.0
				}
				return 0
			}(), quantizeBarBeats)
			if predBarBeat < 0 {
				predBarBeat += quantizeBarBeats
			}
			phaseErr := math.Abs(wrapBarDelta(barBeat - predBarBeat))
			if phaseErr > quantizePhaseJumpBeat {
				immediate = true
				phaseReset = true
			}
		}

		nextBeatIdx := predBeatIdx
		if !sameLayer || phaseReset {
			// On seek, layer change, or beatgrid phase reset, never decrease beatIndex.
			if nextBeatIdx < q.monotonicBeatFloor {
				nextBeatIdx = q.monotonicBeatFloor
			}
			if phaseReset && nextBeatIdx == t.anchorBeatIdx && math.Abs(obsPhase-predPhase) > quantizePhaseJumpBeat {
				nextBeatIdx++
			}
		} else {
			// Continuous playback: snap phase to EngineX beatgrid while keeping beatIndex monotonic.
			// Handle small jitter across the 0.99 <-> 0.01 beat boundary without double-stepping or going backward.
			diff := obsPhase - predPhase
			if diff > 0.5 && nextBeatIdx > t.anchorBeatIdx {
				// Predictor stepped slightly early across the boundary; stay monotonic (do not decrement below floor).
				if nextBeatIdx > q.monotonicBeatFloor {
					nextBeatIdx--
				}
			} else if diff < -0.5 {
				// EngineX already crossed the beat boundary just before predictor.
				nextBeatIdx++
			}
		}
		if nextBeatIdx < q.monotonicBeatFloor {
			nextBeatIdx = q.monotonicBeatFloor
		}
		q.monotonicBeatFloor = nextBeatIdx

		t.playing = playing
		t.master = master
		t.bpm = bpm
		t.anchorPhase = obsPhase
		t.anchorBeatIdx = nextBeatIdx
		t.anchorNs = nowNs
		t.lastUpdateNs = obsNs
		t.beatIndexValid = true
		t.deckID = d.Deck
		t.sourceID = srcID
		t.lastObservedAt = d.ObservedAt
		t.lastBarBeat = barBeat
		if d.PositionMS > 0 && !math.IsNaN(d.PositionMS) && !math.IsInf(d.PositionMS, 0) {
			t.lastPosMS = d.PositionMS
			t.hasPosMS = true
		}
		t.hasBarBeat = true
		t.phaseReset = phaseReset
	}

	q.evaluateLocked(nowNs)
	if immediate {
		q.signalImmediate()
	}
	return immediate
}

// IngestLANPacket decodes, sequence-filters, and applies one incoming EXQM UDP packet from a LAN peer.
// Returns (accepted, immediatePublish, err). Older or duplicate sequence numbers are silently ignored
// without refreshing the stale timer.
func (q *quantizeController) IngestLANPacket(raw []byte) (bool, bool, error) {
	return q.IngestLANPacketAt(q.nowNs(), raw)
}

func (q *quantizeController) IngestLANPacketAt(nowNs int64, raw []byte) (bool, bool, error) {
	pkt, err := DecodeQuantizePacket(raw)
	q.mu.Lock()
	if err != nil {
		q.malformedPackets++
		cnt := q.malformedPackets
		q.mu.Unlock()
		q.logger.Logf(nowNs, "malformed", "rejected malformed EXQM packet (total=%d): %v", cnt, err)
		return false, false, err
	}
	if pkt.Seq == 0 {
		q.malformedPackets++
		cnt := q.malformedPackets
		q.mu.Unlock()
		q.logger.Logf(nowNs, "malformed", "rejected malformed EXQM packet: zero seq (total=%d)", cnt)
		return false, false, errors.New("quantize sequence number must be non-zero")
	}

	// Monotonic wrap-safe 32-bit sequence and sender capture-timestamp filtering:
	// ignore duplicates, older sequences, and replayed observations whose sender
	// timestamp did not advance so stale timers can never be refreshed by replays.
	if q.lanHaveSeq {
		diff := int32(pkt.Seq - q.lanLastSeq)
		if diff <= 0 {
			q.mu.Unlock()
			return false, false, nil
		}
		if pkt.Flags&QuantizeFlagValid != 0 && q.lanHaveSrcTs && pkt.TimestampNs > 0 && pkt.TimestampNs <= q.lanLastSrcTs {
			q.lanLastSeq = pkt.Seq
			q.mu.Unlock()
			return false, false, nil
		}
		if diff > 1 {
			gap := uint64(diff - 1)
			q.seqGaps += gap
			totalGaps := q.seqGaps
			prevSeq := q.lanLastSeq
			q.lanLastSeq = pkt.Seq
			q.logger.Logf(nowNs, "seq_gap", "LAN metadata sequence gap: prev=%d got=%d missed=%d (total=%d)", prevSeq, pkt.Seq, gap, totalGaps)
		} else {
			q.lanLastSeq = pkt.Seq
		}
	} else {
		q.lanHaveSeq = true
		q.lanLastSeq = pkt.Seq
	}

	q.rxPackets++
	if pkt.Flags&QuantizeFlagValid == 0 {
		// Peer explicitly signaled invalid/no beat metadata; do not refresh valid timestamp.
		q.lanTrack.valid = false
		q.evaluateLocked(nowNs)
		q.mu.Unlock()
		return true, false, nil
	}
	if pkt.TimestampNs > 0 {
		q.lanHaveSrcTs = true
		q.lanLastSrcTs = pkt.TimestampNs
	}

	playing := pkt.Flags&QuantizeFlagPlaying != 0
	master := pkt.Flags&QuantizeFlagMaster != 0
	phaseReset := pkt.Flags&QuantizeFlagPhaseReset != 0
	beatIdxValid := pkt.Flags&QuantizeFlagBeatIndexValid != 0

	immediate := !q.lanTrack.valid || playing != q.lanTrack.playing || phaseReset

	beatIdx := pkt.BeatIndex
	if !beatIdxValid {
		beatIdx = q.monotonicBeatFloor
	}
	if beatIdx < q.monotonicBeatFloor {
		beatIdx = q.monotonicBeatFloor
	}
	q.monotonicBeatFloor = beatIdx

	q.lanTrack = beatSourceTrack{
		valid:          true,
		playing:        playing,
		master:         master,
		bpm:            pkt.BPM,
		anchorPhase:    pkt.BeatPhase,
		anchorBeatIdx:  beatIdx,
		anchorNs:       nowNs,
		lastUpdateNs:   nowNs,
		beatIndexValid: beatIdxValid,
		phaseReset:     phaseReset,
	}

	// Never implicitly toggle q.enabled (arm bit) when metadata arrives.
	q.evaluateLocked(nowNs)
	q.mu.Unlock()
	if immediate {
		q.signalImmediate()
	}
	return true, immediate, nil
}

// Snapshot returns the current thread-safe Beat FX quantization status evaluated at monotonic now.
func (q *quantizeController) Snapshot() QuantizeSnapshot {
	return q.SnapshotAt(q.nowNs())
}

func (q *quantizeController) SnapshotAt(nowNs int64) QuantizeSnapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.evaluateLocked(nowNs)
}

func (q *quantizeController) evaluateLocked(nowNs int64) QuantizeSnapshot {
	staleNs := int64(QuantizeStaleTimeout)
	autoDisarmNs := int64(QuantizeFirmwareAutoDisarmTimeout)

	localFresh := q.localTrack.valid && q.localTrack.lastUpdateNs > 0 && nowNs-q.localTrack.lastUpdateNs < staleNs
	lanAllowed := q.role == RoleLeftHost && q.rightSource == RightSourceLANPeer
	lanFresh := lanAllowed && q.lanTrack.valid && q.lanTrack.lastUpdateNs > 0 && nowNs-q.lanTrack.lastUpdateNs < staleNs

	chosenSource := QuantizeSourceNone
	var chosen *beatSourceTrack

	switch {
	case localFresh && lanFresh:
		// Arbitrate: playing MASTER/LEAD > playing > paused MASTER/LEAD > paused; local EngineX breaks ties.
		lTier := trackPriorityTier(&q.localTrack)
		rTier := trackPriorityTier(&q.lanTrack)
		if rTier > lTier {
			chosenSource = QuantizeSourceLANPeer
			chosen = &q.lanTrack
		} else {
			chosenSource = QuantizeSourceEngineX
			chosen = &q.localTrack
		}
	case localFresh:
		chosenSource = QuantizeSourceEngineX
		chosen = &q.localTrack
	case lanFresh:
		chosenSource = QuantizeSourceLANPeer
		chosen = &q.lanTrack
	}

	var bpm, phase float64
	var beatIdx uint64
	var playing bool
	var lastUpdateNs int64
	var stale bool
	var firmwareAutoDisarmed bool
	var ageMs int64

	if chosen != nil {
		bpm, phase, beatIdx = chosen.eval(nowNs)
		if beatIdx < q.monotonicBeatFloor {
			beatIdx = q.monotonicBeatFloor
		}
		q.monotonicBeatFloor = beatIdx
		playing = chosen.playing
		lastUpdateNs = chosen.lastUpdateNs
		stale = false
		q.everHadValid = true
		q.lastValidNs = lastUpdateNs
		q.lastValidBPM = bpm
		q.lastValidPhase = phase
		q.lastValidBeatIndex = beatIdx
		q.lastValidPlaying = playing
		if nowNs >= lastUpdateNs {
			ageMs = (nowNs - lastUpdateNs) / 1_000_000
		}
	} else {
		stale = true
		lastUpdateNs = q.lastValidNs
		if q.everHadValid && lastUpdateNs > 0 && nowNs >= lastUpdateNs {
			ageNs := nowNs - lastUpdateNs
			ageMs = ageNs / 1_000_000
			if ageNs >= autoDisarmNs {
				firmwareAutoDisarmed = true
			}
			bpm = q.lastValidBPM
			phase = q.lastValidPhase
			beatIdx = q.lastValidBeatIndex
		}
		// Never keep stale metadata armed.
		if q.enabled {
			q.enabled = false
			q.logger.Logf(nowNs, "stale_disarm", "quantize auto-disarmed: beat metadata stale (age=%dms)", ageMs)
		}
	}

	if !q.usbMode && q.enabled {
		q.enabled = false
	}

	if chosenSource != q.activeSource {
		prev := q.activeSource
		q.activeSource = chosenSource
		q.logger.Logf(nowNs, "source_transition", "beat metadata source changed: %s -> %s", prev, chosenSource)
	}
	if stale != q.lastReportedStale {
		q.lastReportedStale = stale
		if stale {
			q.logger.Logf(nowNs, "stale_transition", "beat metadata became stale (age=%dms threshold=250ms)", ageMs)
		} else {
			q.logger.Logf(nowNs, "stale_transition", "beat metadata fresh (source=%s bpm=%.2f)", chosenSource, bpm)
		}
	}
	if firmwareAutoDisarmed != q.lastFirmwareAutoDis {
		q.lastFirmwareAutoDis = firmwareAutoDisarmed
		if firmwareAutoDisarmed {
			q.logger.Logf(nowNs, "fw_autodisarm", "firmware auto-disarm threshold reached (age=%dms >= 500ms)", ageMs)
		}
	}

	return QuantizeSnapshot{
		Enabled:              q.enabled,
		Armed:                q.enabled,
		BPM:                  math.Round(bpm*100) / 100,
		BeatPhase:            math.Round(phase*10000) / 10000,
		BeatIndex:            beatIdx,
		Source:               chosenSource,
		LastUpdateNs:         lastUpdateNs,
		Stale:                stale,
		USBMode:              q.usbMode,
		RightSource:          q.rightSource,
		Playing:              playing,
		StaleTimeoutMs:       QuantizeStaleTimeout.Milliseconds(),
		FirmwareAutoDisarmMs: QuantizeFirmwareAutoDisarmTimeout.Milliseconds(),
		FirmwareAutoDisarmed: firmwareAutoDisarmed,
		AgeMs:                ageMs,
		Endpoint:             q.endpointDoc,
		TxPackets:            q.txPackets,
		RxPackets:            q.rxPackets,
		SeqGaps:              q.seqGaps,
		MalformedPackets:     q.malformedPackets,
		RejectedArms:         q.rejectedArms,
	}
}

func trackPriorityTier(t *beatSourceTrack) int {
	if !t.valid {
		return -1
	}
	switch {
	case t.playing && t.master:
		return 3
	case t.playing:
		return 2
	case t.master:
		return 1
	default:
		return 0
	}
}

// BuildLocalPublishPacket builds the next outgoing EXQM packet for the local DJM-450 firmware control sink.
// Returns (pkt, true) whenever a valid source is available, or (zero, false) when stale/no valid source.
func (q *quantizeController) BuildLocalPublishPacket(nowNs int64) (QuantizePacket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	snap := q.evaluateLocked(nowNs)
	if snap.Stale || snap.Source == QuantizeSourceNone || snap.BPM <= 0 {
		return QuantizePacket{}, false
	}
	var phaseReset, master, beatIdxValid bool
	var exactBPM, exactPhase float64
	var beatIdx uint64
	var obsTsNs int64
	if snap.Source == QuantizeSourceEngineX && q.localTrack.valid {
		exactBPM, exactPhase, beatIdx = q.localTrack.eval(nowNs)
		phaseReset = q.localTrack.phaseReset
		q.localTrack.phaseReset = false
		master = q.localTrack.master
		beatIdxValid = q.localTrack.beatIndexValid
		obsTsNs = q.localTrack.lastUpdateNs
	} else if snap.Source == QuantizeSourceLANPeer && q.lanTrack.valid {
		exactBPM, exactPhase, beatIdx = q.lanTrack.eval(nowNs)
		phaseReset = q.lanTrack.phaseReset
		q.lanTrack.phaseReset = false
		master = q.lanTrack.master
		beatIdxValid = q.lanTrack.beatIndexValid
		obsTsNs = q.lanTrack.lastUpdateNs
	} else {
		return QuantizePacket{}, false
	}

	flags := QuantizeFlagValid
	if srcBits, ok := sourceToFlagBits(snap.Source); ok {
		flags |= srcBits
	}
	if snap.Playing {
		flags |= QuantizeFlagPlaying
	}
	if beatIdxValid {
		flags |= QuantizeFlagBeatIndexValid
	}
	if q.usbMode {
		flags |= QuantizeFlagUSBMode
	}
	if q.enabled && q.usbMode {
		flags |= QuantizeFlagArmed
	}
	if phaseReset {
		flags |= QuantizeFlagPhaseReset
	}
	if master {
		flags |= QuantizeFlagMaster
	}

	q.txLocalSeq++
	if q.txLocalSeq == 0 {
		q.txLocalSeq = 1
	}
	q.txPackets++
	return QuantizePacket{
		Version:     QuantizePacketVersion,
		Flags:       flags,
		Seq:         q.txLocalSeq,
		TimestampNs: uint64(maxInt64(0, obsTsNs)),
		BPM:         exactBPM,
		BeatPhase:   exactPhase,
		BeatIndex:   beatIdx,
		Source:      snap.Source,
	}, true
}

// BuildLANPeerPublishPacket builds the next outgoing EXQM packet from a Right Sender deck to Left Host.
// It publishes only the local EngineX deck on the Right SC5000, never setting the host USB/arm flags.
func (q *quantizeController) BuildLANPeerPublishPacket(nowNs int64) (QuantizePacket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	staleNs := int64(QuantizeStaleTimeout)
	if !q.localTrack.valid || q.localTrack.lastUpdateNs <= 0 || nowNs-q.localTrack.lastUpdateNs >= staleNs {
		return QuantizePacket{}, false
	}
	exactBPM, exactPhase, beatIdx := q.localTrack.eval(nowNs)
	if exactBPM <= 0 {
		return QuantizePacket{}, false
	}
	flags := QuantizeFlagValid | QuantizeFlagSourceLANPeer
	if q.localTrack.playing {
		flags |= QuantizeFlagPlaying
	}
	if q.localTrack.beatIndexValid {
		flags |= QuantizeFlagBeatIndexValid
	}
	if q.localTrack.phaseReset {
		flags |= QuantizeFlagPhaseReset
		q.localTrack.phaseReset = false
	}
	if q.localTrack.master {
		flags |= QuantizeFlagMaster
	}

	q.txLANSeq++
	if q.txLANSeq == 0 {
		q.txLANSeq = 1
	}
	q.txPackets++
	return QuantizePacket{
		Version:     QuantizePacketVersion,
		Flags:       flags,
		Seq:         q.txLANSeq,
		TimestampNs: uint64(maxInt64(0, q.localTrack.lastUpdateNs)),
		BPM:         exactBPM,
		BeatPhase:   exactPhase,
		BeatIndex:   beatIdx,
		Source:      QuantizeSourceLANPeer,
	}, true
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
