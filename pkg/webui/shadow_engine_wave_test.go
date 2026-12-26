package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

const (
	hookPID   = 4242 // the Engine whose hook shares its waveforms
	waveSec   = 40   // the test song
	waveRate  = testaudio.Rate
	waveFrame = waveRate / 105
)

// hookDir stands for the hook's directory: Engine runs and shares its waveforms.
type hookDir struct {
	t    *testing.T
	dir  string
	jobs int
}

func newHookDir(t *testing.T) *hookDir {
	t.Helper()
	h := &hookDir{t: t, dir: t.TempDir()}
	oldDir, oldAlive := engineWaveDir, engineAlive
	engineWaveDir, engineAlive = h.dir, func(pid int) bool { return pid == hookPID }
	t.Cleanup(func() { engineWaveDir, engineAlive = oldDir, oldAlive })
	h.put("engine", []byte(strconv.Itoa(hookPID)+"\n"))
	return h
}

func (h *hookDir) put(name string, b []byte) string {
	h.t.Helper()
	p := filepath.Join(h.dir, name)
	if err := os.WriteFile(p+".part", b, 0o644); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Rename(p+".part", p); err != nil {
		h.t.Fatal(err)
	}
	return p
}

// begin: Engine's job is at song, until end.
func (h *hookDir) begin(song string) (end func()) {
	h.jobs++
	p := h.put(fmt.Sprintf("%016x-%d.job", fnvSum(song), h.jobs), []byte(fmt.Sprintf("%d\n%s", hookPID, song)))
	return func() { os.Remove(p) }
}

type hookWave struct {
	frames, blocks, step int32
	size, mtime          int64
	peaks                [3]float32
	entry                func(i int) [6]byte
}

func songWave(song string) hookWave {
	w := hookWave{frames: waveFrame, blocks: waveSec * 105, step: 1, peaks: [3]float32{0.5, 0.4, 0.2}, entry: testEntry}
	if st, err := os.Stat(song); err == nil {
		w.size, w.mtime = st.Size(), st.ModTime().UnixNano()
	}
	return w
}

func testEntry(i int) [6]byte {
	return [6]byte{byte(i), byte(i / 2), byte(i / 3), byte(255 - i%256), 128, 7}
}

func (h *hookDir) wave(song string, w hookWave) {
	var b bytes.Buffer
	entries := (w.blocks + w.step - 1) / w.step
	b.WriteString("EXWAVE1\x00")
	binary.Write(&b, binary.LittleEndian, []int32{w.frames, w.blocks, w.step, entries, int32(len(song)), 3}) // three blocks at the end Engine never reached
	binary.Write(&b, binary.LittleEndian, []int64{w.size, w.mtime})
	binary.Write(&b, binary.LittleEndian, w.peaks)
	b.WriteString(song)
	for i := range int(entries) {
		e := w.entry(i)
		b.Write(e[:])
	}
	h.put(fmt.Sprintf("%016x.wave", fnvSum(song)), b.Bytes())
}

// waveSource is a player whose deck 1 has just loaded a song that nobody has analysed: no library has a row of it.
func waveSource(t *testing.T) (*Server, deckState, *httptest.Server) {
	t.Helper()
	a := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	t.Cleanup(func() { a.Close() })
	song := filepath.Join(t.TempDir(), "new song.wav")
	if err := os.WriteFile(song, testaudio.WAV(testaudio.Song(waveSec)), 0o600); err != nil {
		t.Fatal(err)
	}
	d := deckState{Deck: 1, Key: "0123456789abcdef-aabbccddeeff", Path: song, Net: "net://a/x/new song.wav", rawNet: "net://a/x/new song.wav", Title: "New Song", Artist: "Somebody", SampleRate: waveRate,
		TotalFrames: waveRate * waveSec, DurationMS: waveSec * 1000, Analysed: new(false), loadedAt: time.Now()}
	a.shadow.own = []deckState{d}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return a, d, srv
}

func receiverOf(t *testing.T, srv *httptest.Server) *Server {
	t.Helper()
	b := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	t.Cleanup(func() { b.Close() })
	u, _ := url.Parse(srv.URL)
	b.shadow.peerPort, _ = strconv.Atoi(u.Port())
	return b
}

func lookFor(t *testing.T, b *Server, d deckState, what string, within time.Duration, ok func(deckState, *shadowDisplayEntry) bool) (deckState, *shadowDisplayEntry) {
	t.Helper()
	for deadline := time.Now().Add(within); ; time.Sleep(10 * time.Millisecond) {
		out, e := b.peerDisplayDeck(peerDeck{deckState: d, ip: "127.0.0.1", at: time.Now()}, 1, time.Now())
		if ok(out, e) {
			return out, e
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s; deck %+v", what, within, out)
		}
	}
}

func sent(d deckState) deckState { // what a peer hears of a deck
	d.Path, d.rawNet = "", ""
	return d
}

func readsItself(a *Server) bool {
	a.shadow.sourceDisplay.mu.Lock()
	defer a.shadow.sourceDisplay.mu.Unlock()
	for _, e := range a.shadow.sourceDisplay.entries {
		if e.queued || e.working || e.asset.Waveform != nil {
			return true
		}
	}
	return a.shadow.sourceDisplay.running
}

// A song nobody has analysed: the linked player has the source Engine's own waveform as soon as that is finished, and the
// source does not read the file a second time.
func TestShadowHasEnginesOwnWaveformAtOnce(t *testing.T) {
	h := newHookDir(t)
	a, d, srv := waveSource(t)
	b := receiverOf(t, srv)
	end := h.begin(d.Path)
	_, e := lookFor(t, b, sent(d), "the song without its waveform", 2*time.Second, func(_ deckState, e *shadowDisplayEntry) bool { return e != nil })
	if e.asset.Title != "New Song" || !e.asset.DetailPending || e.asset.Waveform != nil {
		t.Fatalf("while Engine is at it: %+v", e.asset)
	}
	time.Sleep(engineWaveGrace + 200*time.Millisecond) // a long song: Engine is still at it
	if readsItself(a) {
		t.Fatal("the source reads the file although Engine is at its waveform")
	}
	h.wave(d.Path, songWave(d.Path))
	end()
	began := time.Now()
	out, e := lookFor(t, b, sent(d), "Engine's waveform", time.Second, func(d deckState, _ *shadowDisplayEntry) bool { return d.DisplayDetail })
	t.Logf("there %s after Engine had finished it", time.Since(began).Round(time.Millisecond))
	if len(e.wave) != 0 || len(e.overview) != 0 || len(e.styled) != 0 {
		t.Fatal("pictures nobody asked for were drawn while the lane waited for the answer")
	}
	w := e.asset.Engine
	if w == nil || out.DisplayTiles != 0 || len(w.Bands) != 3*105*waveSec || w.SamplesPerBin != waveFrame || w.RGB || len(e.tiles) != 3 || e.tilesReady != 3 {
		t.Fatalf("the waveform: %+v, %d of %d pictures", out, e.tilesReady, len(e.tiles))
	}
	for i := range 105 * waveSec {
		if v := testEntry(i); !bytes.Equal(w.Bands[3*i:3*i+3], v[:3]) || !bytes.Equal(w.Colors[3*i:3*i+3], v[3:]) {
			t.Fatalf("entry %d is not Engine's", i)
		}
	}
	if readsItself(a) {
		t.Fatal("the source read the file")
	}
	// Its analysis comes: another grid, the same picture, also when the file has made room for newer songs.
	os.Remove(filepath.Join(h.dir, fmt.Sprintf("%016x.wave", fnvSum(d.Path))))
	pictures := func() string {
		r := httptest.NewRequest("GET", "/v1/enginex/shadow/display?deck=1&key="+url.QueryEscape(displayTrackKey(peerDeck{deckState: sent(d), ip: "127.0.0.1"})), nil)
		b.shadow.mu.Lock()
		b.shadow.peerDecks = map[int]peerDeck{1: {deckState: sent(d), ip: "127.0.0.1", at: time.Now()}}
		b.shadow.mu.Unlock()
		w := httptest.NewRecorder()
		b.shadowDisplayGet(w, r)
		var v struct {
			WaveformTiles []string
			Detail        bool
		}
		if json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 || !v.Detail || len(v.WaveformTiles) != 3 {
			t.Fatalf("what the screen gets: %d %s", w.Code, w.Body)
		}
		return strings.Join(v.WaveformTiles, " ")
	}
	oldRole := fourDeckRolePath
	fourDeckRolePath = filepath.Join(t.TempDir(), "role")
	t.Cleanup(func() { fourDeckRolePath = oldRole })
	os.WriteFile(fourDeckRolePath, []byte("24"), 0o600)
	ui := b.loadUI()
	ui.FourDeckWaveform, ui.FourDeckRole, ui.ShadowMode = true, "24", "engine"
	if err := b.saveUI(ui); err != nil {
		t.Fatal(err)
	}
	before := pictures()
	d.GridGen = "0123456789abcdef"
	if _, e = lookFor(t, b, sent(d), "the waveform again", time.Second, func(d deckState, _ *shadowDisplayEntry) bool { return d.DisplayDetail }); e.asset.Engine == nil {
		t.Fatal("another picture after the analysis")
	}
	// Engine there makes ready to load the copy: the lane keeps the very pictures it has (the same addresses, nothing is loaded again).
	d.Analysed, d.PerfGen = new(true), "fedcba9876543210"
	a.shadow.sourceDisplay.mu.Lock() // the analysis is in the source's library now
	row := a.shadow.sourceDisplay.entries[stableTrackKey(d.Key)]
	analysed := *row.asset
	analysed.provisional, analysed.DetailPending = false, false
	row.asset, row.req = &analysed, d.Key+"\x00"+d.GridGen
	a.shadow.sourceDisplay.mu.Unlock()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p := peerDeck{deckState: sent(d), ip: "127.0.0.1", at: time.Now(), few: true}
		if p.head = displayHead(p); !p.head {
			t.Fatal("not the state meant here")
		}
		if e := b.ensureShadowDisplay(p, time.Now()); e != nil {
			if e.asset.Engine == nil || e.tilesReady != 3 {
				t.Fatalf("the lane loses its waveform: %+v", e.asset)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never")
		}
	}
	if after := pictures(); after != before || !strings.Contains(before, "?wave=") {
		t.Fatalf("other addresses:\n%s\n%s", before, after)
	}
	w2 := httptest.NewRecorder()
	for _, q := range []string{"", "&overview=1", "&tile=1"} { // without a palette, as an older screen asks: drawn then
		r := httptest.NewRecorder()
		b.shadowWaveformGet(r, httptest.NewRequest("GET", strings.Split(strings.Fields(before)[0], "&")[0]+q, nil))
		if r.Code != 200 || !strings.HasPrefix(r.Body.String(), "\x89PNG") {
			t.Fatalf("the picture %q without a palette: %d", q, r.Code)
		}
	}
	b.shadowWaveformGet(w2, httptest.NewRequest("GET", strings.Fields(before)[2]+"&rgb=0&low=126bfd&mid=01e771&high=ffffff&saturation=1&brightAmp=1&brightGain=1&brightFloor=0", nil))
	if img, err := png.Decode(w2.Body); w2.Code != 200 || err != nil || img.Bounds().Dx() != 105*waveSec-2*2048 {
		t.Fatalf("a picture by its address: %d %v", w2.Code, err)
	}
}

// The copy of a song gets the source's blocks with it, for the hook: as the source's hook wrote them.
func TestCopyBringsTheSourcesBlocks(t *testing.T) {
	h := newHookDir(t)
	a, d, srv := waveSource(t)
	b := receiverOf(t, srv)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	p := peerDeck{deckState: sent(d), ip: "127.0.0.1", at: time.Now()}
	a.shadow.own[0].loadedAt = time.Now().Add(-time.Minute)
	if f := b.fetchCopyWave(t.Context(), p, port); f != nil {
		t.Fatal("a file from nowhere")
	}
	h.wave(d.Path, songWave(d.Path))
	f := b.fetchCopyWave(t.Context(), p, port)
	if len(f) != engineWaveHead+6*105*waveSec || string(f[:8]) != engineWaveMagic || binary.LittleEndian.Uint32(f[24:]) != 0 || !bytes.Equal(f[8:24], binaryInts(waveFrame, waveSec*105, 1, waveSec*105)) {
		t.Fatalf("%d bytes", len(f))
	}
	if n := binary.LittleEndian.Uint32(f[28:]); n != 3 {
		t.Fatalf("the copy's Engine is told of %d blocks at the end that nobody has done, not of 3", n)
	}
	for i := range 105 * waveSec {
		if v := testEntry(i); !bytes.Equal(f[engineWaveHead+6*i:][:6], v[:]) {
			t.Fatalf("entry %d", i)
		}
	}
	if bytes.Contains(f, []byte(filepath.Dir(d.Path))) {
		t.Fatal("the song's place on the source's disk goes over the network")
	}
}

func binaryInts(v ...int32) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, v)
	return b.Bytes()
}

func askSource(t *testing.T, a *Server, d deckState, q string) (v shadowDisplayAsset, raw string) {
	t.Helper()
	r := httptest.NewRequest("GET", "/peer/decks/1/display?key="+d.Key+q, nil)
	r.SetPathValue("n", "1")
	w := httptest.NewRecorder()
	a.peerDisplayGet(w, r)
	if w.Code != 200 {
		t.Fatalf("display%s: %d %s", q, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v, w.Body.String()
}

// A receiver of an older build gets what it always got, also beside a new one that has Engine's.
func TestOlderReceiverKeepsTheEnvelope(t *testing.T) {
	h := newHookDir(t)
	a, d, _ := waveSource(t)
	h.wave(d.Path, songWave(d.Path))
	if v, _ := askSource(t, a, d, "&part=1&engine=1"); v.Engine == nil || v.DetailPending || !v.Detail || v.Waveform != nil {
		t.Fatalf("a new receiver: %+v", v)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		v, raw := askSource(t, a, d, "&part=1")
		if strings.Contains(raw, "engineWave") {
			t.Fatal("an older receiver is told of Engine's waveform")
		}
		if !v.DetailPending {
			if v.DetailSource != "source-envelope" || v.Waveform == nil || len(v.Waveform.Bands) != 3*105*waveSec {
				t.Fatalf("an older receiver: source %q", v.DetailSource)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("an older receiver never gets its waveform")
		}
	}
	if v, _ := askSource(t, a, d, "&part=1&engine=1"); v.Engine == nil || v.Waveform != nil {
		t.Fatalf("a new receiver beside it: %+v", v)
	}
}

// An older source knows nothing of Engine's waveform: its envelope is drawn as ever.
func TestOlderSourceIsDrawnAsBefore(t *testing.T) {
	bands := bytes.Repeat([]byte{200, 100, 50, 90, 60, 30}, waveSec*105/2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/display") {
			http.NotFound(w, r)
			return
		}
		v := provisionalDisplay(deckState{Analysed: new(false), SampleRate: waveRate, TotalFrames: waveRate * waveSec})
		v.Version, v.Key, v.Detail, v.DetailSource = 1, r.URL.Query().Get("key"), true, "source-envelope"
		v.Waveform = &enginedb.DisplayWave{Bands: bands, SamplesPerBin: waveFrame}
		json.NewEncoder(w).Encode(v)
	}))
	defer srv.Close()
	b := receiverOf(t, srv)
	d := deckState{Deck: 1, Key: "0123456789abcdef-aabbccddeeff", DurationMS: waveSec * 1000}
	_, e := lookFor(t, b, d, "the envelope", 2*time.Second, func(d deckState, _ *shadowDisplayEntry) bool { return d.DisplayDetail })
	want, _ := renderShadowWave(enginedb.DisplayWave{Bands: bands}, 2048, 128)
	if e.asset.Engine != nil || !bytes.Equal(e.wave, want) {
		t.Fatal("the envelope is drawn in another way")
	}
}

// The source reads the file itself when it is clear that nothing comes from Engine, and only then.
func TestSourceReadsTheFileWhenEngineSharesNothing(t *testing.T) {
	pending := func(a *Server, d deckState) (engine bool) {
		v, _ := askSource(t, a, d, "&part=1&engine=1")
		return v.DetailPending && v.DetailSource == "engine"
	}
	t.Run("an Engine without the hook's file", func(t *testing.T) {
		h := newHookDir(t)
		os.Remove(filepath.Join(h.dir, "engine"))
		a, d, _ := waveSource(t)
		if pending(a, d) || !readsItself(a) {
			t.Fatal("waits for a waveform that never comes")
		}
	})
	t.Run("an Engine that is gone", func(t *testing.T) {
		h := newHookDir(t)
		a, d, _ := waveSource(t)
		h.begin(d.Path)
		engineAlive = func(int) bool { return false }
		if pending(a, d) || !readsItself(a) {
			t.Fatal("waits for an Engine that is gone")
		}
	})
	t.Run("a job that was broken off", func(t *testing.T) {
		h := newHookDir(t)
		a, d, _ := waveSource(t)
		end := h.begin(d.Path)
		if !pending(a, d) || readsItself(a) {
			t.Fatal("reads the file beside Engine")
		}
		end()
		if !pending(a, d) || readsItself(a) {
			t.Fatal("gives up at once: the next job is about to begin")
		}
		time.Sleep(engineWaveGrace + 50*time.Millisecond)
		if pending(a, d) || !readsItself(a) {
			t.Fatal("still waits")
		}
		// Engine's comes after all: our own reading ends for it.
		h.wave(d.Path, songWave(d.Path))
		if v, _ := askSource(t, a, d, "&engine=1"); v.Engine == nil {
			t.Fatal("Engine's waveform is left lying")
		}
		for deadline := time.Now().Add(2 * time.Second); readsItself(a); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the source goes on reading the file")
			}
		}
	})
	t.Run("a song loaded long ago", func(t *testing.T) {
		newHookDir(t)
		a, d, _ := waveSource(t)
		a.shadow.own[0].loadedAt = time.Now().Add(-time.Minute)
		if pending(a, d) || !readsItself(a) {
			t.Fatal("waits for a job that ran long ago")
		}
	})
}

// The right song's picture, never another one's, never of a file that has changed, never a damaged one.
func TestOnlyTheRightSongsWaveform(t *testing.T) {
	h := newHookDir(t)
	_, d, _ := waveSource(t)
	other := filepath.Join(t.TempDir(), "other.wav")
	os.WriteFile(other, []byte("x"), 0o600)
	h.wave(other, songWave(other))
	if w, state := lookEngineWave(d, waveRate); w != nil || state != engineWaveSoon {
		t.Fatalf("another song's: %v %d", w != nil, state)
	}
	h.begin(other)
	if _, state := lookEngineWave(d, waveRate); state != engineWaveSoon {
		t.Fatalf("another song's job: %d", state)
	}
	changed := songWave(d.Path)
	changed.mtime++
	h.wave(d.Path, changed)
	if w, _ := lookEngineWave(d, waveRate); w != nil {
		t.Fatal("the waveform of the file that was here before")
	}
	h.wave(d.Path, songWave(d.Path))
	if w, state := lookEngineWave(d, waveRate); w == nil || state != engineWaveThere {
		t.Fatal("the right one")
	}
	link := filepath.Join(t.TempDir(), "link.wav")
	if err := os.Symlink(d.Path, link); err != nil {
		t.Fatal(err)
	}
	if w, _ := lookEngineWave(deckState{Path: link}, waveRate); w == nil {
		t.Fatal("the same file by another name")
	}
	name := filepath.Join(h.dir, fmt.Sprintf("%016x.wave", fnvSum(d.Path)))
	whole, _ := os.ReadFile(name)
	for _, n := range []int{0, 7, 40, engineWaveHead, engineWaveHead + 5, len(whole) - 1} {
		os.WriteFile(name, whole[:n], 0o600)
		if w, _ := lookEngineWave(d, waveRate); w != nil {
			t.Fatalf("a file that ends after %d bytes", n)
		}
	}
	for at := 8; at < 32; at += 4 { // each number of the head
		for _, v := range []uint32{0, 0xffffffff, 1 << 30} {
			bad := bytes.Clone(whole)
			binary.LittleEndian.PutUint32(bad[at:], v)
			os.WriteFile(name, bad, 0o600)
			if w, _ := lookEngineWave(d, waveRate); w != nil && at != 28 { // the last one means nothing yet
				t.Fatalf("a head with %d at %d", v, at)
			}
		}
	}
	// Another length than the deck's song: the source does not hand it on.
	a, d2, _ := waveSource(t)
	short := songWave(d2.Path)
	short.blocks -= 40
	h.wave(d2.Path, short)
	if v, _ := askSource(t, a, d2, "&engine=1"); v.Engine != nil || !readsItself(a) {
		t.Fatal("a waveform of another length")
	}
}

// The song is on this player's own drive, or on a third one's, and the peer plays it over Engine Link: the picture is with the player.
func TestEnginesWaveformOfASongOnAnotherDrive(t *testing.T) {
	h := newHookDir(t)
	a, d, srv := waveSource(t)
	a.shadow.own[0].Path, a.shadow.own[0].Key = "", ""
	b := receiverOf(t, srv)
	p := peerDeck{deckState: sent(d), ip: "127.0.0.1", at: time.Now()}
	p.Key, p.local = "local-1", d.Path
	fetch := func(p peerDeck) *shadowDisplayEntry {
		t.Helper()
		slot := &shadowDisplayEntry{}
		b.shadow.display.mu.Lock()
		if e := b.shadow.display.entries["x"]; e != nil {
			slot = e
		}
		b.shadow.display.entries = map[string]*shadowDisplayEntry{"x": slot}
		b.shadow.display.mu.Unlock()
		b.fetchShadowDisplay(p, "x", slot)
		b.shadow.display.mu.Lock()
		defer b.shadow.display.mu.Unlock()
		return b.shadow.display.entries["x"]
	}
	end := h.begin(d.Net)
	for _, where := range []string{"this player's drive", "a third player's drive"} {
		if where != "this player's drive" {
			b.shadow.display.entries = nil
			p.local, p.netHostIP, p.Key = "", "127.0.0.1", fmt.Sprintf("net-%x", fnvSum(p.Net))
			end = h.begin(d.Net)
			os.Remove(filepath.Join(h.dir, fmt.Sprintf("%016x.wave", fnvSum(d.Net))))
		}
		if e := fetch(p); e.asset == nil || !e.asset.DetailPending || e.asset.DetailSource != "engine" || readsItself(b) {
			t.Fatalf("%s: while the player's Engine is at it: %+v", where, e.asset)
		}
		w := songWave("")
		h.wave(d.Net, w)
		end()
		if e := fetch(p); e.asset == nil || e.asset.Engine == nil || e.asset.DetailPending || len(e.tiles) != 3 || readsItself(b) {
			t.Fatalf("%s: %+v", where, e.asset)
		}
	}
	// Nobody else is told: the deck has to have the song.
	for _, q := range []string{"net=net://a/x/other.wav", "net=", ""} {
		r := httptest.NewRequest("GET", "/peer/decks/1/wave?"+q, nil)
		r.SetPathValue("n", "1")
		w := httptest.NewRecorder()
		if a.peerWaveGet(w, r); w.Code != http.StatusConflict {
			t.Fatalf("%q: %d", q, w.Code)
		}
	}
}

// Heights and strengths are Engine's; the RGB style's blocks come three to a dot and are halved.
func TestEngineWaveOfTheRGBStyle(t *testing.T) {
	h := newHookDir(t)
	_, d, _ := waveSource(t)
	w := songWave(d.Path)
	w.frames, w.blocks = waveRate/315, waveSec*315
	w.entry = func(i int) [6]byte { return [6]byte{byte(100 + i%2*50), 40, 20, 10, 20, 30} }
	h.wave(d.Path, w)
	got, _ := lookEngineWave(d, waveRate)
	if got == nil || !got.RGB || got.SamplesPerBin != 2*(waveRate/315) || len(got.Bands) != 3*waveSec*315/2 || !got.valid(waveRate, waveSec*1000) {
		t.Fatalf("%+v", got)
	}
	if !bytes.Equal(got.Bands[:3], []byte{125, 40, 20}) || !bytes.Equal(got.Colors[:3], []byte{10, 20, 30}) {
		t.Fatal(got.Bands[:3], got.Colors[:3])
	}
	// An hour's mix: as many as a receiver draws.
	long := &engineWaveFile{head: [6]int32{waveFrame, 378000, 3, 126000, 0, 0}}
	if v := long.wave(bytes.NewReader(bytes.Repeat([]byte{9, 8, 7, 6, 5, 4}, 126000)), waveRate); v == nil || len(v.Bands) != 3*63000 || v.SamplesPerBin != 6*waveFrame || !v.valid(waveRate, 3600000) || v.Bands[1] != 8 || v.Colors[3*62999+2] != 4 {
		t.Fatal("an hour's mix")
	}
	// A player with another style than the source's: how loud a band is, against how loud it is beside its peak, and back.
	w = songWave(d.Path)
	w.entry = func(int) [6]byte { return [6]byte{200, 100, 50, 200, 100, 50} }
	w.peaks = [3]float32{0.4, 0.3, 0.1}
	h.wave(d.Path, w)
	got, _ = lookEngineWave(d, waveRate)
	loud, _ := got.bandsFor(0, 2, true)
	if !bytes.Equal(loud, []byte{100, 38, 6, 100, 38, 6}) { // 200*0.4/0.8, 100*0.3/0.8, 50*0.1/0.8
		t.Fatal(loud)
	}
	back := &engineWave{Bands: loud, Colors: loud, RGB: true, Peaks: got.Peaks}
	if b, _ := back.bandsFor(0, 1, false); !bytes.Equal(b, []byte{200, 101, 48}) {
		t.Fatal(b)
	}
	if b, _ := got.bandsFor(1, 2, false); !bytes.Equal(b, []byte{200, 100, 50}) {
		t.Fatal(b)
	}
	quiet := &engineWave{Bands: []byte{9, 9, 9}, Colors: []byte{9, 9, 9}, RGB: true}
	if b, _ := quiet.bandsFor(0, 1, false); !bytes.Equal(b, []byte{0, 0, 0}) {
		t.Fatal(b)
	}
}

func TestEngineWaveIsDrawnAsEngineDrawsIt(t *testing.T) {
	stock := shadowWaveStyle{Dim: 1, Saturation: 1.612, BrightAmp: 0.473, BrightGain: 2.405, BrightFloor: 0.197,
		Fade:   [3]color.NRGBA{{0x07, 0x59, 0xd5, 0x80}, {0x08, 0xf3, 0x02, 0x99}, {0xff, 0xff, 0xff, 0x73}},
		Colors: [3]color.NRGBA{{0x12, 0x6b, 0xfd, 0xf2}, {0x01, 0xe7, 0x71, 0xe6}, {0xff, 0xff, 0xff, 0xf2}}}
	draw := func(bands, colors []byte, rgb bool, style shadowWaveStyle) func(x, up int) color.NRGBA {
		t.Helper()
		w := &engineWave{Bands: bands, Colors: colors, RGB: rgb, Peaks: [3]float64{1, 1, 1}}
		style.RGB = rgb
		b, err := w.render(0, len(bands)/3, len(bands)/3, style)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Dy() != engineWaveHeight {
			t.Fatal(err, img.Bounds())
		}
		return func(x, up int) color.NRGBA {
			c := color.NRGBAModel.Convert(img.At(x, engineWaveHeight/2-1-up)).(color.NRGBA)
			if below := color.NRGBAModel.Convert(img.At(x, engineWaveHeight/2+up)).(color.NRGBA); below != c {
				t.Fatalf("not mirrored at %d, %d", x, up)
			}
			return c
		}
	}
	near := func(what string, got, want color.NRGBA) {
		t.Helper()
		for _, d := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B), int(got.A) - int(want.A)} {
			if math.Abs(float64(d)) > 3 {
				t.Fatalf("%s: %v, want %v", what, got, want)
			}
		}
	}
	three := func(v ...byte) (out []byte) { // three blocks of each
		for ; len(v) > 0; v = v[3:] {
			out = append(out, bytes.Repeat(v[:3], 3)...)
		}
		return out
	}
	at := draw(three(255, 0, 0, 128, 0, 0, 128, 0, 0, 0, 0, 0), three(255, 0, 0, 0, 0, 0, 255, 0, 0, 0, 0, 0), false, stock)
	near("low at full height and strength", at(1, 60), stock.Colors[0])
	near("low at half height, faded", at(4, 28), stock.Fade[0])
	near("above it", at(4, 35), color.NRGBA{})
	near("low at half height, full strength", at(7, 28), stock.Colors[0])
	near("silence", at(10, 3), color.NRGBA{})
	// A step from full height to half of it is a slope over the blocks beside it, not a stair.
	if top, foot := at(2, 45), at(3, 45); top.A < foot.A || top.A >= stock.Colors[0].A || foot.A == 0 {
		t.Fatalf("a stair: %v, %v", top, foot)
	}
	// The bands are not added up: the high band at its own height, over the others.
	at = draw([]byte{255, 255, 255}, []byte{255, 255, 255}, false, stock)
	if c := at(0, 62); c.R < 230 || c.G < 230 || c.B < 230 {
		t.Fatalf("the high band over the others: %v", c)
	}
	// How high each band goes, as measured on Engine's own screen with painted blocks: the block's height, the mid band's, the high one's.
	for _, m := range [][3]float64{{0.15, 0.082, 0.038}, {0.25, 0.153, 0.078}, {0.35, 0.227, 0.130}, {0.45, 0.317, 0.200}, {0.55, 0.420, 0.290}, {0.65, 0.537, 0.412}, {0.75, 0.670, 0.577}, {0.85, 0.828, 0.793}, {0.95, 1, 1}} {
		got := engineBandHeights([3]float64{m[0], m[0], m[0]})
		if got[0] != m[0] || math.Abs(got[1]-m[1]) > 0.008 || math.Abs(got[2]-m[2]) > 0.008 {
			t.Fatalf("a band of %v is drawn %v high, Engine draws %v", m[0], got, m)
		}
	}
	// And the strengths of the colours: the block's, the mid band's, the high one's.
	for _, m := range [][3]float64{{0.1, 0.035, 0.14}, {0.2, 0.09, 0.292}, {0.3, 0.16, 0.455}, {0.4, 0.275, 0.63}, {0.5, 0.463, 0.805}, {0.6, 0.738, 0.99}, {0.7, 1, 1}, {1, 1, 1}} {
		got := engineStrengths([3]float64{m[0], m[0], m[0]})
		if got[0] != m[0] || math.Abs(got[1]-m[1]) > 0.012 || math.Abs(got[2]-m[2]) > 0.012 {
			t.Fatalf("a strength of %v is drawn as %v, Engine has %v", m[0], got, m)
		}
	}
	at = draw(three(0, 128, 0, 0, 0, 128), three(255, 255, 255, 255, 255, 255), false, stock)
	near("mid at half height", at(1, 21), stock.Colors[1])
	near("above it", at(1, 26), color.NRGBA{})
	near("high at half height", at(4, 13), stock.Colors[2])
	near("above it", at(4, 18), color.NRGBA{})
	rgb := stock
	rgb.Colors = [3]color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}
	at = draw(three(128, 0, 0, 60, 60, 0, 0, 0, 0), make([]byte, 27), true, rgb)
	near("a red body, 0.9 of its height", at(1, 26), color.NRGBA{255, 0, 0, 255})
	near("above it", at(1, 31), color.NRGBA{})
	if c := at(4, 20); c.R != c.G || c.R < 100 || c.B != 0 {
		t.Fatalf("low and mid mixed: %v", c)
	}
	// A song in pictures of any length is the song in one: no seam.
	song := &engineWave{Peaks: [3]float64{1, 1, 1}}
	for i := range 300 {
		v := testEntry(i * 7)
		song.Bands, song.Colors = append(song.Bands, v[:3]...), append(song.Colors, v[3:]...)
	}
	decode := func(lo, hi int) *image.NRGBA {
		b, err := song.render(lo, hi, hi-lo, stock)
		if err != nil {
			t.Fatal(err)
		}
		img, _ := png.Decode(bytes.NewReader(b))
		return img.(*image.NRGBA)
	}
	whole := decode(0, 300)
	for _, lo := range []int{0, 100, 200} {
		part := decode(lo, lo+100)
		for y := range engineWaveHeight {
			if !bytes.Equal(part.Pix[y*part.Stride:][:400], whole.Pix[y*whole.Stride+4*lo:][:400]) {
				t.Fatalf("a seam at entry %d", lo)
			}
		}
	}
	if _, err := (&engineWave{}).render(0, 1, 1, stock); err == nil {
		t.Fatal("a picture of nothing")
	}
}

// The song is unloaded while the source holds a receiver's request: the request ends.
func TestWaitingForEnginesWaveformEndsWithTheSong(t *testing.T) {
	h := newHookDir(t)
	a, d, _ := waveSource(t)
	h.begin(d.Path)
	go func() {
		time.Sleep(200 * time.Millisecond)
		a.shadow.mu.Lock()
		a.shadow.own = nil
		a.shadow.mu.Unlock()
	}()
	began := time.Now()
	v, err := a.sourceDisplayEngine(context.Background(), d, d.Key, "", true)
	if took := time.Since(began); err != nil || !v.DetailPending || took > time.Second {
		t.Fatalf("%v after %s", err, took)
	}
}

// Engine's timeline of an AAC file begins at the coder's priming: its blocks do too, and the lane puts them there.
func TestEngineWaveOfAnAACFileBeginsWithItsPriming(t *testing.T) {
	h := newHookDir(t)
	a, d, srv := waveSource(t)
	song := filepath.Join(t.TempDir(), "song.m4a")
	if err := os.WriteFile(song, aacWithEditList(1024), 0o600); err != nil {
		t.Fatal(err)
	}
	d.Path = song
	a.shadow.own[0].Path = song
	h.wave(song, songWave(song))
	b := receiverOf(t, srv)
	_, e := lookFor(t, b, sent(d), "Engine's waveform", 2*time.Second, func(d deckState, _ *shadowDisplayEntry) bool { return d.DisplayDetail })
	if e.asset.Engine.Start != -1024 {
		t.Fatalf("begins at %v", e.asset.Engine.Start)
	}
	for name, b := range map[string][]byte{"gone.m4a": nil, "alac.m4a": testfixture.ALAC(44100, 4410, 16), "song.wav": testaudio.WAV(testaudio.Song(1))} {
		p := filepath.Join(t.TempDir(), name)
		if b != nil {
			os.WriteFile(p, b, 0o600)
		}
		if at := engineWaveStart(p); at != 0 {
			t.Fatalf("%s begins at %v", name, at)
		}
	}
	if (&engineWave{Bands: make([]byte, 6), Colors: make([]byte, 6), SamplesPerBin: 420, Start: 1e6}).valid(44100, 19) {
		t.Fatal("a start far away is taken")
	}
}

// aacWithEditList is the head of an AAC file as ffmpeg writes one: priming samples of the coder before the music, named by an edit list.
func aacWithEditList(priming uint32) []byte {
	box := func(name string, parts ...[]byte) []byte {
		body := bytes.Join(parts, nil)
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(body))), name...), body...)
	}
	u32 := func(v ...uint32) (b []byte) {
		for _, x := range v {
			b = binary.BigEndian.AppendUint32(b, x)
		}
		return b
	}
	mp4a := make([]byte, 28)
	mp4a[17], mp4a[19] = 2, 16
	binary.BigEndian.PutUint32(mp4a[24:], 44100<<16)
	trak := box("trak", box("edts", box("elst", u32(0, 1, 1000, priming, 0x00010000))), box("mdia", box("mdhd", u32(0, 0, 0, 44100, 4410000, 0)),
		box("hdlr", u32(0, 0), []byte("soun"), make([]byte, 12)), box("minf", box("stbl", box("stsd", u32(0, 1), box("mp4a", mp4a))))))
	return append(append(box("ftyp", []byte("M4A \x00\x00\x00\x00")), box("moov", trak)...), box("mdat", make([]byte, 1000))...)
}
