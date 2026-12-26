package webui

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

func TestOwnForPeerCarriesBeatForward(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	now := time.Now()
	w := httptest.NewRecorder()
	body := fmt.Sprintf(`[{"deck":1,"playing":true,"positionMs":5000,"pitch":10,"bpm":120,"currentBpm":132,"beat":1.0,"master":true,"at":%d}]`, now.UnixMilli())
	s.decksPost(w, httptest.NewRequest("POST", "/v1/enginex/decks", strings.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("decksPost: %d", w.Code)
	}
	s.shadow.mu.Lock()
	// Simulate 1.5 s passing with alive pings only (no full decks post).
	s.shadow.own[0].At -= 1500
	s.shadow.ownAt = time.Now()
	out := s.shadow.ownForPeer(time.Now())
	s.shadow.mu.Unlock()
	if len(out) != 1 {
		t.Fatalf("len=%d", len(out))
	}
	// 132 BPM = 2.2 beats/s -> +1.5 s = +3.3 beats -> wrapBarBeat(1.0 + 3.3) = 0.3
	if diff := math.Abs(out[0].Beat - 0.3); diff > 0.05 {
		t.Fatalf("carried beat = %.4f, want ~0.3", out[0].Beat)
	}
	if out[0].At != 0 || out[0].Stale {
		t.Fatalf("ownForPeer must keep At == 0 and Stale == false, got At=%d Stale=%v", out[0].At, out[0].Stale)
	}

	// Paused deck does not advance Beat or PositionMS.
	s.shadow.mu.Lock()
	s.shadow.own[0].Playing = false
	s.shadow.own[0].Beat = 2.25
	s.shadow.own[0].PositionMS = 9000
	s.shadow.own[0].At = time.Now().Add(-1500 * time.Millisecond).UnixMilli()
	s.shadow.ownAt = time.Now()
	out = s.shadow.ownForPeer(time.Now())
	s.shadow.mu.Unlock()
	if out[0].Beat != 2.25 || out[0].PositionMS != 9000 {
		t.Fatalf("paused ownForPeer moved Beat=%.3f Pos=%.1f", out[0].Beat, out[0].PositionMS)
	}

	// Deck older than 2 s is marked Stale=true and stops carrying past 2 s.
	s.shadow.mu.Lock()
	s.shadow.own[0].Playing = true
	s.shadow.own[0].Beat = 1.0
	s.shadow.own[0].At = time.Now().Add(-3 * time.Second).UnixMilli()
	s.shadow.ownAt = time.Now().Add(-3 * time.Second)
	out = s.shadow.ownForPeer(time.Now())
	s.shadow.mu.Unlock()
	if !out[0].Stale {
		t.Fatal("ownAt older than 2 s must set Stale=true")
	}
}

func TestDeckClockEndpointAndLoopbackGuard(t *testing.T) {
	uiDir := t.TempDir()
	s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()

	// Non-loopback requests to /v1/enginex/clock are rejected with 403.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "192.168.1.50:12345"
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("LAN GET /v1/enginex/clock = %d, want 403", rec.Code)
	}

	// Initially uiStatus omits deckClock (unchanged digest when dmx-studio is off).
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4000"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"deckClock"`) {
		t.Fatalf("initial /v1/enginex/ui should omit deckClock: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Polling GET /v1/enginex/clock activates deckClock in /v1/enginex/ui without starting shadow beacons.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "127.0.0.1:4001"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("loopback GET /v1/enginex/clock = %d", rec.Code)
	}
	s.shadow.mu.Lock()
	running := s.shadow.running
	s.shadow.mu.Unlock()
	if running {
		t.Fatal("GET /v1/enginex/clock must not start 4-deck shadow beacons")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4002"
	s.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"deckClock":true`) {
		t.Fatalf("expected deckClock:true after clock poll, got %s", rec.Body.String())
	}

	// Posting local clock samples updates /v1/enginex/clock without touching shadow.own.
	nowMS := time.Now().UnixMilli()
	postBody := fmt.Sprintf(`[{"deck":1,"playing":true,"master":true,"lead":true,"bpm":120,"currentBpm":120,"beat":1.5,"positionMs":4000,"at":%d}]`, nowMS-250)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(postBody))
	req.RemoteAddr = "127.0.0.1:4003"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("POST /v1/enginex/clock = %d: %s", rec.Code, rec.Body.String())
	}
	s.shadow.mu.Lock()
	ownLen := len(s.shadow.own)
	running = s.shadow.running
	s.shadow.mu.Unlock()
	if ownLen != 0 || running {
		t.Fatalf("clock post touched own=%d or shadow running=%v", ownLen, running)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "127.0.0.1:4004"
	s.ServeHTTP(rec, req)
	var snap struct {
		ClockAPI bool        `json:"clockApi"`
		Now      int64       `json:"now"`
		Decks    []clockDeck `json:"decks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.ClockAPI || len(snap.Decks) != 1 || snap.Decks[0].Source != "local" || !snap.Decks[0].Master {
		t.Fatalf("unexpected clock snapshot: %+v", snap)
	}
	// 250 ms elapsed at 120 BPM = +0.5 beats -> 1.5 + 0.5 = 2.0
	if diff := math.Abs(snap.Decks[0].Beat - 2.0); diff > 0.1 {
		t.Fatalf("carried clock beat = %.3f, want ~2.0", snap.Decks[0].Beat)
	}

	// Out-of-order older POST is ignored.
	oldBody := fmt.Sprintf(`[{"deck":2,"playing":true,"master":true,"bpm":140,"currentBpm":140,"beat":0.5,"at":%d}]`, nowMS-1000)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(oldBody))
	req.RemoteAddr = "127.0.0.1:4005"
	s.ServeHTTP(rec, req)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "127.0.0.1:4006"
	s.ServeHTTP(rec, req)
	snap = struct {
		ClockAPI bool        `json:"clockApi"`
		Now      int64       `json:"now"`
		Decks    []clockDeck `json:"decks"`
	}{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.Decks) != 1 || snap.Decks[0].Deck != 1 {
		t.Fatalf("stale clock post overwrote newer deck: %+v", snap.Decks)
	}

	// Envelope form {"decks":[...]} deduplicates decks (<=4), and invalid JSON returns 400.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader("{bad json"))
	req.RemoteAddr = "127.0.0.1:4007"
	s.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("invalid JSON POST /v1/enginex/clock = %d, want 400", rec.Code)
	}

	nowMS = time.Now().UnixMilli()
	envBody := fmt.Sprintf(`{"decks":[{"deck":1,"playing":false,"master":true,"bpm":120,"currentBpm":120,"beat":2.5,"positionMs":5000,"at":%d},{"deck":1,"playing":true,"bpm":130,"beat":0.1,"at":%d},{"deck":5,"playing":true,"bpm":120,"beat":0.1,"at":%d}]}`, nowMS, nowMS, nowMS)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(envBody))
	req.RemoteAddr = "127.0.0.1:4008"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("envelope POST = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "127.0.0.1:4009"
	s.ServeHTTP(rec, req)
	snap = struct {
		ClockAPI bool        `json:"clockApi"`
		Now      int64       `json:"now"`
		Decks    []clockDeck `json:"decks"`
	}{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.Decks) != 1 || snap.Decks[0].Playing || snap.Decks[0].Beat != 2.5 || snap.Decks[0].PositionMS != 5000 {
		t.Fatalf("paused envelope / dedup check failed: %+v", snap.Decks)
	}

	// Fresh peerDecks are exposed with carried beats; stale peerDecks (>=2s) are skipped.
	masterTrue := true
	s.shadow.mu.Lock()
	s.shadow.peerDecks[3] = peerDeck{
		deckState: deckState{Deck: 3, Playing: true, Master: &masterTrue, BPM: 120, CurrentBPM: 120, Beat: 1.0, Link: "peerA"},
		ip:        "192.168.1.21",
		at:        time.Now().Add(-500 * time.Millisecond),
	}
	s.shadow.peerDecks[4] = peerDeck{
		deckState: deckState{Deck: 4, Playing: true, BPM: 120, CurrentBPM: 120, Beat: 1.0, Link: "peerB"},
		ip:        "192.168.1.22",
		at:        time.Now().Add(-3 * time.Second),
	}
	s.shadow.mu.Unlock()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "127.0.0.1:4010"
	s.ServeHTTP(rec, req)
	snap = struct {
		ClockAPI bool        `json:"clockApi"`
		Now      int64       `json:"now"`
		Decks    []clockDeck `json:"decks"`
	}{}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	foundPeer3, foundPeer4 := false, false
	for _, d := range snap.Decks {
		if d.Source == "peer" && d.Deck == 3 {
			foundPeer3 = true
			if diff := math.Abs(d.Beat - 2.0); diff > 0.15 {
				t.Fatalf("peer deck 3 carried beat = %.3f, want ~2.0", d.Beat)
			}
		}
		if d.Source == "peer" && d.Deck == 4 {
			foundPeer4 = true
		}
	}
	if !foundPeer3 || foundPeer4 {
		t.Fatalf("peer deck filtering mismatch: found3=%v found4=%v decks=%+v", foundPeer3, foundPeer4, snap.Decks)
	}

	// After 15 s without GET /clock (and dmx-studio disabled), deckClock returns to false/omitted.
	s.shadow.mu.Lock()
	s.shadow.clockPolled = time.Now().Add(-16 * time.Second)
	s.shadow.mu.Unlock()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4011"
	s.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), `"deckClock"`) {
		t.Fatalf("expired clockPolled should omit deckClock: %s", rec.Body.String())
	}
}

func TestDeckClockWantedByEitherMaestroModID(t *testing.T) {
	for _, id := range []string{"maestro-dmx-studio", "dmx-studio"} {
		uiDir := t.TempDir()
		s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
		state := `{"mods":{"` + id + `":{"enabled":true}}}`
		if err := os.WriteFile(filepath.Join(uiDir, "mods-state.json"), []byte(state), 0o644); err != nil {
			t.Fatal(err)
		}
		if !s.deckClockWanted(time.Now()) {
			t.Errorf("enabled %s should want the deck clock", id)
		}
		s.Close()
	}
	uiDir := t.TempDir()
	s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	if err := os.WriteFile(filepath.Join(uiDir, "mods-state.json"), []byte(`{"mods":{"jog-logo-studio":{"enabled":true}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if s.deckClockWanted(time.Now()) {
		t.Error("another mod must not switch the deck clock on")
	}
}

// The Control Center's MaestroDMX tab follows this field of the settings poll.
func TestMaestroModFieldNamesTheEnabledMod(t *testing.T) {
	uiDir := t.TempDir()
	s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	state := func(mods string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(uiDir, "mods-state.json"), []byte(`{"mods":{`+mods+`}}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	overlay := func(file string) {
		t.Helper()
		path := filepath.Join(uiDir, "mods-overlay", "EngineXMods", file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("Item {}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := func(when, id string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/enginex/ui", nil)
		req.RemoteAddr = "127.0.0.1:4010"
		s.ServeHTTP(rec, req)
		var v struct {
			MaestroMod *string `json:"maestroMod"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if id == "" && v.MaestroMod != nil || id != "" && (v.MaestroMod == nil || *v.MaestroMod != id) {
			t.Fatalf("%s: maestroMod is %v, want %q", when, v.MaestroMod, id)
		}
	}
	want("no Mod", "")
	state(`"maestro-dmx-studio":{"enabled":true}`)
	want("enabled, but refused by this firmware (no overlay)", "")
	overlay("maestro-dmx-studio/Panel.qml")
	want("enabled", "maestro-dmx-studio")
	state(`"maestro-dmx-studio":{"enabled":true,"quarantined":true}`)
	want("quarantined", "")
	state(`"maestro-dmx-studio":{"enabled":false}`)
	want("off", "")
	overlay("dmx-studio/Panel.qml")
	state(`"dmx-studio":{"enabled":true}`)
	want("the official DMX Studio", "")
	overlay("dmx-studio/MaestroNative.qml")
	want("an early Maestro build under the shared id", "dmx-studio")
	state(`"dmx-studio":{"enabled":true},"maestro-dmx-studio":{"enabled":true}`)
	want("both", "maestro-dmx-studio")
	if err := os.WriteFile(filepath.Join(uiDir, "safe-mode"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	want("safe mode", "")
}

func TestDeckClockIncludesProlinkAndModEnabledFlag(t *testing.T) {
	uiDir := t.TempDir()
	s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()

	// Enabling dmx-studio in mods-state.json sets deckClock in /v1/enginex/ui without polling first.
	if err := os.WriteFile(filepath.Join(uiDir, "mods-state.json"), []byte(`{"mods":{"dmx-studio":{"enabled":true}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4010"
	s.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"deckClock":true`) {
		t.Fatalf("enabled dmx-studio should set deckClock:true, got %s", rec.Body.String())
	}

	// Inject a Pro DJ Link CDJ device and verify /v1/enginex/clock exposes it.
	prolinkMu.Lock()
	postedDevices[s] = map[string]prolink.Device{
		"2": {
			Address:      "192.168.1.20",
			Name:         "CDJ-3000",
			Number:       2,
			PacketType:   0x28,
			BPM:          125,
			EffectiveBPM: 125,
			BeatInBar:    3,
			Playing:      true,
			Master:       true,
			LastSeen:     time.Now(),
		},
	}
	prolinkMu.Unlock()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "127.0.0.1:4011"
	s.ServeHTTP(rec, req)
	var snap struct {
		Decks []clockDeck `json:"decks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Decks) != 1 || snap.Decks[0].Source != "prolink" || snap.Decks[0].Deck != 2 || !snap.Decks[0].Master {
		t.Fatalf("expected prolink CDJ deck in clock snapshot, got %+v", snap.Decks)
	}
	if snap.Decks[0].Beat < 2.0 || snap.Decks[0].Beat >= 3.0 {
		t.Fatalf("expected beat in [2, 3), got %.3f", snap.Decks[0].Beat)
	}
}

func TestDeckClockActiveWhileUSBPreparingAndScratchMarksDeckActive(t *testing.T) {
	priDir := t.TempDir()
	restore := bridge.SetPriorityDirForTest(priDir)
	defer restore()

	base := t.TempDir()
	uiDir := filepath.Join(base, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prepPath := filepath.Join(base, "usb-preparing")
	s := New(Config{UIDir: uiDir, StateDir: filepath.Join(base, "state"), USBPreparingPath: prepPath}, nil)
	defer s.Close()

	// Without USBPreparing, dmx-studio, or /clock poll, deckClock is omitted.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4100"
	s.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), `"deckClock"`) {
		t.Fatalf("expected deckClock omitted when idle, got %s", rec.Body.String())
	}

	// Active background USB import (/run/enginex-usb-preparing) enables deckClock on 2-deck players.
	if err := os.WriteFile(prepPath, []byte(`{"state":"loading","done":12,"total":2416}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4101"
	s.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"deckClock":true`) {
		t.Fatalf("expected deckClock:true while usbPreparing is active, got %s", rec.Body.String())
	}

	// Paused platter/scratch sample via POST /v1/enginex/clock marks deck active without PlayState.
	nowMS := time.Now().UnixMilli()
	cBody := fmt.Sprintf(`[{"deck":1,"playing":false,"cue":false,"scratch":true,"at":%d}]`, nowMS)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(cBody))
	req.RemoteAddr = "127.0.0.1:4102"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 || !bridge.IsDeckActive() {
		t.Fatalf("expected scratch clock post to mark deck active: code=%d active=%v", rec.Code, bridge.IsDeckActive())
	}

	// Removing usb-preparing returns deckClock to omitted once no /clock GET is active.
	_ = os.Remove(prepPath)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4103"
	s.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), `"deckClock"`) {
		t.Fatalf("expected deckClock omitted after usbPreparing ends, got %s", rec.Body.String())
	}
}

func TestUIStatusNeverBlocksOnModsManagerLock(t *testing.T) {
	base := t.TempDir()
	uiDir := filepath.Join(base, "ui")
	modDir := filepath.Join(base, "mods", "slow-mod")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(base, "started")
	release := filepath.Join(base, "release")
	script := fmt.Sprintf("#!/bin/sh\ntouch %q\nwhile [ ! -f %q ]; do sleep 0.02; done\n", started, release)
	if err := os.WriteFile(filepath.Join(modDir, "mod.json"), []byte(`{"id":"slow-mod","version":"1.0.0","script":"start.sh"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "start.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "mods-state.json"), []byte(`{"mods":{"slow-mod":{"enabled":true},"dmx-studio":{"enabled":true}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()

	resumeDone := make(chan struct{})
	go func() {
		defer close(resumeDone)
		s.modsResume()
	}()
	defer func() {
		_ = os.WriteFile(release, nil, 0o644)
		<-resumeDone
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatal("slow mod start script did not acquire manager lock")
	}

	uiDone := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/enginex/ui", nil)
		req.RemoteAddr = "127.0.0.1:4020"
		s.ServeHTTP(rec, req)
		uiDone <- rec.Code
	}()
	select {
	case code := <-uiDone:
		if code != 200 {
			t.Fatalf("GET /v1/enginex/ui = %d, want 200", code)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("GET /v1/enginex/ui stalled while StartEnabled held managerMu")
	}
}

// Findings 4.1 & 4.4:
//  1. SongLoading posted on /v1/enginex/clock or /v1/enginex/decks persists loading:true in
//     rb-deck-activity.json even while all decks are paused.
//  2. When a deck was already playing before /run/enginex-usb-preparing appeared, GET
//     /v1/enginex/ui refreshes rb-deck-activity.json immediately without a 3 s blind spot.
func TestSongLoadingAndImmediateDeckClockRefresh(t *testing.T) {
	priDir := t.TempDir()
	defer bridge.SetPriorityDirForTest(priDir)()

	base := t.TempDir()
	uiDir := filepath.Join(base, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prepPath := filepath.Join(base, "usb-preparing")
	s := New(Config{UIDir: uiDir, StateDir: filepath.Join(base, "state"), USBPreparingPath: prepPath}, nil)
	defer s.Close()

	actFile := filepath.Join(priDir, "rb-deck-activity.json")
	nowMS := time.Now().UnixMilli()

	// 1. Paused deck loading a track via /v1/enginex/clock must persist loading:true.
	cBody := fmt.Sprintf(`[{"deck":1,"playing":false,"loading":true,"at":%d}]`, nowMS)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(cBody))
	req.RemoteAddr = "127.0.0.1:4201"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("clock post: %d", rec.Code)
	}
	raw, err := os.ReadFile(actFile)
	if err != nil || !strings.Contains(string(raw), `"loading":true`) {
		t.Fatalf("clock post loading=true did not persist loading in rb-deck-activity.json: err=%v body=%s", err, string(raw))
	}

	// Clear loading via /v1/enginex/clock, then verify /v1/enginex/decks songLoading also works.
	cBody = fmt.Sprintf(`[{"deck":1,"playing":false,"loading":false,"at":%d}]`, nowMS+10)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(cBody))
	req.RemoteAddr = "127.0.0.1:4202"
	s.ServeHTTP(rec, req)
	raw, _ = os.ReadFile(actFile)
	if strings.Contains(string(raw), `"loading":true`) {
		t.Fatalf("loading did not clear: %s", string(raw))
	}

	dBody := fmt.Sprintf(`[{"deck":1,"playing":false,"songLoading":true,"at":%d}]`, nowMS+20)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/decks", strings.NewReader(dBody))
	req.RemoteAddr = "127.0.0.1:4203"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("decks post: %d", rec.Code)
	}
	raw, err = os.ReadFile(actFile)
	if err != nil || !strings.Contains(string(raw), `"loading":true`) {
		t.Fatalf("decks post songLoading=true did not persist loading: err=%v body=%s", err, string(raw))
	}

	// 2. Deck started playing earlier; rb-deck-activity.json expired/removed; USB preparing starts.
	// GET /v1/enginex/ui must immediately refresh rb-deck-activity.json to active=true (0 s lag).
	cBody = fmt.Sprintf(`[{"deck":1,"playing":true,"loading":false,"at":%d}]`, nowMS+30)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(cBody))
	req.RemoteAddr = "127.0.0.1:4204"
	s.ServeHTTP(rec, req)
	_ = os.Remove(actFile)
	if bridge.IsDeckActive() {
		t.Fatal("expected inactive after removing activity file")
	}
	if err := os.WriteFile(prepPath, []byte(`{"state":"importing","done":0,"total":100}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/ui", nil)
	req.RemoteAddr = "127.0.0.1:4205"
	s.ServeHTTP(rec, req)
	if rec.Code != 200 || !bridge.IsDeckActive() {
		t.Fatalf("GET /v1/enginex/ui did not immediately refresh playing deck activity on USB prepare: code=%d active=%v", rec.Code, bridge.IsDeckActive())
	}
}

func TestDeckClockExposesObservedProvenanceAndAge(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()

	sampleAt := time.Now().Add(-120 * time.Millisecond)
	s.shadow.mu.Lock()
	s.shadow.clockAt = sampleAt
	s.shadow.clockDecks = []deckState{{
		Deck: 1, Playing: true, BPM: 128, CurrentBPM: 128, Beat: 1.0, PositionMS: 5000, At: sampleAt.UnixMilli(),
	}}
	s.shadow.mu.Unlock()

	get := func() struct {
		Decks []clockDeck `json:"decks"`
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/enginex/clock", nil)
		req.RemoteAddr = "127.0.0.1:4301"
		s.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET /v1/enginex/clock = %d", rec.Code)
		}
		var out struct {
			Decks []clockDeck `json:"decks"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode clock: %v", err)
		}
		return out
	}

	first := get()
	if len(first.Decks) != 1 {
		t.Fatalf("got %d decks, want 1", len(first.Decks))
	}
	d1 := first.Decks[0]
	if d1.ObservedAt != sampleAt.UnixMilli() {
		t.Fatalf("observedAt = %d, want %d", d1.ObservedAt, sampleAt.UnixMilli())
	}
	if d1.ObservedAgeMs == nil || *d1.ObservedAgeMs < 100 || *d1.ObservedAgeMs > 1000 {
		t.Fatalf("observedAgeMs = %v, want ~120ms", d1.ObservedAgeMs)
	}
	time.Sleep(25 * time.Millisecond)
	second := get()
	d2 := second.Decks[0]
	if d2.ObservedAt != d1.ObservedAt {
		t.Fatalf("repeated GET changed observedAt: %d -> %d", d1.ObservedAt, d2.ObservedAt)
	}
	if d2.ObservedAgeMs == nil || *d2.ObservedAgeMs <= *d1.ObservedAgeMs {
		t.Fatalf("repeated GET did not increase observedAgeMs: first=%v second=%v", d1.ObservedAgeMs, d2.ObservedAgeMs)
	}

	// A pre-aged sample posted just now (d.At 320 ms in the past, lastSeen == now) must report
	// observedAgeMs >= 300 ms from capture time rather than 0 ms from HTTP receipt time.
	s2 := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s2.Close()
	agedAt := time.Now().Add(-320 * time.Millisecond).UnixMilli()
	postBody := fmt.Sprintf(`[{"deck":1,"playing":true,"master":true,"bpm":128,"currentBpm":128,"beat":1.0,"positionMs":5000,"at":%d}]`, agedAt)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(postBody))
	req.RemoteAddr = "127.0.0.1:4302"
	s2.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("POST aged /v1/enginex/clock = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/v1/enginex/clock", nil)
	req.RemoteAddr = "127.0.0.1:4303"
	s2.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET aged /v1/enginex/clock = %d", rec.Code)
	}
	var aged struct {
		Decks []clockDeck `json:"decks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &aged); err != nil {
		t.Fatalf("decode aged clock: %v", err)
	}
	if len(aged.Decks) != 1 {
		t.Fatalf("got %d aged decks, want 1", len(aged.Decks))
	}
	if aged.Decks[0].ObservedAt != agedAt {
		t.Fatalf("aged observedAt = %d, want %d", aged.Decks[0].ObservedAt, agedAt)
	}
	if aged.Decks[0].ObservedAgeMs == nil || *aged.Decks[0].ObservedAgeMs < 300 {
		t.Fatalf("aged observedAgeMs = %v, want >= 300ms", aged.Decks[0].ObservedAgeMs)
	}
}
