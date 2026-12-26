package webui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The song's length as its analysis writes it may be another than the deck said while it was new. Engine's waveform is refused then, also the
// one the source keeps: the song is drawn from the file as before, and its title, grid and cues do not go with the picture.
func TestSourcesKeptWaveformOfAnotherLength(t *testing.T) {
	h := newHookDir(t)
	a, d, _ := waveSource(t)
	h.wave(d.Path, songWave(d.Path))
	if v, _ := askSource(t, a, d, "&part=1&engine=1"); v.Engine == nil {
		t.Fatalf("Engine's waveform: %+v", v)
	}
	c := &a.shadow.sourceDisplay
	c.mu.Lock()
	row := c.entries[stableTrackKey(d.Key)]
	analysed := *row.asset
	analysed.provisional, analysed.DetailPending, analysed.DurationMS = false, false, waveSec*1000+400
	analysed.Overview.SamplesPerBin = analysed.DurationMS / 1000 * waveRate / float64(len(analysed.Overview.Bands)/3)
	row.asset = &analysed
	c.mu.Unlock()
	v, _ := askSource(t, a, d, "&part=1&engine=1")
	if v.Engine != nil || v.Title != "New Song" {
		t.Fatalf("a picture of another length: %+v", v)
	}
}

// Two loads of one name on another player's drive: the song there was replaced. While Engine is at the new one the old one's picture is not it.
func TestOldWaveformOfAReplacedSongOnAnotherDrive(t *testing.T) {
	h := newHookDir(t)
	a, _, _ := waveSource(t)
	song := "net://b/x/song.mp3"
	a.shadow.own[0].Path, a.shadow.own[0].Key = "", ""
	a.shadow.own[0].Net, a.shadow.own[0].rawNet = song, song
	ask := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/peer/decks/1/wave?net="+song, nil)
		r.SetPathValue("n", "1")
		w := httptest.NewRecorder()
		a.peerWaveGet(w, r)
		return w
	}
	h.wave(song, songWave(song))
	if w := ask(); w.Code != http.StatusOK {
		t.Fatalf("the first load: %d", w.Code)
	}
	end := h.begin(song)
	if w := ask(); w.Code != http.StatusAccepted {
		t.Fatalf("while Engine draws the new one: %d, %d bytes", w.Code, w.Body.Len())
	}
	next := songWave(song)
	next.entry = func(i int) [6]byte { return [6]byte{9, 8, 7, 6, 5, 4} }
	h.wave(song, next)
	end()
	if w := ask(); w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("CQgHCQgH")) {
		t.Fatalf("the new one: %d", w.Code)
	}
}

// The player's Engine has a waveform of another length than the library on the drive says: the lane has the picture that the drive's owner
// makes of the file, as before, and does not stay empty.
func TestPlayersWaveformOfAnotherLength(t *testing.T) {
	h := newHookDir(t)
	a, d, srv := waveSource(t)
	a.shadow.own[0].Path, a.shadow.own[0].Key = "", ""
	b := receiverOf(t, srv)
	p := peerDeck{deckState: sent(d), ip: "127.0.0.1", at: time.Now()}
	p.Key, p.local = "local-1", d.Path
	b.shadow.peerDecks = map[int]peerDeck{1: p}
	b.shadow.peerLocal = map[string]peerLocalFile{p.Net: {key: p.Key, file: d.Path}}
	b.shadow.peerDecks[1] = peerDeck{deckState: deckState{Deck: 1, Net: p.Net}, ip: p.ip, at: time.Now()}
	w := songWave("")
	w.blocks += 105
	h.wave(d.Net, w)
	slot := &shadowDisplayEntry{}
	b.shadow.display.entries = map[string]*shadowDisplayEntry{"x": slot}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		b.fetchShadowDisplay(p, "x", slot)
		b.shadow.display.mu.Lock()
		slot = b.shadow.display.entries["x"]
		b.shadow.display.mu.Unlock()
		if slot.asset != nil && slot.asset.Engine != nil {
			t.Fatal("a picture of another length")
		}
		if slot.asset != nil && slot.asset.DetailSource == "source-envelope" && !slot.asset.DetailPending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the lane stays without a waveform: %+v", slot.asset)
		}
	}
}
