package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// A shadow deck's copy has its source's large waveform beside it, from deck A's stick or from one in this deck, and it goes
// with the copy. The copy does not wait for it.
func TestShadowCopyHasRekordboxsWaveform(t *testing.T) {
	expf := validTestEXPF(128)
	a, b, stick, _ := linkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/peer/decks/1/audio":
				_, _ = w.Write([]byte("AUDIO"))
			case "/peer/decks/1/perf":
				_, _ = w.Write(expf)
			default:
				next.ServeHTTP(w, r)
			}
		})
	})
	want := httptest.NewRecorder()
	a.answerRekordboxFile(want, t.Context(), rbFileWave, rbFileRequest{File: filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))})
	if got := b.fetchShadowWave(t.Context(), netTrack(1)); !bytes.Equal(got, want.Body.Bytes()) {
		t.Fatalf("%d bytes from the source's deck, want %d", len(got), want.Body.Len())
	}
	if got := a.fetchShadowWave(t.Context(), netTrack(1)); !bytes.Equal(got, want.Body.Bytes()) {
		t.Fatalf("%d bytes from this deck's own stick, want %d", len(got), want.Body.Len())
	}
	if b.fetchShadowWave(t.Context(), "streaming://TIDAL/Track/1") != nil || b.fetchShadowWave(t.Context(), "") != nil {
		t.Fatal("a streamed track has none")
	}

	// The whole way: the source deck says what it plays, and this deck brings the copy.
	b.shadow.mu.Lock()
	b.shadowFetchPeer("k", peerDeck{deckState: deckState{Deck: 1, Key: "k", Ext: ".m4a", Name: "Song.m4a", Net: netTrack(1)}, ip: "127.0.0.1"})
	b.shadow.mu.Unlock()
	copied := ""
	for end := time.Now().Add(5 * time.Second); copied == "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		b.shadow.mu.Lock()
		copied = b.shadow.files["k"]
		b.shadow.mu.Unlock()
	}
	var beside []byte
	for end := time.Now().Add(2 * time.Second); beside == nil && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		beside, _ = os.ReadFile(copied + shadowWaveExt)
	}
	if copied == "" || !bytes.Equal(beside, want.Body.Bytes()) {
		t.Fatalf("copy %q has %d bytes of waveform beside it, want %d", copied, len(beside), want.Body.Len())
	}

	local := filepath.Join(t.TempDir(), "peer-1", "Song.mp3")
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	has := func(ext string) bool { _, err := os.Stat(local + ext); return err == nil }
	ready := make(chan []byte, 1)
	ready <- []byte("RBXW1")
	if saveShadowWave(local, ready); !has(shadowWaveExt) || has(shadowWavePart) {
		t.Fatal("the waveform that was there is not beside the copy")
	}
	if removeShadowSidecars(local); has(shadowWaveExt) {
		t.Fatal("the waveform stays behind")
	}
	late := make(chan []byte, 1)
	saveShadowWave(local, late)
	if has(shadowWaveExt) || !has(shadowWavePart) {
		t.Fatal("the hook is not told that the waveform is on its way")
	}
	if err := os.WriteFile(local, nil, 0o600); err != nil { // published
		t.Fatal(err)
	}
	late <- []byte("RBXW1")
	for end := time.Now().Add(5 * time.Second); !has(shadowWaveExt) && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	if !has(shadowWaveExt) || has(shadowWavePart) {
		t.Fatal("the late waveform was not saved")
	}
	none := make(chan []byte, 1)
	none <- nil
	if saveShadowWave(local, none); has(shadowWaveExt) || has(shadowWavePart) {
		t.Fatal("an older source's copy keeps a waveform")
	}
}

// The first copy got no picture. When Engine asks again the same song is on a different deck of the source.
func TestShadowCopyWaveFollowsMovedDeck(t *testing.T) {
	oldWait, oldAgain := copyWaveLoad, copyWaveAgain
	copyWaveLoad, copyWaveAgain = 300*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { copyWaveLoad, copyWaveAgain = oldWait, oldAgain })
	old := peerDeck{deckState: deckState{Deck: 1, Key: "0123456789abcdef-11111111", DurationMS: 1000}, ip: "127.0.0.1"}
	live := peerDeck{deckState: deckState{Deck: 2, Key: "0123456789abcdef-22222222", DurationMS: 1000}, ip: old.ip}
	other := peerDeck{deckState: deckState{Deck: 3, Key: "0123456789abcdef-33333333"}, ip: "10.0.0.99"}
	want := (&engineWaveFile{head: [6]int32{420, 2, 1, 2}}).file(bytes.NewReader(bytes.Repeat([]byte{1, 2, 3, 4, 5, 6}, 2)))
	first := make(chan string, 1)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case first <- r.URL.RequestURI():
		default:
		}
		if r.URL.Path != "/peer/decks/2/wave" || r.URL.Query().Get("key") != live.Key {
			w.WriteHeader(http.StatusConflict)
			return
		}
		_, _ = w.Write(want)
	}))
	t.Cleanup(source.Close)
	s := receiverOf(t, source)
	local := filepath.Join(t.TempDir(), "copy.wav")
	if err := os.WriteFile(local, []byte("synthetic copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.shadow.mu.Lock()
	w := s.shadow.noteCopyWave(local, old, s.shadow.peerPort)
	w.busy = true
	s.shadow.followCopyWaves(other)
	if w.p.ip != old.ip {
		t.Errorf("same track key changed the source address to %s", w.p.ip)
	}
	w.p, w.busy = old, false
	s.shadow.peerDecks = map[int]peerDeck{2: live}
	s.shadow.mu.Unlock()
	body, err := json.Marshal(map[string]string{"file": local})
	if err != nil {
		t.Fatal(err)
	}
	reply := httptest.NewRecorder()
	s.serveShadowCopyWave(reply, httptest.NewRequest(http.MethodPost, ShadowCopyWaveRoute, bytes.NewReader(body)))
	if reply.Code != http.StatusAccepted {
		t.Fatalf("copy waveform status %d", reply.Code)
	}
	select {
	case got := <-first:
		want := "/peer/decks/2/wave?file=1&wait=1&key=" + live.Key
		if got != want {
			t.Errorf("waveform asked the old deck: got %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the copy did not ask its source")
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		s.shadow.mu.Lock()
		busy := w.busy
		s.shadow.mu.Unlock()
		got, err := os.ReadFile(local + shadowWaveExt)
		_, partErr := os.Stat(local + shadowWavePart)
		if !busy && os.IsNotExist(partErr) {
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("the re-asked waveform was not saved: %d bytes, %v", len(got), err)
			}
			break
		}
		if !time.Now().Before(end) {
			t.Fatal("waveform fetch did not finish")
		}
	}
}
