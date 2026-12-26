package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// cdjCaller speaks to our dbserver as a CDJ-3000 does. It is written apart from pkg/prolink's own encoder.
type cdjCaller struct {
	*testing.T
	c  net.Conn
	tx uint32
}

func (c *cdjCaller) ask(kind uint16, args ...uint32) (uint16, []any) {
	c.Helper()
	c.tx++
	b := []byte{0x11, 0x87, 0x23, 0x49, 0xae, 0x11}
	tx := c.tx
	if kind == 0 {
		tx = 0xfffffffe
	}
	b = binary.BigEndian.AppendUint32(b, tx)
	b = append(b, 0x10, byte(kind>>8), byte(kind), 0x0f, byte(len(args)), 0x14, 0, 0, 0, 12)
	kinds := make([]byte, 12)
	for i := range args {
		kinds[i] = 6
	}
	b = append(b, kinds...)
	for _, a := range args {
		b = binary.BigEndian.AppendUint32(append(b, 0x11), a)
	}
	if _, err := c.c.Write(b); err != nil {
		c.Fatal(err)
	}
	return c.hear()
}

func (c *cdjCaller) hear() (uint16, []any) {
	c.Helper()
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(c.c, b); err != nil {
			c.Fatalf("the CDJ waits: %v", err)
		}
		return b
	}
	size := func(most uint32) int { // a length out of step with the conversation can be 4 GB
		n := binary.BigEndian.Uint32(read(4))
		if n > most {
			c.Fatalf("a field of %d bytes: the answer is not in the form that was expected", n)
		}
		return int(n)
	}
	field := func() any {
		switch t := read(1)[0]; t {
		case 0x0f:
			return uint32(read(1)[0])
		case 0x10:
			return uint32(binary.BigEndian.Uint16(read(2)))
		case 0x11:
			return binary.BigEndian.Uint32(read(4))
		case 0x14:
			return read(size(8 << 20))
		case 0x26:
			raw := read(2 * size(4096))
			u := make([]uint16, len(raw)/2)
			for i := range u {
				u[i] = binary.BigEndian.Uint16(raw[2*i:])
			}
			return string(bytes.TrimRight([]byte(string(utf16.Decode(u))), "\x00"))
		default:
			c.Fatalf("a field of kind %#x", t)
			return nil
		}
	}
	field()
	field()
	kind := field().(uint32)
	n := field().(uint32)
	kinds := field().([]byte)
	if int(n) > len(kinds) {
		c.Fatalf("%d fields with %d kinds", n, len(kinds))
	}
	args := make([]any, n)
	for i := range args {
		if i > 0 && kinds[i] == 3 && args[i-1] == uint32(0) { // a blob of no bytes is not on the wire at all
			args[i] = []byte(nil)
			continue
		}
		args[i] = field()
	}
	return uint16(kind), args
}

// rows opens a list and draws all of it.
func (c *cdjCaller) rows(kind uint16, where uint32, args ...uint32) [][]any {
	c.Helper()
	k, a := c.ask(kind, append([]uint32{where}, args...)...)
	if k != 0x4000 {
		c.Fatalf("%04x is answered with %04x", kind, k)
	}
	n := a[1].(uint32)
	if n == 0 || n == 0xffffffff {
		return nil
	}
	if k, _ = c.ask(0x3000, where, 0, n, 0, n, 0xc, 1, 0); k != 0x4001 {
		c.Fatalf("a list is drawn with %04x", k)
	}
	var out [][]any
	for {
		k, a := c.hear()
		if k == 0x4201 {
			return out
		}
		if out = append(out, a); uint32(len(out)) > n {
			c.Fatalf("more than the %d rows that were promised", n)
		}
	}
}

// The whole way of a streamed song to a CDJ: our player has a card, the card has the lists, the song loads with cover place, tempo, waveforms and
// grid, and its file comes over the network. No drive is in the unit.
func TestACDJLoadsAStreamingSongOfTheUnit(t *testing.T) {
	state, stream := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(cdjIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	song := clickWAV(120, 24)
	if err := os.WriteFile(filepath.Join(stream, "soundcloud-77.wav"), song, 0o644); err != nil {
		t.Fatal(err)
	}
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 5, 2), Port: 50002})
	if err != nil {
		t.Skip("no loopback network:", err)
	}
	defer cdj.Close()
	at := "127.63.5.1:0"
	s := New(Config{StateDir: state, StreamDir: stream, UIDir: t.TempDir(), ProlinkExport: prolink.ExportConfig{AllowLinkOnly: true, IP: net.IPv4(127, 63, 5, 1), MAC: net.HardwareAddr{2, 0, 0, 0, 5, 1}, Name: "EngineX SC6000",
		DBAddr: at, PortmapAddr: at, DiscoveryAddr: at, StatusAddr: at, BeatAddr: at, AnnounceAddr: "127.63.5.1:9", ProbeDuration: 20 * time.Millisecond}}, NewJobs(Pipeline{}))
	defer endsWithin(t, 30*time.Second, "the service", s.Close)
	s.prolinkShareOn.Store(true)
	if err := s.prolinkExport.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	st := s.prolinkExport.Status()
	for end := time.Now().Add(5 * time.Second); (st.Number == 0 || st.DBAddress == "") && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		st = s.prolinkExport.Status()
	}
	if st.DBAddress == "" {
		t.Fatalf("nothing is offered: %+v", st)
	}
	hello := make([]byte, 0x36)
	copy(hello, "Qspt1WmJOL\x06\x00CDJ-3000")
	hello[0x20], hello[0x21], hello[0x23], hello[0x24], hello[0x25], hello[0x34], hello[0x35] = 1, 3, 0x36, 1, 1, 1, 0x64
	copy(hello[0x26:], []byte{2, 0, 0, 0, 5, 2, 127, 63, 5, 2})
	discovery, _ := net.ResolveUDPAddr("udp4", st.DiscoveryAddress)
	status, _ := net.ResolveUDPAddr("udp4", st.StatusAddress)
	_, _ = cdj.WriteToUDP(hello, discovery)
	question := make([]byte, 0x30)
	copy(question, "Qspt1WmJOL\x05CDJ-3000")
	question[0x21], question[0x2b], question[0x2f] = 1, st.Number, 2
	var card, medium []byte
	b := make([]byte, 2048)
	for end := time.Now().Add(5 * time.Second); (card == nil || medium == nil) && time.Now().Before(end); {
		_, _ = cdj.WriteToUDP(question, status)
		_ = cdj.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, _, err := cdj.ReadFromUDP(b)
		switch {
		case err != nil:
		case b[10] == 0x0a && n > 0xc0:
			card = bytes.Clone(b[:n])
		case b[10] == 6 && n >= 0xc0:
			medium = bytes.Clone(b[:n])
		}
	}
	if card == nil || card[0x73] != 0 || card[0x6f] != 4 || card[0x74] != 2 {
		t.Fatalf("our player does not say that it has a card and no drive: % x", card)
	}
	if medium == nil || medium[0x2b] != 2 || binary.BigEndian.Uint16(medium[0xa6:]) != 1 {
		t.Fatalf("the card is not described: % x", medium)
	}
	c, err := net.Dial("tcp4", st.DBAddress)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(60 * time.Second))
	call := &cdjCaller{T: t, c: c}
	_, _ = c.Write([]byte{0x11, 0, 0, 0, 1})
	if _, err := io.ReadFull(c, make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	if k, a := call.ask(0, 1, 0x14); k != 0 || len(a) != 2 {
		t.Fatalf("greeted with %04x %v", k, a)
	}
	const menu, load = 1<<24 | 1<<16 | 2<<8 | 1, 1<<24 | 8<<16 | 2<<8 | 1
	lists := call.rows(0x1105, menu, 0, 0, 1)
	var names []string
	for _, r := range lists {
		names = append(names, r[3].(string))
	}
	if fmt.Sprint(names) != "[All songs on this unit SoundCloud]" {
		t.Fatal(names)
	}
	songs := call.rows(0x1105, menu, 0, lists[0][1].(uint32), 0)
	if len(songs) != 1 || songs[0][3] != "Low Tide" {
		t.Fatalf("%v", songs)
	}
	id := songs[0][1].(uint32)
	started := time.Now()
	info := call.rows(0x2102, load, id)
	if len(info) == 0 || info[0][0].(uint32) == 0 {
		t.Fatalf("%v", info)
	}
	var wave []byte
	for wave == nil && time.Since(started) < 30*time.Second { // a player asks once; here it is asked until it is there, to see how long that takes
		if k, a := call.ask(0x2c04, load, id, binary.LittleEndian.Uint32([]byte("PWV7")), binary.LittleEndian.Uint32([]byte("2EX\x00"))); k == 0x4f02 && len(a) > 3 {
			if w, _ := a[3].([]byte); len(w) > 3*150*23 {
				wave = w
			}
		}
	}
	t.Logf("scrolling waveform %v after the load", time.Since(started).Round(time.Millisecond))
	if wave == nil {
		t.Fatal("the song has no scrolling waveform")
	}
	var grid []byte
	for grid == nil && time.Since(started) < 50*time.Second {
		if k, a := call.ask(0x2204, load, id); k == 0x4602 && len(a) > 3 {
			if g, _ := a[3].([]byte); len(g) > 40*16 {
				grid = g
			}
		}
	}
	t.Logf("beat grid %v after the load", time.Since(started).Round(time.Millisecond))
	if grid == nil {
		t.Fatal("the song has no beat grid")
	}
	if k, a := call.ask(0x2004, load, 0, id, 0); k != 0x4402 || len(a) < 4 || len(a[3].([]byte)) < 900 {
		t.Fatalf("no small waveform: %04x", k)
	}
	// The same over the file server: what a player reads that does not ask for sections, and the song itself.
	nfs := &prolink.NFSClient{IP: net.IPv4(127, 63, 5, 1), Portmap: st.PortmapPort}
	tr, a, err := prolink.FetchAnalysis(context.Background(), nfs, 2, id)
	if err != nil || len(a.Beats) < 40 || cdjWave(a, "PWV7") == nil || cdjWave(a, "PWV5") == nil || tr.Title != "Low Tide" {
		t.Fatalf("the analysis files: %v, %+v", err, tr)
	}
	file, err := prolink.FetchTrack(context.Background(), nfs, 2, id, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); !bytes.Equal(got, song) {
		t.Fatalf("the song came with %d bytes of %d", len(got), len(song))
	}
	// The list now shows the tempo that was found.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if r := call.rows(0x2002, load, id); len(r) > 0 {
			for _, row := range r {
				if row[6].(uint32) == 0x0d && row[1].(uint32) == 12000 {
					return
				}
			}
		}
		if time.Now().After(end) {
			t.Fatal("the tempo that was found is not shown")
		}
	}
}

// A unit without a streaming song shows a CDJ no card: a DJ who never streams would wonder what that second medium is. The card comes with
// the first song and goes with the last one, without a new start, and our player keeps its number.
func TestACDJSeesNoCardWithoutAStreamingSong(t *testing.T) {
	state, stream := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(cdjIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stream, "spotify-abc.ogg"), []byte("OggS, which no player reads"), 0o644); err != nil {
		t.Fatal(err)
	}
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 6, 2), Port: 50002})
	if err != nil {
		t.Skip("no loopback network:", err)
	}
	defer cdj.Close()
	at := "127.63.6.1:0"
	s := New(Config{StateDir: state, StreamDir: stream, UIDir: t.TempDir(), ProlinkExport: prolink.ExportConfig{AllowLinkOnly: true, IP: net.IPv4(127, 63, 6, 1), MAC: net.HardwareAddr{2, 0, 0, 0, 6, 1}, Name: "EngineX SC6000",
		DBAddr: at, PortmapAddr: at, DiscoveryAddr: at, StatusAddr: at, BeatAddr: at, AnnounceAddr: "127.63.6.1:9", ProbeDuration: 20 * time.Millisecond}}, nil)
	defer endsWithin(t, 30*time.Second, "the service", s.Close)
	s.prolinkShareOn.Store(true)
	if err := s.prolinkExport.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	st := s.prolinkExport.Status()
	for end := time.Now().Add(5 * time.Second); st.Number == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		st = s.prolinkExport.Status()
	}
	hello := make([]byte, 0x36)
	copy(hello, "Qspt1WmJOL\x06\x00CDJ-3000")
	hello[0x20], hello[0x21], hello[0x23], hello[0x24], hello[0x25], hello[0x34], hello[0x35] = 1, 3, 0x36, 1, 1, 1, 0x64
	copy(hello[0x26:], []byte{2, 0, 0, 0, 6, 2, 127, 63, 6, 2})
	question := make([]byte, 0x30)
	copy(question, "Qspt1WmJOL\x05CDJ-3000")
	question[0x21], question[0x2b], question[0x2f] = 1, st.Number, 2
	discovery, _ := net.ResolveUDPAddr("udp4", st.DiscoveryAddress)
	status, _ := net.ResolveUDPAddr("udp4", st.StatusAddress)
	b := make([]byte, 2048)
	// sees waits for a status that says there is a card, or there is none, and fails when the card is described while there is none
	sees := func(what string, card bool) {
		t.Helper()
		same := 0
		var last []byte
		for end := time.Now().Add(12 * time.Second); time.Now().Before(end); {
			_, _ = cdj.WriteToUDP(hello, discovery)
			_, _ = cdj.WriteToUDP(question, status)
			_ = cdj.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, _, err := cdj.ReadFromUDP(b)
			if err != nil || n < 0xc0 {
				continue
			}
			if b[10] == 6 {
				if !card && same > 0 {
					t.Fatalf("%s: the card is described all the same", what)
				}
				continue
			}
			if b[10] != 0x0a {
				continue
			}
			last = bytes.Clone(b[:n])
			if (b[0x73] == 0) != card || (b[0x74]&2 != 0) != card || !card && (b[0x75] != 0 || b[0xb7] != 0) {
				same = 0
				continue
			}
			if same++; same == 3 {
				if b[0x21] != st.Number {
					t.Fatalf("%s: our number went from %d to %d", what, st.Number, b[0x21])
				}
				return
			}
		}
		t.Fatalf("%s: the CDJ sees % x", what, last[min(len(last), 0x6a):min(len(last), 0xb8)])
	}
	sees("no song", false)
	song := filepath.Join(stream, "soundcloud-77.wav")
	if err := os.WriteFile(song, clickWAV(120, 2), 0o644); err != nil {
		t.Fatal(err)
	}
	sees("the first song came", true)
	if err := os.Remove(song); err != nil {
		t.Fatal(err)
	}
	sees("the last song went", false)
}
