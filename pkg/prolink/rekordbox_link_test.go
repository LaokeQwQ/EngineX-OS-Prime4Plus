package prolink

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"
)

// A presence query must follow its context even when the port service accepts
// TCP but never sends its two-byte reply.
func TestRekordboxPortCancellationAndLinkOff(t *testing.T) {
	for _, tc := range []struct {
		name  string
		port  uint16
		stall bool
		want  bool
	}{
		{"ready", 12524, false, true}, {"link_off", 0, false, false},
		{"unavailable", 0xffff, false, false}, {"stalled", 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				c, err := ln.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(time.Second))
				q := make([]byte, 19)
				if _, err := io.ReadFull(c, q); err != nil {
					return
				}
				if tc.stall {
					io.Copy(io.Discard, c)
					return
				}
				var b [2]byte
				binary.BigEndian.PutUint16(b[:], tc.port)
				c.Write(b[:])
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			port, err := rekordboxPort(ctx, net.IPv4(127, 0, 0, 1), ln.Addr().(*net.TCPAddr).Port)
			if (err == nil) != tc.want || tc.want && port != int(tc.port) {
				t.Fatalf("port=%d err=%v", port, err)
			}
			if time.Since(start) > 500*time.Millisecond {
				t.Fatal("query ignored its context")
			}
			ln.Close()
			<-done
		})
	}
}

// fakeRekordbox answers like the computer cmd/rbx-probe talked to: a port query, then one
// compact-framed dbserver session. rows maps a menu request to the rows it lists.
type fakeRekordbox struct {
	t     *testing.T
	rows  map[uint16][]dbItem
	none  uint16 // a request answered with "no results"
	blobs map[uint16][]byte
	// reply, when set, answers a request in its place: the raw bytes to send.
	reply func(m dbMessage) []byte
	// sorted is what a track list answers to a sort order (the second request argument), and
	// failing sort orders are answered "unavailable".
	sorted map[uint32][]dbItem
	failed map[uint32]bool
	mu     sync.Mutex
	seen   []dbMessage
	bye    chan struct{}
	query  net.Listener
}

func newFakeRekordbox(t *testing.T, rows map[uint16][]dbItem) *fakeRekordbox {
	f := &fakeRekordbox{t: t, rows: rows, bye: make(chan struct{})}
	db, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.query, err = net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); f.query.Close() })
	go func() {
		for {
			c, err := f.query.Accept()
			if err != nil {
				return
			}
			io.ReadFull(c, make([]byte, 19))
			c.Write(binary.BigEndian.AppendUint16(nil, uint16(db.Addr().(*net.TCPAddr).Port)))
			c.Close()
		}
	}()
	go func() {
		for {
			c, err := db.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeRekordbox) port() int { return f.query.Addr().(*net.TCPAddr).Port }

func (f *fakeRekordbox) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	hello := make([]byte, 5)
	io.ReadFull(r, hello)
	c.Write(hello)
	var pending []dbItem
	for {
		m, err := readDBMessage(r)
		if err != nil {
			return
		}
		f.mu.Lock()
		f.seen = append(f.seen, m)
		f.mu.Unlock()
		if f.reply != nil && m.kind != 0 && m.kind != 0x0100 {
			c.Write(f.reply(m))
			continue
		}
		switch m.kind {
		case 0:
			c.Write(compactWire(m.tx, 0x4000, dbNumber(0), dbNumber(17)))
		case 0x0100:
			close(f.bye)
			return
		case 0x3000:
			start, n := m.args[1].n, m.args[2].n
			c.Write(compactWire(m.tx, 0x4001, dbNumber(0x3000), dbNumber(n)))
			for _, it := range pending[start : start+n] {
				c.Write(compactWire(m.tx, 0x4101, it.row(false)...))
			}
			c.Write(compactWire(m.tx, 0x4201, dbNumber(0x3000), dbNumber(0)))
		case 0x2204, 0x2004, 0x2904, 0x2104, 0x2b04, 0x2c04, 0x2003:
			blob := f.blobs[m.kind]
			reply := map[uint16]uint16{0x2204: 0x4602, 0x2004: 0x4402, 0x2904: 0x4a02, 0x2104: 0x4702, 0x2b04: 0x4e02, 0x2c04: 0x4f02, 0x2003: 0x4002}[m.kind]
			status := uint32(0)
			if len(blob) == 0 {
				status = 50 // not available
			}
			c.Write(compactWire(m.tx, reply, dbNumber(uint32(m.kind)), dbNumber(status), dbNumber(uint32(len(blob))), dbField{tag: 0x14, data: blob}, dbNumber(1)))
		default:
			pending = f.rows[m.kind]
			if sort := uint32(0); len(m.args) > 1 && (m.kind == 0x1004 || m.kind == 0x1105) && m.args[1].n != 0 {
				sort = m.args[1].n
				if f.failed[sort] {
					c.Write(compactWire(m.tx, 0x4003, dbNumber(uint32(m.kind))))
					continue
				}
				pending = f.sorted[sort]
			}
			if m.kind == f.none {
				c.Write(compactWire(m.tx, 0x4000, dbNumber(uint32(m.kind)), dbNumber(0xffffffff)))
				continue
			}
			c.Write(compactWire(m.tx, 0x4000, dbNumber(uint32(m.kind)), dbNumber(uint32(len(pending)))))
		}
	}
}

func TestRekordboxLinkBrowsesAndReadsThePath(t *testing.T) {
	var tracks []dbItem
	for i := uint32(1); i <= 150; i++ {
		tracks = append(tracks, dbItem{id: i, kind: 4, label: "Track " + strconv.Itoa(int(i))})
	}
	f := newFakeRekordbox(t, map[uint16][]dbItem{
		0x1004: tracks,
		0x1105: {{id: 7, kind: RekordboxFolder, label: "Sets"}, {id: 9, kind: RekordboxPlaylist, label: "\ufffaWarm up\ufffb"}},
		// What rekordbox lists for a track; the row of kind 0 is the audio path.
		0x2102: {{id: 1, kind: 4}, {id: 392, kind: 0xb}, {id: 5, kind: 0, label: "/Users/dj/Music/A B/ü.mp3"}, {id: 1, kind: 0x2f}},
	})
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	all, err := l.Tracks()
	if err != nil || len(all) != 150 || all[149].ID != 150 || all[0].Title != "Track 1" {
		t.Fatalf("tracks: %d %v", len(all), err)
	}
	lists, err := l.Playlists(0)
	if err != nil || len(lists) != 2 || lists[0].Kind != RekordboxFolder || lists[1].Label != "Warm up" || lists[1].ID != 9 {
		t.Fatalf("playlists: %+v %v", lists, err)
	}
	path, err := l.Path(5)
	if err != nil || path != "/Users/dj/Music/A B/ü.mp3" {
		t.Fatalf("path: %q %v", path, err)
	}
	l.Close()
	select {
	case <-f.bye:
	case <-time.After(2 * time.Second):
		t.Fatal("no 0x0100 teardown")
	}
	renders, where := 0, uint32(5<<24|1<<16|4<<8|1)
	for _, m := range f.seen {
		if m.kind == 0x3000 {
			renders++
		}
		if m.kind != 0 && m.kind != 0x0100 && m.args[0].n != where {
			t.Fatalf("0x%04x asks %#x, want %#x", m.kind, m.args[0].n, where)
		}
	}
	if renders != 3+1+1 { // 150 tracks in chunks of 64, then the playlists, then the path
		t.Fatalf("%d renders", renders)
	}
	if f.seen[0].kind != 0 || f.seen[0].tx != 0xfffffffe || f.seen[0].args[0].n != 5 {
		t.Fatalf("session setup: %+v", f.seen[0])
	}
}

func TestRekordboxLinkNoResultsAndLinkOff(t *testing.T) {
	f := newFakeRekordbox(t, nil)
	f.none = 0x1004
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if all, err := l.Tracks(); err != nil || len(all) != 0 {
		t.Fatalf("no results: %v %v", all, err)
	}
	if _, err := l.Path(5); err == nil {
		t.Fatal("a track with no path rows has a path")
	}

	off, _ := net.Listen("tcp4", "127.0.0.1:0")
	defer off.Close()
	go func() {
		c, _ := off.Accept()
		io.ReadFull(c, make([]byte, 19))
		c.Write([]byte{0xff, 0xff})
		c.Close()
	}()
	if _, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), off.Addr().(*net.TCPAddr).Port, 0); err == nil {
		t.Fatal("LINK off accepted")
	}
}

func TestParsePacketRekordboxStatus(t *testing.T) {
	b := make([]byte, 56)
	copy(b, magic)
	b[10] = 0x29
	copy(b[11:], "rekordbox")
	b[0x21] = 17
	d, err := ParsePacket(b, 50002, net.IPv4(192, 168, 1, 9))
	if err != nil || d.Number != 17 || !IsRekordbox(d) || d.PacketType != 0x29 || d.Address != "192.168.1.9" {
		t.Fatalf("rekordbox 0x29: %+v %v", d, err)
	}
	copy(b[11:], "DJM-900NXS2\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	if d, err = ParsePacket(b, 50002, nil); err != nil || d.Number != 17 {
		t.Fatalf("a computer's own number is enough where its name is not rekordbox: %+v %v", d, err)
	}
	b[0x21] = 33
	if _, err := ParsePacket(b, 50002, nil); err == nil {
		t.Fatal("a mixer's 0x29 was not accepted before and must not start to be")
	}
	keep := make([]byte, 54)
	copy(keep, magic)
	keep[10] = 6
	copy(keep[12:], "rekordbox")
	keep[0x24] = 17
	if d, err = ParsePacket(keep, 50000, nil); err != nil || !IsRekordbox(d) || d.Number != 17 {
		t.Fatalf("rekordbox keepalive: %+v %v", d, err)
	}
}

func TestRekordboxLinkReadsAnalysisBlobs(t *testing.T) {
	big := bytes.Repeat([]byte{7}, 200000) // PWV7 of a long track: more than a menu field may hold
	f := newFakeRekordbox(t, nil)
	f.blobs = map[uint16][]byte{0x2204: {1, 2, 3}, 0x2c04: big, 0x2104: nil}
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if b, err := l.BeatGrid(5); err != nil || !bytes.Equal(b, []byte{1, 2, 3}) {
		t.Fatalf("beat grid: %v %v", b, err)
	}
	if b, err := l.Analysis(5, "PWV7", "2EX"); err != nil || !bytes.Equal(b, big) {
		t.Fatalf("PWV7: %d bytes %v", len(b), err)
	}
	// Nothing for the track: no data and no error, and the session goes on.
	if b, err := l.Cues(5); err != nil || len(b) != 0 {
		t.Fatalf("no cues: %v %v", b, err)
	}
	if b, err := l.BeatGrid(5); err != nil || len(b) != 3 {
		t.Fatalf("after the empty answer: %v %v", b, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.seen {
		if m.kind == 0x2c04 && (m.args[2].n != 0x37565750 || m.args[3].n != 0x00584532) { // "PWV7", "2EX" little-endian
			t.Fatalf("ANLZ tag request: %+v", m.args)
		}
		if m.kind == 0x2204 && m.args[0].n != 5<<24|8<<16|4<<8|1 {
			t.Fatalf("beat grid asks on menu %#x", m.args[0].n)
		}
	}
}

// rekordbox 7.3 (#434): the requests a CDJ makes for the scrolling waveform, the preview and
// both cue lists reach the right menu with the right arguments, and a track rekordbox has
// nothing for (status 50) answers with no data and no error, so the caller may ask the next.
func TestRekordboxLinkAsksTheCDJWaveformAndCueRequests(t *testing.T) {
	detail := bytes.Repeat([]byte{0x25}, 450)
	preview := bytes.Repeat([]byte{0x31}, 900)
	legacy := make([]byte, 36)
	legacy[1], legacy[2] = 1, 1
	f := newFakeRekordbox(t, nil)
	f.blobs = map[uint16][]byte{0x2904: detail, 0x2004: preview, 0x2104: legacy, 0x2b04: nil}
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if b, err := l.WaveformDetail(9); err != nil || !bytes.Equal(b, detail) {
		t.Fatalf("detail: %d bytes %v", len(b), err)
	}
	if b, err := l.WaveformPreview(9); err != nil || !bytes.Equal(b, preview) {
		t.Fatalf("preview: %d bytes %v", len(b), err)
	}
	if b, err := l.Cues(9); err != nil || !bytes.Equal(b, legacy) {
		t.Fatalf("plain cue list: %d bytes %v", len(b), err)
	}
	if b, err := l.CuesExtended(9); err != nil || len(b) != 0 {
		t.Fatalf("coloured cue list with nothing in it: %d bytes %v", len(b), err)
	}
	// The session goes on after the empty answer.
	if b, err := l.WaveformDetail(9); err != nil || len(b) != len(detail) {
		t.Fatalf("after the empty answer: %d bytes %v", len(b), err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// The scrolling waveform asks the main menu; the others the data menu, the preview with
	// its type (4) before the track.
	want := map[uint16][]uint32{
		0x2904: {5<<24 | 1<<16 | 4<<8 | 1, 9, 0},
		0x2004: {5<<24 | 8<<16 | 4<<8 | 1, 4, 9, 0},
		0x2104: {5<<24 | 8<<16 | 4<<8 | 1, 9},
		0x2b04: {5<<24 | 8<<16 | 4<<8 | 1, 9, 0},
	}
	seen := map[uint16]bool{}
	for _, m := range f.seen {
		args, ok := want[m.kind]
		if !ok {
			continue
		}
		seen[m.kind] = true
		if len(m.args) != len(args) {
			t.Fatalf("0x%04x asked with %d arguments, want %d", m.kind, len(m.args), len(args))
		}
		for i, a := range args {
			if m.args[i].n != a {
				t.Fatalf("0x%04x argument %d is %#x, want %#x", m.kind, i, m.args[i].n, a)
			}
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("requests seen: %v", seen)
	}
}

// A track row names its artwork in argument 8; 0x2003 on the data menu hands out the picture.
func TestRekordboxLinkReadsTrackArtwork(t *testing.T) {
	jpeg := []byte("\xff\xd8\xff\xe0 cover")
	f := newFakeRekordbox(t, map[uint16][]dbItem{0x1004: {{id: 1, kind: 4, label: "One", art: 42}, {id: 2, kind: 4, label: "Two"}}})
	f.blobs = map[uint16][]byte{0x2003: jpeg}
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	all, err := l.Tracks()
	if err != nil || len(all) != 2 || all[0].Art != 42 || all[1].Art != 0 {
		t.Fatalf("tracks: %+v %v", all, err)
	}
	if b, err := l.Artwork(42); err != nil || !bytes.Equal(b, jpeg) {
		t.Fatalf("artwork: %q %v", b, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	last := f.seen[len(f.seen)-1]
	if last.kind != 0x2003 || last.args[0].n != 5<<24|8<<16|4<<8|1 || last.args[1].n != 42 {
		t.Fatalf("artwork request: 0x%04x %+v", last.kind, last.args)
	}
}

// A cover reply is checked before its bytes are read: the request it answers, its kind, its
// status and its declared length, and at most RekordboxArtMax is accepted.
func TestRekordboxArtworkReplyIsCheckedAndBounded(t *testing.T) {
	jpeg := []byte("\xff\xd8\xff\xe0 cover")
	art := func(tx uint32, kind uint16, req, status, length uint32, data []byte) []byte {
		return compactWire(tx, kind, dbNumber(req), dbNumber(status), dbNumber(length), dbField{tag: 0x14, data: data}, dbNumber(1))
	}
	for _, tc := range []struct {
		name  string
		reply func(m dbMessage) []byte
		want  []byte
		err   bool
	}{
		{"ok", func(m dbMessage) []byte { return art(m.tx, 0x4002, 0x2003, 0, uint32(len(jpeg)), jpeg) }, jpeg, false},
		{"none", func(m dbMessage) []byte { return art(m.tx, 0x4002, 0x2003, 50, 0, nil) }, nil, false},
		{"other_transaction", func(m dbMessage) []byte { return art(m.tx+1, 0x4002, 0x2003, 0, uint32(len(jpeg)), jpeg) }, nil, true},
		{"other_kind", func(m dbMessage) []byte { return art(m.tx, 0x4602, 0x2003, 0, uint32(len(jpeg)), jpeg) }, nil, true},
		{"other_request", func(m dbMessage) []byte { return art(m.tx, 0x4002, 0x2204, 0, uint32(len(jpeg)), jpeg) }, nil, true},
		{"length_mismatch", func(m dbMessage) []byte { return art(m.tx, 0x4002, 0x2003, 0, uint32(len(jpeg))+1, jpeg) }, nil, true},
		{"unavailable", func(m dbMessage) []byte { return compactWire(m.tx, 0x4003, dbNumber(0x2003)) }, nil, true},
		// Only the header of a too-large field is sent: refusing it must not wait for its bytes.
		{"too_large", func(m dbMessage) []byte {
			b := compactWire(m.tx, 0x4002, dbNumber(0x2003), dbNumber(0), dbNumber(512<<10+1), dbField{tag: 0x14, data: make([]byte, 512<<10+1)}, dbNumber(1))
			return b[:len(b)-(512<<10+1)-5]
		}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeRekordbox(t, nil)
			f.reply = tc.reply
			l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			start := time.Now()
			b, err := l.Artwork(42)
			if (err != nil) != tc.err || !bytes.Equal(b, tc.want) || time.Since(start) > time.Second {
				t.Fatalf("%q %v after %s", b, err, time.Since(start))
			}
		})
	}
}

func TestRekordboxLinkAsksAsTheDecksOwnPlayer(t *testing.T) {
	for player, want := range map[byte]uint32{0: 5, 2: 2, 4: 4} { // a deck with no number asks as 5
		f := newFakeRekordbox(t, map[uint16][]dbItem{0x1004: {{id: 1, kind: 4, label: "One"}}})
		l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), player)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.Tracks(); err != nil {
			t.Fatal(err)
		}
		l.Close()
		f.mu.Lock()
		for _, m := range f.seen {
			if m.kind == 0 && m.args[0].n != want || m.kind == 0x1004 && m.args[0].n>>24 != want {
				t.Fatalf("player %d: 0x%04x asks as %#x, want %d", player, m.kind, m.args[0].n, want)
			}
		}
		f.mu.Unlock()
	}
}

func TestRekordboxTracksJoinArtistTempoAndKeyByIDInTheListsOrder(t *testing.T) {
	// The plain list is B, A, C. Sorted by artist or by tempo the lists come in those orders,
	// with the artist, or "<tempo> bpm - <key>" and the tempo times 100 as the row's parent, as
	// rekordbox 7 sent them. A has no tempo row; C has a tempo and no key.
	f := newFakeRekordbox(t, map[uint16][]dbItem{0x1004: {{id: 2, kind: 4, label: "B"}, {id: 1, kind: 4, label: "A"}, {id: 3, kind: 4, label: "C"}}})
	f.sorted = map[uint32][]dbItem{
		2: {{id: 1, kind: 0x0704, label: "A", secondary: "Artist One"}, {id: 2, kind: 0x0704, label: "B", secondary: "Artist Two"}, {id: 3, kind: 0x0704, label: "C"}},
		4: {{parent: 9550, id: 3, kind: 0x0d04, label: "C", secondary: "95.5 bpm"}, {parent: 12800, id: 2, kind: 0x0d04, label: "B", secondary: "128.0 bpm - Abm"}, {id: 1, kind: 0x0004, label: "A", secondary: "stays unread"}},
	}
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := l.Tracks()
	want := []RekordboxTrack{{ID: 2, Title: "B", Artist: "Artist Two", BPM: 128, Key: "Abm"}, {ID: 1, Title: "A", Artist: "Artist One"}, {ID: 3, Title: "C", BPM: 95.5}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("joined rows: %+v %v", got, err)
	}
	lists := 0
	f.mu.Lock()
	for _, m := range f.seen {
		if m.kind == 0x1004 {
			lists++
		}
	}
	f.mu.Unlock()
	if lists != 4 { // plain, artist, tempo/key and duration: never one request per row
		t.Fatalf("%d track list requests", lists)
	}
}

// #579: the stars are in the order "by rating", in the row's parent. A track without any is not named with one.
func TestRekordboxRatingsAreAskedWithTheRatingOrder(t *testing.T) {
	f := newFakeRekordbox(t, map[uint16][]dbItem{0x1004: {{id: 1, kind: 4, label: "A"}}, 0x1105: {{id: 1, kind: 4, label: "A"}}})
	f.sorted = map[uint32][]dbItem{5: {{parent: 0, id: 3, kind: 0x0a04, label: "C"}, {parent: 2, id: 1, kind: 0x0a04, label: "A"}, {parent: 5, id: 2, kind: 0x0a04, label: "B"},
		{parent: 12800, id: 4, kind: 0x0d04, label: "another column"}, {parent: 200, id: 5, kind: 0x0a04, label: "no number of stars"}}}
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	want := map[uint32]int{1: 2, 2: 5}
	if got, err := l.Ratings(9, false); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("a playlist's stars: %v %v", got, err)
	}
	if got, err := l.Ratings(0, true); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the collection's stars: %v %v", got, err)
	}
	var lists [][]uint32
	f.mu.Lock()
	for _, m := range f.seen {
		if m.kind == 0x1105 || m.kind == 0x1004 {
			var args []uint32
			for _, a := range m.args[1:] {
				args = append(args, a.n)
			}
			lists = append(lists, args)
		}
	}
	f.mu.Unlock()
	if !reflect.DeepEqual(lists, [][]uint32{{5, 9, 0}, {5}}) {
		t.Fatalf("asked as %v", lists)
	}
}

func TestRekordboxPlaylistTracksJoinAndATrackTwice(t *testing.T) {
	f := newFakeRekordbox(t, map[uint16][]dbItem{0x1105: {{id: 5, kind: 4, label: "Loop"}, {id: 6, kind: 4, label: "Tune"}, {id: 5, kind: 4, label: "Loop"}}})
	f.sorted = map[uint32][]dbItem{2: {{id: 6, kind: 0x0704, secondary: "Other"}, {id: 5, kind: 0x0704, secondary: "Artist"}}}
	f.failed = map[uint32]bool{4: true} // a column rekordbox will not give: what came before it stays
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := l.PlaylistTracks(9)
	if err == nil {
		t.Fatal("the refused sort order is not reported")
	}
	if len(got) != 3 || got[0].Artist != "Artist" || got[1].Artist != "Other" || got[2].Artist != "Artist" || got[2].Title != "Loop" || got[0].BPM != 0 {
		t.Fatalf("the same track twice, in the playlist's order: %+v", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.seen {
		if m.kind == 0x1105 && (m.args[2].n != 9 || m.args[3].n != 0) {
			t.Fatalf("a playlist's tracks are asked as (sort, id, 0): %+v", m.args)
		}
	}
}

func TestRekordboxTempoRowGivesTempoFromTheParentAndKeyFromTheText(t *testing.T) {
	// Rows as rekordbox 7 sent them sorted by tempo (mac-run-6): the tempo times 100 is the parent.
	for _, tc := range []struct {
		parent uint32
		second string
		bpm    float64
		key    string
	}{{8000, "80.0 bpm - Fm", 80, "Fm"}, {8200, "82.0 bpm - Db", 82, "Db"}, {12600, "126.0 bpm - Abm", 126, "Abm"}, {14210, "142.1 bpm", 142.1, ""}, {0, "", 0, ""}} {
		var tr RekordboxTrack
		rbxColumns[1].set(&tr, RekordboxItem{Parent: tc.parent, Second: tc.second})
		if tr.BPM != tc.bpm || tr.Key != tc.key {
			t.Errorf("%q: %v %q, want %v %q", tc.second, tr.BPM, tr.Key, tc.bpm, tc.key)
		}
	}
}
