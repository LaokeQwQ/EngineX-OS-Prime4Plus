package prolink

// A whole recorded conversation of a real CDJ-3000 with a library server, asked of ours request by request: it connects, opens the
// categories, the sort menu, an artist, his songs, loads one, plays it and loads the next (testdata/cdj3000-session.json). With the
// old server it ended at the first message, and the player showed "Waiting.." for ever (#579).

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

type recordedCall struct {
	TX      uint32
	Kind    string
	Args    []*uint32
	Answers []struct {
		Kind, Fields string
		Numbers      []*uint32
		Rows         []string
	}
}

func recordedSession(t *testing.T) []recordedCall {
	t.Helper()
	b, err := os.ReadFile("testdata/cdj3000-session.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Calls []recordedCall }
	if err := json.Unmarshal(b, &file); err != nil || len(file.Calls) < 90 {
		t.Fatal(len(file.Calls), err)
	}
	return file.Calls
}

// cdjSays is a message as a CDJ-3000 writes it: one kind for each field, and a blob of no bytes left off. nil is such a blob.
func cdjSays(tx uint32, kind uint16, args ...*uint32) []byte {
	b := binary.BigEndian.AppendUint32([]byte{0x11, 0x87, 0x23, 0x49, 0xae, 0x11}, tx)
	b = append(b, 0x10, byte(kind>>8), byte(kind), 0x0f, byte(len(args)), 0x14, 0, 0, 0, byte(len(args)))
	for _, a := range args {
		if a == nil {
			b = append(b, 3)
		} else {
			b = append(b, 6)
		}
	}
	for _, a := range args {
		if a != nil {
			b = binary.BigEndian.AppendUint32(append(b, 0x11), *a)
		}
	}
	return b
}

func nums(n ...uint32) []*uint32 {
	out := make([]*uint32, len(n))
	for i := range n {
		out[i] = &n[i]
	}
	return out
}

// cdjHears reads one message and says its field kinds as they were on the wire.
func cdjHears(t *testing.T, c net.Conn) (dbMessage, string) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	h := make([]byte, 20)
	if _, err := io.ReadFull(c, h); err != nil {
		t.Fatalf("the player waits for ever: %v", err)
	}
	n := binary.BigEndian.Uint32(h[16:])
	if n > 64 { // out of step with the conversation it can be 4 GB
		t.Fatalf("an answer with %d kinds of fields: %x", n, h)
	}
	kinds := make([]byte, n)
	if _, err := io.ReadFull(c, kinds); err != nil {
		t.Fatal(err)
	}
	rest := io.MultiReader(bytes.NewReader(h), bytes.NewReader(kinds), c)
	m, err := readDBMessageMax(rest, 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	fields := ""
	for _, k := range kinds {
		fields += strconv.Itoa(int(k))
	}
	return m, fields
}

// cdj3000Stick is a stick with twelve songs of one artist, two of them the ones of the recording, all with an analysis.
func cdj3000Stick(t *testing.T) (*rekordbox.Library, string) {
	t.Helper()
	root := t.TempDir()
	lib := &rekordbox.Library{Keys: map[uint32]string{1: "Gm", 7: "D"}}
	bands := make([]byte, 3*2400)
	for i := range bands {
		bands[i] = byte(i % 120)
	}
	list := rekordbox.Playlist{ID: 40, Name: "Warm up"}
	for i, id := range []uint32{0x475f, 0x35fe, 0xeea, 0x3b34, 0x19fa, 0xce6, 0x28dc, 0x6272, 0x7bb0, 0x4842, 0x1b5c, 0x431d} {
		song := rekordbox.Track{ID: id, Title: fmt.Sprintf("Song %02d", 12-i), Artist: "The Artist", Album: []string{"One", "Two"}[i%2], Path: fmt.Sprintf("/Contents/%d.mp3", i), BPM: 90 + float64(i), Duration: 16, Key: []string{"D", "Gm"}[i%2], Rating: i % 6, FileSize: 4000}
		a := &rekordbox.Analysis{Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bands}}}
		for b := range 32 {
			a.Beats = append(a.Beats, rekordbox.Beat{Number: uint16(b%4 + 1), BPM: song.BPM, TimeMS: uint32(100 + b*500)})
		}
		for c := range 4 {
			a.Cues = append(a.Cues, rekordbox.Cue{HotCue: uint32(c + 1), TimeMS: uint32(100 + c*2000), Name: "Cue"}, rekordbox.Cue{TimeMS: uint32(100 + c*2000), Name: "Cue"})
		}
		path, err := writeANLZ(root, id, song.Path, a)
		if err != nil {
			t.Fatal(err)
		}
		song.AnalysisPath = path
		lib.Tracks = append(lib.Tracks, song)
		list.Tracks = append(list.Tracks, id)
	}
	lib.Playlists = []rekordbox.Playlist{{ID: 30, Name: "Sets", Folder: true}, {ID: 40, ParentID: 30, Name: "Warm up", Tracks: list.Tracks}, {ID: 50, ParentID: 30, Name: "Empty"}}
	return lib, root
}

// cdj3000Dial opens the library as a CDJ-3000 does: where is the server, the greeting, and who are we, with two numbers.
func cdj3000Dial(t *testing.T, address string) net.Conn {
	t.Helper()
	q, err := net.Dial("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	_ = q.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = q.Write([]byte{0, 0}) // in two pieces, as it comes from a player
	time.Sleep(5 * time.Millisecond)
	_, _ = q.Write([]byte("\x00\x0fRemoteDBServer\x00"))
	port := make([]byte, 2)
	if _, err := io.ReadFull(q, port); err != nil {
		t.Fatal("where is the server:", err)
	}
	q.Close()
	host, _, _ := net.SplitHostPort(address)
	c, err := net.Dial("tcp4", net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port)))))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	_, _ = c.Write([]byte{0x11, 0, 0, 0, 1})
	hello := make([]byte, 5)
	if _, err := io.ReadFull(c, hello); err != nil || !bytes.Equal(hello, []byte{0x11, 0, 0, 0, 1}) {
		t.Fatalf("greeting % x: %v", hello, err)
	}
	return c
}

func TestARecordedCDJ3000BrowsesAndLoads(t *testing.T) {
	lib, root := cdj3000Stick(t)
	s := &DBServer{Library: lib, Root: root, Number: func() byte { return 2 }}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c := cdj3000Dial(t, s.Addr().String())
	artist := uint32(0)
	titles := map[string]bool{"4": true, "704": true, "2304": true}
	lists := map[uint32]uint32{} // place on the screen -> rows of the list there
	for _, call := range recordedSession(t) {
		kind64, _ := strconv.ParseUint(call.Kind, 16, 16)
		kind := uint16(kind64)
		args := append([]*uint32(nil), call.Args...)
		if kind == 0x1102 || kind == 0x1202 { // the recorded artist is ours
			args[2] = &artist
		}
		if kind == 0x3000 && *args[1] < lists[*args[0]] { // as many rows as our list has
			n := min(*args[2], lists[*args[0]]-*args[1])
			args[2] = &n
		}
		if _, err := c.Write(cdjSays(call.TX, kind, args...)); err != nil {
			t.Fatalf("%s: %v", call.Kind, err)
		}
		m, fields := cdjHears(t, c)
		want := call.Answers[0]
		if m.tx != call.TX || fmt.Sprintf("%04x", m.kind) != want.Kind || fields != want.Fields {
			t.Fatalf("%s: answered %04x with fields %q, rekordbox %s with %q", call.Kind, m.kind, fields, want.Kind, want.Fields)
		}
		if m.args[0].n != *want.Numbers[0] && kind != 0 {
			t.Fatalf("%s: the answer names %#x, not %#x", call.Kind, m.args[0].n, *want.Numbers[0])
		}
		switch {
		case kind == 0:
			if m.args[0].n != 2 || m.args[1].n != 0x14 {
				t.Fatalf("who we are: %+v", m.args)
			}
		case m.kind == 0x4000 && kind >= 0x1000 && kind < 0x3000:
			lists[*args[0]] = m.args[1].n
			if m.args[1].n == 0 {
				t.Fatalf("%s: an empty list", call.Kind)
			}
		case kind == 0x2c04 && *args[2] == 0x49535350: // the phrases, which this stick has not
			if m.args[1].n != dbNoData || m.args[2].n != 0 || m.args[4].n != 0 {
				t.Fatalf("no phrases: %+v", m.args)
			}
		case strings.HasPrefix(want.Fields, "6663") && *want.Numbers[1] == 0 && kind != 0x2003:
			// It had this data: so have we, with its length in front, and the last number says so too.
			if m.args[1].n != 0 || m.args[2].n == 0 || int(m.args[2].n) != len(m.args[3].data) {
				t.Fatalf("%s: no data (%d, %d bytes)", call.Kind, m.args[1].n, len(m.args[3].data))
			}
			if n := len(want.Numbers) - 1; n == 4 && (*want.Numbers[4] == 1 || kind == 0x2b04) && m.args[4].n != *want.Numbers[4] {
				t.Fatalf("%s: ends with %d, not %d", call.Kind, m.args[4].n, *want.Numbers[4])
			}
		case kind == 0x2003 && m.args[1].n != 0x32:
			t.Fatalf("no picture: state %#x", m.args[1].n)
		}
		if kind != 0x3000 {
			continue
		}
		if m.args[1].n != *args[1] {
			t.Fatalf("rows from %d: the head says %d", *args[1], m.args[1].n)
		}
		rows := []string{}
		for {
			r, fields := cdjHears(t, c)
			if r.kind == 0x4201 {
				if fields != "" {
					t.Fatalf("the end of a list has fields %q", fields)
				}
				break
			}
			if r.kind != 0x4101 || r.tx != call.TX || fields != call.Answers[1].Fields {
				t.Fatalf("row %04x with fields %q, want %q", r.kind, fields, call.Answers[1].Fields)
			}
			rows = append(rows, strconv.FormatUint(uint64(r.args[6].n), 16))
			if rows[len(rows)-1] == "7" && artist == 0 {
				artist = r.args[1].n
			}
			if int(r.args[2].n) != len(r.args[3].data) || int(r.args[13].n) != len(r.args[14].data) {
				t.Fatalf("the length of a text is wrong: %+v", r.args)
			}
		}
		if n := *args[2]; uint32(len(rows)) != min(n, lists[*args[0]]) {
			t.Fatalf("%d rows of %d asked for", len(rows), n)
		}
		// The song's facts, the file's and the sort menu are the same rows in the same order.
		if n := len(call.Answers[1].Rows); n == 16 || n == 7 && call.Answers[1].Rows[0] != "a0" {
			for i, r := range call.Answers[1].Rows {
				if r != rows[i] && !(titles[r] && titles[rows[i]]) {
					t.Fatalf("row %d of %v is %s, rekordbox has %v", i, rows, rows[i], call.Answers[1].Rows)
				}
			}
		}
	}
}

// What the recording does not hold, asked as the same player asks it: playlists, folders, sorting, search, nothing found, and
// requests nobody knows. Each gets an answer at once.
func TestACDJ3000NeverWaits(t *testing.T) {
	lib, root := cdj3000Stick(t)
	s := &DBServer{Library: lib, Root: root, Number: func() byte { return 2 }}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c := cdj3000Dial(t, s.Addr().String())
	tx := uint32(0xfffffffe)
	const main = 0x05010301
	raw := func(b []byte) dbMessage {
		t.Helper()
		_, _ = c.Write(b)
		m, _ := cdjHears(t, c)
		if m.tx != tx {
			t.Fatalf("answer to %#x, asked %#x", m.tx, tx)
		}
		return m
	}
	ask := func(kind uint16, args ...uint32) dbMessage {
		t.Helper()
		return raw(cdjSays(tx, kind, nums(args...)...))
	}
	if m := ask(0, 5, 0x14); m.kind != 0 || m.args[0].n != 2 || m.args[1].n != 0x14 {
		t.Fatalf("who we are: %+v", m)
	}
	rowsOf := func(m dbMessage) []dbMessage {
		t.Helper()
		if m.kind != 0x4000 {
			t.Fatalf("no list: %04x", m.kind)
		}
		n := m.args[1].n
		tx++
		if m := ask(0x3000, main, 0, max(n, 1), 0, n, 0xc, 1, 0); m.kind != 0x4001 {
			t.Fatalf("no head: %04x", m.kind)
		}
		var out []dbMessage
		for {
			r, _ := cdjHears(t, c)
			if r.kind == 0x4201 {
				if uint32(len(out)) != n {
					t.Fatalf("%d rows, %d promised", len(out), n)
				}
				return out
			}
			out = append(out, r)
		}
	}
	list := func(kind uint16, args ...uint32) []dbMessage {
		t.Helper()
		tx++
		return rowsOf(ask(kind, append([]uint32{main}, args...)...))
	}
	label := func(m dbMessage) string { return strings.Trim(m.args[3].text(), "\ufffa\ufffb") }
	if top := list(0x1105, 0, 0, 1); len(top) != 1 || top[0].args[6].n != 1 || label(top[0]) != "Sets" {
		t.Fatalf("top: %+v", top)
	}
	if in := list(0x1105, 0, 30, 1); len(in) != 2 || in[0].args[1].n != 40 || in[0].args[6].n != 8 {
		t.Fatalf("folder: %+v", in)
	}
	songs := list(0x1105, 0, 40, 0)
	if len(songs) != 12 || label(songs[0]) != "Song 12" || songs[0].args[9].n != 1 || songs[3].args[9].n != 4 {
		t.Fatalf("list: %+v", songs[0].args)
	}
	if r := songs[0].args; r[11].n != 20 || r[12].n != 7 || r[14].text() != "D" || r[15].n != 9000 {
		t.Fatalf("key and tempo of the row: %+v", r)
	}
	for _, sorted := range []struct {
		by   uint32
		want func(a, b []dbField) bool
	}{
		{1, func(a, b []dbField) bool { return a[3].text() <= b[3].text() }},
		{4, func(a, b []dbField) bool { return a[15].n <= b[15].n && a[0].n == a[15].n && a[6].n == 0x10d04 }}, // 1: an MP3 file
		{5, func(a, b []dbField) bool { return a[0].n >= b[0].n && a[6].n == 0x10a04 }},
		{0xc, func(a, b []dbField) bool { return a[11].n <= b[11].n && a[6].n == 0x10f04 }},
		{3, func(a, b []dbField) bool { return a[5].text() <= b[5].text() && a[6].n == 0x10204 }},
	} {
		rows := list(0x1105, sorted.by, 40, 0)
		for i := 1; i < len(rows); i++ {
			if !sorted.want(rows[i-1].args, rows[i].args) {
				t.Fatalf("sorted by %d: row %d %+v after %+v", sorted.by, i, rows[i].args, rows[i-1].args)
			}
		}
		if len(rows) != 12 {
			t.Fatal("rows lost by sorting", len(rows))
		}
	}
	if len(list(0x1105, 0, 50, 0)) != 0 || len(list(0x1105, 0, 999, 0)) != 0 || len(list(0x1105, 0, 999, 1)) != 0 {
		t.Fatal("an empty list, or one that is gone")
	}
	search := func(kind uint16, text string) []dbMessage {
		t.Helper()
		tx++
		word := dbString(text)
		b := dbMessage{tx, kind, []dbField{dbNumber(main), dbNumber(0), dbNumber(uint32(len(word.data))), word, dbNumber(0)}}.bytes()
		m := raw(b)
		return rowsOf(m)
	}
	for _, kind := range []uint16{0x1300, 0x1500} {
		if n := len(search(kind, "song 0")); n != 10 { // every word anywhere, as the player itself searches: Song 10 too
			t.Fatalf("search found %d", n)
		}
		if len(search(kind, "nothing like that")) != 0 || len(search(kind, "")) != 0 {
			t.Fatal("search found what is not there")
		}
	}
	if len(list(0x1002, 0)) != 1 || len(list(0x1003, 0)) != 2 || len(list(0x1004, 0)) != 12 {
		t.Fatal("artists, albums, songs")
	}
	albums := list(0x1003, 0)
	if n := len(list(0x1103, 0, albums[0].args[1].n)); n != 6 {
		t.Fatalf("an album has %d songs", n)
	}
	// A song that is not there: "no rows", as rekordbox says it, and an empty list if the rows are asked for all the same.
	tx++
	if m := ask(0x2002, main, 0xdeadbeef); m.kind != 0x4000 || m.args[1].n != 0xffffffff {
		t.Fatalf("no such song: %+v", m)
	}
	// The lists of the categories answer whatever a player leaves away or adds.
	for _, kind := range []uint16{0x1001, 0x1006, 0x1007, 0x1008, 0x100a, 0x100d, 0x1010, 0x1011, 0x1012, 0x1013, 0x1014, 0x1101, 0x1106, 0x1107, 0x1108, 0x110a, 0x110d, 0x1110, 0x1111,
		0x1112, 0x1114, 0x1201, 0x1206, 0x1208, 0x120a, 0x1214, 0x1301, 0x130a} {
		for _, args := range [][]uint32{{main}, {main, 0}, {main, 0, 0xffffffff}, {main, 1, 2, 3, 4, 5, 6, 7, 8}} {
			tx++
			if m := ask(kind, args...); m.kind != 0x4000 || m.args[0].n != uint32(kind) {
				t.Fatalf("%04x with %d fields: %+v", kind, len(args), m)
			}
		}
	}
	// Nobody knows these, in any number of fields: a list is empty, anything else is "not available".
	for _, kind := range []uint16{0x100c, 0x1017, 0x1213, 0x10ff, 0x1fff, 0x2042, 0x2202, 0x3107, 0x30ff, 0x5000, 0xffff} {
		for _, args := range [][]uint32{{main}, {main, 1}, {main, 1, 2, 3, 4, 5, 6, 7, 8}, {}} {
			tx++
			m := ask(kind, args...)
			if m.kind != 0x4000 && m.kind != 0x4003 || m.args[0].n != uint32(kind) {
				t.Fatalf("%04x with %d fields: %+v", kind, len(args), m)
			}
			if m.kind == 0x4000 && m.args[1].n != 0 {
				t.Fatalf("%04x: rows of a list nobody knows", kind)
			}
		}
	}
	// The slot is empty, the track type is another.
	for _, where := range []uint32{0x05010201, 0x05010401, 0x05010302, 0x05010001} {
		tx++
		if m := ask(0x1000, where, 0, 0xffffffff); m.kind != 0x4003 {
			t.Fatalf("%08x: %+v", where, m)
		}
	}
	// The account for KUVO, asked for after every load: the next request comes only after its answer.
	tx++
	if m := ask(0x3006, 0x05090301); m.kind != 0x4d02 || len(m.args) != 4 || len(m.args[3].data) != 160 {
		t.Fatalf("3006: %+v", m)
	}
	if n := len(list(0x2602, 0x475f)); n != 13 {
		t.Fatalf("2602: %d rows", n)
	}
	// Saving a cue: the only "no" after which a CDJ-3000 does not try again for ever is the list's own answer.
	tx++
	save := dbMessage{tx, 0x2705, []dbField{dbNumber(main), dbNumber(0x475f), dbNumber(1), dbNumber(0x38), {tag: 0x14, data: make([]byte, 0x38)}}}
	if m := raw(save.bytes()); m.kind != 0x4e02 || m.args[1].n != 0x32 {
		t.Fatalf("saving a cue: %+v", m)
	}
	// What a player only tells us has no answer: the next one belongs to the next request.
	for _, told := range []uint16{0x2005, 0x3001, 0x3101, 0x3201, 0x3203} {
		tx++
		_, _ = c.Write(dbMessage{tx, told, []dbField{dbNumber(main), dbNumber(0x475f)}}.bytes())
	}
	tx++
	if m := ask(0x1000, main, 0, 0x05cfffff); m.kind != 0x4000 || m.args[1].n < 5 {
		t.Fatalf("after what was only told: %+v", m)
	}
	// Two lists of different places on the screen, asked for before the first one's rows.
	tx++
	if m := ask(0x1002, 0x05010301, 0); m.args[1].n != 1 {
		t.Fatal("artists")
	}
	tx++
	if m := ask(0x2002, 0x05020301, 0x475f); m.args[1].n != 16 {
		t.Fatal("facts")
	}
	tx++
	if m := ask(0x3000, 0x05010301, 0, 1, 0, 1, 0xc, 1, 0); m.kind != 0x4001 {
		t.Fatal("rows of the first")
	}
	if m, _ := cdjHears(t, c); m.args[6].n != 7 {
		t.Fatal("the first list was lost")
	}
}

// nfsAsk is one call of a player's file reader. It answers with what follows the call's own result code.
func nfsAsk(t *testing.T, to string, port int, prog, vers, proc uint32, args func(*xdr)) *reader {
	t.Helper()
	c, err := net.Dial("udp4", net.JoinHostPort(to, strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.(*net.UDPConn).SetReadBuffer(1 << 20)
	call := &xdr{}
	call.u32(77).u32(0).u32(2).u32(prog).u32(vers).u32(proc).u32(0).opaque(nil).u32(0).opaque(nil)
	args(call)
	if _, err := c.Write(call.Bytes()); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 65536)
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, err := c.Read(b)
	if err != nil {
		t.Fatalf("program %d, procedure %d: %v", prog, proc, err)
	}
	r := &reader{b: b[:n]}
	for i := range 6 { // the call's number, "an answer", accepted, two of the sender's, "it worked"
		if v := r.u32(); i > 1 && v != 0 {
			t.Fatalf("program %d, procedure %d: refused (%d at %d)", prog, proc, v, i)
		}
	}
	return r
}

// A CDJ-3000 opens a stick with an Engine library, goes to a playlist, loads the song and reads it in pieces of 32 KB: through the
// whole exporter, as it runs on a unit.
func TestACDJ3000PlaysFromAnEngineDrive(t *testing.T) {
	root := t.TempDir()
	song := make([]byte, 200<<10)
	for i := range song {
		song[i] = byte(i * 13 >> 3)
	}
	for _, dir := range []string{"Engine Library/Database2", "Music"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "Music", "one.flac"), song, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer endsWithin(t, 30*time.Second, "the library server", func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE Track(id INTEGER PRIMARY KEY, title TEXT, artist TEXT, album TEXT, bpm INTEGER, bpmAnalyzed REAL, length INTEGER, path TEXT, filename TEXT);
		CREATE TABLE Playlist(id INTEGER PRIMARY KEY, title TEXT, parentListId INTEGER, nextListId INTEGER);
		CREATE TABLE PlaylistEntity(id INTEGER PRIMARY KEY, listId INTEGER, trackId INTEGER, nextEntityId INTEGER);
		INSERT INTO Track VALUES(1, 'One', 'Somebody', 'First', 128, 128.0, 240, '../Music/one.flac', 'one.flac');
		INSERT INTO Playlist VALUES(10, 'Tonight', 0, 0);
		INSERT INTO PlaylistEntity VALUES(1, 10, 1, 0);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	e := NewExporter(testExportConfig(root))
	defer endsWithin(t, 30*time.Second, "the export", e.Close)
	if err := e.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	waitNumber(t, e, 4, time.Second)
	c := cdj3000Dial(t, e.Status().DBAddress)
	tx := uint32(0xfffffffe)
	ask := func(kind uint16, args ...uint32) dbMessage {
		t.Helper()
		_, _ = c.Write(cdjSays(tx, kind, nums(args...)...))
		m, _ := cdjHears(t, c)
		tx++
		return m
	}
	rows := func(kind uint16, where uint32, args ...uint32) []dbMessage {
		t.Helper()
		n := ask(kind, append([]uint32{where}, args...)...).args[1].n
		if m := ask(0x3000, where, 0, n, 0, n, 0xc, 1, 0); m.kind != 0x4001 {
			t.Fatalf("rows of %04x: %04x", kind, m.kind)
		}
		var out []dbMessage
		for {
			m, _ := cdjHears(t, c)
			if m.kind == 0x4201 {
				return out
			}
			out = append(out, m)
		}
	}
	if m := ask(0, 1, 0x14); m.kind != 0 || m.args[0].n != 4 {
		t.Fatalf("who we are: %+v", m)
	}
	if top := words(rows(0x1000, 0x01010301, 0, 0x05cfffff)); top != "PLAYLIST TRACK ARTIST ALBUM BPM SEARCH" {
		t.Fatalf("categories: %s", top)
	}
	lists := rows(0x1105, 0x01010301, 0, 0, 1)
	if len(lists) != 1 || lists[0].args[3].text() != "Tonight" {
		t.Fatalf("lists: %+v", lists)
	}
	songs := rows(0x1105, 0x01010301, 0, lists[0].args[1].n, 0)
	if len(songs) != 1 || songs[0].args[3].text() != "One" || songs[0].args[5].text() != "Somebody" || songs[0].args[15].n != 12800 {
		t.Fatalf("songs: %+v", songs)
	}
	file := rows(0x2102, 0x01080301, songs[0].args[1].n)
	if len(file) != 7 || file[0].args[1].n != 5 || file[4].args[0].n != uint32(len(song)) {
		t.Fatalf("the file: %+v", file)
	}
	host, port := "127.63.0.1", e.Status().PortmapPort
	where := func(prog, vers uint32) int {
		return int(nfsAsk(t, host, port, rpcPortmap, 2, 3, func(x *xdr) { x.u32(prog).u32(vers).u32(17).u32(0) }).u32())
	}
	mount := nfsAsk(t, host, where(rpcMount, 1), rpcMount, 1, 1, func(x *xdr) { x.opaque(pioneerName("/C/")) })
	if st := mount.u32(); st != 0 {
		t.Fatal("mount:", st)
	}
	handle := bytes.Clone(mount.b[:fhSize])
	files := where(rpcNFS, 2)
	for _, name := range strings.Split(strings.Trim(file[4].args[3].text(), "/"), "/") {
		r := nfsAsk(t, host, files, rpcNFS, 2, 4, func(x *xdr) { x.Write(handle); x.opaque(pioneerName(name)) })
		if st := r.u32(); st != 0 {
			t.Fatalf("lookup: %d", st)
		}
		handle = bytes.Clone(r.b[:fhSize])
	}
	var got []byte
	for len(got) < len(song) {
		r := nfsAsk(t, host, files, rpcNFS, 2, 6, func(x *xdr) { x.Write(handle); x.u32(uint32(len(got))).u32(32 << 10).u32(0) })
		if st := r.u32(); st != 0 {
			t.Fatalf("read: %d", st)
		}
		for range 17 {
			r.u32()
		}
		piece := r.opaque(64 << 10)
		if want := min(32<<10, len(song)-len(got)); len(piece) != want {
			t.Fatalf("%d bytes at %d, asked for %d: a player takes a short piece for the end of the song", len(piece), len(got), want)
		}
		got = append(got, piece...)
	}
	if !bytes.Equal(got, song) {
		t.Fatal("not the song")
	}
}

// The recorded cue entries: the unit of time, the chain of memory cues, and the colour behind the name.
func TestCuesAreInTheFormACDJ3000Reads(t *testing.T) {
	a := &trackAnalysis{Analysis: &rekordbox.Analysis{Cues: []rekordbox.Cue{
		{TimeMS: 0x5be1, Name: "CUE(Auto)"}, {HotCue: 2, TimeMS: 0x53, Name: "CUE(Auto)"}, {TimeMS: 0x1d3, Name: "CUE(Auto)"},
		{HotCue: 1, TimeMS: 0x1d3, Name: "CUE(Auto)", Color: [4]byte{255, 0, 0xff, 0}, ColorCode: 0x15},
		{HotCue: 3, TimeMS: 4000, EndMS: 6000, Loop: true, LoopNumerator: 4, LoopDenominator: 1}}}}
	args := a.cueArgsColor()
	list, le := args[1].data, binary.LittleEndian
	if args[2].n != 5 || int(args[0].n) != len(list) || le.Uint32(list) != 0x90 {
		t.Fatalf("list of %d entries, %d bytes, the first %#x", args[2].n, len(list), le.Uint32(list))
	}
	first := list[:0x90]
	if first[4] != 1 || first[6] != 1 || le.Uint16(first[0x0a:]) != 1000 || le.Uint32(first[0x0c:]) != 0x1d3 || le.Uint32(first[0x10:]) != 0xffffffff || le.Uint32(first[0x20:]) != 0xffffffff ||
		le.Uint32(first[0x34:]) != 0x56 || le.Uint16(first[0x48:]) != 0x14 || le.Uint32(first[0x5e:]) != 0x2c || !bytes.Equal(first[0x63:0x66], []byte{0, 0xff, 0}) {
		t.Fatalf("hot cue A:\n% x", first)
	}
	loop := list[0x120:]
	if loop[4] != 3 || loop[6] != 2 || le.Uint32(loop[0x10:]) != 6000 || le.Uint16(loop[0x42:]) != 4 || le.Uint16(loop[0x44:]) != 1 {
		t.Fatalf("loop C:\n% x", loop[:0x4a])
	}
	n := le.Uint32(loop)
	one, two := loop[n:], loop[n+0x90:]
	if one[4] != 0 || le.Uint32(one[0x0c:]) != 0x1d3 || le.Uint32(one[0x20:]) != 0x0001ffff || le.Uint32(two[0x0c:]) != 0x5be1 || le.Uint32(two[0x20:]) != 0xffff0000 {
		t.Fatalf("memory cues:\n% x\n% x", one[:0x24], two[:0x24])
	}
}

// A line about a request nobody answers comes into the log, once, without anything of the DJ in it.
func TestLinkNotesAreFewAndSayNothingPrivate(t *testing.T) {
	var l noteLimit
	now := time.Unix(1000, 0)
	if _, ok := l.take("a", now); !ok {
		t.Fatal("the first line")
	}
	for i := range 5 {
		if _, ok := l.take("a", now.Add(time.Duration(i)*time.Second)); ok {
			t.Fatal("the same line again")
		}
	}
	if missed, ok := l.take("a", now.Add(61*time.Second)); !ok || missed != 5 {
		t.Fatal("after a minute", missed, ok)
	}
	went := 0
	for i := range 500 {
		if _, ok := l.take(strconv.Itoa(i), now.Add(62*time.Second)); ok {
			went++
		}
	}
	if went > linkNotesAMinute {
		t.Fatal("lines a minute:", went)
	}
	addr := &net.TCPAddr{IP: net.IPv4(192, 168, 7, 9), Port: 5}
	for _, err := range []error{&net.OpError{Op: "write", Net: "tcp", Source: addr, Addr: addr, Err: os.NewSyscallError("write", os.ErrPermission)}, io.ErrUnexpectedEOF} {
		if s := linkErr(err); strings.Contains(s, "192.") || s == "" {
			t.Fatalf("%q", s)
		}
	}
}
