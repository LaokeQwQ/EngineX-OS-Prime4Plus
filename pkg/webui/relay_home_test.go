package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// The address under "Cloud login relay" may be a relay with a Stems renderer behind it, or a computer's own: the Stems helper at home behind a
// tunnel (run-home-worker --with-tunnel, discussion 554), which makes Stems and nothing else.

// stemsServer is the real renderer's own answer, at its own address or behind a relay. asked lists what it was asked for.
func stemsServer(t *testing.T, relay bool) (srv *httptest.Server, asked func() []string) {
	t.Helper()
	backend := &stems.Backend{Secret: "pw", Name: stems.Neural, Qualities: []string{stems.QualityStandard, stems.QualityHigh}, Slot: make(chan struct{}, 2)}
	var mu sync.Mutex
	var list []string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		list = append(list, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if relay {
			if r.URL.Path != "/healthz/stems" {
				w.Write([]byte(`{}`))
				return
			}
			r.URL.Path = "/healthz"
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := list
		list = nil
		return out
	}
}

func serverWithStemsAt(t *testing.T, address string) *Server {
	t.Helper()
	ui := t.TempDir()
	if err := os.WriteFile(filepath.Join(ui, "settings.conf"), []byte("stems_target=server\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "code", UIDir: ui, StateDir: t.TempDir(), MediaRoot: t.TempDir(), SpotifyClientID: testSpotifyClientID,
		SpotifyAccountsURL: "https://offline.example.invalid", LiveStemsIndexPath: filepath.Join(t.TempDir(), "index")}, nil)
	t.Cleanup(func() { s.Close() })
	password := "pw"
	if err := s.updateRelayConfig(&address, &password); err != nil {
		t.Fatal(err)
	}
	return s
}

// askNow is the question that is otherwise asked every 30 seconds.
func (s *Server) askNow() *stems.LANState {
	relayProbeMu.Lock()
	delete(relayProbed, s.cfg.StateDir)
	relayProbeMu.Unlock()
	saved := s.savedLANStems()
	if saved != nil {
		saved.Checked = saved.Checked.Add(-time.Minute)
	}
	relay, password := s.relaySettings()
	return s.probeRelayStems(relay, password, saved)
}

// Instant Stems could not be switched on with a server at all, and the row Stems Quality never came: of what the server says only its name was kept.
func TestTheWholeAnswerOfAStemsServerIsKept(t *testing.T) {
	for _, relay := range []bool{true, false} {
		srv, _ := stemsServer(t, relay)
		s := serverWithStemsAt(t, srv.URL)
		if st := s.askNow(); st == nil || !st.Online || !st.Realtime || st.RealtimeProtocol != 1 || !st.AAC2 || !st.Relay || st.Direct == relay ||
			!stems.OffersQuality(st.Qualities, stems.QualityHigh) || st.Endpoint != srv.URL || st.Hostname == "" || st.Backend != stems.Neural {
			t.Fatalf("relay=%v: %+v", relay, st)
		}
		if got := s.liveStemsRendererSnapshot(); got.Target != "server" || !got.Online || !got.Offer.Realtime || got.Client.Endpoint != srv.URL || got.Client.Secret != "pw" {
			t.Fatalf("relay=%v: Instant Stems does not know the server: %+v", relay, got)
		}
		r := httptest.NewRequest(http.MethodPost, liveStemsRoutePrefix+"/config", strings.NewReader(`{"enabled":true}`))
		r.RemoteAddr = "127.0.0.1:40000"
		r.Header.Set("Authorization", "Bearer code")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("relay=%v: Instant Stems on: %d %s", relay, w.Code, w.Body)
		}
	}
}

// A computer that only makes Stems has no page for signing in: the QR code opens the unit's own, from the first moment on, and no sign-in, no
// setting and no question about settings goes there.
func TestAStemsComputerGetsNoSignIns(t *testing.T) {
	home, asked := stemsServer(t, false)
	s := serverWithStemsAt(t, home.URL)
	page := func(provider string) string {
		r := httptest.NewRequest(http.MethodPost, "/v1/enginex/login?provider="+provider, nil)
		r.RemoteAddr = "127.0.0.1:40000"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", provider, w.Code, w.Body)
		}
		if flow := s.logins[provider]; flow.viaRelay == strings.Contains(flow.Target, ":8080/") {
			t.Errorf("%s: %+v", provider, flow)
		}
		return s.logins[provider].Target
	}
	if to := page("deezer"); !strings.Contains(to, ":8080/m/deezer?t=") { // nobody has asked the address yet what it is
		t.Fatalf("the QR code opens %s", to)
	}
	if st := s.askNow(); st == nil || !st.Direct {
		t.Fatalf("%+v", st)
	}
	asked()
	if to := page("spotify"); !strings.Contains(to, ":8080/m/spotify?t=") {
		t.Fatalf("the QR code opens %s", to)
	}
	if err := s.pullRelayConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.pushRelayConfig(context.Background(), map[string]any{"deezerArl": "secret"}); err != nil {
		t.Fatal(err)
	}
	if got := asked(); len(got) != 0 {
		t.Fatalf("the computer was asked %q", got)
	}

	relay, asked := stemsServer(t, true)
	if err := s.updateRelayConfig(&relay.URL, nil); err != nil {
		t.Fatal(err)
	}
	if to := page("spotify"); !strings.HasPrefix(to, relay.URL+"/m/spotify?t=") {
		t.Fatalf("a real relay: the QR code opens %s", to)
	}
	if got := asked(); len(got) != 1 || got[0] != "POST /api/relay/session" {
		t.Fatalf("a real relay was asked %q", got)
	}
}

// A server that was switched off was shown as online for as long as the unit ran. One lost answer changes nothing yet.
func TestAStemsServerThatIsGoneIsNotShownAsOnline(t *testing.T) {
	var gone sync.Mutex
	down := false
	backend := &stems.Backend{Secret: "pw", Name: stems.Neural, Slot: make(chan struct{}, 1)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gone.Lock()
		defer gone.Unlock()
		if down {
			http.Error(w, "the tunnel has nobody at its other end", http.StatusBadGateway)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer srv.Close()
	set := func(v bool) { gone.Lock(); down = v; gone.Unlock() }
	s := serverWithStemsAt(t, srv.URL)
	online := func() bool {
		var st stems.LANState
		b, err := os.ReadFile(filepath.Join(s.cfg.StateDir, stems.LANStateName))
		if err != nil || json.Unmarshal(b, &st) != nil {
			t.Fatalf("stems-lan.json: %s %v", b, err)
		}
		if st.Endpoint != srv.URL || !st.Relay || st.Hostname == "" {
			t.Fatalf("%+v", st)
		}
		return st.Online
	}
	for round := range 2 {
		set(false)
		if st := s.askNow(); st == nil || !st.Online || !online() {
			t.Fatalf("round %d: %+v", round, st)
		}
		set(true)
		if st := s.askNow(); st != nil || !online() {
			t.Fatalf("round %d: one lost answer: %+v", round, st)
		}
		if st := s.askNow(); st == nil || st.Online || online() {
			t.Fatalf("round %d: gone, and shown as online: %+v", round, st)
		}
		if got := s.liveStemsRendererSnapshot(); got.Online {
			t.Fatalf("round %d: Instant Stems still counts on it: %+v", round, got)
		}
	}
}
