package webui

import (
	"encoding/json"
	"fmt"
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
)

// Engine 5.4.0 keeps a streamed track's address where 5.3.0 had the path of its download, so nobody can say which file
// plays: the linked player showed "No Track Loaded" for the whole track. It shows the deck now as far as the source's
// library row knows the track, asks for no audio, and the source does not search its libraries at every post.
func TestShadowStreamedTrackWithoutAFileShowsOnThePeer(t *testing.T) {
	t.Run("own stick", func(t *testing.T) { streamedTrackWithoutAFile(t, false) })
	// Loaded from the stick in the player that shows it: only that player's library has the row.
	t.Run("the other player's stick", func(t *testing.T) { streamedTrackWithoutAFile(t, true) })
}

func streamedTrackWithoutAFile(t *testing.T, theirStick bool) {
	dataRoot, mediaRoot, recvMedia := t.TempDir(), t.TempDir(), t.TempDir()
	const uri = "streaming://TIDAL/Track/77640617"
	stick := filepath.Join(mediaRoot, "STICK", "Engine Library", "Database2", "m.db")
	if theirStick {
		stick = filepath.Join(recvMedia, "STICK", "Engine Library", "Database2", "m.db")
	}
	writeStreamLibWithTrack(t, stick, uri, uri, "Plain Track", "Mock Artist", 125, 1, 250, 2000)
	execLib(t, stick, `UPDATE Track SET filename = 'Plain Track.flac', isAvailable = 0`)
	download := filepath.Join(dataRoot, "downloads", "TIDAL", strings.Repeat("a", 40)+".flac")
	if err := os.MkdirAll(filepath.Dir(download), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(download, []byte("fLaC"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer src.Close()
	src.shadow.dataRoot, src.shadow.mediaRoot = dataRoot, mediaRoot
	var audio atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/audio") {
			audio.Add(1)
		}
		src.ServeHTTP(w, r)
	}))
	defer web.Close()
	u, _ := url.Parse(web.URL)
	port, _ := strconv.Atoi(u.Port())

	recv := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer recv.Close()
	recv.shadow.dataRoot, recv.shadow.mediaRoot, recv.shadow.peerPort = t.TempDir(), recvMedia, port
	jumps, analysed := 0, false
	step := func(net string) deckState {
		t.Helper()
		jumps++
		body := fmt.Sprintf(`[{"deck":1,"net":%q,"title":"Plain Track","artist":"Mock Artist","bpm":125,"currentBpm":125,"durationMs":396000,"playing":true,"positionMs":%d,"jumps":%d,"analysed":%t}]`, net, 1000*jumps, jumps, analysed)
		resp, err := http.Post(web.URL+"/v1/enginex/decks", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp, err = http.Get(web.URL + "/peer/decks"); err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var said struct{ Decks []deckState }
		if err := json.NewDecoder(resp.Body).Decode(&said); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		recv.shadow.mu.Lock()
		recv.shadow.takePeer("127.0.0.1", said.Decks, now)
		recv.shadow.mu.Unlock()
		for _, d := range recv.shadowComposeMode("auto", "24", now) {
			if d.Deck == 1 {
				return d
			}
		}
		return deckState{}
	}
	d := step(uri)
	if !d.DisplayOnly || d.Key == "" || d.Title != "Plain Track" || d.Path != "" {
		t.Fatalf("the peer's lane of a streamed track without a file: %+v, want it shown by the display renderer", d)
	}
	analysed = true // the lane was there while Engine still worked on the track
	waitFor(t, "the lane's waveform", func() bool { return step(uri).DisplayDetail })
	first := d.Key
	if d = step(uri); d.Loading || d.Key != first || !d.Playing {
		t.Fatalf("the lane went back to loading: %+v", d)
	}
	entry := recv.shadow.display.entries
	recv.shadow.display.mu.Lock()
	shown := false
	for _, e := range entry {
		shown = shown || e.asset != nil && e.asset.Title == "Plain Track" && len(e.asset.Overview.Bands) > 0 && len(e.asset.Beats) > 0
	}
	recv.shadow.display.mu.Unlock()
	if !shown {
		t.Fatal("the lane has no small waveform or no beats from the source's library row")
	}
	if n := audio.Load(); n != 0 {
		t.Fatalf("the peer asked for the audio %d times: there is no file", n)
	}
	// Steady posts do not open the libraries again.
	moved := stick + ".away"
	if err := os.Rename(stick, moved); err != nil {
		t.Fatal(err)
	}
	if d = step(uri); d.Key != first {
		t.Fatalf("a steady post looked the track up again: %+v", d)
	}
	if err := os.Rename(moved, stick); err != nil {
		t.Fatal(err)
	}
	// Ejected: the lane is empty again.
	if d = step(""); d.Key != "" || d.Loading {
		t.Fatalf("an ejected deck still shows: %+v", d)
	}
}
