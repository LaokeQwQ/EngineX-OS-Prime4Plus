package prolink

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// slowPlayer is a player that is busy with its own song: it has a library on its stick and answers every READ of it after a while.
type slowPlayer struct {
	c     *net.UDPConn
	pdb   []byte
	pause time.Duration
	mu    sync.Mutex
	reads map[uint32]int // offset -> how often it was read
}

func newSlowPlayer(t *testing.T, at *net.UDPAddr, pdb []byte, pause time.Duration) *slowPlayer {
	t.Helper()
	c, err := net.ListenUDP("udp4", at)
	if err != nil {
		t.Fatal(err)
	}
	p := &slowPlayer{c: c, pdb: pdb, pause: pause, reads: map[uint32]int{}}
	done := make(chan struct{})
	go func() { defer close(done); p.serve() }()
	t.Cleanup(func() { c.Close(); <-done })
	return p
}

func (p *slowPlayer) serve() {
	b := make([]byte, 1<<16)
	for {
		n, from, err := p.c.ReadFromUDP(b)
		if err != nil {
			return
		}
		r := &reader{b: b[:n]}
		xid := r.u32()
		r.u32() // a call
		r.u32() // RPC 2
		program := r.u32()
		r.u32()
		procedure := r.u32()
		for range 2 {
			r.u32()
			r.opaque(400)
		}
		out := (&xdr{}).u32(xid).u32(1).u32(0).u32(0).u32(0).u32(0)
		attributes := func() { // of a file as large as the library
			for i := range uint32(17) {
				if i == 5 {
					out.u32(uint32(len(p.pdb)))
				} else {
					out.u32(1)
				}
			}
		}
		switch {
		case program == rpcPortmap:
			out.u32(uint32(p.c.LocalAddr().(*net.UDPAddr).Port))
		case program == rpcMount:
			out.u32(0)
			out.Write(make([]byte, fhSize))
		case procedure == 4:
			r.fixed(fhSize)
			if name, _ := decodeNFSName(r.opaque(400)); name != "PIONEER" && name != "rekordbox" && name != "export.pdb" {
				out.u32(2)
				break
			}
			out.u32(0)
			out.Write(make([]byte, fhSize))
			attributes()
		case procedure == 6:
			r.fixed(fhSize)
			at, count := r.u32(), r.u32()
			time.Sleep(p.pause)
			p.mu.Lock()
			p.reads[at]++
			p.mu.Unlock()
			out.u32(0)
			attributes()
			out.opaque(p.pdb[at:min(at+count, uint32(len(p.pdb)))])
		}
		_, _ = p.c.WriteToUDP(out.Bytes(), from)
	}
}

// A CDJ that is read while it plays needs longer than one round for a large library. We began at its first byte again every time, so the
// song's title and waveform never came and the player was read without an end.
func TestALargeLibraryOfASlowPlayerIsReadOnce(t *testing.T) {
	old := mediaFetch
	mediaFetch = 300 * time.Millisecond
	defer func() { mediaFetch = old }()
	pdb := append(testfixture.PDB(), make([]byte, 1<<20)...) // free pages behind it, as a large library has
	pdb = pdb[:len(pdb)/4096*4096]
	p := newSlowPlayer(t, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}, pdb, 8*time.Millisecond) // about a second for all of it
	m := &MediaCache{Dir: t.TempDir(), Portmap: p.c.LocalAddr().(*net.UDPAddr).Port}
	dev := Device{Number: 1, SourcePlayer: 1, SourceSlot: slotUSB, TrackID: 1}
	host, title, rounds := net.IPv4(127, 0, 0, 1), "", 0
	for ; title == "" && rounds < 12; rounds++ {
		_, title, _ = m.resolve(dev, host)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	reads, twice := 0, 0
	for _, n := range p.reads {
		reads += n
		twice += n - 1
	}
	if title == "" {
		t.Fatalf("no title after %d rounds and %d reads of the same %d pieces", rounds, reads, len(p.reads))
	}
	if rounds < 3 || twice > rounds*nfsReadWindow {
		t.Fatalf("%d rounds, %d reads for %d pieces, %d of them again", rounds, reads, len(p.reads), twice)
	}
}

// Two of them play, and are asked in turn: each library comes to its end. Beyond four at once the one that was not asked longest begins anew.
func TestTheLibrariesOfTwoSlowPlayersComeInTurn(t *testing.T) {
	old := mediaFetch
	mediaFetch = 300 * time.Millisecond
	defer func() { mediaFetch = old }()
	pdb := append(testfixture.PDB(), make([]byte, 1<<20)...)
	pdb = pdb[:len(pdb)/4096*4096]
	first := newSlowPlayer(t, &net.UDPAddr{IP: net.IPv4(127, 63, 90, 1)}, pdb, 8*time.Millisecond)
	port := first.c.LocalAddr().(*net.UDPAddr).Port
	newSlowPlayer(t, &net.UDPAddr{IP: net.IPv4(127, 63, 90, 2), Port: port}, pdb, 8*time.Millisecond)
	m := &MediaCache{Dir: t.TempDir(), Portmap: port}
	titles := [2]string{}
	for round := 0; round < 12 && (titles[0] == "" || titles[1] == ""); round++ {
		for i := range titles {
			if titles[i] == "" {
				_, titles[i], _ = m.resolve(Device{Number: byte(i + 1), SourcePlayer: byte(i + 1), SourceSlot: slotUSB, TrackID: 1}, net.IPv4(127, 63, 90, byte(i+1)))
			}
		}
	}
	if titles[0] == "" || titles[1] == "" {
		t.Fatalf("titles after 12 rounds each: %q", titles)
	}
	if len(m.begun) != 0 {
		t.Fatalf("%d pieces kept of libraries that are here", len(m.begun))
	}
	for i := range 9 {
		m.goOn(fmt.Sprint(i), "a").data = []byte{1}
	}
	if len(m.begun) != mediaBegunMost || m.goOn("8", "a").data == nil || m.goOn("5", "a").data == nil || m.goOn("0", "a").data != nil {
		t.Fatalf("%d kept", len(m.begun))
	}
	if m.goOn("8", "b").data != nil {
		t.Fatal("a piece of another library")
	}
	for _, b := range m.begun {
		b.at = b.at.Add(-2 * mediaBegunKept)
	}
	if m.goOn("9", "a"); len(m.begun) != 1 {
		t.Fatalf("%d kept of players that nobody asks any more", len(m.begun))
	}
}
