package webui

// Console-side tests for ConsoleLineView responding to linked player asks.

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// csConsole is a PRIME 4+ with the Line In view on and a file to name on its decks, served like the deck's
// own stream-sync.
func csConsole(t *testing.T, lineIn bool) (*Server, *httptest.Server) {
	t.Helper()
	clSetBoard(t, "jc11s")
	dir := t.TempDir()
	if lineIn {
		os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("console_line_view=1\n"), 0o600)
	}
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	t.Cleanup(s.Close)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "enginex", "Stream"), 0o755)
	os.WriteFile(filepath.Join(root, "enginex", "Stream", "a.mp3"), make([]byte, 4096), 0o600)
	s.shadow.dataRoot = root
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return s, srv
}

// csPost is what the console's QML posts: these decks, each with a track (none: the empty post).
func csPost(t *testing.T, c *Server, decks ...int) {
	t.Helper()
	var parts []string
	for _, d := range decks {
		parts = append(parts, fmt.Sprintf(`{"deck":%d,"title":"C%d","net":"net://u/(Unknown)/enginex/Stream/a.mp3","link":"{c0ns01e}","playing":true,"positionMs":1000,"at":%d}`, d, d, time.Now().UnixMilli()))
	}
	w := httptest.NewRecorder()
	c.decksPost(w, httptest.NewRequest("POST", "/v1/enginex/decks", strings.NewReader("["+strings.Join(parts, ",")+"]")))
	if w.Code != 200 {
		t.Fatalf("post: %d", w.Code)
	}
}

// csPull is what a unit gets from the console's /peer/decks with this query.
func csPull(t *testing.T, srv *httptest.Server, query string) []deckState {
	t.Helper()
	resp, err := http.Get(srv.URL + "/peer/decks" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Decks []deckState }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body.Decks
}

func TestConsoleSendGivesItsDecksOnlyToAPlayerThatAsks(t *testing.T) {
	c, srv := csConsole(t, true)
	csPost(t, c, 1, 2)
	if got := csPull(t, srv, ""); len(got) != 0 {
		t.Fatalf("a pull without console=1 must get nothing, got %+v", got)
	}
	if len(c.shadow.askers) != 0 {
		t.Fatalf("a plain pull is no ask: %v", c.shadow.askers)
	}
	got := csPull(t, srv, "?console=1")
	if len(got) != 2 || got[0].Deck != 1 || got[1].Deck != 2 || got[0].Model != "PRIME4PLUS" || got[0].Title != "C1" || got[0].Path != "" {
		t.Fatalf("the asker gets both decks, stamped with the console's model and no file: %+v", got)
	}
	if got := csPull(t, srv, ""); len(got) != 0 {
		t.Fatalf("a plain pull still gets nothing while somebody else asks: %+v", got)
	}
	// The Line In view off (Stock): nobody is listened to, nothing is sent, nothing is noted.
	c2, srv2 := csConsole(t, false)
	csPost(t, c2, 1)
	if got := csPull(t, srv2, "?console=1"); len(got) != 0 || len(c2.shadow.askers) != 0 || c2.shadow.hears.Load() || c2.shadow.askConn != nil {
		t.Fatalf("a console on Stock answers an ask with nothing and notes nothing: %+v %v", got, c2.shadow.askers)
	}
}

func TestConsoleSendStartsWhenAskedAndStopsWhenTheLastAskerIsSilent(t *testing.T) {
	old := consoleAskHold
	consoleAskHold = 3 * time.Second
	defer func() { consoleAskHold = old }()
	c, srv := csConsole(t, true)
	held := func(believes string) (bool, time.Duration) {
		start := time.Now()
		resp, err := http.Get(srv.URL + "/v1/enginex/consolesend?asked=" + believes)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body struct{ Asked bool }
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body.Asked, time.Since(start)
	}
	// Nobody asks: a QML that believes so is told at once; one that believes nobody does is held.
	if asked, d := held("1"); asked || d > time.Second {
		t.Fatalf("asked=%v after %v", asked, d)
	}
	// Held while idle: a player's pull wakes it immediately.
	ch := make(chan bool, 1)
	go func() { a, _ := held("0"); ch <- a }()
	time.Sleep(40 * time.Millisecond)
	csPull(t, srv, "?console=1")
	select {
	case a := <-ch:
		if !a {
			t.Fatal("woke with asked=false after an ask")
		}
	case <-time.After(time.Second):
		t.Fatal("held request did not wake on ask")
	}
	// Asker ages out: the held request returns asked=false without waiting for the full hold.
	c.shadow.mu.Lock()
	for ip := range c.shadow.askers {
		c.shadow.askers[ip] = time.Now().Add(-(shadowPeerSeenTimeout - 80*time.Millisecond))
	}
	c.shadow.mu.Unlock()
	if asked, d := held("1"); asked || d > 2*time.Second {
		t.Fatalf("after asker went silent: asked=%v in %v", asked, d)
	}
}

func TestConsoleAskDatagramWakesTheConsoleAndItAnswersWithABeacon(t *testing.T) {
	bc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	defer bc.Close()
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	askPort := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	oldPort, oldBeacon := shadowAskPort, shadowBeaconOn
	clSetBoard(t, "jc11s") // sets shadowBeaconOn=false first, so enable it after
	shadowAskPort, shadowBeaconOn = askPort, true
	defer func() { shadowAskPort, shadowBeaconOn = oldPort, oldBeacon }()

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("console_line_view=1\n"), 0o600)
	c := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer c.Close()
	c.shadow.mu.Lock()
	c.shadow.pushPort = bc.LocalAddr().(*net.UDPAddr).Port
	listening := c.shadow.askConn != nil
	c.shadow.mu.Unlock()
	if !listening {
		t.Fatal("a console with Line In on did not open the ask listener")
	}
	cl, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: askPort})
	if err != nil {
		t.Skip(err)
	}
	defer cl.Close()
	cl.Write([]byte("something else"))
	cl.Write([]byte(shadowAskMagic))
	bc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, _, err := bc.ReadFromUDP(buf)
	if err != nil || string(buf[:n]) != "EngineX-shadow 1" {
		t.Fatalf("the asker finds the console by its beacon: %q %v", buf[:n], err)
	}
	c.shadow.mu.Lock()
	asked := c.shadow.askedNow(time.Now())
	c.shadow.mu.Unlock()
	if !asked {
		t.Fatal("the ask was not noted")
	}
	// Line In off: the listener closes and the asks are forgotten.
	c.consoleAskSync(false)
	if c.shadow.askConn != nil || len(c.shadow.askers) != 0 {
		t.Fatal("the listener outlived the setting")
	}
}
