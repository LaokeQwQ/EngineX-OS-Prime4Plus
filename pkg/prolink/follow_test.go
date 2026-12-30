package prolink

import (
	"encoding/binary"
	"math"
	"math/rand"
	"net"
	"testing"
	"time"
)

// A deck of ours and a CDJ, both on a clock of the test. The deck does what the follower says, a quarter of a second late, as on a unit: the
// screen's report, our answer, Engine.
type besideBench struct {
	t           *testing.T
	now         time.Time
	rnd         *rand.Rand
	lead        leadLine
	leadAt      float64 // beats since the beginning
	leadBPM     float64 // as it is heard
	leadTrack   float64
	deckAt      float64
	track       float64
	pitch       float64
	f           Follower
	beat, bar   bool
	jumps       int
	orders      []besideOrder
	unknownTill time.Time
	every       int64     // ms from one report to the next, 100 without it
	wrong       float64   // ms the report puts our deck beside where it is
	stuckTill   time.Time // until then the network holds the CDJ's packets back, and then they come all at once
	stuck       []int     // which beats
}

type besideOrder struct {
	at          time.Time
	pitch, jump float64
}

func (b *besideBench) heardBPM() float64 { return b.track * (1 + b.pitch/100) }

// run lets both play for so long.
func (b *besideBench) run(d time.Duration) {
	const tick = 5 * time.Millisecond
	for end := b.now.Add(d); b.now.Before(end); {
		was := math.Floor(b.leadAt)
		b.now = b.now.Add(tick)
		if !b.now.Before(b.stuckTill) {
			for _, inBar := range b.stuck {
				b.lead.heard(b.now, inBar, b.leadTrack, (b.leadBPM/b.leadTrack-1)*100)
			}
			b.stuck = nil
		}
		b.leadAt += tick.Seconds() * 1.00005 * b.leadBPM / 60 // its clock is not ours
		b.deckAt += tick.Seconds() * b.heardBPM() / 60
		if whole := math.Floor(b.leadAt); whole != was && b.now.Before(b.stuckTill) {
			b.stuck = append(b.stuck, int(math.Mod(whole, 4)))
		} else if whole != was {
			// The packet says the beat a little late: the network, and the player's own clock.
			late := time.Duration(b.rnd.ExpFloat64() * float64(2*time.Millisecond))
			since := time.Duration((b.leadAt - whole) * 60 / b.leadBPM * float64(time.Second))
			b.lead.heard(b.now.Add(late-since), int(math.Mod(whole, 4)), b.leadTrack, (b.leadBPM/b.leadTrack-1)*100)
		}
		for len(b.orders) > 0 && !b.now.Before(b.orders[0].at) {
			o := b.orders[0]
			b.orders = b.orders[1:]
			b.pitch = o.pitch
			if o.jump != 0 {
				b.deckAt += o.jump/60000*b.track - 0.03 + b.rnd.NormFloat64()*0.01 // Engine lands a little late
				b.jumps++
				b.unknownTill = b.now.Add(500 * time.Millisecond)
			}
		}
		if b.now.UnixMilli()%max(100, b.every) < tick.Milliseconds() {
			// The screen reads Engine's place now and then: measured with the real one, it is a few ms wrong, and so for some reports in a row.
			b.wrong = b.wrong*0.72 + b.rnd.NormFloat64()*2.6
			s := Stand{Player: 1, BPM: b.lead.bpm, Track: b.track, Place: math.Mod(b.deckAt+b.wrong*b.track/60000+4, 4), PlaceKnown: b.now.After(b.unknownTill)}
			s.Beat, s.BeatKnown = b.lead.beatIn(b.now)
			if s.BPM == 0 {
				continue
			}
			pitch, jump := b.f.Step(b.now, s, b.beat, b.bar)
			b.orders = append(b.orders, besideOrder{b.now.Add(250 * time.Millisecond), pitch, jump})
		}
	}
}

// off is how many ms our deck is ahead of the CDJ's beat, in a ring of n beats.
func (b *besideBench) off(n float64) float64 {
	return around(b.deckAt-b.leadAt, n) * 60000 / b.leadBPM
}

func newBeside(t *testing.T, track, leadTrack, leadPitch, ahead float64) *besideBench {
	return &besideBench{t: t, now: time.UnixMilli(1_700_000_000_000), rnd: rand.New(rand.NewSource(7)), track: track, leadTrack: leadTrack, leadBPM: leadTrack * (1 + leadPitch/100), deckAt: ahead, beat: true}
}

func TestADeckOfOursFollowsTheBeatOfACDJ(t *testing.T) {
	for ahead := -0.5; ahead <= 0.5; ahead += 0.05 {
		b := newBeside(t, 124, 128, 0, ahead)
		b.run(8 * time.Second)
		if d := math.Abs(b.heardBPM() - 128); d > 0.6 {
			t.Errorf("%.2f beats ahead: %.2f BPM beside 128", ahead, b.heardBPM())
		}
		if b.jumps > 1 {
			t.Errorf("%.2f beats ahead: jumped %d times", ahead, b.jumps)
		}
		worst, still := 0.0, 0
		for range 600 { // a minute
			b.run(100 * time.Millisecond)
			worst = max(worst, math.Abs(b.off(1)))
			if math.Abs(b.heardBPM()-128) < 0.005 {
				still++
			}
		}
		t.Logf("%.2f beats ahead: up to %.1f ms in the minute after, %d jumps, the tempo stood still for %d of 600", ahead, worst, b.jumps, still)
		if still < 560 {
			t.Errorf("%.2f beats ahead: the tempo on the screen stood still for %d tenths of a second in a minute", ahead, still)
		}
		if worst > 8 || b.jumps > 1 {
			t.Errorf("%.2f beats ahead: up to %.1f ms beside the beat in the minute after, %d jumps", ahead, worst, b.jumps)
		}
	}
}

func TestADeckOfOursThatIsLookedAtTwiceASecondFollowsToo(t *testing.T) {
	for _, ahead := range []float64{-0.4, -0.1, 0.06, 0.45} {
		b := newBeside(t, 124, 128, 0, ahead)
		b.every = 500
		b.run(12 * time.Second)
		worst := 0.0
		for range 600 {
			b.run(100 * time.Millisecond)
			worst = max(worst, math.Abs(b.off(1)))
		}
		if worst > 9 || b.jumps > 1 {
			t.Errorf("%.2f beats ahead: up to %.1f ms beside the beat, %d jumps", ahead, worst, b.jumps)
		}
	}
}

func TestADeckOfOursFollowsThePitchOfACDJ(t *testing.T) {
	b := newBeside(t, 128, 128, 0, 0.1)
	b.run(8 * time.Second)
	jumps := b.jumps
	for i := range 40 { // the fader goes to +4 % in four seconds
		b.leadBPM = 128 * (1 + float64(i+1)*0.1/100)
		b.lead.pitched(b.now, float64(i+1)*0.1)
		b.run(100 * time.Millisecond)
		if d := math.Abs(b.off(1)); d > 25 {
			t.Fatalf("while the CDJ goes to %.2f BPM our deck is %.1f ms beside its beat", b.leadBPM, d)
		}
	}
	b.run(6 * time.Second)
	if d := math.Abs(b.off(1)); d > 8 || b.jumps != jumps || math.Abs(b.heardBPM()-133.12) > 0.3 {
		t.Errorf("%.1f ms beside the beat, %.2f BPM beside 133.12, %d jumps more", d, b.heardBPM(), b.jumps-jumps)
	}
}

func TestABarAHalfAndTwiceTheTempo(t *testing.T) {
	b := newBeside(t, 126, 128, 0, 1.7)
	b.bar = true
	b.run(12 * time.Second)
	if d := math.Abs(b.off(4)); d > 8 {
		t.Errorf("SYNC by the bar: %.1f ms beside the CDJ's bar", d)
	}
	b = newBeside(t, 126, 128, 0, 1.7)
	b.run(12 * time.Second)
	if d := math.Abs(b.off(1)); d > 8 {
		t.Errorf("SYNC by the beat: %.1f ms beside the CDJ's beat", d)
	}
	if d := math.Abs(b.off(4)); d < 200 {
		t.Error("SYNC by the beat moved the deck by whole beats")
	}
	for _, c := range []struct{ track, want float64 }{{66, 64}, {250, 256}} {
		b = newBeside(t, c.track, 128, 0, 0.3)
		b.run(12 * time.Second)
		if math.Abs(b.heardBPM()-c.want) > 0.6 {
			t.Errorf("a song of %.0f BPM beside 128 plays at %.2f, not at %.0f", c.track, b.heardBPM(), c.want)
		}
		ring := 1.0 // beats of ours
		if c.track < 128 {
			ring = 0.5
		}
		if d := math.Abs(around(b.deckAt-b.leadAt*c.want/128, ring) * 60000 / c.want); d > 8 {
			t.Errorf("a song of %.0f BPM is %.1f ms beside the beat", c.track, d)
		}
	}
	// SYNC for the tempo alone: the beat stays where the DJ put it.
	b = newBeside(t, 126, 128, 0, 0.3)
	b.beat = false
	b.run(12 * time.Second)
	if b.jumps != 0 || math.Abs(b.heardBPM()-128) > 0.01 {
		t.Errorf("SYNC of the tempo alone: %d jumps, %.2f BPM", b.jumps, b.heardBPM())
	}
}

func TestTheDeckGoesOnWhenTheCDJIsNotHeard(t *testing.T) {
	b := newBeside(t, 124, 128, 0, 0.2)
	b.run(8 * time.Second)
	if _, ok := b.lead.beatIn(b.now.Add(3 * time.Second)); ok {
		t.Fatal("a CDJ that has said no beat for three seconds still has one")
	}
	// The CDJ jumps to a hot cue that lies beside the beat: our deck goes there once.
	jumps := b.jumps
	b.leadAt += 0.4
	b.run(8 * time.Second)
	if d := math.Abs(b.off(1)); d > 8 || b.jumps != jumps+1 {
		t.Errorf("after the CDJ's jump: %.1f ms beside the beat, %d jumps", d, b.jumps-jumps)
	}
}

// Over Wi-Fi the packets of a CDJ can be held back and then come all at once. A beat counts only when it lies where the ones before it say: three
// that arrive together say nothing, and the deck that the audience hears stays where it is.
func TestBeatsThatComeAllAtOnceDoNotMoveTheDeck(t *testing.T) {
	for _, held := range []time.Duration{120, 300, 480, 700, 950, 1400, 2100, 3000} {
		b := newBeside(t, 124, 128, 0, 0.2)
		b.run(10 * time.Second)
		jumps, worst := b.jumps, 0.0
		for range 25 {
			b.stuckTill = b.now.Add(held*time.Millisecond + time.Duration(b.rnd.Intn(200))*time.Millisecond)
			for range 60 {
				b.run(100 * time.Millisecond)
				worst = max(worst, math.Abs(b.off(1)))
			}
		}
		t.Logf("held back for %d ms, 25 times: up to %.1f ms beside the beat, %d jumps", held, worst, b.jumps-jumps)
		if b.jumps != jumps || worst > 15 {
			t.Errorf("packets held back for %d ms: %d jumps, up to %.1f ms beside the beat", held, b.jumps-jumps, worst)
		}
	}
}

// What a CDJ says to everybody makes its line, what a unit of ours says does not: Engine keeps those together by itself.
func TestBesideSaysWhoIsMaster(t *testing.T) {
	r := &exportRun{network: &net.IPNet{IP: net.IPv4(169, 254, 0, 0), Mask: net.CIDRMask(16, 32)}, player: 3, players: []byte{3}, yielded: true}
	e := &Exporter{run: r}
	now := time.Now()
	r.deck = ExportDeck{Playing: true, Master: true, BPM: 124, Beat: 1.5, At: now}
	say := func(name string, number byte) {
		addr := net.IPv4(169, 254, 0, number)
		for i := range 5 {
			r.leadHeard(Device{Name: name, Address: addr.String(), Number: number, PacketType: 0x28, BeatInBar: byte(i%4) + 1, BPM: 128, LastSeen: now.Add(time.Duration(i-4) * 60 * time.Second / 128)})
		}
		r.heardLocked(addr, peerStatus(number, name, 0xe4, 1, 0xff, 0))
	}
	if _, ok := e.Beside(now); ok {
		t.Fatal("nobody is MASTER")
	}
	say("EngineX SC6000", 2)
	if _, ok := e.Beside(now); ok {
		t.Fatal("a unit of ours is no CDJ")
	}
	say("CDJ-3000", 1)
	s, ok := e.Beside(now)
	if !ok || s.Player != 1 || s.Name != "CDJ-3000" || !s.BeatKnown || !s.PlaceKnown || math.Abs(s.BPM-128) > 1e-9 || math.Abs(s.Beat) > 1e-6 || math.Abs(s.Place-1.5) > 0.01 {
		t.Fatalf("%v %+v", ok, s)
	}
	r.leadHeard(Device{Name: "CDJ-3000", Address: "169.254.0.1", Number: 1, PacketType: 0x0b, Pitch: 2, LastSeen: now})
	if s, _ = e.Beside(now); math.Abs(s.BPM-130.56) > 1e-6 {
		t.Fatalf("the CDJ's fader moved, and its tempo is %.2f", s.BPM)
	}
	r.yielded = false
	if _, ok = e.Beside(now); ok {
		t.Fatal("MASTER was pressed on our deck, and it still follows the CDJ")
	}
	r.yielded = true
	if _, ok = e.Beside(now.Add(2 * time.Second)); ok {
		t.Fatal("it has not said for two seconds that it is MASTER")
	}
	// The old CDJ's beat has expired but its line still contains a tempo. A new
	// MASTER reporting the same number must not revive that line.
	r.leads[1].beat = now.Add(-3 * time.Second)
	r.heardLocked(net.IPv4(169, 254, 0, 1), peerStatus(1, "EngineX SC6000", 0xe4, 1, 0xff, 0))
	if s, ok = e.Beside(time.Now()); ok {
		t.Errorf("followed %.2f BPM from the old CDJ after an EngineX unit took its number", s.BPM)
	}
	r.heardLocked(net.IPv4(169, 254, 0, 6), peerStatus(1, "CDJ-3000", 0xe4, 1, 0xff, 0))
	r.leadHeard(Device{Name: "CDJ-3000", Address: "169.254.0.1", Number: 1, PacketType: 0x28, BeatInBar: 1, BPM: 128, LastSeen: time.Now()})
	if s, ok = e.Beside(time.Now()); ok {
		t.Errorf("followed %.2f BPM from an old address with the new CDJ's number", s.BPM)
	}
	for i := range 5 {
		r.leadHeard(Device{Name: "CDJ-3000", Address: "169.254.0.6", Number: 1, PacketType: 0x28, BeatInBar: byte(i%4) + 1, BPM: 134, LastSeen: now.Add(time.Duration(i-4) * 60 * time.Second / 134)})
	}
	if s, ok = e.Beside(time.Now()); !ok || math.Abs(s.BPM-134) > 1e-6 {
		t.Errorf("new master's own beats: %v %.2f BPM", ok, s.BPM)
	}
}

// rekordbox on a computer takes MASTER with a number of its own, 17 and more, and says so in a mixer's status: SYNC on a deck of ours
// follows it as it follows a player.
func TestBesideAComputerThatIsMaster(t *testing.T) {
	r := &exportRun{network: &net.IPNet{IP: net.IPv4(169, 254, 0, 0), Mask: net.CIDRMask(16, 32)}, player: 3, players: []byte{3}, yielded: true}
	now, addr := time.Now(), net.IPv4(169, 254, 0, 40)
	r.deck = ExportDeck{Playing: true, Master: true, BPM: 124, Beat: 1.5, At: now}
	status := make([]byte, 0x38)
	copy(status, magic)
	copy(status[11:], "rekordbox")
	status[10], status[0x21], status[0x27], status[0x36] = 0x29, 17, 0xe0, 0xff
	for i := range 5 {
		r.leadHeard(Device{Name: "rekordbox", Address: addr.String(), Number: 17, PacketType: 0x28, BeatInBar: byte(i%4) + 1, BPM: 128, LastSeen: now.Add(time.Duration(i-4) * 60 * time.Second / 128)})
	}
	r.heardLocked(addr, status)
	if s, ok := (&Exporter{run: r}).Beside(now); !ok || s.Player != 17 || math.Abs(s.BPM-128) > 1e-9 {
		t.Fatalf("beside rekordbox as MASTER: %v %+v", ok, s)
	}
}

// A CDJ that is MASTER says its beats also for a song whose tempo it does not know. That is no tempo of 0 for our deck, which came to a stop:
// it keeps its own until the CDJ says one, and then goes on with that when a later beat has none.
func TestBesideAMasterWithoutATempo(t *testing.T) {
	for name, c := range map[string]struct {
		bpm   uint16
		pitch uint32
	}{"none": {0, 0x100000}, "not known": {0xffff, 0x100000}, "fader at -100 %": {12800, 0}} {
		r := &exportRun{player: 3, players: []byte{3}, yielded: true}
		e, now, ip := &Exporter{run: r}, time.Now(), net.IPv4(169, 254, 1, 1)
		r.deck = ExportDeck{Playing: true, Master: true, BPM: 124, Beat: 1.5, At: now}
		r.heardLocked(ip, peerStatus(1, "CDJ-3000", 0xe4, 0, 0xff, 1))
		beat := func(bpm uint16, pitch uint32) {
			b := (&exportRun{name: "CDJ-3000", player: 1, players: []byte{1}}).beatPacketOf(1, ExportDeck{BPM: 128}, 0, [6]float64{}, 0)
			binary.BigEndian.PutUint16(b[0x5a:], bpm)
			binary.BigEndian.PutUint32(b[0x54:], pitch)
			d, err := ParsePacket(b, 50001, ip)
			if err != nil {
				t.Fatal(err)
			}
			d.LastSeen = now
			r.leadHeard(d)
		}
		beat(c.bpm, c.pitch)
		if s, ok := e.Beside(now); ok {
			pitch, _ := new(Follower).Step(now, s, true, false)
			t.Errorf("tempo %s: our deck is sent to %.0f %%", name, pitch)
		}
		beat(12800, 0x100000)
		beat(c.bpm, c.pitch) // and a later one of that kind changes nothing
		if s, ok := e.Beside(now); !ok || s.BPM != 128 {
			t.Errorf("128, then tempo %s: %v %.2f", name, ok, s.BPM)
		}
	}
}
