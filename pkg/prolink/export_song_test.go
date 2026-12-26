package prolink

import (
	"bytes"
	"encoding/binary"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// songGrid is n beats of a song at bpm, the first at first ms, the second of a bar.
func songGrid(n int, bpm, first float64) []rekordbox.Beat {
	out := make([]rekordbox.Beat, n)
	for i := range out {
		out[i] = rekordbox.Beat{Number: uint16((i+1)%4 + 1), BPM: bpm, TimeMS: uint32(math.Round(first + float64(i)*60000/bpm))}
	}
	return out
}

func be32(b []byte, at int) uint32 { return binary.BigEndian.Uint32(b[at:]) }

// Two CDJ-2000nexus and the notes agree: the times to the next beats are those at normal speed, whatever the pitch. We gave them at the
// deck's own, so at +8 % a player expected the beat 8 % too early.
func TestBeatTimesAreAtNormalSpeed(t *testing.T) {
	r := &exportRun{player: 2}
	for _, pitch := range []float64{0, 8, -8, 50} {
		b := r.beatPacket(ExportDeck{BPM: 120, Pitch: pitch}, 2, 0)
		for i, want := range []uint32{500, 1000, 1000, 2000, 3000, 4000} { // the third beat of a bar: two to the next bar
			if got := be32(b, 0x24+4*i); got != want {
				t.Fatalf("pitch %v, time %d: %d ms, want %d", pitch, i, got, want)
			}
		}
		if got := be32(b, 0x54); got != uint32(math.Round(0x100000*(1+pitch/100))) {
			t.Fatalf("pitch %v goes out as %#x", pitch, got)
		}
	}
}

// With the song's grid the beat, its number and the times come from the song, not from the deck's tempo: also where the tempo changes.
func TestBeatsComeFromTheSongsGrid(t *testing.T) {
	grid := songGrid(64, 120, 100)
	for i, at := 32, float64(grid[31].TimeMS); i < 64; i++ { // from here on 100 BPM
		at += 600
		grid[i].TimeMS, grid[i].BPM = uint32(at), 100
	}
	now := time.Now()
	r := &exportRun{player: 1, players: []byte{1}, songs: map[string]*exportSong{"/m/a.mp3": {slot: 3, id: 9, beats: grid, shift: 26, ms: 40000}}}
	d := ExportDeck{Playing: true, BPM: 120, Pitch: 4, File: "/m/a.mp3", At: now, PositionMS: float64(grid[30].TimeMS) - 26 + 250, Beat: 3.9}
	inBar, frac, next, number, ok := r.beatOf(d, now)
	if !ok || number != 31 || inBar != int(grid[30].Number)-1 || math.Abs(frac-0.5) > 0.01 {
		t.Fatalf("beat %d (number %d) %v %v", inBar, number, frac, ok)
	}
	for i, want := range []float64{250, 850, 250 + 600*float64(3-inBar), 250 + 3*600, 250 + 600*float64(7-inBar), 250 + 7*600} {
		if math.Abs(next[i]-want) > 1 {
			t.Fatalf("time %d: %v ms, want %v", i, next[i], want)
		}
	}
	// 100 ms later at +4 % the deck is 104 ms further.
	if _, frac, _, _, _ := r.beatOf(d, now.Add(100*time.Millisecond)); math.Abs(frac-354.0/500) > 0.01 {
		t.Fatalf("100 ms on: %v", frac)
	}
	// The status names the song, the beat and the place in the bar; the position packet the place in the song.
	r.driveForTest()
	st := r.statusFor(1, d, true)
	if st[0x28] != 1 || st[0x29] != 3 || st[0x2a] != 1 || be32(st, 0x2c) != 9 || be32(st, 0xa0) != 31 || st[0xa6] != byte(grid[30].Number) || st[0x7b] != 3 {
		t.Fatalf("status: song % x, beat %d, in bar %d, play state %d", st[0x28:0x30], be32(st, 0xa0), st[0xa6], st[0x7b])
	}
	p := r.positionPacket(1, d, now)
	if len(p) != 0x3c || p[10] != 0x0b || p[0x21] != 1 || be32(p, 0x24) != 40 || be32(p, 0x28) != grid[30].TimeMS+250 || be32(p, 0x2c) != 400 || be32(p, 0x38) != 1248 {
		t.Fatalf("position % x", p)
	}
	back, err := ParsePacket(p, 50001, nil)
	if err != nil || back.PlayPositionMS != grid[30].TimeMS+250 || back.Pitch != 4 || math.Abs(back.BPM-120) > 0.01 {
		t.Fatalf("read back: %+v %v", back, err)
	}
	// Paused in the song: still there, on its beat, not playing.
	d.Playing = false
	st = r.statusFor(1, d, true)
	if be32(st, 0x2c) != 9 || be32(st, 0xa0) != 31 || st[0x7b] != 5 || st[0x89]&0x40 != 0 {
		t.Fatalf("paused: song %d, beat %d, state %d", be32(st, 0x2c), be32(st, 0xa0), st[0x7b])
	}
}

// driveForTest makes r a run that hands out a drive.
func (r *exportRun) driveForTest() {
	r.mounted, r.nfs, r.lib, r.peers = true, &NFSServer{Root: "/m"}, &rekordbox.Library{}, map[string]exportPeer{}
}

// linkPeer is another player on the test's network.
type linkPeer struct {
	*net.UDPConn
	e      *Exporter
	number byte
}

func (p *linkPeer) say(t *testing.T, to string, b []byte) {
	t.Helper()
	a, err := net.ResolveUDPAddr("udp4", to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.WriteToUDP(b, a); err != nil {
		t.Fatal(err)
	}
}

func (p *linkPeer) keepalive(t *testing.T, name string) {
	b := linkPacket(6, 0x36, 12)
	clear(b[12:32])
	copy(b[12:32], name)
	b[0x21], b[0x24], b[0x25] = 3, p.number, 1
	copy(b[0x26:], []byte{2, 0, 0, 0, 9, p.number})
	copy(b[0x2c:], p.LocalAddr().(*net.UDPAddr).IP.To4())
	b[0x30], b[0x34], b[0x35] = 2, 1, 0x64
	p.say(t, p.e.Status().DiscoveryAddress, b)
}

// The whole way, as a unit runs it: a stick with an Engine library or a rekordbox one, a song from it on a deck. The other player sees
// our status name the song, asks our library for it, and gets it. Another song, or one that is not on the stick, is never named. The
// stick is pulled: our player stays on the link with its number, and what was asked about the song on the deck is still answered.
func TestAnotherPlayerSeesTheSongOnOurDeck(t *testing.T) {
	old := mountedExports
	defer func() { mountedExports = old }()
	root := t.TempDir()
	testfixture.Export(t, root)
	roots := []string{root}
	mountedExports = func() []string { return roots }
	cfg := testExportConfig("")
	cfg.Root, cfg.AllowLinkOnly, cfg.Name = "", true, "EngineX SC6000"
	e := NewExporter(cfg)
	defer endsWithin(t, 30*time.Second, "the export", e.Close)
	if err := e.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	waitNumber(t, e, 4, time.Second)
	r := e.run
	r.mu.Lock()
	song := r.lib.Tracks[0]
	r.mu.Unlock()
	file := filepath.Join(root, filepath.FromSlash(strings.ToUpper(song.Path))) // whatever its case
	deck := ExportDeck{Playing: true, Master: true, BPM: 120, At: time.Now(), File: file, PositionMS: 1000}
	e.SetUnit(deck, false)
	status := func() []byte {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.statusPacket()
	}
	st := status()
	if st[0x21] != 4 || st[0x28] != 4 || st[0x29] != 3 || st[0x2a] != 1 || be32(st, 0x2c) != song.ID || st[0x89]&0x60 != 0x60 {
		t.Fatalf("status: player %d, song % x, flags %#x", st[0x21], st[0x28:0x30], st[0x89])
	}
	if name := string(bytes.TrimRight(st[11:31], "\x00")); name != "EngineX SC6000" {
		t.Fatalf("we are %q", name)
	}
	db := e.Status().DBAddress
	c := cdj3000Dial(t, db)
	tx := uint32(1)
	ask := func(kind uint16, args ...uint32) dbMessage {
		t.Helper()
		_, _ = c.Write(cdjSays(tx, kind, nums(args...)...))
		tx++
		m, _ := cdjHears(t, c)
		return m
	}
	ask(0, 1, 0x14)
	facts := func(when string) {
		t.Helper()
		if m := ask(0x2002, 0x01020301, song.ID); m.kind != 0x4000 || m.args[1].n != 16 {
			t.Fatalf("%s: facts %+v", when, m)
		}
		if m := ask(0x3000, 0x01020301, 0, 1, 0, 16, 0xc, 1, 0); m.kind != 0x4001 {
			t.Fatal(when)
		}
		if m, _ := cdjHears(t, c); m.args[3].text() != song.Title {
			t.Fatalf("%s: title %q", when, m.args[3].text())
		}
		cdjHears(t, c)
		if m := ask(0x2204, 0x01080301, song.ID); m.kind != 0x4602 || m.args[1].n != 0 || len(m.args[3].data) < 36 {
			t.Fatalf("%s: grid %+v", when, m)
		}
		for _, tag := range [][2]uint32{{0x35565750, 0x545845}, {0x37565750, 0x584532}, {0x36565750, 0x584532}} { // PWV5, PWV7, PWV6
			kind := uint16(0x2c04)
			if tag[1] == 0x584532 {
				kind = 0x2d04
			}
			if m := ask(kind, 0x01080301, song.ID, tag[0], tag[1]); m.kind != 0x4f02 || m.args[1].n != 0 || m.args[4].n != 1 {
				t.Fatalf("%s: waveform %#x: %+v", when, tag[0], m)
			}
		}
	}
	facts("with the stick")
	// A song that only lies beside it, or on another drive, is not named.
	for _, other := range []string{filepath.Join(root, "Contents", "nobody.mp3"), "/data/x/" + filepath.Base(song.Path), ""} {
		d := deck
		d.File = other
		e.SetUnit(d, false)
		if st := status(); be32(st, 0x2c) != 0 || st[0x29] != 0 || st[0x89]&0x40 == 0 {
			t.Fatalf("a song we do not hand out is named: % x", st[0x28:0x30])
		}
	}
	e.SetUnit(deck, false)
	time.Sleep(100 * time.Millisecond) // it is read beside
	// The stick is pulled.
	roots = nil
	if err := os.Rename(root, root+"-gone"); err != nil {
		t.Fatal(err)
	}
	if err := e.Rebind(); err != nil {
		t.Fatal(err)
	}
	if e.run != r || e.Status().Number != 4 {
		t.Fatal("the unit left the link when its stick was pulled")
	}
	st = status()
	if st[0x6f] != 4 || st[0x75] != 0 || st[0x89]&0x60 != 0x60 {
		t.Fatalf("without the stick: medium %d, flags %#x", st[0x6f], st[0x89])
	}
	facts("from memory")
	if m := ask(0x1000, 0x01010301, 0, 0xffffffff); m.kind == 0x4000 && m.args[1].n != 0 {
		t.Fatalf("a stick that is gone can be browsed: %+v", m)
	}
	// It comes back: the same connection browses again.
	if err := os.Rename(root+"-gone", root); err != nil {
		t.Fatal(err)
	}
	roots = []string{root}
	if err := e.Rebind(); err != nil {
		t.Fatal(err)
	}
	if m := ask(0x1000, 0x01010301, 0, 0xffffffff); m.kind != 0x4000 || m.args[1].n < 5 {
		t.Fatalf("back again: %+v", m)
	}
	facts("back again")
	if st := status(); st[0x6f] != 0 || be32(st, 0x2c) != song.ID || e.Status().Number != 4 {
		t.Fatalf("back again: % x", st[0x28:0x30])
	}
}

// One place in a stick's library that cannot be read used to keep the unit off the link altogether (#579).
func TestABrokenLibraryDoesNotKeepTheUnitOffTheLink(t *testing.T) {
	old := mountedExports
	defer func() { mountedExports = old }()
	root := t.TempDir()
	testfixture.Write(t, root, "PIONEER/rekordbox/export.pdb", []byte("this is no library"))
	mountedExports = func() []string { return []string{root} }
	cfg := testExportConfig("")
	cfg.Root, cfg.AllowLinkOnly = "", true
	e := NewExporter(cfg)
	defer endsWithin(t, 30*time.Second, "the export", e.Close)
	if err := e.SetEnabled(true); err != nil {
		t.Fatal("a broken library kept us off the link:", err)
	}
	waitNumber(t, e, 4, time.Second)
	if st := e.Status(); st.Root != "" {
		t.Fatalf("%+v", st)
	}
	if err := e.Rebind(); err != nil || e.Status().Number != 4 {
		t.Fatal(err)
	}
}

// MASTER on a unit whose decks Engine alone knows: ours leads when nobody does; a deck of ours that starts to play leaves a CDJ its
// MASTER; MASTER pressed asks the CDJ for it, and it is ours when the CDJ has answered.
func TestMasterOfAUnitInTheStockLayout(t *testing.T) {
	e := NewExporter(testExportConfig(t.TempDir()))
	e.cfg.Root, e.cfg.AllowLinkOnly, e.cfg.BeatAddr = "", true, "127.63.0.1:0" // a beat port of its own: other tests share the usual one
	old := mountedExports
	defer func() { mountedExports = old }()
	mountedExports = func() []string { return nil }
	defer endsWithin(t, 30*time.Second, "the export", e.Close)
	if err := e.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	waitNumber(t, e, 4, time.Second)
	r := e.run
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 0, 77)})
	if err != nil {
		t.Fatal(err)
	}
	defer cdj.Close()
	p := &linkPeer{cdj, e, 1}
	master := func(on bool) {
		t.Helper()
		p.keepalive(t, "CDJ-3000")
		flags := byte(0xc4)
		if on {
			flags |= 0x20
		}
		b := peerStatus(1, "CDJ-3000", flags, 1, 0xff, 5)
		for range 3 {
			p.say(t, e.Status().StatusAddress, b)
			time.Sleep(15 * time.Millisecond)
		}
	}
	ours := func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.statusPacket()[0x89]&0x20 != 0 }
	deck := func(playing bool) ExportDeck {
		return ExportDeck{Master: true, Playing: playing, BPM: 125, Beat: 1, At: time.Now()}
	}
	master(false)
	if !e.HasPlayers() {
		t.Fatal("a CDJ is there, and nobody asks what our decks do")
	}
	e.SetUnit(deck(true), false)
	if !ours() {
		t.Fatal("nobody is master, our deck plays: it is")
	}
	// Stopped, the CDJ takes over; ours starts again.
	e.SetUnit(ExportDeck{}, false)
	ours()
	master(true)
	e.SetUnit(deck(true), false)
	if ours() {
		t.Fatal("our deck started to play and took MASTER from the CDJ")
	}
	master(true)
	e.SetUnit(deck(true), false)
	if ours() {
		t.Fatal("our deck plays on and took MASTER from the CDJ")
	}
	// Its cable is out for a moment, and ours leads meanwhile. The CDJ has been MASTER all along: one of them has to give way.
	r.mu.Lock()
	r.masters[1] = time.Now().Add(-2 * time.Second)
	r.mu.Unlock()
	e.SetUnit(deck(true), false)
	if !ours() {
		t.Fatal("the CDJ is out of hearing, our deck plays: it is")
	}
	master(true)
	e.SetUnit(deck(true), false)
	if ours() {
		t.Fatal("the cable is in again: the CDJ says MASTER, and so do we")
	}
	// MASTER pressed on ours: the CDJ is asked, and until it answers it stays the master.
	master(true)
	e.SetUnit(deck(true), true)
	if ours() {
		t.Fatal("claimed without asking")
	}
	answer := linkPacket(0x27, 0x2c, 11)
	answer[0x21], answer[0x27], answer[0x2b] = 1, 1, 1
	r.mu.Lock()
	beat := r.beatConn().LocalAddr().String()
	r.mu.Unlock()
	p.say(t, beat, answer)
	for heard := false; !heard; time.Sleep(time.Millisecond) {
		r.mu.Lock()
		if heard = r.askUntil.IsZero(); heard {
			r.wasMaster = false // no status of ours has gone out yet
		}
		r.mu.Unlock()
	}
	e.SetUnit(deck(true), false) // before the CDJ has heard us: it says that it is master until then
	if !ours() {
		t.Fatal("the CDJ gave MASTER to us, and we gave it back")
	}
	master(false)
	e.SetUnit(deck(true), false)
	if !ours() {
		t.Fatal("the CDJ gave MASTER to us")
	}
}

// What is no Pro DJ Link that we know is said once in the log and remembered for the diagnosis, on every port.
func TestAnUnknownFormOfTheLinkIsNoted(t *testing.T) {
	unknownForm.Store(0)
	noteForm([]byte("Qspt1WmJOL\x06"), 50000, true)
	noteForm([]byte{1, 2}, 50000, true)
	noteForm([]byte{0x16, 3, 3, 0, 1, 2, 3, 4, 5, 6, 7, 8}, 50000, false)
	if !UnknownFormAt().IsZero() {
		t.Fatal("what we know, or what is not from our network, was taken for something unknown")
	}
	noteForm([]byte{0x16, 3, 3, 0, 1, 2, 3, 4, 5, 6, 7, 8}, 50002, true)
	if UnknownFormAt().IsZero() {
		t.Fatal("an unknown form was not noted")
	}
	unknownForm.Store(0)
	s := &DBServer{Library: &rekordbox.Library{}, Number: func() byte { return 2 }}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer endsWithin(t, 30*time.Second, "the library server", s.Close)
	c, err := net.Dial("tcp4", s.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte{0x16, 3, 1, 2, 0, 1, 0, 1})
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := c.Read(make([]byte, 8)); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("the connection stayed open: %d %v", n, err)
	}
	if UnknownFormAt().IsZero() {
		t.Fatal("not noted")
	}
}

// A new report that puts the deck a few ms back over a beat that was already told does not tell that beat again.
func TestABeatIsToldOnce(t *testing.T) {
	r := &exportRun{players: []byte{4}, player: 4, done: make(chan struct{}), beatWake: make(chan struct{}, 1), name: "EngineX SC6000"}
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 9, 2), Port: 50001})
	if err != nil {
		t.Skip("no loopback network:", err)
	}
	defer cdj.Close()
	if r.beat, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 9, 1)}); err != nil {
		t.Skip("no loopback network:", err)
	}
	defer r.beat.Close()
	r.peers = map[string]exportPeer{"a": {number: 1, name: "CDJ-3000", seen: time.Now(), ip: net.IPv4(127, 63, 9, 2), sixPlayer: true}}
	start := time.Now()
	report := func(early float64) { // 120 BPM, early or late by some ms
		now := time.Now()
		r.mu.Lock()
		r.deck = ExportDeck{Playing: true, Master: true, BPM: 120, Beat: math.Mod(now.Sub(start).Seconds()*2+early/500, 4), At: now}
		r.mu.Unlock()
		r.wakeBeat()
	}
	report(0)
	r.wg.Add(1)
	go r.beatLoop()
	got := make(chan time.Time, 64)
	go func() {
		b := make([]byte, 512)
		for {
			if _, _, err := cdj.ReadFromUDP(b); err != nil {
				return
			}
			got <- time.Now()
		}
	}()
	for i := 0; time.Since(start) < 2300*time.Millisecond; i++ {
		time.Sleep(6 * time.Millisecond)
		report([]float64{6, -14, 3, -20}[i%4])
	}
	close(r.done)
	endsWithin(t, 30*time.Second, "the beats", r.wg.Wait)
	if n := len(got); n != 4 {
		t.Fatalf("4 beats went by, the CDJ heard %d", n)
	}
}

// A deck whose place is not known yet sends neither beats nor its place, and both begin by themselves when it is: no other word comes
// from a deck that simply plays on.
func TestBeatsAndPlaceWaitUntilTheyAreKnown(t *testing.T) {
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 10, 2), Port: 50001})
	if err != nil {
		t.Skip("no loopback network:", err)
	}
	defer cdj.Close()
	r := &exportRun{players: []byte{4}, player: 4, done: make(chan struct{}), beatWake: make(chan struct{}, 1), positionWake: make(chan struct{}, 1), name: "EngineX SC6000",
		songs: map[string]*exportSong{"/a.mp3": {slot: slotUSB, id: 1, ms: 300000}}}
	if r.beat, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 10, 1)}); err != nil {
		t.Skip("no loopback network:", err)
	}
	defer r.beat.Close()
	r.peers = map[string]exportPeer{"a": {number: 1, name: "CDJ-3000", seen: time.Now(), ip: net.IPv4(127, 63, 10, 2), sixPlayer: true}}
	start := time.Now()
	r.deck = ExportDeck{Playing: true, Master: true, BPM: 240, Beat: 0.1, File: "/a.mp3", PositionMS: 1000, At: start, KnownFrom: start.Add(500 * time.Millisecond), KnownUntil: start.Add(1300 * time.Millisecond)}
	r.wg.Add(2)
	go r.beatLoop()
	go r.positionLoop()
	defer func() { close(r.done); endsWithin(t, 30*time.Second, "the export", r.wg.Wait) }()
	got := map[byte][]time.Duration{}
	b := make([]byte, 512)
	_ = cdj.SetReadDeadline(start.Add(1700 * time.Millisecond))
	for {
		_, _, err := cdj.ReadFromUDP(b)
		if err != nil {
			break
		}
		got[b[10]] = append(got[b[10]], time.Since(start))
	}
	for kind, least := range map[byte]int{0x28: 2, 0x0b: 15} {
		all := got[kind]
		if len(all) < least || all[0] < 490*time.Millisecond || all[len(all)-1] > 1360*time.Millisecond {
			t.Fatalf("packets of kind %#x: %v", kind, all)
		}
	}
}

// The service has one Go processor on a unit. While a CDJ follows our beats it has three, so that a beat does not wait for a song that is
// analysed; without a CDJ, and when the link is off, one again.
func TestTheBeatsHaveRoomBesideOtherWork(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	e := NewExporter(testExportConfig(t.TempDir()))
	e.cfg.Root, e.cfg.AllowLinkOnly, e.cfg.BeatAddr = "", true, "127.63.0.1:0"
	old := mountedExports
	defer func() { mountedExports = old }()
	mountedExports = func() []string { return nil }
	defer endsWithin(t, 30*time.Second, "the export", e.Close)
	if err := e.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	waitNumber(t, e, 4, 2*time.Second)
	is := func(want int, when string) {
		t.Helper()
		for end := time.Now().Add(4 * time.Second); runtime.GOMAXPROCS(0) != want; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %d Go processors, wanted %d", when, runtime.GOMAXPROCS(0), want)
			}
		}
	}
	is(1, "nobody on the link")
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 0, 78)})
	if err != nil {
		t.Fatal(err)
	}
	defer cdj.Close()
	p := &linkPeer{cdj, e, 1}
	p.keepalive(t, "CDJ-3000")
	is(3, "a CDJ is there")
	e.heardAt.Store(time.Now().Add(-time.Minute).UnixMilli())
	is(1, "the CDJ is gone")
	p.keepalive(t, "CDJ-3000")
	is(3, "it is back")
	e.Close()
	is(1, "the link is off")
}
