package webui

// Console-side tests for PRIME 4+ Stage 1 ConsoleLineView querying linked players on Line In.

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func listenUDP(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func readUDP(c *net.UDPConn, wait time.Duration) string {
	c.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 256)
	n, _, err := c.ReadFromUDP(buf)
	if err != nil {
		return ""
	}
	return string(buf[:n])
}

func shareAsked(t *testing.T, srv *httptest.Server) bool {
	t.Helper()
	resp, err := http.Get(srv.URL + "/v1/enginex/consolesend")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Asked bool }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body.Asked
}

// Two consoles with Line In on: each asks for players beside its beacon, and neither may take the other's ask for a
// player's (it would sample and send its decks for nobody). A player's ask still wakes it, as before.
func TestALineInConsoleIgnoresAnotherConsolesAskForPlayers(t *testing.T) {
	other := listenUDP(t)
	probe := listenUDP(t)
	askPort := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	oldPort, oldBeacon := shadowAskPort, shadowBeaconOn
	clSetBoard(t, "jc11s")
	shadowAskPort, shadowBeaconOn = askPort, true
	defer func() { shadowAskPort, shadowBeaconOn = oldPort, oldBeacon }()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("console_line_view=1\n"), 0o600)
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	t.Cleanup(s.Close)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.shadow.mu.Lock()
	s.shadow.pushPort = other.LocalAddr().(*net.UDPAddr).Port
	listening := s.shadow.askConn != nil
	s.shadow.mu.Unlock()
	if !listening {
		t.Fatal("a console with Line In on does not listen")
	}
	cl, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: askPort})
	if err != nil {
		t.Skip(err)
	}
	defer cl.Close()
	cl.Write([]byte(shadowAskPlayerMagic))
	if got := readUDP(other, 300*time.Millisecond); got != "" {
		t.Fatalf("a console answered another console's ask for players: %q", got)
	}
	if shareAsked(t, srv) {
		t.Fatal("another console's ask for players made this console send")
	}
	cl.Write([]byte(shadowAskMagic))
	if got := readUDP(other, 2*time.Second); got != "EngineX-shadow 1" {
		t.Fatalf("a player's ask is no longer answered: %q", got)
	}
}

func peerRecorder(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Write([]byte(`{"decks":[]}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), queries...) }
}

// A PRIME 4+ console asks for linked players with ?line=1 only while a channel is on Line.
func TestALineInConsolePullsWithLineAndOthersDoNot(t *testing.T) {
	for _, tc := range []struct {
		name, board, conf string
		linePoll          time.Duration
		want              string
	}{
		{"PRIME 4+, a channel on Line", "jc11s", "console_line_view=1\n", time.Millisecond, "line=1"},
		{"PRIME 4+, the last channel left Line 4 s ago", "jc11s", "console_line_view=1\n", 4 * time.Second, ""},
		{"PRIME 4+, Line In on, never on Line", "jc11s", "console_line_view=1\n", 0, ""},
		{"PRIME 4+, Line In off", "jc11s", "", time.Millisecond, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clSetBoard(t, tc.board)
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "settings.conf"), []byte(tc.conf), 0o600)
			s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			defer s.Close()
			peer, queries := peerRecorder(t)
			u, _ := url.Parse(peer.URL)
			port, _ := strconv.Atoi(u.Port())
			s.shadow.mu.Lock()
			s.shadow.peerPort = port
			s.shadow.peers["127.0.0.1"] = time.Now()
			if tc.linePoll > 0 {
				s.shadow.polled = time.Now().Add(-tc.linePoll)
			}
			s.shadow.mu.Unlock()
			s.shadowPollPeers()
			got := queries()
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("pulled with %q, want %q", got, tc.want)
			}
		})
	}
}
