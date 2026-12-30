//go:build unix

package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

func TestLiveStemsServerWiringGatesAuthAndExternalCompute(t *testing.T) {
	stateDir := t.TempDir()
	uiDir := t.TempDir()
	mediaDir := t.TempDir()
	indexPath := filepath.Join(t.TempDir(), "live-stems-index")
	s := New(Config{
		AccessToken:        "secret-tok",
		UIDir:              uiDir,
		StateDir:           stateDir,
		MediaRoot:          mediaDir,
		LiveStemsIndexPath: indexPath,
	}, nil)
	defer s.Close()

	doReq := func(remoteAddr, method, path, body, token string) *httptest.ResponseRecorder {
		var rBody *bytes.Buffer
		if body != "" {
			rBody = bytes.NewBufferString(body)
		} else {
			rBody = bytes.NewBuffer(nil)
		}
		r := httptest.NewRequest(method, liveStemsRoutePrefix+path, rBody)
		r.RemoteAddr = remoteAddr
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		return rec
	}

	// Non-loopback requests to /v1/* are rejected by the loopback gateway guard (403).
	if w := doReq("192.0.2.1:1234", http.MethodGet, "/status", "", "secret-tok"); w.Code != http.StatusForbidden {
		t.Fatalf("non-loopback GET status = %d, want 403", w.Code)
	}

	// Unauthenticated loopback request is rejected on /v1/enginex/stems/live/status.
	if w := doReq("127.0.0.1:12345", http.MethodGet, "/status", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status = %d, want 401", w.Code)
	}

	// Authenticated default status has enabled=false and externalComputeOnline=false.
	w := doReq("127.0.0.1:12345", http.MethodGet, "/status", "", "secret-tok")
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", w.Code, w.Body.String())
	}
	var st struct {
		Enabled               bool `json:"enabled"`
		ExternalComputeOnline bool `json:"externalComputeOnline"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Enabled || st.ExternalComputeOnline {
		t.Fatalf("default status = %+v, want both false", st)
	}

	// Enabling without an online external realtime neural renderer fails with 409.
	if w := doReq("127.0.0.1:12345", http.MethodPost, "/config", `{"enabled":true}`, "secret-tok"); w.Code != http.StatusConflict {
		t.Fatalf("POST config without external renderer = %d %s, want 409", w.Code, w.Body.String())
	}

	// Local target must still be refused even if stems-lan.json advertises realtime neural.
	lanJSON, _ := json.Marshal(stems.LANState{
		Endpoint:         "http://192.168.1.50:17890",
		Backend:          "htdemucs",
		Realtime:         true,
		RealtimeProtocol: 1,
		Online:           true,
		Checked:          time.Now().UTC(),
	})
	if err := os.WriteFile(filepath.Join(stateDir, stems.LANStateName), lanJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	if w := doReq("127.0.0.1:12345", http.MethodPost, "/config", `{"enabled":true}`, "secret-tok"); w.Code != http.StatusConflict {
		t.Fatalf("POST config with official/local UI target = %d %s, want 409", w.Code, w.Body.String())
	}

	// Enabling works when UI stems_target is "lan" and stems-lan.json advertises online realtime neural compute.
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("stems_target=lan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := doReq("127.0.0.1:12345", http.MethodPost, "/config", `{"enabled":true}`, "secret-tok"); w.Code != http.StatusOK {
		t.Fatalf("POST config with lan target = %d %s, want 200", w.Code, w.Body.String())
	}
	if !s.loadInstantStemsSetting() {
		t.Fatal("expected instant-stems setting to persist true")
	}

	// Switching UI target back to "local" immediately drops externalComputeOnline to false.
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("stems_target=local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w = doReq("127.0.0.1:12345", http.MethodGet, "/status", "", "secret-tok")
	if w.Code != http.StatusOK {
		t.Fatalf("GET status after local flip = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.ExternalComputeOnline {
		t.Fatalf("expected externalComputeOnline=false under local target, got %+v", st)
	}

	// Track resolver accepts an audio file inside MediaRoot and rejects traversal outside roots.
	track := filepath.Join(mediaDir, "song.wav")
	writeSilentWAV(t, track, 2)
	resolved, err := s.resolveLiveStemsTrack(context.Background(), 1, track)
	if err != nil || resolved == "" {
		t.Fatalf("resolveLiveStemsTrack valid WAV = %q, %v", resolved, err)
	}
	outside := filepath.Join(t.TempDir(), "escape.wav")
	writeSilentWAV(t, outside, 2)
	if _, err := s.resolveLiveStemsTrack(context.Background(), 1, outside); err == nil {
		t.Fatal("expected resolveLiveStemsTrack to reject path outside roots")
	}
}

func TestLiveStemsWebConsoleAPIAndDeckClockGate(t *testing.T) {
	stateDir := t.TempDir()
	uiDir := t.TempDir()
	mediaDir := t.TempDir()
	indexPath := filepath.Join(t.TempDir(), "live-stems-index")
	s := New(Config{
		AccessToken:        "secret-tok",
		UIDir:              uiDir,
		StateDir:           stateDir,
		MediaRoot:          mediaDir,
		LiveStemsIndexPath: indexPath,
	}, nil)
	defer s.Close()

	callAPI := func(remoteAddr, method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/stems/live"+path, strings.NewReader(body))
		r.RemoteAddr = remoteAddr
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		return rec
	}

	// Unauthenticated LAN call to /api/stems/live/status is rejected with 401.
	if w := callAPI("192.0.2.1:1234", http.MethodGet, "/status", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated LAN GET /api/stems/live/status = %d, want 401", w.Code)
	}

	// Authenticated LAN call succeeds and defaults to disabled / offline.
	if w := callAPI("192.0.2.1:1234", http.MethodGet, "/status", "", "secret-tok"); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"enabled":false`) ||
		!strings.Contains(w.Body.String(), `"externalComputeOnline":false`) {
		t.Fatalf("LAN GET /api/stems/live/status = %d %s", w.Code, w.Body.String())
	}

	// Refuses enabling on local/official UI targets (409).
	lanJSON, _ := json.Marshal(stems.LANState{
		Endpoint:         "http://192.168.1.50:17890",
		Backend:          "htdemucs",
		Realtime:         true,
		RealtimeProtocol: 1,
		Online:           true,
		Checked:          time.Now().UTC(),
	})
	if err := os.WriteFile(filepath.Join(stateDir, stems.LANStateName), lanJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	if w := callAPI("192.0.2.1:1234", http.MethodPost, "/config", `{"enabled":true}`, "secret-tok"); w.Code != http.StatusConflict {
		t.Fatalf("LAN POST config on official target = %d %s, want 409", w.Code, w.Body.String())
	}

	// deckClock must stay omitted in /v1/enginex/ui while Instant Stems is off.
	getUI := func() string {
		r := httptest.NewRequest(http.MethodGet, "/v1/enginex/ui", nil)
		r.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /v1/enginex/ui = %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if uiBody := getUI(); strings.Contains(uiBody, `"deckClock"`) {
		t.Fatalf("expected /v1/enginex/ui to omit deckClock while Instant Stems is off, got %s", uiBody)
	}

	// Enable LAN target + Instant Stems via LAN Web Console API -> deckClock flips true.
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("stems_target=lan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := callAPI("192.0.2.1:1234", http.MethodPost, "/config", `{"enabled":true}`, "secret-tok"); w.Code != http.StatusOK {
		t.Fatalf("LAN POST config on lan target = %d %s, want 200", w.Code, w.Body.String())
	}
	if uiBody := getUI(); !strings.Contains(uiBody, `"deckClock":true`) {
		t.Fatalf("expected /v1/enginex/ui to include deckClock:true when Instant Stems is active, got %s", uiBody)
	}

	// Disabling returns deckClockWanted to omitted.
	if w := callAPI("192.0.2.1:1234", http.MethodPost, "/config", `{"enabled":false}`, "secret-tok"); w.Code != http.StatusOK {
		t.Fatalf("LAN POST disable = %d %s", w.Code, w.Body.String())
	}
	if uiBody := getUI(); strings.Contains(uiBody, `"deckClock"`) {
		t.Fatalf("expected /v1/enginex/ui to omit deckClock after disable, got %s", uiBody)
	}
}

func TestLiveStemsDeckTelemetryFeedEndToEnd(t *testing.T) {
	type segSeen struct {
		start uint64
		core  uint32
		rate  uint32
		ch    uint16
	}
	var mu sync.Mutex
	var seen []segSeen
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/stems/segment" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil || len(body) < 56 || string(body[:4]) != "EXLS" {
			http.Error(w, "bad EXLS", http.StatusBadRequest)
			return
		}
		gen := binary.LittleEndian.Uint64(body[8:])
		start := binary.LittleEndian.Uint64(body[16:])
		rate := binary.LittleEndian.Uint32(body[32:])
		ch := binary.LittleEndian.Uint16(body[36:])
		core := binary.LittleEndian.Uint32(body[48:])
		mu.Lock()
		seen = append(seen, segSeen{start: start, core: core, rate: rate, ch: ch})
		mu.Unlock()

		pcmBytes := core * uint32(ch) * 3 * 2
		resp := make([]byte, 40+pcmBytes)
		copy(resp, "EXLR")
		binary.LittleEndian.PutUint16(resp[4:], 1)
		binary.LittleEndian.PutUint64(resp[8:], gen)
		binary.LittleEndian.PutUint64(resp[16:], start)
		binary.LittleEndian.PutUint32(resp[24:], core)
		binary.LittleEndian.PutUint32(resp[28:], rate)
		binary.LittleEndian.PutUint16(resp[32:], ch)
		resp[34] = 3
		binary.LittleEndian.PutUint32(resp[36:], pcmBytes)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(resp)
	}))
	defer remote.Close()

	stateDir := t.TempDir()
	uiDir := t.TempDir()
	mediaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("stems_target=lan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lanJSON, _ := json.Marshal(stems.LANState{
		Endpoint:         remote.URL,
		Backend:          "htdemucs",
		Realtime:         true,
		RealtimeProtocol: 1,
		Online:           true,
		Checked:          time.Now().UTC(),
	})
	if err := os.WriteFile(filepath.Join(stateDir, stems.LANStateName), lanJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	indexPath := filepath.Join(t.TempDir(), "live-stems-index")
	s := New(Config{
		AccessToken:        "secret-tok",
		UIDir:              uiDir,
		StateDir:           stateDir,
		MediaRoot:          mediaDir,
		LiveStemsIndexPath: indexPath,
	}, nil)
	defer s.Close()

	// Turn Instant Stems on through /api/stems/live/config.
	cfgReq := httptest.NewRequest(http.MethodPost, "/api/stems/live/config", strings.NewReader(`{"enabled":true}`))
	cfgReq.RemoteAddr = "192.0.2.1:1234"
	cfgReq.Header.Set("Authorization", "Bearer secret-tok")
	cfgRec := httptest.NewRecorder()
	s.ServeHTTP(cfgRec, cfgReq)
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("POST /api/stems/live/config = %d %s", cfgRec.Code, cfgRec.Body.String())
	}

	// Write a 10s PCM16 WAV on USB1 inside mediaDir.
	wavPath := filepath.Join(mediaDir, "USB1", "Music", "deck-wav.wav")
	writeSilentWAV(t, wavPath, 10)

	postLoopback := func(path string, body string) uint32 {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:4100"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("POST %s = %d %s", path, w.Code, w.Body.String())
		}
		var reply struct {
			OK            bool   `json:"ok"`
			LiveStemsMask uint32 `json:"liveStemsMask"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatalf("POST %s invalid JSON %s: %v", path, w.Body.String(), err)
		}
		return reply.LiveStemsMask
	}
	fetchStatus := func() map[int]stems.DeckLiveCoverage {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/stems/live/status", nil)
		r.RemoteAddr = "192.0.2.1:1234"
		r.Header.Set("Authorization", "Bearer secret-tok")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/stems/live/status = %d %s", w.Code, w.Body.String())
		}
		var out struct {
			Decks map[int]stems.DeckLiveCoverage `json:"decks"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Decks
	}
	waitCoverage := func(desc string, pred func(stems.DeckLiveCoverage) bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if cov := fetchStatus()[1]; pred(cov) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; last coverage: %+v", desc, fetchStatus()[1])
	}

	// Feed load + play via /v1/enginex/clock.
	postLoopback("/v1/enginex/clock", `[{"deck":1,"playing":true,"scratch":false,"loading":false,"net":"net://unit/USB1/Music/deck-wav.wav","sampleRate":44100,"totalFrames":441000,"frame":0,"positionMs":0}]`)

	waitCoverage("deck 1 WAV ready range at start", func(c stems.DeckLiveCoverage) bool {
		return c.Active && len(c.ReadyRanges) > 0 && c.ReadyRanges[0].StartFrame == 0
	})
	if mask := postLoopback("/v1/enginex/clock", `[{"deck":1,"playing":true,"scratch":false,"loading":false,"net":"net://unit/USB1/Music/deck-wav.wav","sampleRate":44100,"totalFrames":441000,"frame":4410,"positionMs":100}]`); mask != 1 {
		t.Fatalf("/v1/enginex/clock liveStemsMask = %#x, want 0x1", mask)
	}
	if rawIdx, err := os.ReadFile(indexPath); err != nil || len(rawIdx) < 320 || binary.LittleEndian.Uint32(rawIdx[4:]) != 1 {
		t.Fatalf("expected live stems index slot 1 active in %s, err=%v len=%d", indexPath, err, len(rawIdx))
	}

	// Feed scratch jump via /v1/enginex/clock to 5.0 s (frame 220500).
	postLoopback("/v1/enginex/clock", `[{"deck":1,"playing":false,"scratch":true,"loading":false,"net":"net://unit/USB1/Music/deck-wav.wav","sampleRate":44100,"totalFrames":441000,"frame":220500,"positionMs":5000}]`)
	waitCoverage("deck 1 scrubbed WAV ready range covering frame 220500", func(c stems.DeckLiveCoverage) bool {
		for _, r := range c.ReadyRanges {
			if r.StartFrame <= 220500 && r.EndFrame > 220500 {
				return true
			}
		}
		return false
	})

	// A loop of sixteen beats, told with the deck's place as soon as it is set: the piece it begins with is still there at its end, two pieces on.
	writeSilentWAV(t, filepath.Join(mediaDir, "USB1", "Music", "loop-wav.wav"), 40)
	inLoop := func(c stems.DeckLiveCoverage, sec float64) bool {
		at := int64(sec * 44100)
		return slices.ContainsFunc(c.ReadyRanges, func(r stems.FrameRange) bool { return r.StartFrame <= at && at < r.EndFrame })
	}
	for sec := 0.0; sec < 24.2; sec += 0.5 {
		loop := ""
		if sec > 16.6556 {
			loop = `,"loop":true,"loopStatus":3,"loopIn":16655.6,"loopOut":24222.8`
		}
		postLoopback("/v1/enginex/clock", fmt.Sprintf(`[{"deck":1,"playing":true,"net":"net://unit/USB1/Music/loop-wav.wav","sampleRate":44100,"totalFrames":1764000,"frame":%d,"positionMs":%g%s}]`, int64(sec*44100), sec*1000, loop))
		waitCoverage(fmt.Sprintf("the pieces from %g s on", sec), func(c stems.DeckLiveCoverage) bool { return inLoop(c, sec) && inLoop(c, sec+4) })
		if sec == 0 {
			// A deck says its place ten times a second. Told faster than that, while the song was still being taken up, two seconds of it counted as a
			// jump, and what came within a tenth of a second after the jump was passed over: the test failed one time in three.
			time.Sleep(150 * time.Millisecond)
		}
	}
	time.Sleep(300 * time.Millisecond) // whatever else is wanted ahead has come, and taken the place of what is not
	if c := fetchStatus()[1]; !inLoop(c, 16.6556) || !inLoop(c, 20.6556) {
		t.Fatalf("at the end of the loop the pieces it begins with are gone: %+v", c.ReadyRanges)
	}

	// Feed unload via /v1/enginex/clock.
	if mask := postLoopback("/v1/enginex/clock", `[{"deck":1,"playing":false,"scratch":false,"loading":false,"net":"","sampleRate":44100,"totalFrames":0,"frame":0,"positionMs":0}]`); mask != 0 {
		t.Fatalf("/v1/enginex/clock unload liveStemsMask = %#x, want 0", mask)
	}
	waitCoverage("deck 1 cleared after unload", func(c stems.DeckLiveCoverage) bool {
		return !c.Active && len(c.ReadyRanges) == 0
	})

	// Also exercise 4-deck /v1/enginex/decks path, using a real compressed MP3 when ffmpeg is available.
	if ffmpegBin, err := exec.LookPath("ffmpeg"); err == nil {
		mp3Path := filepath.Join(mediaDir, "USB1", "Music", "deck-mp3.mp3")
		if out, err := exec.Command(ffmpegBin, "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=6", "-ac", "2", "-c:a", "libmp3lame", "-b:a", "192k", mp3Path).CombinedOutput(); err == nil {
			postLoopback("/v1/enginex/decks", `[{"deck":1,"playing":true,"scratch":false,"songLoading":false,"net":"net://unit/USB1/Music/deck-mp3.mp3","sampleRate":44100,"totalFrames":264600,"frame":0,"positionMs":0}]`)
			waitCoverage("deck 1 compressed MP3 ready range", func(c stems.DeckLiveCoverage) bool {
				return c.Active && len(c.ReadyRanges) > 0
			})
			if mask := postLoopback("/v1/enginex/decks", `[{"deck":1,"playing":true,"scratch":false,"songLoading":false,"net":"net://unit/USB1/Music/deck-mp3.mp3","sampleRate":44100,"totalFrames":264600,"frame":4410,"positionMs":100}]`); mask != 1 {
				t.Fatalf("/v1/enginex/decks liveStemsMask = %#x, want 0x1", mask)
			}
			postLoopback("/v1/enginex/decks", `[{"deck":1,"playing":false,"scratch":false,"songLoading":false,"net":"","sampleRate":44100,"totalFrames":0,"frame":0,"positionMs":0}]`)
			waitCoverage("deck 1 cleared after MP3 unload", func(c stems.DeckLiveCoverage) bool {
				return !c.Active && len(c.ReadyRanges) == 0
			})
		} else {
			t.Logf("skipping compressed mp3 sub-check (ffmpeg encode unavailable: %s)", string(out))
		}
	}

	// Every deck of the board gets a ring: with the scheduler's default of sixteen slots the
	// first track took the shared budget and decks 2 to 4 stayed without Stems.
	postLoopback("/v1/enginex/decks", `[`+strings.Join(func() (decks []string) {
		for d := 1; d <= 4; d++ {
			decks = append(decks, fmt.Sprintf(`{"deck":%d,"playing":true,"scratch":false,"songLoading":false,"net":"net://unit/USB1/Music/deck-wav.wav","sampleRate":44100,"totalFrames":441000,"frame":0,"positionMs":0}`, d))
		}
		return
	}(), ",")+`]`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		decks, missing := fetchStatus(), 0
		for d := 1; d <= 4; d++ {
			if c := decks[d]; !c.Active || len(c.ReadyRanges) == 0 {
				missing = d
			}
		}
		if missing == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("four decks loaded, deck %d has no Stems: %+v", missing, decks[missing])
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 2 {
		t.Fatalf("expected at least 2 segment requests reached external renderer, got %d", len(seen))
	}
}

func TestIndexHTMLContainsInstantStemsControlAndRoutes(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, want := range []string{
		`id="instantStemsRow"`,
		`id="instantStems"`,
		`stems/live/status`,
		`stems/live/config`,
		`tInstantStems`,
		`sInstantStemsNeedExt`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("pkg/webui/index.html missing %q", want)
		}
	}
}

// The deck's own Settings row: POST /v1/enginex/ui?instantStems=1 from loopback, without the
// console code the live stems routes ask for. Off unless switched on; refused with no computer.
func TestLiveStemsUISettingToggle(t *testing.T) {
	stateDir, uiDir := t.TempDir(), t.TempDir()
	s := New(Config{AccessToken: "secret-tok", UIDir: uiDir, StateDir: stateDir, MediaRoot: t.TempDir(),
		LiveStemsIndexPath: filepath.Join(t.TempDir(), "live-stems-index")}, nil)
	defer s.Close()
	ui := func(method, query string) (int, bool) {
		t.Helper()
		r := httptest.NewRequest(method, "/v1/enginex/ui"+query, nil)
		r.RemoteAddr = "127.0.0.1:40000"
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		var v struct {
			InstantStems *bool `json:"instantStems"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		if rec.Code == http.StatusOK && v.InstantStems == nil {
			t.Fatalf("%s %s: no instantStems in %s", method, query, rec.Body.String())
		}
		return rec.Code, v.InstantStems != nil && *v.InstantStems
	}
	if code, on := ui("GET", ""); code != 200 || on {
		t.Fatalf("a fresh deck: %d instantStems=%v, want off", code, on)
	}
	// No computer online: refused, nothing saved.
	if code, _ := ui("POST", "?instantStems=1"); code != http.StatusConflict {
		t.Fatalf("on without a computer = %d, want 409", code)
	}
	if code, on := ui("GET", ""); code != 200 || on || s.loadInstantStemsSetting() {
		t.Fatalf("after the refusal: %d instantStems=%v", code, on)
	}
	if code, _ := ui("POST", "?instantStems=maybe"); code != http.StatusBadRequest {
		t.Fatalf("invalid value = %d, want 400", code)
	}
	lanJSON, _ := json.Marshal(stems.LANState{Endpoint: "http://192.168.1.50:17890", Backend: "htdemucs", Realtime: true,
		RealtimeProtocol: 1, Online: true, Checked: time.Now().UTC()})
	if err := os.WriteFile(filepath.Join(stateDir, stems.LANStateName), lanJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("stems_target=lan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, on := ui("POST", "?instantStems=1"); code != 200 || !on {
		t.Fatalf("on with a LAN computer: %d instantStems=%v", code, on)
	}
	if !s.loadInstantStemsSetting() {
		t.Fatal("not saved")
	}
	// The other settings of that request are untouched, and the switch survives a restart.
	if b, _ := os.ReadFile(filepath.Join(uiDir, "settings.conf")); !strings.Contains(string(b), "stems_target=lan") || strings.Contains(string(b), "instant") {
		t.Fatalf("settings.conf: %s", b)
	}
	s2 := New(Config{AccessToken: "secret-tok", UIDir: uiDir, StateDir: stateDir, MediaRoot: t.TempDir(),
		LiveStemsIndexPath: filepath.Join(t.TempDir(), "live-stems-index-2")}, nil)
	if !s2.instantStemsOn.Load() {
		t.Error("a restarted suite reports the switch off")
	}
	s2.Close()
	if code, on := ui("POST", "?instantStems=0"); code != 200 || on || s.loadInstantStemsSetting() {
		t.Fatalf("off: %d instantStems=%v", code, on)
	}
	// The console code is still required on the live stems routes themselves.
	r := httptest.NewRequest("POST", liveStemsRoutePrefix+"/config", strings.NewReader(`{"enabled":true}`))
	r.RemoteAddr = "127.0.0.1:40000"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("config without the console code = %d, want 401", rec.Code)
	}
}

func TestLiveStemsDecksPerBoard(t *testing.T) {
	for _, unknown := range []string{"", "FUTURE4DECK", "UNKNOWN"} {
		if got := liveStemsDecks(unknown); got != 4 {
			t.Errorf("unknown board %q = %d decks, want 4", unknown, got)
		}
		if slots := stems.LiveSlotsForDecks(liveStemsDecks(unknown)); slots != 4 {
			t.Errorf("unknown board %q = %d slots/deck, want 4", unknown, slots)
		}
	}
	wantDecks := map[string]int{
		// Standalone dual-layer players (4-deck shadow mode) and native 4-deck all-in-ones (incl. AZ04 JP24).
		"SC5000": 4, "SC5000M": 4, "SC6000": 4, "SC6000M": 4,
		"PRIME4": 4, "PRIME4PLUS": 4, "SCLIVE4": 4, "PRIME4G2": 4,
		// 2-deck all-in-ones (incl. AZ04 RMZ2).
		"PRIME2": 2, "PRIMEGO": 2, "PRIMEGOPLUS": 2, "SCLIVE2": 2,
		"MIXSTREAMPRO": 2, "MIXSTREAMPROPLUS": 2, "MIXSTREAMPROGO": 2, "SYSTEMONE": 2,
	}
	if len(wantDecks) != len(imagePrefixes) {
		t.Fatalf("expected map has %d boards, imagePrefixes has %d", len(wantDecks), len(imagePrefixes))
	}
	for _, board := range imagePrefixes {
		want, ok := wantDecks[board]
		if !ok {
			t.Fatalf("board %s missing from explicit deck-count expectations", board)
		}
		if got := liveStemsDecks(board); got != want {
			t.Errorf("%s = %d decks, want %d", board, got, want)
		}
		wantSlots := 8
		if want == 4 {
			wantSlots = 4
		}
		if slots := stems.LiveSlotsForDecks(liveStemsDecks(board)); slots != wantSlots {
			t.Errorf("%s = %d slots/deck, want %d", board, slots, wantSlots)
		}
	}
}

// Between two reports a deck only says that it is still there. What is made of its Stems has to go on with it all the same: from the place it
// was at when it last told one, at its tempo. The report itself stays as it was, or whatever else reckons from it goes ahead twice (No. 128).
func TestLiveStemsGoOnWithADeckThatOnlySaysItIsThere(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if len(body) < 56 || string(body[:4]) != "EXLS" {
			http.NotFound(w, r)
			return
		}
		sound := binary.LittleEndian.Uint32(body[48:]) * uint32(binary.LittleEndian.Uint16(body[36:])) * 3 * 2
		out := make([]byte, 40+sound)
		copy(out, "EXLR\x01\x00")
		copy(out[8:24], body[8:24])   // its generation and where it starts
		copy(out[24:28], body[48:52]) // how long
		copy(out[28:32], body[32:36]) // its rate
		copy(out[32:34], body[36:38]) // its channels
		out[34] = 3
		binary.LittleEndian.PutUint32(out[36:], sound)
		w.Write(out)
	}))
	defer remote.Close()
	stateDir, uiDir, mediaDir := t.TempDir(), t.TempDir(), t.TempDir()
	lan, _ := json.Marshal(stems.LANState{Endpoint: remote.URL, Backend: "htdemucs", Realtime: true, RealtimeProtocol: 1, Online: true, Checked: time.Now().UTC()})
	for path, text := range map[string]string{filepath.Join(uiDir, "settings.conf"): "stems_target=lan\n", filepath.Join(stateDir, stems.LANStateName): string(lan)} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Config{AccessToken: "secret-tok", UIDir: uiDir, StateDir: stateDir, MediaRoot: mediaDir, LiveStemsIndexPath: filepath.Join(t.TempDir(), "live-stems-index")}, nil)
	defer s.Close()
	post := func(path, body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:4100"
		r.Header.Set("Authorization", "Bearer secret-tok")
		w := httptest.NewRecorder()
		if s.ServeHTTP(w, r); w.Code != http.StatusOK && w.Code != http.StatusNoContent {
			t.Fatalf("POST %s = %d %s", path, w.Code, w.Body.String())
		}
	}
	post("/api/stems/live/config", `{"enabled":true}`)
	writeSilentWAV(t, filepath.Join(mediaDir, "USB1", "Music", "deck.wav"), 30)
	at := func() float64 { // the second of the song that the Stems are made for
		s.liveStems.mu.Lock()
		defer s.liveStems.mu.Unlock()
		return float64(s.liveStems.feeds[0].lastFrame) / 44100
	}
	report := func(position float64) {
		post("/v1/enginex/decks", fmt.Sprintf(`[{"deck":1,"playing":true,"net":"net://unit/USB1/Music/deck.wav","sampleRate":44100,"totalFrames":1323000,"frame":%d,"positionMs":%g,"at":%d}]`,
			int64(position*44.1), position, time.Now().UnixMilli()))
	}
	report(1000)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) { // the song is opened in the background
		if report(1100); at() == 1.1 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the song never came in: %v s", at())
		}
	}
	// alive is a sign of life `ago` after the report, from a deck at that pitch.
	alive := func(ago time.Duration, pitch float64, playing bool) (before, after deckState) {
		s.shadow.mu.Lock()
		s.shadow.own[0].At, s.shadow.own[0].Pitch, s.shadow.own[0].Playing = time.Now().Add(-ago).UnixMilli(), pitch, playing
		s.shadow.ownAt, before = time.Now(), s.shadow.own[0]
		s.shadow.mu.Unlock()
		post("/v1/enginex/decks/alive", "")
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		return before, s.shadow.own[0]
	}
	for _, c := range []struct {
		ago     time.Duration
		pitch   float64
		playing bool
		want    float64
	}{{5 * time.Second, 0, true, 6.1}, {8 * time.Second, 10, true, 9.9}, {9 * time.Second, 0, false, 1.1}} {
		before, after := alive(c.ago, c.pitch, c.playing)
		if got := at(); got < c.want-0.01 || got > c.want+2 { // later by what the call itself took
			t.Errorf("%v after a report at 1.1 s, pitch %+g, playing %v: Stems for %.2f s, want %.2f", c.ago, c.pitch, c.playing, got, c.want)
		}
		if after.PositionMS != 1100 || after.At != before.At || after.Frame != before.Frame {
			t.Errorf("the report itself was moved: %v ms at %d, frame %d", after.PositionMS, after.At-before.At, after.Frame)
		}
	}
}

func TestLiveStemsLoopOfADeck(t *testing.T) {
	status := func(n int) *int { return &n }
	for _, c := range []struct {
		d    deckState
		want stems.FrameRange
	}{
		{deckState{}, stems.FrameRange{}},
		{deckState{Loop: true, LoopIn: 1000, LoopOut: 3000}, stems.FrameRange{StartFrame: 44100, EndFrame: 132300}},
		{deckState{Loop: true, LoopIn: 0, LoopOut: 500, LoopStatus: status(3)}, stems.FrameRange{StartFrame: 0, EndFrame: 22050}},
		{deckState{Loop: true}, stems.FrameRange{}},                                                                             // a page that does not know where it lies
		{deckState{LoopIn: 1000, LoopOut: 3000, LoopStatus: status(3)}, stems.FrameRange{}},                                     // left: its ends stay to be seen
		{deckState{LoopIn: 1000, LoopStatus: status(1)}, stems.FrameRange{StartFrame: 44100}},                                   // IN is pressed
		{deckState{LoopIn: 1000, LoopOut: 900, Loop: true, LoopStatus: status(3)}, stems.FrameRange{}},                          // no loop at all
		{deckState{LoopStatus: status(1)}, stems.FrameRange{}},                                                                  // IN at the very beginning: nothing to keep
		{deckState{Loop: true, LoopIn: 16655.578, LoopOut: 24222.766}, stems.FrameRange{StartFrame: 734511, EndFrame: 1068224}}, // to the frame
	} {
		if got := liveStemsLoop(c.d, 44100); got != c.want {
			t.Errorf("%+v: %+v, want %+v", c.d, got, c.want)
		}
	}
}
