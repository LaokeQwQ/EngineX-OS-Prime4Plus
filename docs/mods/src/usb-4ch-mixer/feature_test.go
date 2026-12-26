package usb4ch

import (
	"errors"
	"math"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

func TestFloatS24RoundTripAndClamp(t *testing.T) {
	in := []float32{0.0, 0.5, -0.5, 0.999999, -1.0, 1.5, -1.5, float32(math.NaN())}
	packed := make([]byte, len(in)*3)
	Float32ToS24_3LE(in, packed)

	out := make([]float32, len(in))
	S24_3LEToFloat32(packed, out)

	want := []float32{0.0, 0.5, -0.5, 1.0, -1.0, 1.0, -1.0, 0.0}
	for i := range want {
		if math.Abs(float64(out[i]-want[i])) > 1e-5 {
			t.Fatalf("idx %d: got %f, want %f (raw=%x)", i, out[i], want[i], packed[i*3:i*3+3])
		}
	}
}

func TestInterleave8DJM450Order(t *testing.T) {
	// Left: [LA_L, LA_R, LB_L, LB_R], Right: [RA_L, RA_R, RB_L, RB_R]
	// DJM-450 8ch order: [LA_L, LA_R, RA_L, RA_R, LB_L, LB_R, RB_L, RB_R]
	left := []float32{0.1, 0.2, 0.5, 0.6}
	right := []float32{0.3, 0.4, 0.7, 0.8}
	out := make([]float32, 8)
	Interleave8(left, right, out, 1)

	want := []float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("slot %d: got %v, want %v", i, out[i], want[i])
		}
	}
}

func TestFourDistinctVerificationTones(t *testing.T) {
	var gen ToneGen
	const frames = 4800 // 100 ms @ 48 kHz
	buf := make([]float32, frames*8)
	label := gen.Fill8("all", buf, frames)
	if label != "all" {
		t.Fatalf("label = %q, want all", label)
	}

	// Measure Goertzel / DFT energy of each stereo pair at all 4 test frequencies
	// to prove each channel group carries ONLY its own exact frequency!
	freqs := [4]float64{FreqLeftA, FreqRightA, FreqLeftB, FreqRightB}
	for pair := 0; pair < 4; pair++ {
		bestIdx := -1
		bestMag := 0.0
		for fIdx, freq := range freqs {
			var re, im float64
			for n := 0; n < frames; n++ {
				s := float64(buf[n*8+pair*2])
				if buf[n*8+pair*2] != buf[n*8+pair*2+1] {
					t.Fatalf("pair %d frame %d L/R mismatch", pair, n)
				}
				ang := 2.0 * math.Pi * freq * float64(n) / SampleRate
				re += s * math.Cos(ang)
				im -= s * math.Sin(ang)
			}
			mag := math.Hypot(re, im) / float64(frames)
			if mag > bestMag {
				bestMag = mag
				bestIdx = fIdx
			}
		}
		if bestIdx != pair {
			t.Fatalf("pair %d dominant freq index = %d, want %d", pair, bestIdx, pair)
		}
		if bestMag < 0.10 || bestMag > 0.15 {
			t.Fatalf("pair %d tone magnitude = %.4f, want ~%.4f", pair, bestMag, ToneAmplitude/2)
		}
	}

	// Verify solo CH3 (Left B -> slots 4-5) leaves CH1, CH2, CH4 completely silent.
	gen.Reset()
	label = gen.Fill8("ch3", buf, 256)
	if label != "ch3" {
		t.Fatalf("solo label = %q, want ch3", label)
	}
	for f := 0; f < 256; f++ {
		for _, silentSlot := range []int{0, 1, 2, 3, 6, 7} {
			if buf[f*8+silentSlot] != 0 {
				t.Fatalf("ch3 solo leaked into slot %d: %v", silentSlot, buf[f*8+silentSlot])
			}
		}
	}
}

func TestDriftQueueTracksClockOffsetWithoutDropout(t *testing.T) {
	// Test both 256f primary (768f target = 16.0 ms) and 128f fallback cadence with smooth PLL.
	for _, tc := range []struct {
		name   string
		period int
		target float64
		blocks int
	}{
		{"primary-256f", 256, driftTargetFill, 3750}, // 20 seconds @ 187.5 Hz
		{"ethernet-256f", 256, driftTargetFillEthernet, 3750},
		{"fallback-128f", 128, driftTargetFill, 7500}, // 20 seconds @ 375 Hz
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := NewDriftQueue(tc.target)
			inChunk := make([]float32, 225*4)
			outChunk := make([]float32, tc.period*4)
			phase := 0.0
			prodAcc := 0.0
			activeBlocks := 0
			var lastPPM float64
			for block := 0; block < tc.blocks; block++ {
				prodAcc += float64(tc.period) * 1.00008
				for prodAcc >= 225.0 {
					for i := 0; i < 225; i++ {
						v := float32(0.5 * math.Sin(2*math.Pi*440.0*phase/48000.0))
						inChunk[i*4+0] = v
						inChunk[i*4+1] = v
						inChunk[i*4+2] = -v
						inChunk[i*4+3] = -v
						phase++
					}
					q.Push(inChunk)
					prodAcc -= 225.0
				}
				var active bool
				active, _, lastPPM = q.Pop(outChunk, tc.period)
				if active {
					activeBlocks++
				}
			}
			over, under := q.Stats()
			if over != 0 || under != 0 {
				t.Fatalf("unexpected drift queue drops: overruns=%d underruns=%d", over, under)
			}
			if activeBlocks < tc.blocks-20 {
				t.Fatalf("activeBlocks = %d, want >= %d", activeBlocks, tc.blocks-20)
			}
			if lastPPM < 40 || lastPPM > 130 {
				t.Fatalf("steady-state driftPpm = %.1f, want locked near +80 ppm [40..130]", lastPPM)
			}
		})
	}
}

func TestLANPacketRoundTrip(t *testing.T) {
	in := make([]float32, lanChunkFrames*4)
	for i := range in {
		in[i] = float32(math.Sin(float64(i)*0.1) * 0.5)
	}
	pkt := make([]byte, lanHeaderBytes+lanChunkFrames*4*3)
	n, err := EncodeLANPacketWithFlags(42, lanFlagSenderWired, in, pkt)
	if err != nil {
		t.Fatal(err)
	}
	wantSize := lanHeaderBytes + lanChunkFrames*4*3
	if n != wantSize {
		t.Fatalf("packet size = %d, want %d", n, wantSize)
	}
	out := make([]float32, lanChunkFrames*4)
	seq, frames, flags, err := DecodeLANPacketWithFlags(pkt[:n], out)
	if err != nil {
		t.Fatal(err)
	}
	if seq != 42 || frames != lanChunkFrames || flags != lanFlagSenderWired {
		t.Fatalf("got seq=%d frames=%d flags=%#x, want 42/%d/%#x", seq, frames, flags, lanChunkFrames, lanFlagSenderWired)
	}
	for i := range in {
		if math.Abs(float64(in[i]-out[i])) > 1e-5 {
			t.Fatalf("sample %d mismatch: %f vs %f", i, in[i], out[i])
		}
	}
}

func TestDriftQueueAbsorbsWiFiJitterAndTrimsBurst(t *testing.T) {
	q := NewDriftQueue(driftTargetFillWiFi) // 1440 frames = 30 ms
	inChunk := make([]float32, lanChunkFrames*4)
	outChunk := make([]float32, 128*4)

	// Simulate 5 seconds of 96-frame UDP packets with periodic 22 ms Wi-Fi stalls (every 0.5 s):
	// must experience ZERO underruns and ZERO overruns.
	var pending int
	for block := 0; block < 1875; block++ {
		if block%188 >= 100 && block%188 < 108 {
			// 8 * 2.67 ms = 21.3 ms Wi-Fi stall: packets queue in router/AP.
			pending += 128
		} else {
			pending += 128
			for pending >= lanChunkFrames {
				for i := range inChunk {
					inChunk[i] = 0.25
				}
				q.Push(inChunk)
				pending -= lanChunkFrames
			}
		}
		q.Pop(outChunk, 128)
	}
	over, under := q.Stats()
	if over != 0 || under != 0 {
		t.Fatalf("Wi-Fi 21 ms jitter caused drops: overruns=%d underruns=%d", over, under)
	}

	// Switching to wired target (768f) and receiving a sudden 3000-frame backlog must trim promptly.
	q.SetTargetFill(driftTargetFill)
	big := make([]float32, 3000*4)
	q.Push(big)
	_, fill, _ := q.Pop(outChunk, 128)
	if fill > 1100 {
		t.Fatalf("expected burst trim near 768f, got smoothFill=%.1f", fill)
	}
}

func TestPeerSelectorPrefersWiredAndFailsOver(t *testing.T) {
	var sel peerSelector
	t0 := time.Unix(1000, 0)

	wifi := peerRoute{PeerIP: "192.168.1.108", LocalIP: "192.168.1.187", Transport: "wifi", Wired: false}
	eth := peerRoute{PeerIP: "169.254.10.1", LocalIP: "169.254.10.2", Transport: "ethernet", Wired: true}

	if got := sel.Observe(t0, wifi, LinkModeAuto); got != wifi {
		t.Fatalf("expected wifi route, got %+v", got)
	}
	if got := sel.Observe(t0.Add(time.Second), eth, LinkModeAuto); got != eth {
		t.Fatalf("expected ethernet route to preempt wifi, got %+v", got)
	}
	// Fresh Wi-Fi beacon must NOT preempt active Ethernet link in auto mode.
	if got := sel.Observe(t0.Add(2*time.Second), wifi, LinkModeAuto); got != eth {
		t.Fatalf("wifi beacon preempted live ethernet: got %+v", got)
	}
	// Explicit Wi-Fi mode must select Wi-Fi even while Ethernet is fresh.
	if got, ok := sel.Best(t0.Add(2*time.Second), LinkModeWiFi); !ok || got != wifi {
		t.Fatalf("wifi-only mode expected wifi, got %+v (ok=%v)", got, ok)
	}
	// Once Ethernet beacon times out (>4s), auto falls back to Wi-Fi while ethernet-only returns empty.
	if got, ok := sel.Best(t0.Add(6*time.Second), LinkModeAuto); !ok || got != wifi {
		t.Fatalf("expected failover to wifi after wired timeout, got %+v (ok=%v)", got, ok)
	}
	if got, ok := sel.Best(t0.Add(6*time.Second), LinkModeEthernet); ok {
		t.Fatalf("ethernet-only mode should not fail over to wifi, got %+v", got)
	}
}

func TestDirectedBroadcastAndIfaceMatch(t *testing.T) {
	_, ethNet, _ := net.ParseCIDR("169.254.10.1/16")
	ethNet.IP = net.ParseIP("169.254.10.1").To4()
	if b := directedBroadcastIPv4(ethNet); b == nil || b.String() != "169.254.255.255" {
		t.Fatalf("eth bcast = %v, want 169.254.255.255", b)
	}
	_, wifiNet, _ := net.ParseCIDR("192.168.1.108/24")
	wifiNet.IP = net.ParseIP("192.168.1.108").To4()
	if b := directedBroadcastIPv4(wifiNet); b == nil || b.String() != "192.168.1.255" {
		t.Fatalf("wifi bcast = %v, want 192.168.1.255", b)
	}

	ifaces := []ifaceIPv4{
		{Name: "wlan0", IP: wifiNet.IP, Net: wifiNet, Transport: "wifi", Wired: false},
		{Name: "eth0", IP: ethNet.IP, Net: ethNet, Transport: "ethernet", Wired: true},
	}
	lip, tr, wired := matchLocalIfaceIn(ifaces, net.ParseIP("169.254.10.2"), true)
	if lip != "169.254.10.1" || tr != "ethernet" || !wired {
		t.Fatalf("match eth0 = (%s, %s, %v), want (169.254.10.1, ethernet, true)", lip, tr, wired)
	}
	lip, tr, wired = matchLocalIfaceIn(ifaces, net.ParseIP("192.168.1.187"), false)
	if lip != "192.168.1.108" || tr != "wifi" || wired {
		t.Fatalf("match wlan0 = (%s, %s, %v), want (192.168.1.108, wifi, false)", lip, tr, wired)
	}
}

func TestFeatureActionsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Validate bad actions return 400.
	if _, err := f.Action(map[string]any{"action": "set_role", "role": "bogus"}); !modkit.IsBad(err) {
		t.Fatalf("expected 400 for bad role, got %v", err)
	}
	if _, err := f.Action(map[string]any{"action": "set_right_source", "rightSource": "invalid"}); !modkit.IsBad(err) {
		t.Fatalf("expected 400 for bad rightSource, got %v", err)
	}
	if _, err := f.Action(map[string]any{"action": "set_test_tone", "mode": "ch9"}); !modkit.IsBad(err) {
		t.Fatalf("expected 400 for bad test tone, got %v", err)
	}
	if _, err := f.Action(map[string]any{"action": "set_link_mode", "linkMode": "bluetooth"}); !modkit.IsBad(err) {
		t.Fatalf("expected 400 for bad linkMode, got %v", err)
	}

	// Valid settings persist cleanly across reload.
	for _, role := range []string{RoleAuto, RoleLeftHost, RoleRightHost, RoleLeftSender, RoleRightSender} {
		if _, err := f.Action(map[string]any{"action": "set_role", "role": role}); err != nil {
			t.Fatalf("set_role %s: %v", role, err)
		}
		fReload, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if fReload.role != role {
			fReload.Close()
			t.Fatalf("persisted role = %q, want %q", fReload.role, role)
		}
		fReload.Close()
	}
	if _, err := f.Action(map[string]any{"action": "set_role", "role": RoleRightSender}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Action(map[string]any{"action": "set_right_source", "rightSource": RightSourceUSBCapture}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Action(map[string]any{"action": "set_link_mode", "linkMode": LinkModeEthernet}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Action(map[string]any{"action": "set_peer_host", "peerHost": "192.168.1.108"}); err != nil {
		t.Fatal(err)
	}

	f2, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	if f2.role != RoleRightSender || f2.rightSource != RightSourceUSBCapture || f2.linkMode != LinkModeEthernet || f2.peerHost != "192.168.1.108" {
		t.Fatalf("persisted config mismatch: role=%s right=%s link=%s peer=%s", f2.role, f2.rightSource, f2.linkMode, f2.peerHost)
	}
}

func TestParseDeckSide(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"13", "left"},
		{"31", "left"},
		{"1", "left"},
		{"3", "left"},
		{"left", "left"},
		{"", "left"},
		{"24", "right"},
		{"42", "right"},
		{"2", "right"},
		{"4", "right"},
		{"right", "right"},
		{"right-host", "right"},
		{"right-sender", "right"},
	}
	for _, tc := range cases {
		if got := parseDeckSide(tc.in); got != tc.want {
			t.Fatalf("parseDeckSide(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMixHost8PreservesPhysicalChannelOrder(t *testing.T) {
	// Left audio: A=[0.1, 0.2], B=[0.5, 0.6]; Right audio: A=[0.3, 0.4], B=[0.7, 0.8].
	// Regardless of which side hosts the DJM-450 over USB, CH1..CH4 must stay:
	// [LeftA_L, LeftA_R, RightA_L, RightA_R, LeftB_L, LeftB_R, RightB_L, RightB_R].
	leftAudio := []float32{0.1, 0.2, 0.5, 0.6}
	rightAudio := []float32{0.3, 0.4, 0.7, 0.8}
	want := []float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8}

	gotLeftHost := make([]float32, 8)
	mixHost8("left", leftAudio, rightAudio, gotLeftHost, 1)
	for i := range want {
		if gotLeftHost[i] != want[i] {
			t.Fatalf("left-host slot %d = %v, want %v", i, gotLeftHost[i], want[i])
		}
	}

	gotRightHost := make([]float32, 8)
	mixHost8("right", rightAudio, leftAudio, gotRightHost, 1)
	for i := range want {
		if gotRightHost[i] != want[i] {
			t.Fatalf("right-host slot %d = %v, want %v", i, gotRightHost[i], want[i])
		}
	}
}

func TestFillLeft4VerificationTones(t *testing.T) {
	var gen ToneGen
	const frames = 4800
	buf := make([]float32, frames*4)
	label := gen.FillLeft4("all", buf, frames)
	if label != "all" {
		t.Fatalf("label = %q, want all", label)
	}
	freqs := [2]float64{FreqLeftA, FreqLeftB}
	for pair := 0; pair < 2; pair++ {
		bestIdx := -1
		bestMag := 0.0
		for fIdx, freq := range freqs {
			var re, im float64
			for n := 0; n < frames; n++ {
				s := float64(buf[n*4+pair*2])
				if buf[n*4+pair*2] != buf[n*4+pair*2+1] {
					t.Fatalf("pair %d frame %d L/R mismatch", pair, n)
				}
				ang := 2.0 * math.Pi * freq * float64(n) / SampleRate
				re += s * math.Cos(ang)
				im -= s * math.Sin(ang)
			}
			mag := math.Hypot(re, im) / float64(frames)
			if mag > bestMag {
				bestMag = mag
				bestIdx = fIdx
			}
		}
		if bestIdx != pair {
			t.Fatalf("pair %d dominant freq index = %d, want %d", pair, bestIdx, pair)
		}
	}
}

func TestAutoRoleDetectsPlugAndUnplugOnRightAndLeft(t *testing.T) {
	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var plugged atomic.Bool
	var side atomic.Value
	side.Store("right")

	f.autoProbeInterval = 15 * time.Millisecond
	f.clockPollFunc = func() *engineClockDeck { return nil }
	f.readDeckSide = func() string {
		s, _ := side.Load().(string)
		return s
	}
	f.discoverDevices = func() []PCMDevice {
		if !plugged.Load() {
			return nil
		}
		return []PCMDevice{{
			Card: 3, ID: "DJM450", Name: "DJM-450", USBID: "2b73:0013",
			Device: "hw:3,0", HasPlayback: true, PlayChans: 8, IsDJM450: true,
		}}
	}
	f.openPlaybackFunc = func(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (pcmPlayback, error) {
		return nil, errors.New("fake pcm unavailable")
	}

	// Avoid binding real UDP receiver ports during test by keeping rightSource = off.
	if _, err := f.Action(map[string]any{"action": "set_right_source", "rightSource": RightSourceOff}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Action(map[string]any{"action": "set_role", "role": RoleAuto}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Action(map[string]any{"action": "enable"}); err != nil {
		t.Fatal(err)
	}

	waitRole := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			stAny, err := f.Status()
			if err != nil {
				t.Fatal(err)
			}
			st := stAny.(object)
			if st["activeRole"] == want {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		stAny, _ := f.Status()
		t.Fatalf("timed out waiting for activeRole=%q; status=%+v", want, stAny)
	}

	// 1. Unplugged on right deck -> acts as right-sender.
	waitRole(RoleRightSender)

	// 2. DJM-450 plugged into right deck -> switches automatically to right-host.
	plugged.Store(true)
	waitRole(RoleRightHost)

	// 3. DJM-450 unplugged -> switches back to right-sender.
	plugged.Store(false)
	waitRole(RoleRightSender)

	// 4. On left deck when DJM-450 is plugged -> becomes left-host.
	side.Store("left")
	plugged.Store(true)
	waitRole(RoleLeftHost)
}
