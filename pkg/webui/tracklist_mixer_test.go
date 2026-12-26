package webui

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
	"github.com/Cd1s/EngineX-OS/pkg/stagelinq"
)

// mixerOnTheNet is an X1850 as far as our listener looks: it greets, and counts who comes to its directory and who leaves again.
func mixerOnTheNet(t *testing.T, every time.Duration) (came, left chan struct{}) {
	t.Helper()
	// The mixer's directory. It counts its partners and tells each of them nothing, like a mixer that is still thinking.
	dir, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	came, left = make(chan struct{}, 256), make(chan struct{}, 256)
	go func() {
		for {
			c, err := dir.Accept()
			if err != nil {
				return
			}
			came <- struct{}{}
			go func() {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
				left <- struct{}{}
			}()
		}
	}()

	// Its announcement.
	hello, err := stagelinq.EncodeDiscovery(stagelinq.DiscoveryPacket{Token: [16]byte{5, 8, 3}, Source: "X1850 PRIME",
		Action: stagelinq.ActionHowdy, SoftwareName: "X1850", SoftwareVersion: "1.7", Port: uint16(dir.Addr().(*net.TCPAddr).Port)})
	if err != nil {
		t.Fatal(err)
	}
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) { serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1) }); err != nil {
			return err
		}
		return serr
	}}
	air, err := lc.ListenPacket(t.Context(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			_, _ = air.WriteTo(hello, &net.UDPAddr{IP: net.IPv4(127, 255, 255, 255), Port: stagelinq.DiscoveryPort})
			select {
			case <-stop:
				return
			case <-time.After(every):
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-stopped; _ = air.Close() })
	return came, left
}

// playerForTest is a player without a mixer whose service may listen on the discovery port, and its console.
func playerForTest(t *testing.T) (srv *Server, ask func(method, path string)) {
	t.Helper()
	setBoardForTest(t, "inmusic,jp14")
	oldOpens := opensDiscoveryPort
	opensDiscoveryPort = func(string) bool { return true }
	t.Cleanup(func() { opensDiscoveryPort = oldOpens })
	jobs := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true})})
	t.Cleanup(func() { jobs.Close() })
	srv = New(Config{AccessToken: "tok", StateDir: t.TempDir(), UIDir: t.TempDir()}, jobs)
	srv.RegisterBroadcastRoutes()
	t.Cleanup(func() { srv.Close() })
	return srv, func(method, path string) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
	}
}

// #583: an X1850 has a partner in Engine (Engine Connect). Our own connection to it follows the faders for the set
// tracklist, so it may be there only while a set runs: opening the Web Console or asking for the tracklist is no reason.
func TestPlayerTalksToTheMixerOnlyWhileASetRuns(t *testing.T) {
	came, left := mixerOnTheNet(t, 50*time.Millisecond)
	_, ask := playerForTest(t)

	ask("GET", "/api/broadcast") // the Live Stream card: every opening of the Web Console
	ask("GET", "/api/tracklist") // its button "Load"
	select {
	case <-came:
		t.Fatal("no set is running, and the player connected to the mixer beside Engine")
	case <-time.After(time.Second):
	}

	ask("POST", "/api/tracklist?active=1")
	select {
	case <-came:
	case <-time.After(5 * time.Second):
		t.Fatal("a set is running, and the player never asked the mixer for its faders")
	}

	ask("POST", "/api/tracklist?active=0")
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Fatal("the set is over, and the player is still connected to the mixer")
	}
	select {
	case <-came:
		t.Fatal("the set is over, and the player connected to the mixer again")
	case <-time.After(time.Second):
	}
}

// One set ends and the next begins at once, twenty times: each has one session with the mixer, that of the set before does not end it, and at
// the end nothing is left open.
func TestTwentySetsRightAfterEachOtherEachKeepTheirMixer(t *testing.T) {
	came, left := mixerOnTheNet(t, time.Millisecond)
	_, ask := playerForTest(t)
	const sets = 20
	for n := 1; n <= sets; n++ {
		ask("POST", "/api/tracklist?active=1")
		select {
		case <-came:
		case <-time.After(5 * time.Second):
			t.Fatalf("set %d never reached the mixer", n)
		}
		if n < sets {
			ask("POST", "/api/tracklist?active=0")
		}
	}
	time.Sleep(300 * time.Millisecond)
	if again, gone := len(came), len(left); again != 0 || gone != sets-1 {
		t.Fatalf("the last of %d sets runs: %d sessions too many, %d ended", sets, again, gone)
	}
	ask("POST", "/api/tracklist?active=0")
	for end := time.Now().Add(5 * time.Second); len(left) < sets; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d of %d sessions ended", len(left), sets)
		}
	}
}

func TestClosingTheServerInTheMiddleOfASetDoesNotHang(t *testing.T) {
	came, _ := mixerOnTheNet(t, time.Millisecond)
	for range 5 {
		srv, ask := playerForTest(t)
		ask("POST", "/api/tracklist?active=1")
		<-came
		done := make(chan struct{})
		go func() {
			defer close(done)
			var both sync.WaitGroup
			both.Go(func() { ask("POST", "/api/tracklist?active=0") })
			both.Go(srv.Close)
			both.Wait()
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the server never came to its end")
		}
	}
}
