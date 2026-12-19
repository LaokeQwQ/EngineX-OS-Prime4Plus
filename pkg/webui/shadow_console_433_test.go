package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func isolateFourDeckRolePath(t *testing.T) {
	t.Helper()
	old := fourDeckRolePath
	fourDeckRolePath = filepath.Join(t.TempDir(), "four_deck_role")
	t.Cleanup(func() { fourDeckRolePath = old })
}

// Both player senders post BOTH role slots, even when neither has a song.
// Exercise their on-wire replies to real console asks independently of HTTP timing.
func TestConsole433ThreeUnits(t *testing.T) {
	c, _ := csConsole(t, true)
	csPost(t, c, 1)
	left := clNewUnit(t, "jp07", "192.168.72.13")
	right := clNewUnit(t, "jp07", "192.168.72.24")
	isolateFourDeckRolePath(t)
	settings := func(u *clUnit, row bool, mode string) {
		t.Helper()
		flag := 0
		if row {
			flag = 1
		}
		conf := fmt.Sprintf("four_deck_waveform=1\nconsole_decks=%d\nshadow_mode=%s\n", flag, mode)
		if err := os.WriteFile(u.s.uiDir()+"/settings.conf", []byte(conf), 0600); err != nil {
			t.Fatal(err)
		}
		u.s.applyShadowFlags(u.s.loadUI())
	}
	settings(left, true, "auto")
	settings(right, true, "auto")
	publish := func(u *clUnit, slots []int) {
		var ds []deckState
		for i, slot := range slots {
			ds = append(ds, deckState{Deck: slot, Active: i == 0, Link: u.ip})
		}
		w := httptest.NewRecorder()
		u.s.decksPost(w, httptest.NewRequest("POST", "/v1/enginex/decks", bytes.NewReader(mustJSON(t, ds))))
		if w.Code != 200 {
			t.Fatalf("post %d", w.Code)
		}
	}
	pull := func(to *clUnit, from *Server, ip string) {
		suffix := ""
		if to.s.shadow.askConsole.Load() {
			suffix = "?console=1"
		}
		r := httptest.NewRequest("GET", "/peer/decks"+suffix, nil)
		r.RemoteAddr = to.ip + ":8080"
		w := httptest.NewRecorder()
		from.peerDecksGet(w, r)
		var body struct{ Decks []deckState }
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		console, players := splitConsole(body.Decks)
		sh := to.s.shadow
		sh.mu.Lock()
		defer sh.mu.Unlock()
		if len(console) > 0 {
			sh.takeConsole(ip, console, time.Now())
		}
		sh.takePeer(ip, players, time.Now())
		// Seed an exact, already-fetched asset so currentShadowDisplay is tested through
		// to selection of the actual asset, without any remote I/O or a fake waveform.
		cache := &sh.display
		cache.mu.Lock()
		defer cache.mu.Unlock()
		for _, p := range sh.consoleDecks {
			e := cache.claim(displayPeerID(p), time.Now())
			e.asset = &shadowDisplayAsset{Title: "PRIME 4", Key: displayTrackKey(p)}
		}
	}
	publish(left, []int{1, 3})
	publish(right, []int{2, 4})
	const consoleIP = "192.168.72.12"
	pull(left, c, consoleIP)
	pull(right, c, consoleIP)
	pull(left, right.s, right.ip)
	pull(right, left.s, left.ip)
	var prior = map[*clUnit]string{}
	check := func(u *clUnit, role string, want int, placeholders bool) {
		t.Helper()
		if err := os.WriteFile(fourDeckRolePath, []byte(role), 0600); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"auto", "engine", "cdj"} {
			settings(u, u.s.shadow.askConsole.Load(), mode)
			out := u.s.shadowComposeMode(mode, role, time.Now())
			if want == 0 && prior[u] != "" {
				w := httptest.NewRecorder()
				u.s.shadowDisplayGet(w, httptest.NewRequest("GET", prior[u], nil))
				if w.Code != 404 {
					t.Fatalf("%s: disabled/reassigned console asset status %d", mode, w.Code)
				}
			}
			seen := [5]bool{}
			actual := 0
			for _, d := range out {
				if seen[d.Deck] {
					t.Fatalf("role=%s mode=%s duplicate lane %d", role, mode, d.Deck)
				}
				seen[d.Deck] = true
				if d.Console != 0 {
					actual = d.Deck
					if d.Console != 1 || d.Model != "PRIME4" || !d.Playing || !d.DisplayOnly || d.Path != "" || d.Net != "" || d.Active || d.Master == nil || *d.Master {
						t.Fatalf("bad console owner/state: %+v", d)
					}
					for _, key := range []string{d.Key, "retired-key"} {
						r := httptest.NewRequest("GET", "/v1/enginex/shadow/display?deck="+strconv.Itoa(d.Deck)+"&key="+url.QueryEscape(key), nil)
						e, served := u.s.currentShadowDisplay(r)
						if key == d.Key {
							prior[u] = r.URL.String()
							if e == nil || e.asset == nil || e.asset.Title != "PRIME 4" || e.asset.Key != key || served.Console != 1 {
								t.Fatalf("role=%s mode=%s console asset missing/wrong on %d: %v", role, mode, d.Deck, e)
							}
						} else if e != nil || served.Console != 0 {
							t.Fatal("retired key resolved")
						}
					}
				}
			}
			if actual != want || placeholders && len(out) != 2 {
				t.Fatalf("role=%s mode=%s console lane=%d want=%d, output=%+v", role, mode, actual, want, out)
			}
		}
	}
	check(left, "13", 2, true)
	check(right, "24", 1, true)
	settings(right, false, "auto")
	pull(left, right.s, right.ip) // remote flag does not suppress ordinary player publishing
	check(right, "24", 0, true)
	check(left, "13", 2, true)
	settings(right, true, "auto")
	pull(right, c, consoleIP)
	check(right, "24", 1, true)
	left.s.shadow.mu.Lock()
	left.s.shadow.takePeer(right.ip, nil, time.Now())
	left.s.shadow.mu.Unlock()
	check(left, "13", 2, false) // disconnect: same console, same lane
	// Occupied lanes take back ownership; the old valid URL must no longer resolve.
	right.post(t, clDeck{deck: 2, title: "B2"}, clDeck{deck: 4, title: "B4"})
	pull(left, right.s, right.ip)
	check(left, "13", 0, true)
}

func TestConsole433OccupiedSibling(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		d    deckState
	}{
		{"paused title", deckState{Title: "paused"}},
		{"playing", deckState{Playing: true}},
		{"network only", deckState{Net: "net://peer/volume/unresolved.flac"}},
		{"loading", deckState{Loading: true}},
		{"song loading", deckState{SongLoading: true}},
		{"duration only", deckState{DurationMS: 90000}},
		{"metadata only", deckState{MetadataOnly: true}},
		{"stream URI only", deckState{StreamURI: "streaming://example/track"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := clNewUnit(t, "jp07", "192.168.72.13")
			sh := u.s.shadow
			sh.askConsole.Store(true)
			sh.takeConsole("127.0.0.1", []deckState{{Deck: 1, Model: "PRIME4", Net: "net://console/test.flac", Playing: true}}, now)
			// Duplicate source roles 13+13: remapped source 1 owns lane 2, source 3 maps to lane 4.
			busy := tc.d
			busy.Deck = 1
			sh.takePeer("127.0.0.2", []deckState{busy, {Deck: 3, Active: true}}, now)
			for _, mode := range []string{"auto", "engine", "cdj"} {
				ds := u.s.shadowComposeMode(mode, "13", now)
				if len(ds) != 2 || ds[0].Src != 1 || ds[0].Deck != 2 || ds[0].Console != 0 || ds[1].Deck != 4 || ds[1].Console != 1 {
					t.Fatalf("%s: wrong loaded/empty priority: %+v", mode, ds)
				}
			}
			busy.Deck = 3
			sh.takePeer("127.0.0.2", []deckState{{Deck: 1, Title: "already loaded"}, busy}, now)
			for _, mode := range []string{"auto", "engine", "cdj"} {
				ds := u.s.shadowComposeMode(mode, "13", now)
				if len(ds) != 2 || ds[0].Console != 0 || ds[1].Console != 0 {
					t.Fatalf("%s: occupied sibling evicted: %+v", mode, ds)
				}
			}
		})
	}
}

// A cached paused console is not an idle Engine lane. A local toggle may leave
// the peer version unchanged: the old idle client's next request needs the body.
func TestConsole433PausedConsoleIsNotIdle(t *testing.T) {
	u := clNewUnit(t, "jp07", "192.168.72.13")
	isolateFourDeckRolePath(t)
	if err := os.WriteFile(fourDeckRolePath, []byte("13"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(u.s.uiDir()+"/settings.conf", []byte("four_deck_waveform=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sh := u.s.shadow
	now := time.Now()
	sh.takeConsole("127.0.0.1", []deckState{{Deck: 1, Key: "paused", Model: "PRIME4", Link: "console"}}, now)
	p := sh.consoleDecks[1]
	sh.display.claim(displayPeerID(p), now).asset = &shadowDisplayAsset{Key: displayTrackKey(p)}
	req := func(suffix string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/v1/enginex/shadow"+suffix, nil)
		ctx, cancel := context.WithCancel(r.Context())
		cancel() // finish only the poll wait immediately
		w := httptest.NewRecorder()
		u.s.shadowGet(w, r.WithContext(ctx))
		return w
	}
	if w := req(""); w.Header().Get("X-Shadow-Idle") != "1" {
		t.Fatal("empty receiver must stay eligible for idle replies")
	}
	if err := os.WriteFile(u.s.uiDir()+"/settings.conf", []byte("four_deck_waveform=1\nconsole_decks=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	u.s.applyShadowFlags(u.s.loadUI())
	sh.mu.Lock()
	ver := sh.ver
	sh.mu.Unlock()
	w := req(fmt.Sprintf("?ver=%d&idle=1", ver))
	var body struct{ Decks []deckState }
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Decks) != 1 || body.Decks[0].Console != 1 || w.Header().Get("X-Shadow-Unchanged") != "" || w.Header().Get("X-Shadow-Idle") != "" {
		t.Fatalf("paused console not published: %+v headers=%v", body, w.Header())
	}
}

func makeTestLibraryWav(t *testing.T, name string) (mediaRoot, vol, path string) {
	t.Helper()
	_, root, db := testlibrary.Create(t)
	path = filepath.Join(root, "Contents", name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const rate = 8000
	const samples = 2 * rate
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	binary.Write(&wav, binary.LittleEndian, uint32(36+samples*2))
	wav.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		binary.Write(&wav, binary.LittleEndian, v)
	}
	wav.WriteString("data")
	binary.Write(&wav, binary.LittleEndian, uint32(samples*2))
	for i := 0; i < samples; i++ {
		binary.Write(&wav, binary.LittleEndian, int16(16000*math.Sin(2*math.Pi*100*float64(i)/rate)))
	}
	if err := os.WriteFile(path, wav.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 2, SampleRate: rate}, &rekordbox.Analysis{
		Beats:     []rekordbox.Beat{{TimeMS: 250, BPM: 120, Number: 1}, {TimeMS: 750, BPM: 120, Number: 2}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{100, 50, 25, 80, 40, 20}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO Track(path,filename,bpmAnalyzed,isAnalyzed) VALUES(?,?,120,0)`, "../Contents/"+name, name); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=?`, p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(root), filepath.Base(root), path
}

func TestConsole433Roles3And4AllFourDecksLoaded(t *testing.T) {
	c, _ := csConsole(t, true)
	// Console owns Decks 1 & 2, both loaded.
	csPost(t, c, 1, 2)
	left := clNewUnit(t, "jp07", "192.168.72.33")
	right := clNewUnit(t, "jp07", "192.168.72.44")
	isolateFourDeckRolePath(t)
	setMode := func(u *clUnit, role, mode string) {
		t.Helper()
		conf := fmt.Sprintf("four_deck_waveform=1\nfour_deck_role=%s\nconsole_decks=1\nshadow_mode=%s\n", role, mode)
		if err := os.WriteFile(u.s.uiDir()+"/settings.conf", []byte(conf), 0600); err != nil {
			t.Fatal(err)
		}
		u.s.applyShadowFlags(u.s.loadUI())
	}
	left.post(t, clDeck{deck: 3, title: "Left3"})
	right.post(t, clDeck{deck: 4, title: "Right4"})
	setMode(left, "3", "auto")
	setMode(right, "4", "auto")

	pull := func(to *clUnit, from *Server, ip string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/peer/decks?console=1", nil)
		r.RemoteAddr = to.ip + ":8080"
		w := httptest.NewRecorder()
		from.peerDecksGet(w, r)
		var body struct{ Decks []deckState }
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		console, players := splitConsole(body.Decks)
		sh := to.s.shadow
		sh.mu.Lock()
		defer sh.mu.Unlock()
		if len(console) > 0 {
			sh.takeConsole(ip, console, time.Now())
		}
		if len(players) > 0 {
			sh.takePeer(ip, players, time.Now())
		}
		cache := &sh.display
		cache.mu.Lock()
		defer cache.mu.Unlock()
		for _, p := range sh.consoleDecks {
			e := cache.claim(displayPeerID(p), time.Now())
			e.asset = &shadowDisplayAsset{Title: fmt.Sprintf("PRIME4-%d", p.Deck), Key: displayTrackKey(p)}
		}
	}
	const consoleIP = "192.168.72.10"
	pull(left, c, consoleIP)
	pull(right, c, consoleIP)
	pull(left, right.s, right.ip)
	pull(right, left.s, left.ip)

	verifyUnit := func(u *clUnit, role string, ownDeck, peerDeck int, peerTitle string) {
		t.Helper()
		if err := os.WriteFile(fourDeckRolePath, []byte(role), 0600); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"auto", "engine", "cdj"} {
			setMode(u, role, mode)
			out := u.s.shadowComposeMode(mode, role, time.Now())
			if len(out) != 3 {
				t.Fatalf("role=%s mode=%s: got %d shadow decks, want 3: %+v", role, mode, len(out), out)
			}
			byDeck := map[int]deckState{}
			for _, d := range out {
				if d.Deck == ownDeck {
					t.Fatalf("role=%s mode=%s: own deck %d overwritten: %+v", role, mode, ownDeck, d)
				}
				byDeck[d.Deck] = d
			}
			for _, cd := range []int{1, 2} {
				d, ok := byDeck[cd]
				if !ok || d.Console != cd || !d.DisplayOnly {
					t.Fatalf("role=%s mode=%s: missing console deck %d: %+v", role, mode, cd, out)
				}
				req := httptest.NewRequest("GET", "/v1/enginex/shadow/display?deck="+strconv.Itoa(cd)+"&key="+url.QueryEscape(d.Key), nil)
				e, served := u.s.currentShadowDisplay(req)
				if e == nil || e.asset == nil || e.asset.Title != fmt.Sprintf("PRIME4-%d", cd) || served.Console != cd {
					t.Fatalf("role=%s mode=%s: console display %d unresolved: e=%v served=%+v", role, mode, cd, e, served)
				}
			}
			pd, ok := byDeck[peerDeck]
			if !ok || pd.Console != 0 || pd.Title != peerTitle {
				t.Fatalf("role=%s mode=%s: peer deck %d mismatch: %+v", role, mode, peerDeck, out)
			}
		}
	}
	verifyUnit(left, "3", 3, 4, "Right4")
	verifyUnit(right, "4", 4, 3, "Left3")
}

func TestConsole433ThirdHostNetDisplayAndZeroDeckDiscovery(t *testing.T) {
	mediaRoot, vol, _ := makeTestLibraryWav(t, "shared.wav")
	const prime4UUID = "11111111-2222-3333-4444-555555555555"
	netPath := fmt.Sprintf("net://%s/%s/Contents/shared.wav", prime4UUID, vol)

	// PRIME 4 has 0 own decks loaded and learns its Link UUID via X-EngineX-Link on consoleLineGet.
	prime4 := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer prime4.Close()
	prime4.shadow.mediaRoot = mediaRoot
	prime4.shadow.dataRoot = t.TempDir()

	rLine := httptest.NewRequest("GET", "/v1/enginex/shadow?line=3,4", nil)
	rLine.Header.Set("X-EngineX-Link", "{"+strings.ToUpper(prime4UUID)+"}")
	wLine := httptest.NewRecorder()
	prime4.consoleLineGet(wLine, rLine, false)
	if got := wLine.Header().Get("X-EngineX-Link"); got != prime4UUID {
		t.Fatalf("consoleLineGet X-EngineX-Link = %q, want %q", got, prime4UUID)
	}

	var detailZeroSeen atomic.Bool
	var netDisplayHits atomic.Int32
	p4Mux := http.NewServeMux()
	p4Mux.HandleFunc("GET /peer/decks", prime4.peerDecksGet)
	p4Mux.HandleFunc("GET /peer/net/display", func(w http.ResponseWriter, r *http.Request) {
		netDisplayHits.Add(1)
		if r.URL.Query().Get("detail") == "0" {
			detailZeroSeen.Store(true)
		}
		prime4.peerNetDisplayGet(w, r)
	})
	p4Srv := httptest.NewServer(p4Mux)
	defer p4Srv.Close()
	uParsed, err := url.Parse(p4Srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	p4Host, p4PortStr, err := net.SplitHostPort(uParsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	p4Port, _ := strconv.Atoi(p4PortStr)

	// Right SC5000 plays the track from PRIME 4's drive (Key == "", Net == netPath).
	now := time.Now()
	rightDeck := deckState{
		Deck:  4,
		Link:  "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		Title: "Shared Track",
		Net:   netPath,
		// Paused to also verify non-idle behavior below.
		Playing: false,
	}
	prime4.shadow.mu.Lock()
	prime4.shadow.takePeer("192.168.72.44", []deckState{rightDeck}, now)
	prime4.shadow.mu.Unlock()

	// Left SC5000 (role "3") discovers PRIME 4's UUID -> IP mapping via X-EngineX-Link from 0-deck /peer/decks.
	left := clNewUnit(t, "jp07", "192.168.72.33")
	left.s.shadow.peerPort = p4Port
	left.s.shadow.mu.Lock()
	left.s.shadow.peers[p4Host] = now
	left.s.shadow.ownLink = "33333333-3333-3333-3333-333333333333"
	left.s.shadow.mu.Unlock()
	left.s.shadowPollPeers()

	if gotIP := left.s.shadow.peerIPForLink(prime4UUID, time.Now()); gotIP != p4Host {
		t.Fatalf("0-deck X-EngineX-Link discovery failed: peerIPForLink = %q, want %q", gotIP, p4Host)
	}

	left.s.shadow.mu.Lock()
	left.s.shadow.takePeer("192.168.72.44", []deckState{rightDeck}, time.Now())
	left.s.shadow.mu.Unlock()

	isolateFourDeckRolePath(t)
	if err := os.WriteFile(fourDeckRolePath, []byte("3"), 0600); err != nil {
		t.Fatal(err)
	}
	wantAssetKey := fmt.Sprintf("net-%x", fnvSum(netPath))
	wantDeckKey := displayTrackKey(peerDeck{deckState: deckState{Deck: 4, Link: rightDeck.Link, Key: wantAssetKey}})

	for _, mode := range []string{"auto", "engine", "cdj"} {
		conf := fmt.Sprintf("four_deck_waveform=1\nfour_deck_role=3\nshadow_mode=%s\n", mode)
		if err := os.WriteFile(left.s.uiDir()+"/settings.conf", []byte(conf), 0600); err != nil {
			t.Fatal(err)
		}
		left.s.applyShadowFlags(left.s.loadUI())
		out := left.s.shadowComposeMode(mode, "3", time.Now())
		if len(out) != 1 || out[0].Deck != 4 || !out[0].DisplayOnly || out[0].Key != wantDeckKey {
			t.Fatalf("mode=%s: third-host net:// deck = %+v, want DisplayOnly key=%s", mode, out, wantDeckKey)
		}
		// Wait for async fetchShadowDisplay against PRIME 4's /peer/net/display to finish.
		deadline := time.Now().Add(5 * time.Second)
		var entry *shadowDisplayEntry
		for time.Now().Before(deadline) {
			req := httptest.NewRequest("GET", "/v1/enginex/shadow/display?deck=4&key="+url.QueryEscape(wantDeckKey), nil)
			entry, _ = left.s.currentShadowDisplay(req)
			if entry != nil && entry.asset != nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if entry == nil || entry.asset == nil || entry.asset.Key != wantAssetKey {
			t.Fatalf("mode=%s: currentShadowDisplay never became ready for third-host net:// (got %+v)", mode, entry)
		}
	}
	if netDisplayHits.Load() == 0 {
		t.Fatal("expected /peer/net/display requests against PRIME 4")
	}
	if detailZeroSeen.Load() {
		t.Fatal("third-host net:// display must not send detail=0 (p.head must be false)")
	}

	// Verify paused DisplayOnly third-host deck is NOT marked idle in auto mode shadowGet.
	if err := os.WriteFile(left.s.uiDir()+"/settings.conf", []byte("four_deck_waveform=1\nfour_deck_role=3\nshadow_mode=auto\n"), 0600); err != nil {
		t.Fatal(err)
	}
	left.s.shadow.mu.Lock()
	ver := left.s.shadow.ver
	left.s.shadow.mu.Unlock()
	req := httptest.NewRequest("GET", fmt.Sprintf("/v1/enginex/shadow?ver=%d&idle=1", ver), nil)
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	w := httptest.NewRecorder()
	left.s.shadowGet(w, req.WithContext(ctx))
	if w.Header().Get("X-Shadow-Idle") != "" || w.Header().Get("X-Shadow-Unchanged") != "" {
		t.Fatalf("paused DisplayOnly deck treated as idle: headers=%v", w.Header())
	}
	var resp struct{ Decks []deckState }
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Decks) != 1 || !resp.Decks[0].DisplayOnly || resp.Decks[0].Key != wantDeckKey {
		t.Fatalf("paused DisplayOnly shadowGet decks = %+v, want key=%s", resp.Decks, wantDeckKey)
	}
}

func TestConsole433PeerNetDisplayAuthorization(t *testing.T) {
	mediaRoot, vol, _ := makeTestLibraryWav(t, "auth.wav")
	const ownUUID = "22222222-3333-4444-5555-666666666666"
	netPath := fmt.Sprintf("net://%s/%s/Contents/auth.wav", ownUUID, vol)

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), LinkUUID: ownUUID}, nil)
	defer s.Close()
	s.shadow.mediaRoot = mediaRoot
	s.shadow.dataRoot = t.TempDir()

	call := func(np string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/peer/net/display?path="+url.QueryEscape(np), nil)
		s.peerNetDisplayGet(w, req)
		return w
	}

	// 1. Unloaded valid path -> 403 Forbidden.
	if w := call(netPath); w.Code != http.StatusForbidden {
		t.Fatalf("unloaded path: got %d, want 403", w.Code)
	}

	// 2. Wrong UUID -> 404 Not Found.
	if w := call(fmt.Sprintf("net://99999999-9999-9999-9999-999999999999/%s/Contents/auth.wav", vol)); w.Code != http.StatusNotFound {
		t.Fatalf("wrong UUID: got %d, want 404", w.Code)
	}

	// 3. Path traversal & NUL byte -> 404 Not Found (even if registered as active).
	traversal := fmt.Sprintf("net://%s/%s/../../etc/passwd", ownUUID, vol)
	s.shadow.mu.Lock()
	s.shadow.peerDecks[4] = peerDeck{deckState: deckState{Deck: 4, Net: traversal}, at: time.Now()}
	s.shadow.mu.Unlock()
	if w := call(traversal); w.Code != http.StatusNotFound {
		t.Fatalf("traversal path: got %d, want 404", w.Code)
	}
	if w := call(netPath + "\x00.wav"); w.Code != http.StatusNotFound {
		t.Fatalf("NUL path: got %d, want 404", w.Code)
	}

	// 4. Stale peer (>15s or Stale=true) -> 403 Forbidden.
	s.shadow.mu.Lock()
	s.shadow.peerDecks[4] = peerDeck{deckState: deckState{Deck: 4, Net: netPath, Stale: true}, at: time.Now()}
	s.shadow.mu.Unlock()
	if w := call(netPath); w.Code != http.StatusForbidden {
		t.Fatalf("stale peer flag: got %d, want 403", w.Code)
	}
	s.shadow.mu.Lock()
	s.shadow.peerDecks[4] = peerDeck{deckState: deckState{Deck: 4, Net: netPath}, at: time.Now().Add(-20 * time.Second)}
	s.shadow.mu.Unlock()
	if w := call(netPath); w.Code != http.StatusForbidden {
		t.Fatalf("expired peer: got %d, want 403", w.Code)
	}

	// 5. Active live peer -> 200 OK with Cache-Control: no-store.
	s.shadow.mu.Lock()
	s.shadow.peerDecks[4] = peerDeck{deckState: deckState{Deck: 4, Net: netPath}, at: time.Now()}
	s.shadow.mu.Unlock()
	w := call(netPath)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("active peer: got %d cache=%q body=%s", w.Code, w.Header().Get("Cache-Control"), w.Body.String())
	}
	var asset shadowDisplayAsset
	if err := json.Unmarshal(w.Body.Bytes(), &asset); err != nil || asset.Version != 1 {
		t.Fatalf("bad display asset json: %v %+v", err, asset)
	}

	// 6. Mismatched client key -> 400 Bad Request, must not poison/thrash source cache.
	expectedKey := fmt.Sprintf("net-%x", fnvSum(netPath))
	for _, badKey := range []string{"attacker-poison-key", "net-0000000000000000", expectedKey + "-extra"} {
		bw := httptest.NewRecorder()
		breq := httptest.NewRequest("GET", "/peer/net/display?path="+url.QueryEscape(netPath)+"&key="+url.QueryEscape(badKey), nil)
		s.peerNetDisplayGet(bw, breq)
		if bw.Code != http.StatusBadRequest {
			t.Fatalf("bad key %q: got %d, want 400", badKey, bw.Code)
		}
		s.shadow.sourceDisplay.mu.Lock()
		_, poisoned := s.shadow.sourceDisplay.entries[badKey]
		_, poisonedStable := s.shadow.sourceDisplay.entries[stableTrackKey(badKey)]
		s.shadow.sourceDisplay.mu.Unlock()
		if poisoned || poisonedStable {
			t.Fatalf("bad key %q poisoned source cache", badKey)
		}
	}
	// Matching canonical key succeeds with 200 OK.
	gw := httptest.NewRecorder()
	greq := httptest.NewRequest("GET", "/peer/net/display?path="+url.QueryEscape(netPath)+"&key="+url.QueryEscape(expectedKey), nil)
	s.peerNetDisplayGet(gw, greq)
	if gw.Code != http.StatusOK {
		t.Fatalf("canonical key %q: got %d, want 200", expectedKey, gw.Code)
	}
}

func TestConsole433TakeConsoleDualNIC(t *testing.T) {
	sh := newShadowState()
	now := time.Now()
	const uuidA = "aaaaaaaa-1111-2222-3333-444444444444"
	const uuidB = "bbbbbbbb-1111-2222-3333-444444444444"
	const wifiIP = "192.168.1.50"
	const wiredIP = "169.254.10.20"

	// 1. Initial arrival over Wi-Fi.
	sh.takeConsole(wifiIP, []deckState{{Deck: 1, Model: "PRIME4", Link: "{" + strings.ToUpper(uuidA) + "}", Seq: 100, Title: "Track1"}}, now)
	if sh.consoleIP != wifiIP || sh.consoleLink != uuidA || sh.consoleSeq != 100 || sh.consoleDecks[1].ip != wifiIP {
		t.Fatalf("initial wifi state: ip=%q link=%q seq=%d deck=%+v", sh.consoleIP, sh.consoleLink, sh.consoleSeq, sh.consoleDecks[1])
	}

	// 2. Same console over wired 169.254. with same Seq upgrades IP immediately.
	sh.takeConsole(wiredIP, []deckState{{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: 100, Title: "Track1"}}, now.Add(50*time.Millisecond))
	if sh.consoleIP != wiredIP || sh.consoleDecks[1].ip != wiredIP || sh.peerLinks[uuidA].ip != wiredIP {
		t.Fatalf("wired upgrade failed: ip=%q deckIP=%q peerLink=%+v", sh.consoleIP, sh.consoleDecks[1].ip, sh.peerLinks[uuidA])
	}

	// 3. Stale lower Seq from Wi-Fi is ignored and does not downgrade IP.
	sh.takeConsole(wifiIP, []deckState{{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: 90, Title: "StaleTrack"}}, now.Add(100*time.Millisecond))
	if sh.consoleIP != wiredIP || sh.consoleDecks[1].Title != "Track1" {
		t.Fatalf("stale seq overwrote state: ip=%q title=%q", sh.consoleIP, sh.consoleDecks[1].Title)
	}

	// 4. Newer Seq from Wi-Fi updates deck state while keeping wired IP preferred.
	sh.takeConsole(wifiIP, []deckState{{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: 200, Title: "Track2"}}, now.Add(150*time.Millisecond))
	if sh.consoleIP != wiredIP || sh.consoleDecks[1].ip != wiredIP || sh.consoleDecks[1].Title != "Track2" || sh.consoleSeq != 200 {
		t.Fatalf("newer wifi update lost wired preference: ip=%q deck=%+v seq=%d", sh.consoleIP, sh.consoleDecks[1], sh.consoleSeq)
	}

	// 5. Different console UUID is rejected while console A owns active decks.
	sh.takeConsole("169.254.99.99", []deckState{{Deck: 2, Model: "PRIME4", Link: uuidB, Seq: 300, Title: "OtherConsole"}}, now.Add(200*time.Millisecond))
	if sh.consoleLink != uuidA || len(sh.consoleDecks) != 1 {
		t.Fatalf("second console intruded: link=%q decks=%+v", sh.consoleLink, sh.consoleDecks)
	}

	// 6. Empty update from active wired IP clears all console fields.
	sh.takeConsole(wiredIP, nil, now.Add(250*time.Millisecond))
	if sh.consoleIP != "" || sh.consoleLink != "" || sh.consoleSeq != 0 || !sh.consoleAt.IsZero() || len(sh.consoleDecks) != 0 {
		t.Fatalf("empty update did not clear console state: ip=%q link=%q seq=%d at=%v", sh.consoleIP, sh.consoleLink, sh.consoleSeq, sh.consoleAt)
	}

	// 7. prunePeers after expiry clears console state and expired peerLinks.
	t0 := now.Add(time.Second)
	sh.takeConsole(wiredIP, []deckState{{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: 400, Title: "Track3"}}, t0)
	sh.prunePeers(t0.Add(shadowPeerSeenTimeout + time.Second))
	if sh.consoleIP != "" || sh.consoleLink != "" || sh.consoleSeq != 0 || !sh.consoleAt.IsZero() || len(sh.peerLinks) != 0 {
		t.Fatalf("prunePeers did not clear expired state: ip=%q link=%q seq=%d peerLinks=%+v", sh.consoleIP, sh.consoleLink, sh.consoleSeq, sh.peerLinks)
	}
}

func TestConsole433PendingDetailReuseAndSourceCompletionWake(t *testing.T) {
	// Part A: fetchShadowDisplay reuses cached PNGs while DetailPending && Waveform == nil.
	var pending atomic.Bool
	pending.Store(true)
	ov := enginedb.DisplayWave{Bands: []byte{10, 20, 30, 40, 50, 60}, SamplesPerBin: 44100}
	wf := enginedb.DisplayWave{Bands: []byte{15, 25, 35, 45, 55, 65, 75, 85, 95}, SamplesPerBin: 29400}
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := shadowDisplayAsset{
			Version: 1,
			Key:     "reuse-key",
			DisplayPerformance: enginedb.DisplayPerformance{
				DurationMS: 2000,
				SampleRate: 44100,
				Overview:   ov,
			},
			DetailPending:  pending.Load(),
			DetailProgress: 0.5,
		}
		if !pending.Load() {
			a.Waveform = &wf
			a.Detail = true
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&a)
	}))
	defer peerSrv.Close()
	uParsed, _ := url.Parse(peerSrv.URL)
	host, portStr, _ := net.SplitHostPort(uParsed.Host)
	port, _ := strconv.Atoi(portStr)

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.shadow.peerPort = port

	p := peerDeck{deckState: deckState{Deck: 2, Key: "reuse-key"}, ip: host}
	id := displayPeerID(p)
	sentinelOv := []byte("SENTINEL-OVERVIEW-PNG")
	sentinelWv := []byte("SENTINEL-WAVE-PNG")
	slot := &shadowDisplayEntry{
		asset: &shadowDisplayAsset{
			Version:            1,
			Key:                "reuse-key",
			DisplayPerformance: enginedb.DisplayPerformance{Overview: ov},
			DetailPending:      true,
		},
		overview: sentinelOv,
		wave:     sentinelWv,
	}
	s.shadow.display.mu.Lock()
	s.shadow.display.entries = map[string]*shadowDisplayEntry{id: slot}
	s.shadow.display.mu.Unlock()

	s.fetchShadowDisplay(p, id, slot)

	s.shadow.display.mu.Lock()
	gotPending := s.shadow.display.entries[id]
	s.shadow.display.mu.Unlock()
	if gotPending == nil || gotPending.asset == nil || gotPending.asset.DetailProgress != 0.5 ||
		!bytes.Equal(gotPending.overview, sentinelOv) || !bytes.Equal(gotPending.wave, sentinelWv) {
		t.Fatalf("expected cached PNG reuse while DetailPending (with valid asset update), got progress=%v ov=%q wv=%q",
			gotPending.asset.DetailProgress, gotPending.overview, gotPending.wave)
	}

	// Once detail arrives, fresh PNGs must be rendered.
	pending.Store(false)
	s.fetchShadowDisplay(p, id, gotPending)
	s.shadow.display.mu.Lock()
	gotReady := s.shadow.display.entries[id]
	s.shadow.display.mu.Unlock()
	if gotReady == nil || gotReady.asset == nil || gotReady.asset.DetailPending ||
		bytes.Equal(gotReady.wave, sentinelWv) || !bytes.HasPrefix(gotReady.wave, []byte("\x89PNG")) {
		t.Fatalf("expected rendered PNG once detail completed, got ready=%+v", gotReady)
	}

	// Part B: shadowSourceWorker clears pending display entry retry and calls sh.bump() cleanly.
	mediaRoot, _, wavPath := makeTestLibraryWav(t, "wake.wav")
	ws := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer ws.Close()
	ws.shadow.mediaRoot = mediaRoot
	ws.shadow.own = []deckState{{Deck: 1, Key: "wake-key", Path: wavPath}}

	pendingEntry := &shadowDisplayEntry{
		asset: &shadowDisplayAsset{Version: 1, Key: "wake-key", DetailPending: true},
		retry: time.Now().Add(30 * time.Second),
	}
	ws.shadow.display.mu.Lock()
	ws.shadow.display.entries = map[string]*shadowDisplayEntry{"wake-slot": pendingEntry}
	ws.shadow.display.mu.Unlock()

	ws.shadow.mu.Lock()
	verBefore := ws.shadow.ver
	ws.shadow.mu.Unlock()

	a, err := ws.sourceDisplayAsset(context.Background(), wavPath, "wake-key", true)
	if err != nil || !a.DetailPending {
		t.Fatalf("expected queued DetailPending source job, got err=%v a=%+v", err, a)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ws.shadow.display.mu.Lock()
		cleared := pendingEntry.retry.IsZero()
		ws.shadow.display.mu.Unlock()
		ws.shadow.mu.Lock()
		verNow := ws.shadow.ver
		ws.shadow.mu.Unlock()
		if cleared && verNow > verBefore {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("shadowSourceWorker did not clear pending display retry and bump shadow version")
}

func TestConsole433TakeConsoleWiredToWiFiFailoverAndClockReset(t *testing.T) {
	sh := newShadowState()
	t0 := time.Now()
	const uuidA = "aaaaaaaa-1111-2222-3333-444444444444"
	const wiredIP = "169.254.10.20"
	const wifiIP = "192.168.1.50"

	// 1. Answers arrive over wired 169.254.* first.
	sh.takeConsole(wiredIP, []deckState{
		{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: int64(100 * time.Second), Title: "Wired1"},
		{Deck: 2, Model: "PRIME4", Link: uuidA, Seq: int64(100 * time.Second), Title: "Wired2"},
	}, t0)
	if sh.consoleIP != wiredIP || sh.consoleDecks[1].ip != wiredIP || sh.consoleDecks[2].ip != wiredIP {
		t.Fatalf("initial wired state mismatch: ip=%q d1=%q d2=%q", sh.consoleIP, sh.consoleDecks[1].ip, sh.consoleDecks[2].ip)
	}

	// 2. While within shadowPeerSeenTimeout, Wi-Fi updates keep consoleAt fresh while keeping wired IP preferred.
	mid := t0.Add(2 * time.Second)
	sh.takeConsole(wifiIP, []deckState{
		{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: int64(102 * time.Second), Title: "WiFiEarly1"},
		{Deck: 2, Model: "PRIME4", Link: uuidA, Seq: int64(102 * time.Second), Title: "WiFiEarly2"},
	}, mid)
	if sh.consoleIP != wiredIP || sh.consoleDecks[1].ip != wiredIP || sh.consoleDecks[2].ip != wiredIP {
		t.Fatalf("premature failover before peerLink expiry: ip=%q d1=%q d2=%q", sh.consoleIP, sh.consoleDecks[1].ip, sh.consoleDecks[2].ip)
	}
	mid2 := t0.Add(4 * time.Second)
	sh.takeConsole(wifiIP, []deckState{
		{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: int64(104 * time.Second), Title: "WiFiMid1"},
		{Deck: 2, Model: "PRIME4", Link: uuidA, Seq: int64(104 * time.Second), Title: "WiFiMid2"},
	}, mid2)
	if sh.consoleIP != wiredIP {
		t.Fatalf("premature failover at 4s: ip=%q", sh.consoleIP)
	}

	// 3. Past shadowPeerSeenTimeout with only Wi-Fi arriving (and consoleAt never stale),
	// consoleIP and every consoleDecks[n].ip must fail over cleanly to Wi-Fi.
	afterExpiry := t0.Add(shadowPeerSeenTimeout + 500*time.Millisecond)
	sh.takeConsole(wifiIP, []deckState{
		{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: int64(106 * time.Second), Title: "WiFiFailover1"},
		{Deck: 2, Model: "PRIME4", Link: uuidA, Seq: int64(106 * time.Second), Title: "WiFiFailover2"},
	}, afterExpiry)
	if sh.consoleIP != wifiIP || sh.consoleDecks[1].ip != wifiIP || sh.consoleDecks[2].ip != wifiIP || sh.peerLinks[uuidA].ip != wifiIP {
		t.Fatalf("wired->wifi failover stayed pinned: ip=%q d1=%q d2=%q peerLink=%+v",
			sh.consoleIP, sh.consoleDecks[1].ip, sh.consoleDecks[2].ip, sh.peerLinks[uuidA])
	}
	if sh.consoleDecks[1].Title != "WiFiFailover1" {
		t.Fatalf("failover did not apply deck state: %+v", sh.consoleDecks[1])
	}

	// 4. Stale Seq within 10s behind consoleSeq (with no silence gap) is ignored.
	sh.takeConsole(wifiIP, []deckState{
		{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: int64(100 * time.Second), Title: "Stale"},
	}, afterExpiry.Add(500*time.Millisecond))
	if sh.consoleDecks[1].Title != "WiFiFailover1" || sh.consoleSeq != int64(106*time.Second) {
		t.Fatalf("stale seq within 10s should be ignored: title=%q seq=%d", sh.consoleDecks[1].Title, sh.consoleSeq)
	}

	// 5. NTP clock step-back > 10s (within 2s of last packet) resets ordering and accepts the update.
	stepBackSeq := int64(50 * time.Second)
	sh.takeConsole(wifiIP, []deckState{
		{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: stepBackSeq, Title: "ClockStepBack"},
	}, afterExpiry.Add(time.Second))
	if sh.consoleDecks[1].Title != "ClockStepBack" || sh.consoleSeq != stepBackSeq {
		t.Fatalf("clock step-back (>10s) was not accepted: title=%q seq=%d", sh.consoleDecks[1].Title, sh.consoleSeq)
	}

	// 6. Silence > 2s resets consoleSeq so a restarted peer with lower Seq is accepted.
	afterSilence := afterExpiry.Add(4 * time.Second)
	sh.takeConsole(wifiIP, []deckState{
		{Deck: 1, Model: "PRIME4", Link: uuidA, Seq: int64(45 * time.Second), Title: "AfterSilence"},
	}, afterSilence)
	if sh.consoleDecks[1].Title != "AfterSilence" || sh.consoleSeq != int64(45*time.Second) {
		t.Fatalf("post-silence lower seq was not accepted: title=%q seq=%d", sh.consoleDecks[1].Title, sh.consoleSeq)
	}
}

func TestStableTrackKeyPreservesNetAndLocal(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"net-90ff8acd084ecf4b", "net-90ff8acd084ecf4b"},
		{"local-90ff8acd084ecf4b", "local-90ff8acd084ecf4b"},
		{"abcdef1234567890-12345678", "abcdef1234567890"},
		{"short-1234", "short-1234"},
	} {
		if got := stableTrackKey(tc.in); got != tc.want {
			t.Errorf("stableTrackKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestConsole433ThirdHostNetSourceWorkerCompletesDetail(t *testing.T) {
	mediaRoot, vol, wavPath := makeTestLibraryWav(t, "netdetail.wav")
	const ownUUID = "44444444-5555-6666-7777-888888888888"
	netPath := fmt.Sprintf("net://%s/%s/Contents/netdetail.wav", ownUUID, vol)
	key := fmt.Sprintf("net-%x", fnvSum(netPath))

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), LinkUUID: ownUUID}, nil)
	defer s.Close()
	s.shadow.mediaRoot = mediaRoot
	s.shadow.dataRoot = t.TempDir()

	// Register active third-host peer deck playing netPath.
	s.shadow.mu.Lock()
	s.shadow.peerDecks[4] = peerDeck{deckState: deckState{Deck: 4, Net: netPath}, at: time.Now()}
	s.shadow.mu.Unlock()

	if !s.shadowSourceLoaded(key) {
		t.Fatalf("shadowSourceLoaded(%q) = false, want true", key)
	}

	a, err := s.sourceDisplayAsset(context.Background(), wavPath, key, true)
	if err != nil {
		t.Fatalf("sourceDisplayAsset(%q) error: %v", key, err)
	}
	if !a.DetailPending {
		t.Fatalf("expected initial DetailPending=true, got %+v", a)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		cur, err := s.sourceDisplayAsset(context.Background(), wavPath, key, true)
		if err != nil {
			t.Fatalf("sourceDisplayAsset poll error: %v", err)
		}
		if cur.Detail && cur.Waveform != nil && !cur.DetailPending {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("third-host net- source worker never produced Detail=true for key %q (stayed DetailPending or cancelled)", key)
}

func TestConsole433TakePeerBracedUUIDAcrossIPFlip(t *testing.T) {
	sh := newShadowState()
	t0 := time.Now()
	const rawUUID = "aabbccdd-1122-3344-5566-778899001122"
	const bracedUUID = "{AABBCCDD-1122-3344-5566-778899001122}"
	const wifiIP = "192.168.1.44"
	const wiredIP = "169.254.10.44"

	// 1. Peer arrives over Wi-Fi with braced uppercase UUID on deck 4.
	sh.takePeer(wifiIP, []deckState{{Deck: 4, Link: bracedUUID, Seq: 100, Title: "TrackWiFi"}}, t0)
	if len(sh.peerDecks) != 1 {
		t.Fatalf("initial peerDecks len = %d, want 1", len(sh.peerDecks))
	}
	var slot4 int
	for s, v := range sh.peerDecks {
		if v.Deck == 4 {
			slot4 = s
			v.skew = 12.5
			sh.peerDecks[s] = v
		}
	}
	if slot4 == 0 {
		t.Fatal("missing deck 4 after initial takePeer")
	}

	// 2. Same peer flips to wired IP with braced UUID: must match existing slot, preserve skew, no duplicate slot.
	sh.takePeer(wiredIP, []deckState{{Deck: 4, Link: bracedUUID, Seq: 200, Title: "TrackWired"}}, t0.Add(100*time.Millisecond))
	if len(sh.peerDecks) != 1 {
		t.Fatalf("wired flip created duplicate slots: %+v", sh.peerDecks)
	}
	got := sh.peerDecks[slot4]
	if got.ip != wiredIP || got.Title != "TrackWired" || got.skew != 12.5 {
		t.Fatalf("wired flip mismatch: %+v", got)
	}

	// 3. After wired link expires, peer flips back to Wi-Fi and switches from deck 4 to deck 3:
	// old deck 4 slot must be removed (matched by normalized UUID even though IP changed back to Wi-Fi).
	t1 := t0.Add(shadowPeerSeenTimeout + time.Second)
	sh.takePeer(wifiIP, []deckState{{Deck: 3, Link: rawUUID, Seq: 300, Title: "Deck3Only"}}, t1)
	if len(sh.peerDecks) != 1 {
		t.Fatalf("IP flip back to Wi-Fi orphaned old deck 4 slot: %+v", sh.peerDecks)
	}
	for _, v := range sh.peerDecks {
		if v.Deck != 3 || v.ip != wifiIP || v.Title != "Deck3Only" {
			t.Fatalf("unexpected peerDeck after flip+deck change: %+v", v)
		}
	}
}
