package prolink

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// endsWithin runs f, which has to end: a test that waits for ever holds up the whole run, and nobody sees at what.
func endsWithin(t testing.TB, limit time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(limit):
		b := make([]byte, 1<<20)
		t.Errorf("%s does not end within %v:\n%s", what, limit, b[:runtime.Stack(b, true)])
	}
}

// comingAndGoing is a unit whose only streaming song is there at one question and gone at the next.
type comingAndGoing struct {
	Streams
	mu    sync.Mutex
	lib   *rekordbox.Library
	asked int
	songs map[string]uint32
}

func (c *comingAndGoing) Library() *rekordbox.Library {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.asked++; c.asked%2 == 0 {
		return nil
	}
	return c.lib
}

func (c *comingAndGoing) SongOf(file string) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.songs[file]
}

// The last streaming song can go between two looks at the library, also while a player asks for the card: the export used to end there.
func TestTheCardCanGoWhileAPlayerAsksForIt(t *testing.T) {
	_, link, _ := net.ParseCIDR("127.63.9.0/24")
	r := &exportRun{network: link, player: 4, players: []byte{4}, linkOnly: true, name: "EngineX SC6000", streams: &comingAndGoing{lib: &rekordbox.Library{Tracks: make([]rekordbox.Track, 3)}}}
	var err error
	if r.status, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 9, 11)}); err != nil {
		t.Skip("no loopback network:", err)
	}
	r.wg.Add(1)
	go r.receiveMedia(r.status)
	defer func() { r.status.Close(); endsWithin(t, 30*time.Second, "the export", r.wg.Wait) }()
	p, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 9, 12)})
	if err != nil {
		t.Skip("no loopback network:", err)
	}
	defer p.Close()
	q := make([]byte, 0x30)
	copy(q, magic)
	q[10], q[0x2b], q[0x2f] = 5, 4, slotSD
	b, told := make([]byte, 512), 0
	for range 6 {
		if _, err := p.WriteToUDP(q, r.status.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		_ = p.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		if n, _, err := p.ReadFromUDP(b); err == nil && n == 0xc0 && b[0xa7] == 3 {
			told++
		}
	}
	if told != 3 {
		t.Fatalf("the card was there at 3 of 6 questions, and was described at %d", told)
	}
}

// A streamed song that is on a deck before it is in our lists is named as soon as it is there.
func TestAStreamedSongOnADeckIsNamedWhenItIsInTheLists(t *testing.T) {
	s := &comingAndGoing{asked: 0, songs: map[string]uint32{}}
	r := &exportRun{streams: s, done: make(chan struct{})}
	look := func() *exportSong {
		r.mu.Lock()
		defer r.mu.Unlock()
		s.mu.Lock()
		s.asked = 0
		s.mu.Unlock()
		return r.songLocked("/data/Stream/a.mp3")
	}
	if look() != nil {
		t.Fatal("a song that is not there is named")
	}
	s.lib, s.songs["/data/Stream/a.mp3"] = &rekordbox.Library{}, 77
	if got := look(); got == nil || got.id != 77 || got.slot != slotSD {
		t.Fatalf("the song is in the lists now, and the CDJ is not told: %+v", got)
	}
}

// oneSong is a unit with songs that are all here, and whose analysis is still being made.
type oneSong struct {
	Streams
	lib  *rekordbox.Library
	song []byte
}

func (o *oneSong) Library() *rekordbox.Library { return o.lib }
func (o *oneSong) Analysis(_ uint32, wait time.Duration) *rekordbox.Analysis {
	time.Sleep(wait)
	return nil
}
func (o *oneSong) Open(uint32) (StreamAudio, error) { return songBytes{bytes.NewReader(o.song)}, nil }

type songBytes struct{ *bytes.Reader }

func (songBytes) ModTime() time.Time { return time.Unix(1_700_000_000, 0) }
func (s songBytes) ReadAt(p []byte, off int64, _ time.Duration) (int, error) {
	return s.Reader.ReadAt(p, off)
}

// store is a unit whose songs come and go while players read them. With each song that goes a new library comes.
type store struct {
	Streams
	mu     sync.Mutex
	lib    *rekordbox.Library
	songs  map[uint32][]byte
	closed atomic.Int32
}

func newStore(names ...string) *store {
	s := &store{songs: map[uint32][]byte{}, lib: &rekordbox.Library{}}
	for i, n := range names {
		id := uint32(i + 1)
		s.songs[id] = bytes.Repeat([]byte(n+" "), 20000)
		s.lib.Tracks = append(s.lib.Tracks, rekordbox.Track{ID: id, Title: n, Path: "/Contents/" + n + ".mp3"})
	}
	return s
}

func (s *store) Library() *rekordbox.Library { s.mu.Lock(); defer s.mu.Unlock(); return s.lib }
func (s *store) Open(id uint32) (StreamAudio, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.songs[id]; b != nil {
		return &storeFile{songBytes{bytes.NewReader(b)}, s}, nil
	}
	return nil, os.ErrNotExist
}

// remove deletes a song, as the DJ does on the unit or what makes room on it.
func (s *store) remove(id uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.songs, id)
	lib := &rekordbox.Library{}
	for _, t := range s.lib.Tracks {
		if t.ID != id {
			lib.Tracks = append(lib.Tracks, t)
		}
	}
	if s.lib = lib; len(lib.Tracks) == 0 {
		s.lib = nil
	}
}

type storeFile struct {
	songBytes
	of *store
}

func (f *storeFile) Close() error { f.of.closed.Add(1); return nil }

// nfsPlayer is a player that has our card.
type nfsPlayer struct {
	*testing.T
	host         string
	mount, files int
	root         []byte
}

func newNFSPlayer(t *testing.T, host string, s *NFSServer) *nfsPlayer {
	t.Helper()
	p := &nfsPlayer{T: t, host: host}
	where := func(prog, vers uint32) int {
		return int(nfsAsk(t, host, s.PortmapPort(), rpcPortmap, 2, 3, func(x *xdr) { x.u32(prog).u32(vers).u32(17).u32(0) }).u32())
	}
	p.mount, p.files = where(rpcMount, 1), where(rpcNFS, 2)
	st := uint32(0)
	if p.root, st = p.card(); st != 0 {
		t.Fatal("mount:", st)
	}
	return p
}

func (p *nfsPlayer) card() ([]byte, uint32) {
	p.Helper()
	r := nfsAsk(p.T, p.host, p.mount, rpcMount, 1, 1, func(x *xdr) { x.opaque(pioneerName("/B/")) })
	if st := r.u32(); st != 0 {
		return nil, st
	}
	return bytes.Clone(r.b[:fhSize]), 0
}

func (p *nfsPlayer) walk(names string) (handle []byte, st uint32) {
	p.Helper()
	handle = p.root
	for _, name := range strings.Split(names, "/") {
		r := nfsAsk(p.T, p.host, p.files, rpcNFS, 2, 4, func(x *xdr) { x.Write(handle); x.opaque(pioneerName(name)) })
		if st = r.u32(); st != 0 {
			return nil, st
		}
		handle = bytes.Clone(r.b[:fhSize])
	}
	return handle, 0
}

func (p *nfsPlayer) size(handle []byte) (int, uint32) {
	p.Helper()
	r := nfsAsk(p.T, p.host, p.files, rpcNFS, 2, 1, func(x *xdr) { x.Write(handle) })
	if st := r.u32(); st != 0 {
		return 0, st
	}
	for range 5 {
		r.u32()
	}
	return int(r.u32()), 0
}

func (p *nfsPlayer) read(handle []byte, off int) ([]byte, uint32) {
	p.Helper()
	r := nfsAsk(p.T, p.host, p.files, rpcNFS, 2, 6, func(x *xdr) { x.Write(handle); x.u32(uint32(off)).u32(8 << 10).u32(0) })
	if st := r.u32(); st != 0 {
		return nil, st
	}
	for range 17 {
		r.u32()
	}
	return r.opaque(64 << 10), 0
}

// A song is deleted on the unit, or goes to make room, while a CDJ plays it: the CDJ reads on to its end. Who looks for it now does not
// find it. That is so for the last song on the unit too: the card does not go from under the player.
func TestASongThatIsDeletedPlaysOnOnTheCDJ(t *testing.T) {
	const host = "127.63.0.43"
	have := newStore("one", "two", "three")
	s := &NFSServer{Streams: have}
	if err := s.Listen(host + ":0"); err != nil {
		t.Skip("no loopback network:", err)
	}
	defer endsWithin(t, 30*time.Second, "the file server", s.Close)
	p := newNFSPlayer(t, host, s)
	for _, last := range []bool{false, true} {
		id, name := uint32(1), "one"
		if last {
			id, name = 2, "two"
			have.remove(3)
		}
		want := bytes.Clone(have.songs[id])
		song, st := p.walk("Contents/" + name + ".mp3")
		if st != 0 {
			t.Fatal("the song:", st)
		}
		var got []byte
		for len(got) < len(want) {
			if len(got) > len(want)/3 && have.songs[id] != nil {
				have.remove(id)
			}
			b, st := p.read(song, len(got))
			if st != 0 || len(b) == 0 {
				t.Fatalf("the song was deleted, and the CDJ that plays it stops at %d of %d: state %d (the last song: %v)", len(got), len(want), st, last)
			}
			got = append(got, b...)
		}
		if !bytes.Equal(got, want) {
			t.Fatal("not the song")
		}
		if n, st := p.size(song); st != 0 || n != len(want) {
			t.Fatalf("the song that plays has %d bytes, state %d", n, st)
		}
		if _, st := p.card(); st != 0 {
			t.Fatalf("the card went from under the player: state %d", st)
		}
		if !last {
			if _, st = p.walk("Contents/one.mp3"); st != nfsNoEnt {
				t.Fatalf("a song that is gone is still found: state %d", st)
			}
		}
	}
}

// One player looks for the analysis file of a song that is still being analysed, and waits for it. The song that another player reads
// from us meanwhile does not wait with it.
func TestAPlayingSongIsReadWhileAnAnalysisIsMade(t *testing.T) {
	const analysis = "/PIONEER/USBANLZ/P001/00000001/ANLZ0000."
	o := &oneSong{song: bytes.Repeat([]byte("sound "), 20000), lib: &rekordbox.Library{Tracks: []rekordbox.Track{{ID: 1, Title: "One", Path: "/Contents/one.mp3", AnalysisPath: analysis + "DAT"}}}}
	s := &NFSServer{Streams: o}
	if err := s.Listen("127.63.0.41:0"); err != nil {
		t.Skip("no loopback network:", err)
	}
	defer endsWithin(t, 30*time.Second, "the file server", s.Close)
	const host = "127.63.0.41"
	where := func(prog, vers uint32) int {
		return int(nfsAsk(t, host, s.PortmapPort(), rpcPortmap, 2, 3, func(x *xdr) { x.u32(prog).u32(vers).u32(17).u32(0) }).u32())
	}
	mount := nfsAsk(t, host, where(rpcMount, 1), rpcMount, 1, 1, func(x *xdr) { x.opaque(pioneerName("/B/")) })
	if st := mount.u32(); st != 0 {
		t.Fatal("mount:", st)
	}
	files := where(rpcNFS, 2)
	walk := func(names string) (handle []byte, st uint32) {
		handle = bytes.Clone(mount.b[:fhSize])
		for _, name := range strings.Split(names, "/") {
			r := nfsAsk(t, host, files, rpcNFS, 2, 4, func(x *xdr) { x.Write(handle); x.opaque(pioneerName(name)) })
			if st = r.u32(); st != 0 {
				return nil, st
			}
			handle = bytes.Clone(r.b[:fhSize])
		}
		return handle, 0
	}
	song, st := walk("Contents/one.mp3")
	if st != 0 {
		t.Fatal("the song:", st)
	}
	looked := make(chan uint32, 1)
	go func() {
		_, st := walk(strings.TrimPrefix(analysis, "/") + "EXT")
		looked <- st
	}()
	time.Sleep(60 * time.Millisecond) // the other player waits now
	var got []byte
	for longest := time.Duration(0); len(got) < len(o.song); {
		from := time.Now()
		r := nfsAsk(t, host, files, rpcNFS, 2, 6, func(x *xdr) { x.Write(song); x.u32(uint32(len(got))).u32(8 << 10).u32(0) })
		if longest = max(longest, time.Since(from)); longest > streamAnalysisWait/2 {
			t.Fatalf("a piece of the song that plays took %v", longest)
		}
		if st := r.u32(); st != 0 {
			t.Fatal("read:", st)
		}
		for range 17 {
			r.u32()
		}
		got = append(got, r.opaque(64<<10)...)
	}
	if !bytes.Equal(got, o.song) {
		t.Fatal("not the song")
	}
	select {
	case st := <-looked:
		if st != nfsNoEnt {
			t.Fatal("the analysis file that is not there:", st)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the other player waits for ever")
	}
}

// A song stays open for a player as long as its status says that it has it loaded, however long it is paused, and is closed some time
// after that: then the room it took on the unit is free, and the card goes when it was the last song.
func TestASongIsLetGoWhenNoPlayerHasIt(t *testing.T) {
	const host = "127.63.0.44"
	have := newStore("one")
	card := &streamFiles{Streams: have}
	s := &NFSServer{Streams: card}
	if err := s.Listen(host + ":0"); err != nil {
		t.Skip("no loopback network:", err)
	}
	defer endsWithin(t, 30*time.Second, "the file server", s.Close)
	p := newNFSPlayer(t, host, s)
	song, st := p.walk("Contents/one.mp3")
	if st != 0 {
		t.Fatal("the song:", st)
	}
	have.remove(1)
	r := &exportRun{player: 4, players: []byte{4}, streams: card}
	later := func() { // nobody reads for a while
		card.mu.Lock()
		for _, o := range card.open {
			o.used = o.used.Add(-streamOpenKept - time.Second)
		}
		card.mu.Unlock()
	}
	status := func(from, slot byte, id uint32) { // a CDJ's status with the song it has loaded
		b := make([]byte, 0xd4)
		copy(b, magic)
		b[10], b[0x21], b[0x28], b[0x29], b[0x2a] = 0x0a, 2, from, slot, 1
		binary.BigEndian.PutUint32(b[0x2c:], id)
		r.mu.Lock()
		r.heardLocked(net.IPv4(127, 63, 0, 45), b)
		r.mu.Unlock()
	}
	for range 5 { // the player is paused: ten minutes without a READ
		later()
		status(4, slotSD, 1)
		card.letGo()
	}
	if b, st := p.read(song, 0); st != 0 || len(b) == 0 {
		t.Fatalf("the song that the CDJ has loaded cannot be read any more: state %d", st)
	}
	if card.Library() == nil {
		t.Fatal("the card went from under the player")
	}
	for _, other := range [][3]uint32{{3, slotSD, 1}, {4, slotUSB, 1}, {4, slotSD, 2}} { // the like of it, but not ours
		later()
		status(byte(other[0]), byte(other[1]), other[2])
	}
	card.letGo()
	if have.closed.Load() != 1 {
		t.Fatal("no player has the song any more, and it is still open")
	}
	if _, st := p.read(song, 0); st == 0 {
		t.Fatal("a song that is gone is read")
	}
	if card.Library() != nil {
		t.Fatal("a card without a song")
	}
}

// slowUnit is a unit on whose card every look at a song's files takes long, whatever the time it is given, and whose analysis of a song
// gets better while it is read.
type slowUnit struct {
	*store
	slow time.Duration
	a    atomic.Pointer[rekordbox.Analysis]
	made atomic.Int32
}

func (u *slowUnit) Analysis(uint32, time.Duration) *rekordbox.Analysis {
	u.made.Add(1)
	time.Sleep(u.slow)
	return u.a.Load()
}
func (u *slowUnit) Cover(uint32) []byte { time.Sleep(u.slow); return nil }

func waveOf(level byte) *rekordbox.Analysis {
	return &rekordbox.Analysis{DurationMS: 60000, Beats: []rekordbox.Beat{{Number: 1, BPM: 120}, {Number: 2, BPM: 120, TimeMS: 500}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bytes.Repeat([]byte{level}, 27000)}}}
}

// A CDJ loads a song whose files have to be made here from a slow card; the song that another CDJ plays is read on without a stop.
// The files that the first one reads in pieces are one and the same to their end, also when the analysis gets better meanwhile.
func TestASongPlaysOnWhileTheFilesOfAnotherAreMade(t *testing.T) {
	const host, base = "127.63.0.46", "PIONEER/USBANLZ/P001/00000001/ANLZ0000."
	u := &slowUnit{store: newStore("one", "two"), slow: 300 * time.Millisecond}
	u.a.Store(waveOf(20))
	u.lib.Tracks[0].AnalysisPath = "/" + base + "DAT"
	u.lib.Artwork = map[uint32]string{1: "/PIONEER/Artwork/001/00000001.jpg"}
	s := &NFSServer{Streams: u}
	if err := s.Listen(host + ":0"); err != nil {
		t.Skip("no loopback network:", err)
	}
	defer endsWithin(t, 30*time.Second, "the file server", s.Close)
	plays, loads := newNFSPlayer(t, host, s), newNFSPlayer(t, host, s)
	song, st := plays.walk("Contents/two.mp3")
	if st != 0 {
		t.Fatal("the song:", st)
	}
	done, longest := make(chan struct{}), make(chan time.Duration, 1)
	enough := sync.OnceFunc(func() { close(done) })
	defer enough() // also when the test fails before
	go func() {
		most := time.Duration(0)
		for off := 0; ; off = (off + 8<<10) % (64 << 10) {
			select {
			case <-done:
				longest <- most
				return
			default:
			}
			from := time.Now()
			if _, st := plays.read(song, off); st != 0 {
				t.Errorf("the song that plays: state %d", st)
			}
			most = max(most, time.Since(from))
		}
	}()
	_, _ = loads.walk("PIONEER/Artwork/001/00000001.jpg")
	var first []byte
	for _, ext := range []string{"DAT", "EXT", "2EX"} {
		f, st := loads.walk(base + ext)
		if st != 0 {
			t.Fatalf("the %s: state %d", ext, st)
		}
		n, _ := loads.size(f)
		var got []byte
		for len(got) < n {
			b, st := loads.read(f, len(got))
			if st != 0 || len(b) == 0 {
				t.Fatalf("the %s stops at %d of %d: state %d", ext, len(got), n, st)
			}
			if got = append(got, b...); ext == "2EX" && u.a.Load().Waveforms[0].Data[0] == 20 {
				u.a.Store(waveOf(90)) // it got better, in the middle of a load
			}
		}
		first = got
	}
	if bytes.Count(first, []byte{90}) > 1000 || bytes.Count(first, []byte{20}) < 27000 {
		t.Fatal("the player got the first part of one waveform and the rest of another")
	}
	again, _ := loads.walk(base + "2EX")
	if b, st := loads.read(again, 4096); st != 0 || bytes.Count(b, []byte{90}) < 8000 {
		t.Fatalf("the next one who loads the song gets the old waveform: state %d", st)
	}
	enough()
	select {
	case most := <-longest:
		if most > 200*time.Millisecond {
			t.Fatalf("the song that plays waited %v for the files of another one", most)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the song that plays does not end")
	}
}

// Many ask for the files of one song at the same time: they are made once.
func TestTheFilesOfASongAreMadeOnce(t *testing.T) {
	f := &streamFiles{Streams: newStore("one")}
	t.Cleanup(f.release)
	var made atomic.Int32
	from := waveOf(1)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := f.build("a.EXT", from, func() (map[string][]byte, error) {
				made.Add(1)
				time.Sleep(50 * time.Millisecond)
				return map[string][]byte{"a.EXT": []byte("e"), "a.DAT": []byte("d")}, nil
			})
			if err != nil || string(m.b) != "e" {
				t.Error("not the file:", err)
			}
		}()
	}
	endsWithin(t, 30*time.Second, "the making of the files", wg.Wait)
	if n := made.Load(); n != 1 {
		t.Fatalf("the files were made %d times", n)
	}
	// What is kept for the pieces has an end.
	for i := range 40 {
		_, _ = f.build("b", i, func() (map[string][]byte, error) {
			return map[string][]byte{fmt.Sprint("b", i): make([]byte, 1<<20)}, nil
		})
	}
	size := 0
	for _, m := range f.made {
		size += len(m.b)
	}
	if size > streamMadeBytes {
		t.Fatalf("%d MB are kept", size>>20)
	}
}
