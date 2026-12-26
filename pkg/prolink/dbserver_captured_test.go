package prolink

// What a CDJ-2000nexus asked another one while it loaded a song over the link, sent to our dbserver byte for byte, and what
// the other one answered (testdata/captured-load.json, from Deep Symmetry's captures S06 and S13).

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

type capturedCall struct {
	request, reply []byte
	replyBytes     int
}

func capturedLoad(t *testing.T) map[string]capturedCall {
	t.Helper()
	b, err := os.ReadFile("testdata/captured-load.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Frames map[string]struct {
			Request, Reply string
			ReplyBytes     int
		}
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	out := map[string]capturedCall{}
	for name, f := range file.Frames {
		request, err1 := hex.DecodeString(f.Request)
		reply, err2 := hex.DecodeString(f.Reply)
		if err1 != nil || err2 != nil {
			t.Fatal(name, err1, err2)
		}
		out[name] = capturedCall{request, reply, f.ReplyBytes}
	}
	return out
}

// capturedStick is a rekordbox stick whose song has the captured one's number, and an analysis with every section.
func capturedStick(t *testing.T) (*rekordbox.Library, string) {
	t.Helper()
	root := t.TempDir()
	testfixture.Export(t, root)
	lib, err := rekordbox.ReadPDB(filepath.Join(root, "PIONEER", "rekordbox", "export.pdb"))
	if err != nil {
		t.Fatal(err)
	}
	song := lib.Tracks[0]
	song.ID = 200
	lib.Tracks = append(lib.Tracks, song)
	return lib, root
}

func dialDB(t *testing.T, s *DBServer) net.Conn {
	t.Helper()
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err := net.Dial("tcp4", s.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = c.Write([]byte{0x11, 0, 0, 0, 1})
	if _, err := io.ReadFull(c, make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write(dbRequest(0xfffffffe, 0, 1))
	if dbResponse(t, c).kind != 0x4000 {
		t.Fatal("setup")
	}
	return c
}

// Every question of a load gets the answer of a player: its kind, its number of fields and their kinds, and nothing behind it.
// The old server said "unavailable" to 0x2004, 0x2504 and 0x3100, and put a blob of no bytes on the wire, which a player reads
// as the beginning of the next message.
func TestDBServerAnswersACapturedLoad(t *testing.T) {
	lib, root := capturedStick(t)
	c := dialDB(t, &DBServer{Library: lib, Root: root, Number: func() byte { return 2 }})
	calls := capturedLoad(t)
	for _, name := range []string{"S06 2102", "S06 2004", "S06 2002", "S06 2104", "S06 3100", "S06 2504", "S06 2204", "S06 2904", "S06 2003"} {
		call := calls[name]
		if len(call.request) == 0 {
			t.Fatal("no captured request", name)
		}
		if _, err := c.Write(call.request); err != nil {
			t.Fatal(name, err)
		}
		got := dbResponse(t, c)
		// The kind, the number of fields and their kinds stand in the first 32 bytes; the transaction is the request's.
		want := call.reply[:min(32, len(call.reply))]
		head := got.bytes()[:min(32, len(got.bytes()))]
		if !bytes.Equal(head, want) {
			t.Errorf("%s: answered % x, a player % x", name, head, want)
		}
	}
	// The next message must be where a player looks for it.
	_, _ = c.Write(dbRequest(77, 0x1000, 0x01010301, 0, 0xffffff))
	if m := dbResponse(t, c); m.kind != 0x4000 || m.tx != 77 || m.args[1].n != 5 {
		t.Fatalf("after the load: %+v", m)
	}
}

// A song without analysis: every blob is left off, as a player does (S13: no cues).
func TestDBServerLeavesEmptyBlobsOff(t *testing.T) {
	lib := &rekordbox.Library{Tracks: []rekordbox.Track{{ID: 614, Title: "T", Path: "/Contents/t.mp3"}}}
	c := dialDB(t, &DBServer{Library: lib, Root: t.TempDir(), Number: func() byte { return 1 }})
	call := capturedLoad(t)["S13 2104"]
	request := bytes.Clone(call.request)
	i := bytes.LastIndex(request, []byte{0x11, 0, 0, 2, 0x66})
	if i < 0 {
		t.Fatalf("captured request % x", request)
	}
	request[bytes.Index(request, []byte{0x11, 2, 8, 3, 1})+1] = 1 // it was asked as player 2, we are introduced as 1
	_, _ = c.Write(request)
	raw := make([]byte, len(call.reply))
	if _, err := io.ReadFull(c, raw); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, call.reply) {
		t.Fatalf("no cues:\n got % x\nwant % x", raw, call.reply)
	}
	for tx, args := range [][]uint32{{0x01080301, 614}, {0x01010301, 614, 0}, {0x01010301, 614, binary.LittleEndian.Uint32([]byte("PWV5")), binary.LittleEndian.Uint32([]byte("EXT\x00"))}} {
		kind := []uint16{0x2204, 0x2904, 0x2c04}[tx]
		_, _ = c.Write(dbRequest(uint32(100+tx), kind, args...))
		m := dbResponse(t, c)
		if m.tx != uint32(100+tx) || m.args[2].n != 0 {
			t.Fatalf("%#x of a song without analysis: %+v", kind, m)
		}
	}
	_, _ = c.Write(dbRequest(200, 0x2002, 0x01010301, 9999))
	if m := dbResponse(t, c); m.kind != 0x4000 || m.args[1].n != 0xffffffff {
		t.Fatalf("a song that is not there: %+v", m)
	}
}
