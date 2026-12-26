package webui

import (
	"net"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// A CDJ on the link keeps its place in the list of sources while the unit looks at its stick once more, also when nobody asked for a while
// (Engine starting again) and when it is too busy to answer. A stick that is out, by the CDJ's own word, does not.
func TestAPlayerKeepsItsPlaceWhileItIsLookedAtAgain_579(t *testing.T) {
	const ip = "127.63.0.21"
	usb := t.TempDir()
	testfixture.Write(t, usb, "PIONEER/rekordbox/export.pdb", []byte("export"))
	stick, empty := &prolink.NFSServer{Root: usb}, &prolink.NFSServer{Root: t.TempDir()}
	for _, n := range []*prolink.NFSServer{stick, empty} {
		if err := n.Listen(ip + ":0"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(n.Close)
	}
	silent, err := net.ListenPacket("udp4", ip+":0") // takes the question and says nothing
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	port := stick.PortmapPort()
	old := rbxPlayerNFS
	rbxPlayerNFS = func(ip net.IP) *prolink.NFSClient {
		return &prolink.NFSClient{IP: ip, Portmap: port, Timeout: 20 * time.Millisecond}
	}
	t.Cleanup(func() { rbxPlayerNFS = old })
	// look asks once and waits until the look it started is back; ago is how long ago the player was last seen with its stick.
	look := func(ago time.Duration) (at, after bool) {
		t.Helper()
		rbxMediaChecks.Lock()
		if p := rbxMediaChecks.m[ip]; p != nil {
			p.checked = time.Time{}
			if ago > 0 {
				p.seen = time.Now().Add(-ago)
			}
		}
		rbxMediaChecks.Unlock()
		at = rbxMediaReady(ip)
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			rbxMediaChecks.Lock()
			p := rbxMediaChecks.m[ip]
			done := !p.checking
			p.checked = time.Now() // the next question starts no other look
			rbxMediaChecks.Unlock()
			if done || time.Now().After(end) {
				return at, rbxMediaReady(ip)
			}
		}
	}
	t.Cleanup(func() { rbxMediaChecks.Lock(); delete(rbxMediaChecks.m, ip); rbxMediaChecks.Unlock() })
	if at, after := look(0); at || !after {
		t.Errorf("a new player: listed %v, after the first look %v", at, after)
	}
	if at, after := look(5 * time.Minute); !at || !after {
		t.Errorf("nobody asked for five minutes: listed %v, after the look %v", at, after)
	}
	port = silent.LocalAddr().(*net.UDPAddr).Port
	if at, after := look(15 * time.Second); !at || !after {
		t.Errorf("too busy to answer: listed %v, after the look %v", at, after)
	}
	if at, after := look(time.Minute); !at || after {
		t.Errorf("silent for a minute: listed %v, after the look %v", at, after)
	}
	port = empty.PortmapPort()
	if _, after := look(15 * time.Second); after {
		t.Error("the CDJ says that the stick is out: still listed")
	}
	port = silent.LocalAddr().(*net.UDPAddr).Port
	if at, after := look(15 * time.Second); at || after {
		t.Errorf("out, then silent: listed %v, after the look %v", at, after)
	}
}
