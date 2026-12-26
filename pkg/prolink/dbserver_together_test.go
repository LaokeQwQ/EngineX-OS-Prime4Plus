package prolink

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Several players, each with several connections, take the same long song at the same moment: its files are read once, and songs that
// are asked for together are read a few at a time. Each file has most of a megabyte, a long mix has several; read by everybody for itself it was more than the unit has.
func TestPlayersThatAskTogetherShareOneReading(t *testing.T) {
	const columns, players = 1 << 18, 40
	wave := make([]byte, 12+3*columns)
	binary.BigEndian.PutUint32(wave, 3)
	binary.BigEndian.PutUint32(wave[4:], columns)
	binary.BigEndian.PutUint32(wave[8:], 0x00960000)
	for i := range 3 * columns {
		wave[12+i] = byte(i % 120)
	}
	big := testfixture.PMAI(testfixture.Section("PWV7", 24, wave))
	lib := &rekordbox.Library{}
	for i := range 6 {
		lib.Tracks = append(lib.Tracks, rekordbox.Track{ID: uint32(i + 1), Title: fmt.Sprint(i), Path: fmt.Sprintf("/a%d.mp3", i), AnalysisPath: fmt.Sprintf("/PIONEER/USBANLZ/%d/ANLZ0000.DAT", i)})
	}
	var reads, now, most atomic.Int32
	s := &DBServer{Library: lib, Number: func() byte { return 4 }, Read: func(rel string) ([]byte, error) {
		if rel[len(rel)-3:] != "2EX" {
			return nil, fmt.Errorf("none")
		}
		reads.Add(1)
		n := now.Add(1)
		defer now.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		return bytes.Clone(big), nil
	}}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer endsWithin(t, 30*time.Second, "the library server", s.Close)
	ask := func(want func(i int) dbMessage) {
		t.Helper()
		var ready, done sync.WaitGroup
		start, bad := make(chan struct{}), make(chan string, players)
		conns := make([]net.Conn, players)
		for i := range conns {
			conns[i] = cdj3000Dial(t, s.Addr().String())
			_, _ = conns[i].Write(dbMessage{tx: 0xfffffffe, args: []dbField{dbNumber(1), dbNumber(0x14)}}.bytes())
			if _, err := readDBMessage(conns[i]); err != nil {
				t.Fatal(err)
			}
			_ = conns[i].SetDeadline(time.Now().Add(20 * time.Second))
		}
		for i := range players {
			ready.Add(1)
			done.Add(1)
			go func() {
				defer done.Done()
				c := conns[i]
				ready.Done()
				defer c.Close()
				<-start
				if _, err := c.Write(want(i).bytes()); err != nil {
					bad <- err.Error()
					return
				}
				m, err := readDBMessageMax(c, 8<<20)
				if err != nil || len(m.args) < 4 || len(m.args[3].data) < 3*columns {
					bad <- fmt.Sprintf("player %d got %04x with %d fields: %v", i, m.kind, len(m.args), err)
				}
			}()
		}
		endsWithin(t, 30*time.Second, "the players' getting ready", ready.Wait)
		close(start)
		endsWithin(t, 40*time.Second, "the players' asking", done.Wait)
		select {
		case b := <-bad:
			t.Fatal(b)
		default:
		}
	}
	letters := func(s string) dbField { return dbNumber(binary.LittleEndian.Uint32([]byte(s + "\x00")[:4])) }
	where := dbNumber(uint32(1)<<24 | 1<<16 | slotUSB<<8 | 1)
	section := func(id uint32) dbMessage {
		return dbMessage{tx: 7, kind: 0x2c04, args: []dbField{where, dbNumber(id), letters("PWV7"), letters("2EX")}}
	}
	ask(func(int) dbMessage { return section(1) })
	if n := reads.Swap(0); n > 3 { // one that comes when the first is through reads it again: a section is not kept
		t.Fatalf("%d players took one section of one song, its file was read %d times", players, n)
	}
	ask(func(i int) dbMessage { return section(uint32(i%6) + 1) })
	if n := most.Load(); n > filesAtOnce {
		t.Fatalf("%d large files were in memory at once", n)
	}
	reads.Store(0)
	med := s.medium(slotUSB)
	var wg sync.WaitGroup
	for range players {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a := s.analysis(med, med.tracks[2], 0); a == nil || a.waveform("PWV7") == nil {
				t.Error("no analysis")
			}
		}()
	}
	endsWithin(t, 30*time.Second, "the reading", wg.Wait)
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d connections asked for all of one song, its file was read %d times", players, n)
	}
	for id := uint32(1); id <= 6; id++ {
		s.analysis(med, med.tracks[id], 0)
	}
	huge := &trackAnalysis{size: answersBytes + 1}
	s.answers.put(answerKey{path: "huge"}, huge)
	if len(s.answers.of) != 1 || s.answers.get(answerKey{path: "huge"}) != huge {
		t.Fatalf("%d analyses are kept beside one that takes all the room", len(s.answers.of))
	}
}

// Who asks for the medium's name from outside the link's own network gets no answer: neither the DJ's drive nor our decks are its affair.
func TestTheMediumIsToldOnTheLinkOnly(t *testing.T) {
	_, link, _ := net.ParseCIDR("127.63.9.0/24")
	r := &exportRun{network: link, player: 4, players: []byte{4}, mounted: true, lib: &rekordbox.Library{}, nfs: &NFSServer{}, root: "/media/STICK", name: "EngineX SC6000"}
	var err error
	if r.status, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 9, 1)}); err != nil {
		t.Skip("no loopback network:", err)
	}
	r.wg.Add(1)
	go r.receiveMedia(r.status)
	defer func() { r.status.Close(); endsWithin(t, 30*time.Second, "the export", r.wg.Wait) }()
	for _, c := range []struct {
		from net.IP
		told bool
	}{{net.IPv4(127, 64, 1, 1), false}, {net.IPv4(127, 63, 9, 2), true}} {
		p, err := net.ListenUDP("udp4", &net.UDPAddr{IP: c.from})
		if err != nil {
			t.Skip("no loopback network:", err)
		}
		defer p.Close()
		q := make([]byte, 0x30)
		copy(q, magic)
		q[10], q[0x2b], q[0x2f] = 5, 4, slotUSB
		if _, err := p.WriteToUDP(q, r.status.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		_ = p.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if _, _, err := p.ReadFromUDP(make([]byte, 512)); (err == nil) != c.told {
			t.Fatalf("%v: %v", c.from, err)
		}
	}
}
