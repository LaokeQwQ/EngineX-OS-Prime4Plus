package usb4ch

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

// Test 1: Metadata packet encode/decode and malformed packet rejection.
func TestQuantizePacketEncodeDecodeAndMalformedRejection(t *testing.T) {
	in := QuantizePacket{
		Version:     QuantizePacketVersion,
		Flags:       QuantizeFlagValid | QuantizeFlagPlaying | QuantizeFlagBeatIndexValid | QuantizeFlagUSBMode | QuantizeFlagArmed | QuantizeFlagMaster,
		Seq:         0x01020304,
		TimestampNs: 0x1122334455667788,
		BPM:         128.47,
		BeatPhase:   0.7325,
		BeatIndex:   4096,
		Source:      QuantizeSourceEngineX,
	}
	var buf [QuantizePacketBytes]byte
	n, err := EncodeQuantizePacket(in, buf[:])
	if err != nil {
		t.Fatalf("EncodeQuantizePacket failed: %v", err)
	}
	if n != QuantizePacketBytes {
		t.Fatalf("encoded length = %d, want %d", n, QuantizePacketBytes)
	}

	// Verify exact big-endian wire fields.
	if string(buf[0:4]) != "EXQM" {
		t.Fatalf("magic = %q, want EXQM", string(buf[0:4]))
	}
	if got := binary.BigEndian.Uint16(buf[4:6]); got != 1 {
		t.Fatalf("version = %d, want 1", got)
	}
	if got := binary.BigEndian.Uint32(buf[8:12]); got != 0x01020304 {
		t.Fatalf("seq = 0x%x, want 0x01020304", got)
	}
	if got := binary.BigEndian.Uint64(buf[12:20]); got != 0x1122334455667788 {
		t.Fatalf("timestampNs = 0x%x, want 0x1122334455667788", got)
	}
	if got := binary.BigEndian.Uint64(buf[28:36]); got != 4096 {
		t.Fatalf("beatIndex = %d, want 4096", got)
	}

	out, err := DecodeQuantizePacket(buf[:n])
	if err != nil {
		t.Fatalf("DecodeQuantizePacket failed: %v", err)
	}
	if out.Version != 1 || out.Seq != in.Seq || out.TimestampNs != in.TimestampNs || out.BeatIndex != in.BeatIndex {
		t.Fatalf("decoded header mismatch: %+v", out)
	}
	if out.Source != QuantizeSourceEngineX {
		t.Fatalf("decoded source = %q, want %q", out.Source, QuantizeSourceEngineX)
	}
	if math.Abs(out.BPM-in.BPM) > 0.001 {
		t.Fatalf("decoded BPM = %.6f, want %.6f (<= 0.01 BPM resolution)", out.BPM, in.BPM)
	}
	if math.Abs(out.BeatPhase-in.BeatPhase) > 1e-6 || out.BeatPhase < 0 || out.BeatPhase >= 1.0 {
		t.Fatalf("decoded BeatPhase = %.9f, want %.9f in [0, 1)", out.BeatPhase, in.BeatPhase)
	}

	// Encode validation rejections: non-finite BPM, negative/oversized BPM, phase outside [0, 1), bad flags/source.
	badEncode := []struct {
		name string
		pkt  QuantizePacket
	}{
		{"nan_bpm", QuantizePacket{Flags: QuantizeFlagValid, BPM: math.NaN(), BeatPhase: 0.2, Source: QuantizeSourceEngineX}},
		{"inf_bpm", QuantizePacket{Flags: QuantizeFlagValid, BPM: math.Inf(1), BeatPhase: 0.2, Source: QuantizeSourceEngineX}},
		{"neg_bpm", QuantizePacket{Flags: QuantizeFlagValid, BPM: -120, BeatPhase: 0.2, Source: QuantizeSourceEngineX}},
		{"huge_bpm", QuantizePacket{Flags: QuantizeFlagValid, BPM: 1500, BeatPhase: 0.2, Source: QuantizeSourceEngineX}},
		{"zero_bpm_valid", QuantizePacket{Flags: QuantizeFlagValid, BPM: 0, BeatPhase: 0.2, Source: QuantizeSourceEngineX}},
		{"phase_negative", QuantizePacket{Flags: QuantizeFlagValid, BPM: 120, BeatPhase: -0.01, Source: QuantizeSourceEngineX}},
		{"phase_one", QuantizePacket{Flags: QuantizeFlagValid, BPM: 120, BeatPhase: 1.0, Source: QuantizeSourceEngineX}},
		{"phase_gt_one", QuantizePacket{Flags: QuantizeFlagValid, BPM: 120, BeatPhase: 1.5, Source: QuantizeSourceEngineX}},
		{"phase_nan", QuantizePacket{Flags: QuantizeFlagValid, BPM: 120, BeatPhase: math.NaN(), Source: QuantizeSourceEngineX}},
		{"wrong_version", QuantizePacket{Version: 2, Flags: QuantizeFlagValid, BPM: 120, BeatPhase: 0.5, Source: QuantizeSourceEngineX}},
		{"valid_without_source", QuantizePacket{Flags: QuantizeFlagValid, BPM: 120, BeatPhase: 0.5, Source: QuantizeSourceNone}},
		{"armed_without_usb", QuantizePacket{Flags: QuantizeFlagValid | QuantizeFlagArmed, BPM: 120, BeatPhase: 0.5, Source: QuantizeSourceEngineX}},
		{"reserved_flags", QuantizePacket{Flags: QuantizeFlagValid | 0x8000, BPM: 120, BeatPhase: 0.5, Source: QuantizeSourceEngineX}},
	}
	for _, tc := range badEncode {
		if _, err := EncodeQuantizePacket(tc.pkt, buf[:]); err == nil {
			t.Errorf("EncodeQuantizePacket(%s): expected error, got nil", tc.name)
		}
	}

	// Decode validation rejections: malformed lengths, bad magic, bad version, reserved source/flags, huge BPM, armed-without-USB.
	validRaw := make([]byte, QuantizePacketBytes)
	if _, err := EncodeQuantizePacket(in, validRaw); err != nil {
		t.Fatal(err)
	}
	mutate := func(fn func([]byte)) []byte {
		cp := append([]byte(nil), validRaw...)
		fn(cp)
		return cp
	}
	badDecode := []struct {
		name string
		raw  []byte
	}{
		{"too_short", validRaw[:QuantizePacketBytes-1]},
		{"too_long", append(append([]byte(nil), validRaw...), 0x00)},
		{"bad_magic", mutate(func(b []byte) { copy(b[0:4], "EX4P") })},
		{"bad_version", mutate(func(b []byte) { binary.BigEndian.PutUint16(b[4:6], 2) })},
		{"reserved_source_3", mutate(func(b []byte) { binary.BigEndian.PutUint16(b[6:8], QuantizeFlagValid|0x0003) })},
		{"reserved_high_flag", mutate(func(b []byte) { binary.BigEndian.PutUint16(b[6:8], binary.BigEndian.Uint16(b[6:8])|0x0200) })},
		{"bpm_over_max", mutate(func(b []byte) { binary.BigEndian.PutUint32(b[20:24], 1000<<16) })},
		{"valid_zero_bpm", mutate(func(b []byte) { binary.BigEndian.PutUint32(b[20:24], 0) })},
		{"armed_without_usb", mutate(func(b []byte) {
			binary.BigEndian.PutUint16(b[6:8], QuantizeFlagValid|QuantizeFlagSourceEngineX|QuantizeFlagArmed)
		})},
	}
	for _, tc := range badDecode {
		if _, err := DecodeQuantizePacket(tc.raw); err == nil {
			t.Errorf("DecodeQuantizePacket(%s): expected error, got nil", tc.name)
		}
	}
}

// Test 2: Monotonic sequence handling, duplicate suppression, and rate-limited gap/malformed logging.
func TestQuantizeMonotonicSequenceAndDuplicateSuppression(t *testing.T) {
	var logBuf bytes.Buffer
	logger := newQuantizeLogger(&logBuf)
	logger.minGapNs = 0 // allow immediate capture for verification
	q := newQuantizeController(RoleLeftHost, RightSourceLANPeer, "test", logger)

	now := int64(1_000_000_000)
	q.nowFn = func() int64 { return now }

	mkPkt := func(seq uint32, bpm, phase float64, beatIdx uint64) []byte {
		var b [QuantizePacketBytes]byte
		_, err := EncodeQuantizePacket(QuantizePacket{
			Flags:       QuantizeFlagValid | QuantizeFlagPlaying | QuantizeFlagBeatIndexValid | QuantizeFlagSourceLANPeer,
			Seq:         seq,
			TimestampNs: uint64(now),
			BPM:         bpm,
			BeatPhase:   phase,
			BeatIndex:   beatIdx,
			Source:      QuantizeSourceLANPeer,
		}, b[:])
		if err != nil {
			t.Fatal(err)
		}
		return b[:]
	}

	// Seq 0 must be rejected as malformed.
	if acc, _, err := q.IngestLANPacketAt(now, mkPkt(0, 125, 0.1, 1)); err == nil || acc {
		t.Fatalf("expected seq=0 rejection, got acc=%v err=%v", acc, err)
	}

	// Seq 10 accepted.
	if acc, _, err := q.IngestLANPacketAt(now, mkPkt(10, 125.0, 0.25, 10)); err != nil || !acc {
		t.Fatalf("seq=10 failed: acc=%v err=%v", acc, err)
	}
	firstUpdate := q.SnapshotAt(now).LastUpdateNs

	// Duplicate seq 10 at now+50ms must be ignored and must NOT refresh lastUpdateNs.
	now += int64(50 * time.Millisecond)
	if acc, _, err := q.IngestLANPacketAt(now, mkPkt(10, 130.0, 0.9, 99)); err != nil || acc {
		t.Fatalf("duplicate seq=10 should be silently ignored: acc=%v err=%v", acc, err)
	}
	if snap := q.SnapshotAt(now); snap.LastUpdateNs != firstUpdate || math.Abs(snap.BPM-125.0) > 0.01 {
		t.Fatalf("duplicate seq mutated state: %+v", snap)
	}

	// Older seq 9 at now+60ms must be ignored and must NOT refresh lastUpdateNs.
	now += int64(10 * time.Millisecond)
	if acc, _, err := q.IngestLANPacketAt(now, mkPkt(9, 140.0, 0.5, 50)); err != nil || acc {
		t.Fatalf("older seq=9 should be silently ignored: acc=%v err=%v", acc, err)
	}
	if snap := q.SnapshotAt(now); snap.LastUpdateNs != firstUpdate {
		t.Fatalf("older seq refreshed lastUpdateNs: got %d want %d", snap.LastUpdateNs, firstUpdate)
	}

	// Jump to seq 15 -> 4 missing packets (11,12,13,14) counted as seqGaps and logged.
	now += int64(20 * time.Millisecond)
	if acc, _, err := q.IngestLANPacketAt(now, mkPkt(15, 126.5, 0.4, 12)); err != nil || !acc {
		t.Fatalf("seq=15 failed: acc=%v err=%v", acc, err)
	}
	// Truncated/corrupt packet rejected and counted in malformedPackets.
	if acc, _, err := q.IngestLANPacketAt(now, []byte("EXQM-short")); err == nil || acc {
		t.Fatalf("expected truncated packet rejection, got acc=%v err=%v", acc, err)
	}
	snap := q.SnapshotAt(now)
	if snap.SeqGaps != 4 || snap.RxPackets != 2 || snap.MalformedPackets != 2 {
		t.Fatalf("unexpected counters: seqGaps=%d rx=%d malformed=%d", snap.SeqGaps, snap.RxPackets, snap.MalformedPackets)
	}
	if !strings.Contains(logBuf.String(), "sequence gap") || !strings.Contains(logBuf.String(), "malformed") {
		t.Fatalf("expected seq gap and malformed logs, got: %s", logBuf.String())
	}

	// Rate-limiting check: burst 10 malformed packets within 500ms -> only 1 log line emitted until window elapses.
	var rlBuf bytes.Buffer
	rlLogger := newQuantizeLogger(&rlBuf)
	rlQ := newQuantizeController(RoleLeftHost, RightSourceLANPeer, "test", rlLogger)
	t0 := int64(5_000_000_000)
	for i := 0; i < 10; i++ {
		_, _, _ = rlQ.IngestLANPacketAt(t0+int64(i)*int64(10*time.Millisecond), []byte("bad"))
	}
	if lines := strings.Count(rlBuf.String(), "\n"); lines != 1 {
		t.Fatalf("expected 1 rate-limited log line during burst, got %d: %s", lines, rlBuf.String())
	}
	_, _, _ = rlQ.IngestLANPacketAt(t0+int64(600*time.Millisecond), []byte("bad"))
	if !strings.Contains(rlBuf.String(), "suppressed=9") {
		t.Fatalf("expected suppressed=9 summary after rate-limit window, got: %s", rlBuf.String())
	}
}

// Test 3: Stale transition at 250 ms, auto-disarm, and firmware auto-disarm exposure at 500 ms.
func TestQuantizeStaleTransitionAt250MsAndFirmwareAutoDisarmAt500Ms(t *testing.T) {
	var logBuf bytes.Buffer
	logger := newQuantizeLogger(&logBuf)
	logger.minGapNs = 0
	q := newQuantizeController(RoleLeftHost, RightSourceLANPeer, "test", logger)

	now := int64(10_000_000_000)
	q.nowFn = func() int64 { return now }
	q.SetUSBMode(true)

	var pkt [QuantizePacketBytes]byte
	_, err := EncodeQuantizePacket(QuantizePacket{
		Flags:       QuantizeFlagValid | QuantizeFlagPlaying | QuantizeFlagBeatIndexValid | QuantizeFlagSourceLANPeer,
		Seq:         1,
		TimestampNs: uint64(now),
		BPM:         128.0,
		BeatPhase:   0.1,
		BeatIndex:   5,
		Source:      QuantizeSourceLANPeer,
	}, pkt[:])
	if err != nil {
		t.Fatal(err)
	}
	if acc, _, err := q.IngestLANPacketAt(now, pkt[:]); err != nil || !acc {
		t.Fatalf("ingest failed: acc=%v err=%v", acc, err)
	}
	// Arriving metadata must NOT implicitly arm quantization.
	if snap := q.SnapshotAt(now); snap.Enabled || snap.Stale || snap.Source != QuantizeSourceLANPeer {
		t.Fatalf("unexpected post-ingest state: %+v", snap)
	}

	// Explicitly arm in USB mode while fresh.
	if err := q.SetEnabled(true); err != nil {
		t.Fatalf("explicit arm failed: %v", err)
	}
	if snap := q.SnapshotAt(now); !snap.Enabled || snap.Stale {
		t.Fatalf("expected armed & fresh, got %+v", snap)
	}

	// At 249 ms: still fresh and armed.
	now += int64(249 * time.Millisecond)
	if snap := q.SnapshotAt(now); snap.Stale || !snap.Enabled || snap.FirmwareAutoDisarmed {
		t.Fatalf("at 249ms expected fresh+armed, got %+v", snap)
	}

	// At 250 ms: transitions to stale AND immediately auto-disarms (never keep stale metadata armed).
	now += int64(1 * time.Millisecond)
	if snap := q.SnapshotAt(now); !snap.Stale || snap.Enabled || snap.FirmwareAutoDisarmed || snap.Source != QuantizeSourceNone {
		t.Fatalf("at 250ms expected stale+disarmed+!fwAutoDisarm, got %+v", snap)
	}
	// Attempting to re-arm while stale must be rejected.
	if err := q.SetEnabled(true); !modkit.IsBad(err) {
		t.Fatalf("expected 400 rejecting arm while stale, got %v", err)
	}

	// At 500 ms: firmware auto-disarm window clearly exposed.
	now += int64(250 * time.Millisecond)
	if snap := q.SnapshotAt(now); !snap.Stale || snap.Enabled || !snap.FirmwareAutoDisarmed {
		t.Fatalf("at 500ms expected firmwareAutoDisarmed=true, got %+v", snap)
	}

	// Fresh packet recovers freshness, but MUST NOT implicitly re-arm!
	_, _ = EncodeQuantizePacket(QuantizePacket{
		Flags:       QuantizeFlagValid | QuantizeFlagPlaying | QuantizeFlagBeatIndexValid | QuantizeFlagSourceLANPeer,
		Seq:         2,
		TimestampNs: uint64(now),
		BPM:         128.0,
		BeatPhase:   0.2,
		BeatIndex:   7,
		Source:      QuantizeSourceLANPeer,
	}, pkt[:])
	if acc, _, err := q.IngestLANPacketAt(now, pkt[:]); err != nil || !acc {
		t.Fatalf("recovery packet failed: acc=%v err=%v", acc, err)
	}
	if snap := q.SnapshotAt(now); snap.Stale || snap.Enabled || snap.FirmwareAutoDisarmed || snap.Source != QuantizeSourceLANPeer {
		t.Fatalf("recovery should restore freshness without implicit arming: %+v", snap)
	}
}

// Test 4: Control-plane arm/disarm and forced-off outside USB mode.
func TestQuantizeControlPlaneArmDisarmAndForcedOffOutsideUSB(t *testing.T) {
	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var logBuf bytes.Buffer
	f.quantize.logger = newQuantizeLogger(&logBuf)
	f.quantize.logger.minGapNs = 0
	now := int64(5_000_000_000)
	f.quantize.nowFn = func() int64 { return now }

	// Seed a valid local EngineX deck while USB mode is INACTIVE.
	f.quantize.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", Playing: true, Master: true, CurrentBPM: 124.0, Beat: 1.25, PositionMS: 10000,
	})

	// Non-boolean enabled must return 400.
	if _, err := f.Action(map[string]any{"action": "set_quantize_enabled", "enabled": "yes"}); !modkit.IsBad(err) {
		t.Fatalf("expected 400 for non-boolean enabled, got %v", err)
	}

	// Arm outside USB mode must be rejected and forced false, logging rejected arm request.
	if _, err := f.Action(map[string]any{"action": "set_quantize_enabled", "enabled": true}); !modkit.IsBad(err) {
		t.Fatalf("expected 400 rejecting arm outside USB mode, got %v", err)
	}
	stObj, err := f.Status()
	if err != nil {
		t.Fatal(err)
	}
	qSnap := stObj.(object)["quantize"].(QuantizeSnapshot)
	if qSnap.Enabled || qSnap.USBMode || qSnap.RejectedArms != 1 {
		t.Fatalf("expected disarmed outside USB mode with rejectedArms=1, got %+v", qSnap)
	}
	if !strings.Contains(logBuf.String(), "rejected arm request") {
		t.Fatalf("expected rejected arm log entry, got: %s", logBuf.String())
	}

	// Activate USB 4-track mode (Left Host + enabled + DJM-450 connected).
	f.mu.Lock()
	f.enabled = true
	f.role = RoleLeftHost
	f.mixerConnected = true
	f.mu.Unlock()

	// Explicit arm succeeds in USB mode with fresh valid metadata.
	res, err := f.Action(map[string]any{"action": "set_quantize_enabled", "enabled": true})
	if err != nil {
		t.Fatalf("arm inside USB mode failed: %v", err)
	}
	qSnap = res.(object)["quantize"].(QuantizeSnapshot)
	if !qSnap.Enabled || !qSnap.USBMode || qSnap.Source != QuantizeSourceEngineX {
		t.Fatalf("expected armed inside USB mode, got %+v", qSnap)
	}

	// Outgoing packet carries FlagUSBMode and FlagArmed.
	outPkt, ok := f.quantize.BuildLocalPublishPacket(now)
	if !ok || outPkt.Flags&QuantizeFlagArmed == 0 || outPkt.Flags&QuantizeFlagUSBMode == 0 {
		t.Fatalf("expected armed+usb packet, got ok=%v flags=0x%04x", ok, outPkt.Flags)
	}

	// Leaving USB mode (e.g. DJM-450 disconnect) forces enabled to false immediately.
	f.mu.Lock()
	f.mixerConnected = false
	f.quantize.SetUSBMode(f.usbModeActiveLocked())
	f.mu.Unlock()
	if snap := f.quantize.SnapshotAt(now); snap.Enabled || snap.USBMode {
		t.Fatalf("disconnecting USB must force disarmed, got %+v", snap)
	}
	outPkt, ok = f.quantize.BuildLocalPublishPacket(now)
	if !ok || outPkt.Flags&QuantizeFlagArmed != 0 || outPkt.Flags&QuantizeFlagUSBMode != 0 {
		t.Fatalf("metadata may still publish while source is valid, but arm & usbMode bits must be 0: ok=%v flags=0x%04x", ok, outPkt.Flags)
	}

	// Re-enter USB mode, arm again, then verify explicit disarm works cleanly.
	f.mu.Lock()
	f.mixerConnected = true
	f.mu.Unlock()
	if _, err := f.Action(map[string]any{"action": "set_quantize_enabled", "enabled": true}); err != nil {
		t.Fatalf("re-arm failed: %v", err)
	}
	res, err = f.Action(map[string]any{"action": "set_quantize_enabled", "enabled": false})
	if err != nil {
		t.Fatalf("explicit disarm failed: %v", err)
	}
	if res.(object)["quantize"].(QuantizeSnapshot).Enabled {
		t.Fatalf("expected disarmed after set_quantize_enabled(false)")
	}

	// Verify exact JSON contract field names exposed by GET /status under "quantize".
	rawJSON, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal status failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		t.Fatalf("unmarshal status failed: %v", err)
	}
	qMap, ok := parsed["quantize"].(map[string]any)
	if !ok {
		t.Fatalf("missing quantize object in status JSON")
	}
	for _, key := range []string{"enabled", "bpm", "beatPhase", "beatIndex", "source", "lastUpdateNs", "stale", "usbMode", "rightSource", "firmwareAutoDisarmed"} {
		if _, exists := qMap[key]; !exists {
			t.Errorf("missing required quantize status field %q in JSON: %s", key, string(rawJSON))
		}
	}
}

// Test 5: LAN peer metadata loss while PCM packets continue uninterrupted on separate UDP ports.
func TestQuantizeLANPeerMetadataLossWhilePCMContinues(t *testing.T) {
	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Bind separate ephemeral loopback UDP sockets: one for PCM (EX4P), one for metadata (EXQM).
	pcmRx, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer pcmRx.Close()
	metaRx, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer metaRx.Close()

	txConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer txConn.Close()

	stop := make(chan struct{})
	var pcmCount atomic.Uint64
	var wg sync.WaitGroup

	// Independent PCM receiver goroutine (EX4P).
	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]byte, lanHeaderBytes+lanMaxPayload)
		floats := make([]float32, 256*4)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = pcmRx.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
			n, _, err := pcmRx.ReadFromUDP(buf)
			if err != nil {
				continue
			}
			if _, frames, _, err := DecodeLANPacketWithFlags(buf[:n], floats); err == nil && frames > 0 {
				f.rightQueue.Push(floats[:frames*4])
				pcmCount.Add(1)
			}
		}
	}()

	// Independent metadata receiver goroutine (EXQM).
	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]byte, 128)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = metaRx.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
			n, _, err := metaRx.ReadFromUDP(buf)
			if err != nil {
				continue
			}
			_, _, _ = f.quantize.IngestLANPacket(buf[:n])
		}
	}()

	f.quantize.SetControlContext(true, RoleLeftHost, RightSourceLANPeer)

	// Phase 1: send both PCM (EX4P) and valid metadata (EXQM) packets.
	samples := make([]float32, lanChunkFrames*4)
	for i := range samples {
		samples[i] = 0.25
	}
	pcmBuf := make([]byte, lanHeaderBytes+lanChunkFrames*4*3)
	var metaBuf [QuantizePacketBytes]byte

	for i := uint32(1); i <= 4; i++ {
		pn, err := EncodeLANPacketWithFlags(i, lanFlagSenderWired, samples, pcmBuf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := txConn.WriteToUDP(pcmBuf[:pn], pcmRx.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		mn, err := EncodeQuantizePacket(QuantizePacket{
			Flags:       QuantizeFlagValid | QuantizeFlagPlaying | QuantizeFlagBeatIndexValid | QuantizeFlagSourceLANPeer,
			Seq:         i,
			TimestampNs: uint64(monoNowNs()),
			BPM:         126.0,
			BeatPhase:   float64(i) * 0.1,
			BeatIndex:   uint64(i),
			Source:      QuantizeSourceLANPeer,
		}, metaBuf[:])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := txConn.WriteToUDP(metaBuf[:mn], metaRx.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Wait briefly for ingestion and arm quantization.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && f.quantize.Snapshot().Stale {
		time.Sleep(10 * time.Millisecond)
	}
	if err := f.quantize.SetEnabled(true); err != nil {
		t.Fatalf("arm with live LAN metadata failed: %v", err)
	}
	beforeLossPCM := pcmCount.Load()

	// Phase 2: stop metadata completely for >300 ms while PCM keeps streaming continuously.
	for i := uint32(5); i <= 25; i++ {
		pn, err := EncodeLANPacketWithFlags(i, lanFlagSenderWired, samples, pcmBuf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := txConn.WriteToUDP(pcmBuf[:pn], pcmRx.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond) // 21 * 15ms = 315ms (> 250ms stale threshold)
	}

	snap := f.quantize.Snapshot()
	if !snap.Stale || snap.Enabled {
		t.Fatalf("expected stale=true and auto-disarmed after metadata loss, got %+v", snap)
	}
	afterLossPCM := pcmCount.Load()
	if afterLossPCM-beforeLossPCM < 18 {
		t.Fatalf("PCM stream stalled during metadata loss: before=%d after=%d", beforeLossPCM, afterLossPCM)
	}

	// Verify PCM queue still yields non-silent audio frames cleanly.
	out := make([]float32, 128*4)
	active, _, _ := f.rightQueue.Pop(out, 128)
	if !active {
		t.Fatalf("expected rightQueue to remain active during metadata loss")
	}

	close(stop)
	wg.Wait()
}

// Test 6: Play, pause, seek, deck-layer change, beatgrid phase reset, and end-to-end loopback clock -> EXQM UDP.
func TestQuantizePlayPauseSeekLayerChangeAndPhaseReset(t *testing.T) {
	q := newQuantizeController(RoleLeftHost, RightSourceOff, "test", newQuantizeLogger(&bytes.Buffer{}))
	now := int64(20_000_000_000)
	q.nowFn = func() int64 { return now }
	q.SetUSBMode(true)

	// 1) Initial PLAY on Deck 1 @ 120 BPM (2 beats/sec = 0.002 beats/ms), beat=0.20, pos=10000ms.
	if imm := q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 120.0, CurrentBPM: 120.0, Beat: 0.20, PositionMS: 10000,
	}); !imm {
		t.Fatalf("expected immediate trigger on initial play")
	}
	p1, ok := q.BuildLocalPublishPacket(now)
	if !ok || p1.Flags&QuantizeFlagPlaying == 0 || math.Abs(p1.BeatPhase-0.20) > 1e-4 {
		t.Fatalf("unexpected play packet: ok=%v pkt=%+v", ok, p1)
	}

	// Advance 100 ms monotonic: at 120 BPM, phase advances +0.20 -> 0.40, beatIndex stays monotonic.
	now += int64(100 * time.Millisecond)
	sMid := q.SnapshotAt(now)
	if math.Abs(sMid.BeatPhase-0.40) > 0.01 {
		t.Fatalf("expected extrapolated phase ~0.40, got %.4f", sMid.BeatPhase)
	}

	// 2) PAUSE on Deck 1: must trigger immediate update and freeze phase across subsequent elapsed time.
	if imm := q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: false, Master: true,
		BPM: 120.0, CurrentBPM: 120.0, Beat: 0.40, PositionMS: 10100,
	}); !imm {
		t.Fatalf("expected immediate trigger on pause")
	}
	pPause, ok := q.BuildLocalPublishPacket(now)
	if !ok || pPause.Flags&QuantizeFlagPlaying != 0 {
		t.Fatalf("expected paused packet with Playing=0, got ok=%v flags=0x%04x", ok, pPause.Flags)
	}
	now += int64(150 * time.Millisecond)
	sPaused := q.SnapshotAt(now)
	if math.Abs(sPaused.BeatPhase-0.40) > 0.005 {
		t.Fatalf("paused phase should stay frozen at 0.40, got %.4f", sPaused.BeatPhase)
	}

	// 3) RESUME PLAY + SEEK (+15 seconds jump): immediate update with FlagPhaseReset and monotonic beatIndex.
	prevIdx := sPaused.BeatIndex
	if imm := q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 120.0, CurrentBPM: 120.0, Beat: 2.85, PositionMS: 25100,
	}); !imm {
		t.Fatalf("expected immediate trigger on play+seek")
	}
	pSeek, ok := q.BuildLocalPublishPacket(now)
	if !ok || pSeek.Flags&QuantizeFlagPhaseReset == 0 || pSeek.BeatIndex < prevIdx || math.Abs(pSeek.BeatPhase-0.85) > 0.005 {
		t.Fatalf("unexpected seek packet: ok=%v pkt=%+v prevIdx=%d", ok, pSeek, prevIdx)
	}
	prevIdx = pSeek.BeatIndex

	// 4) BEATGRID PHASE RESET (small time delta, big phase jump on same deck): immediate + FlagPhaseReset.
	now += int64(50 * time.Millisecond)
	if imm := q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 120.0, CurrentBPM: 120.0, Beat: 2.15, PositionMS: 25150,
	}); !imm {
		t.Fatalf("expected immediate trigger on beatgrid phase reset")
	}
	pReset, ok := q.BuildLocalPublishPacket(now)
	if !ok || pReset.Flags&QuantizeFlagPhaseReset == 0 || pReset.BeatIndex < prevIdx || math.Abs(pReset.BeatPhase-0.15) > 0.005 {
		t.Fatalf("unexpected phase-reset packet: ok=%v pkt=%+v prevIdx=%d", ok, pReset, prevIdx)
	}
	prevIdx = pReset.BeatIndex

	// 5) DECK-LAYER CHANGE (Deck 1 -> Deck 2): immediate + FlagPhaseReset + monotonic beatIndex.
	now += int64(40 * time.Millisecond)
	if imm := q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 2, Source: "local", SourceID: "local:2", Playing: true, Master: true,
		BPM: 132.0, CurrentBPM: 132.0, Beat: 1.50, PositionMS: 42000,
	}); !imm {
		t.Fatalf("expected immediate trigger on deck-layer change")
	}
	pLayer, ok := q.BuildLocalPublishPacket(now)
	if !ok || pLayer.Flags&QuantizeFlagPhaseReset == 0 || pLayer.BeatIndex < prevIdx || math.Abs(pLayer.BPM-132.0) > 0.01 {
		t.Fatalf("unexpected layer-change packet: ok=%v pkt=%+v prevIdx=%d", ok, pLayer, prevIdx)
	}

	// 6) End-to-end loopback HTTP /v1/enginex/clock client + local UDP sink emission.
	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer httpLn.Close()
	go func() {
		for {
			conn, err := httpLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 512)
				_, _ = c.Read(buf)
				body, _ := json.Marshal(map[string]any{
					"clockApi": true,
					"now":      time.Now().UnixMilli(),
					"decks": []engineClockDeck{{
						Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
						BPM: 128.0, CurrentBPM: 128.0, Beat: 3.5, PositionMS: 5000,
					}},
				})
				fmt.Fprintf(c, "HTTP/1.0 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
			}(conn)
		}
	}()

	sinkRx, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer sinkRx.Close()

	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.webUIURL = "http://" + httpLn.Addr().String()
	f.quantizeTarget = "udp://" + sinkRx.LocalAddr().String()

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.runQuantizeLeftHost(stop, RightSourceOff)
	}()

	raw := make([]byte, 128)
	_ = sinkRx.SetReadDeadline(time.Now().Add(1 * time.Second))
	n, _, err := sinkRx.ReadFromUDP(raw)
	close(stop)
	<-done
	if err != nil {
		t.Fatalf("did not receive EXQM packet from runQuantizeLeftHost: %v", err)
	}
	got, err := DecodeQuantizePacket(raw[:n])
	if err != nil {
		t.Fatalf("DecodeQuantizePacket failed: %v", err)
	}
	if got.Source != QuantizeSourceEngineX || math.Abs(got.BPM-128.0) > 0.01 || got.Flags&QuantizeFlagArmed != 0 {
		t.Fatalf("unexpected live EXQM packet: %+v", got)
	}
}

// Test 7: Restart defaults to disarmed (armed state is never persisted to config.json).
func TestQuantizeRestartDefaultsToDisarmed(t *testing.T) {
	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	now := int64(30_000_000_000)
	f.quantize.nowFn = func() int64 { return now }
	f.quantize.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", Playing: true, Master: true, CurrentBPM: 125.0, Beat: 0.5, PositionMS: 2000,
	})
	f.mu.Lock()
	f.enabled = true
	f.role = RoleLeftHost
	f.mixerConnected = true
	f.mu.Unlock()

	if _, err := f.Action(map[string]any{"action": "set_quantize_enabled", "enabled": true}); err != nil {
		t.Fatalf("arm failed: %v", err)
	}
	if !f.quantize.SnapshotAt(now).Enabled {
		t.Fatalf("expected armed before restart")
	}
	// Trigger a config save via another valid action and verify config.json has no armed field.
	if _, err := f.Action(map[string]any{"action": "set_link_mode", "linkMode": LinkModeEthernet}); err != nil {
		t.Fatalf("set_link_mode failed: %v", err)
	}
	f.Close()

	cfgBytes, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if strings.Contains(strings.ToLower(string(cfgBytes)), "quantize") || strings.Contains(strings.ToLower(string(cfgBytes)), "armed") {
		t.Fatalf("config.json must not persist quantize armed state: %s", string(cfgBytes))
	}

	// Simulate process restart with the exact same state directory.
	f2, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	stObj, err := f2.Status()
	if err != nil {
		t.Fatal(err)
	}
	qSnap := stObj.(object)["quantize"].(QuantizeSnapshot)
	if qSnap.Enabled || qSnap.Armed {
		t.Fatalf("after restart, quantize must default to disarmed, got %+v", qSnap)
	}
}

// Test 8: Task 44 provenance & freshness — cached GETs, pre-aged observations, and replayed
// LAN timestamps never extend the 250 ms stale / 500 ms auto-disarm window.
func TestQuantizeTask44ProvenanceAndFreshness(t *testing.T) {
	q := newQuantizeController(RoleLeftHost, RightSourceLANPeer, "test", newQuantizeLogger(&bytes.Buffer{}))
	now := int64(50_000_000_000)
	q.nowFn = func() int64 { return now }
	q.SetUSBMode(true)

	ageZero := int64(0)
	q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 128.0, CurrentBPM: 128.0, Beat: 1.0, PositionMS: 5000,
		ObservedAt: 1700000001000, ObservedAgeMs: &ageZero,
	})
	if err := q.SetEnabled(true); err != nil {
		t.Fatalf("arm with fresh observedAt failed: %v", err)
	}
	firstUpdate := q.SnapshotAt(now).LastUpdateNs

	// Repeated GET /v1/enginex/clock 120 ms later with the SAME observedAt must NOT refresh lastUpdateNs.
	now += int64(120 * time.Millisecond)
	age120 := int64(120)
	q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 128.0, CurrentBPM: 128.0, Beat: 1.256, PositionMS: 5120,
		ObservedAt: 1700000001000, ObservedAgeMs: &age120,
	})
	if snap := q.SnapshotAt(now); snap.LastUpdateNs != firstUpdate || snap.Stale || !snap.Enabled {
		t.Fatalf("cached GET at 120ms should keep original lastUpdateNs and remain fresh: %+v", snap)
	}

	// At 260 ms total age, another repeated GET with same observedAt must transition to stale + auto-disarm.
	now += int64(140 * time.Millisecond)
	age260 := int64(260)
	q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 128.0, CurrentBPM: 128.0, Beat: 1.55, PositionMS: 5260,
		ObservedAt: 1700000001000, ObservedAgeMs: &age260,
	})
	if snap := q.SnapshotAt(now); !snap.Stale || snap.Enabled {
		t.Fatalf("cached GET past 250ms must become stale and auto-disarm: %+v", snap)
	}

	// A brand-new deck observation already aged >= 250 ms on arrival must also be rejected as stale.
	now += int64(300 * time.Millisecond)
	age300 := int64(300)
	q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 128.0, CurrentBPM: 128.0, Beat: 2.0, PositionMS: 5560,
		ObservedAt: 1700000001300, ObservedAgeMs: &age300,
	})
	if snap := q.SnapshotAt(now); !snap.Stale || !snap.FirmwareAutoDisarmed {
		t.Fatalf("pre-aged >=250ms sample must remain stale and expose firmwareAutoDisarmed at >=500ms: %+v", snap)
	}

	// Outgoing EXQM packet carries original source observation timestamp, not arbitrary publish time.
	age40 := int64(40)
	q.ObserveEngineDeckAt(now, &engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 128.0, CurrentBPM: 128.0, Beat: 2.1, PositionMS: 5600,
		ObservedAt: 1700000001560, ObservedAgeMs: &age40,
	})
	p1, ok := q.BuildLANPeerPublishPacket(now)
	if !ok || p1.TimestampNs != uint64(now-int64(40*time.Millisecond)) {
		t.Fatalf("expected capture TimestampNs = now-40ms, got ok=%v ts=%d want=%d", ok, p1.TimestampNs, now-int64(40*time.Millisecond))
	}
	// A 40 ms heartbeat publish with no newer observation keeps the exact same capture TimestampNs.
	p2, ok := q.BuildLANPeerPublishPacket(now + int64(40*time.Millisecond))
	if !ok || p2.TimestampNs != p1.TimestampNs {
		t.Fatalf("heartbeat publish without new observation must not advance capture TimestampNs: p1=%d p2=%d", p1.TimestampNs, p2.TimestampNs)
	}

	// LAN receiver rejects a higher-seq replay whose sender capture TimestampNs did not advance.
	rx := newQuantizeController(RoleLeftHost, RightSourceLANPeer, "test", newQuantizeLogger(&bytes.Buffer{}))
	rxNow := int64(60_000_000_000)
	rx.nowFn = func() int64 { return rxNow }
	var raw1, raw2 [QuantizePacketBytes]byte
	_, _ = EncodeQuantizePacket(p1, raw1[:])
	_, _ = EncodeQuantizePacket(p2, raw2[:])
	if acc, _, err := rx.IngestLANPacketAt(rxNow, raw1[:]); err != nil || !acc {
		t.Fatalf("first LAN packet failed: acc=%v err=%v", acc, err)
	}
	rxFirst := rx.SnapshotAt(rxNow).LastUpdateNs
	rxNow += int64(100 * time.Millisecond)
	if acc, _, err := rx.IngestLANPacketAt(rxNow, raw2[:]); err != nil || acc {
		t.Fatalf("replayed capture TimestampNs with higher seq must be ignored: acc=%v err=%v", acc, err)
	}
	if snap := rx.SnapshotAt(rxNow); snap.LastUpdateNs != rxFirst {
		t.Fatalf("replayed capture TimestampNs refreshed lastUpdateNs: got %d want %d", snap.LastUpdateNs, rxFirst)
	}
}

func TestQuantizeConcurrentControlContextAndSinkBind(t *testing.T) {
	q := newQuantizeController(RoleLeftHost, RightSourceOff, "test", newQuantizeLogger(&bytes.Buffer{}))
	q.SetUSBMode(true)
	q.ObserveEngineDeck(&engineClockDeck{
		Deck: 1, Source: "local", SourceID: "local:1", Playing: true, Master: true,
		BPM: 128.0, CurrentBPM: 128.0, Beat: 1.0, PositionMS: 5000,
	})

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				q.SetControlContext(true, RoleLeftHost, RightSourceOff)
				_ = q.SetEnabled(true)
				_ = q.SetEnabled(false)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = q.Snapshot()
			}
		}
	}()
	time.Sleep(40 * time.Millisecond)
	close(stop)
	wg.Wait()

	loSink, err := openQuantizeSink("udp://127.0.0.1:17846")
	if err != nil {
		t.Fatalf("open loopback sink: %v", err)
	}
	defer loSink.Close()
	if ip := loSink.udpConn.LocalAddr().(*net.UDPAddr).IP; !ip.IsLoopback() {
		t.Fatalf("loopback target bound non-loopback local IP %v", ip)
	}

	extSink, err := openQuantizeSink("udp://192.0.2.1:17846")
	if err != nil {
		t.Fatalf("open non-loopback sink: %v", err)
	}
	defer extSink.Close()
	if ip := extSink.udpConn.LocalAddr().(*net.UDPAddr).IP; ip.IsLoopback() {
		t.Fatalf("non-loopback target bound loopback local IP %v", ip)
	}
}
