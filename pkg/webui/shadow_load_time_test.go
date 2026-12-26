package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// The way from a load on one unit to the shadow track on the other (maintainer, 2026-12-22: "shadow tracks sync
// slowly"): every wait of our own on it, one by one. Engine's decode and the network are not in these tests.

// timedPeer is a source that says how far its analysis is, as this build's players do.
type timedPeer struct {
	*httptest.Server
	mu             sync.Mutex
	analysed       bool
	body           []byte
	cutAt          int // break the first audio answer off after this many bytes
	audio, ranges  atomic.Int32
	perf           atomic.Int32
	audioAt        time.Time
	expf, native   []byte
	audioDelay     time.Duration
	rangeRequested string
}

func newTimedPeer(t *testing.T, body []byte) *timedPeer {
	t.Helper()
	p := &timedPeer{body: body, expf: validTestEXPF(128), native: validTestNativeAnalysis(t)}
	modified := time.Now().Add(-time.Hour)
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(shadowPerfFormatsHeader, "expf,native,rgb")
		switch r.URL.Path {
		case "/peer/decks/1/audio":
			n := p.audio.Add(1)
			p.mu.Lock()
			p.audioAt = time.Now()
			cut, delay := p.cutAt, p.audioDelay
			if h := r.Header.Get("Range"); h != "" {
				p.ranges.Add(1)
				p.rangeRequested = h
			}
			p.mu.Unlock()
			time.Sleep(delay)
			if n == 1 && cut > 0 {
				w.Header().Set("Last-Modified", modified.UTC().Format(http.TimeFormat))
				w.Header().Set("Content-Length", strconv.Itoa(len(p.body)))
				_, _ = w.Write(p.body[:cut])
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}
			http.ServeContent(w, r, "", modified, bytes.NewReader(p.body))
		case "/peer/decks/1/perf":
			p.mu.Lock()
			ready := p.analysed
			p.mu.Unlock()
			switch {
			case r.URL.Query().Get("format") == "rgb":
				http.NotFound(w, r)
			case !ready:
				p.perf.Add(1)
				http.Error(w, "analysing", http.StatusServiceUnavailable)
			case r.URL.Query().Get("format") == "native":
				_, _ = w.Write(p.native)
			default:
				_, _ = w.Write(p.expf)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *timedPeer) setAnalysed(v bool) {
	p.mu.Lock()
	p.analysed = v
	p.mu.Unlock()
}

// timedReceiver is this player, with the source's deck 1 as peerDeck fields say.
func timedReceiver(t *testing.T, p *timedPeer) (*Server, func(analysed bool, gen string)) {
	t.Helper()
	s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
	t.Cleanup(func() { s.Close() })
	t.Cleanup(p.CloseClientConnections)
	u, _ := url.Parse(p.URL)
	s.shadow.peerPort, _ = strconv.Atoi(u.Port())
	return s, func(analysed bool, gen string) {
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		s.shadow.peerDecks[1] = peerDeck{deckState: deckState{Deck: 1, Key: "timed", Ext: ".flac", Name: "timed.flac", Title: "Timed", Analysed: &analysed, PerfGen: gen}, ip: "127.0.0.1", at: time.Now()}
		s.shadow.bump()
	}
}

func timedDeck(t *testing.T, s *Server) deckState {
	t.Helper()
	s.shadow.mu.Lock()
	if p, ok := s.shadow.peerDecks[1]; ok {
		p.at = time.Now()
		s.shadow.peerDecks[1] = p
	}
	s.shadow.mu.Unlock()
	out := s.shadowComposeLegacy("24", time.Now())
	if len(out) != 1 {
		t.Fatalf("compose: %+v", out)
	}
	return out[0]
}

// The audio comes over while the source's Engine still analyses, nothing is published before the analysis is there,
// the lane says what it waits for, and the copy is ready at once when the source says the analysis is.
func TestShadowCopyBringsTheAudioWhileTheSourceAnalyses(t *testing.T) {
	src := newTimedPeer(t, bytes.Repeat([]byte("AUDIO"), 4000))
	s, source := timedReceiver(t, src)
	source(false, "")
	waitFor(t, "the audio, which must not wait for the analysis", func() bool {
		if d := timedDeck(t, s); d.Path != "" {
			t.Fatalf("published without an analysis: %+v", d)
		}
		return src.audio.Load() > 0
	})
	// A few refused attempts, as in the seconds of a real analysis: they back off, and they cost one request each.
	d := until(t, func() deckState { return timedDeck(t, s) }, "the wait", func(d deckState) bool { return d.Error == shadowAnalysing })
	if d.Path != "" || !d.Loading || d.Progress != 0 {
		t.Fatalf("while the source analyses: %+v", d)
	}
	time.Sleep(1200 * time.Millisecond) // into the backoff (1 s, 2 s, ...)
	for range 5 {
		if d := timedDeck(t, s); d.Path != "" || d.Error != shadowAnalysing {
			t.Fatalf("while the source analyses: %+v", d)
		}
	}
	if n := src.perf.Load(); n > 6 {
		t.Fatalf("asked %d times for an analysis the source announces itself", n)
	}
	// Between two attempts, make the pause an hour: only the source's announcement can end it.
	waitFor(t, "the copy to pause before its next attempt", func() bool {
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		c := s.shadow.copies["peer:timed"]
		if c == nil || c.pendingFails == 0 || s.shadow.busy["peer:timed"] {
			return false
		}
		c.retry = time.Now().Add(time.Hour)
		return true
	})
	src.setAnalysed(true)
	source(true, "0123456789abcdef")
	d = until(t, func() deckState { return timedDeck(t, s) }, "the copy, without waiting out the pause", func(d deckState) bool { return d.Path != "" })
	if b, _ := os.ReadFile(d.Path); !bytes.Equal(b, src.body) || src.audio.Load() != 1 {
		t.Fatalf("copy of %d bytes after %d audio requests, want %d and 1", len(b), src.audio.Load(), len(src.body))
	}
	if _, err := os.Stat(d.Path + ".perf"); err != nil {
		t.Fatalf("the copy came without its analysis: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.shadowDir(), "*", ".fetch-*")); len(left) != 0 {
		t.Fatalf("waiting audio left behind: %v", left)
	}
}

// The receiving QML's held poll answers when the copy is ready, not at its next look.
func TestShadowCopyReadyWakesThePoll(t *testing.T) {
	src := newTimedPeer(t, []byte("AUDIO"))
	src.audioDelay = 120 * time.Millisecond
	src.setAnalysed(true)
	s, source := timedReceiver(t, src)
	source(true, "0123456789abcdef")
	if d := timedDeck(t, s); d.Path != "" {
		t.Fatalf("ready before it ran: %+v", d)
	}
	s.shadow.mu.Lock()
	ver := s.shadow.ver
	s.shadow.mu.Unlock()
	// A hold far longer than the copy takes on any host: coming back before it is over is being woken.
	const hold = time.Minute
	start := time.Now()
	s.shadow.wait(context.Background(), ver, hold)
	if took := time.Since(start); took >= hold {
		t.Fatalf("the poll was held %v although the copy was ready", took)
	}
	if d := timedDeck(t, s); d.Path == "" {
		t.Fatalf("woken without a copy: %+v", d)
	}
}

// A copy that broke off goes on where it stopped; of another version of the file nothing is kept.
func TestShadowCopyGoesOnWhereItBrokeOff(t *testing.T) {
	body := []byte{}
	for i := range 20000 {
		body = append(body, fmt.Sprintf("%05d,", i)...)
	}
	src := newTimedPeer(t, body)
	src.cutAt = 70000
	src.setAnalysed(true)
	s, source := timedReceiver(t, src)
	s.shadow.copyRetry = 20 * time.Millisecond
	source(true, "0123456789abcdef")
	d := until(t, func() deckState { return timedDeck(t, s) }, "the copy", func(d deckState) bool { return d.Path != "" })
	b, _ := os.ReadFile(d.Path)
	src.mu.Lock()
	defer src.mu.Unlock()
	if !bytes.Equal(b, body) || src.audio.Load() != 2 || src.ranges.Load() != 1 {
		t.Fatalf("copy of %d bytes (want %d) after %d requests, %d for a rest (%q)", len(b), len(body), src.audio.Load(), src.ranges.Load(), src.rangeRequested)
	}
}

// The source announces an analysis that its Engine wrote after the deck's post: on the next ping or loop tick, not with
// the QML's next full post up to 5 s later.
func TestShadowSourceAnnouncesALateAnalysis(t *testing.T) {
	dataRoot := t.TempDir()
	lib := filepath.Join(dataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library")
	audio := filepath.Join(dataRoot, "music", "late.wav")
	for _, d := range []string{filepath.Join(lib, "Database2"), filepath.Dir(audio)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(audio, []byte("RIFF audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbFile, _, db := testlibrary.Create(t)
	rel, _ := filepath.Rel(lib, audio)
	if _, err := db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed) VALUES(?,?,'Late',0)`, filepath.ToSlash(rel), "late.wav"); err != nil {
		t.Fatal(err)
	}
	mdb := filepath.Join(lib, "Database2", "m.db")
	publish := func() {
		b, err := os.ReadFile(dbFile)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mdb, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.shadow.beacon = false
	s.shadow.dataRoot, s.shadow.mediaRoot = dataRoot, t.TempDir()
	st, _ := os.Stat(audio)
	busy := false
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{{Deck: 1, Key: "late-1", Path: audio, libraryPath: audio, libraryIdentity: shadowIdentity(st), loadedAt: time.Now().Add(-10 * time.Second), Analysed: &busy}}
	s.shadow.ownAt = time.Now()
	own := s.shadow.own[0]
	s.shadow.mu.Unlock()
	if _, _, err := s.ownPerf(context.Background(), own, false); err == nil || !s.perfAnalysisPending(own, err, false) {
		t.Fatalf("a track its Engine still analyses counts as one without analysis (%v)", err)
	}
	if s.refreshOwnPerfGens(context.Background()) {
		t.Fatal("announced an analysis before there is one")
	}
	p, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 4, SampleRate: 44100, SampleCount: 4 * 44100, BPM: 128}, &rekordbox.Analysis{
		Beats:     []rekordbox.Beat{{TimeMS: 250, BPM: 128, Number: 1}, {TimeMS: 719, BPM: 128, Number: 2}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bytes.Repeat([]byte{180, 120, 60}, 40)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?, beatData=?, overviewWaveFormData=?, quickCues=?, loops=?`, p.TrackData, p.Beats, p.Overview, p.QuickCues, p.Loops); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE Track SET isAnalyzed=1, bpmAnalyzed=128`); err != nil {
		t.Fatal(err)
	}
	publish()
	if !s.refreshOwnPerfGens(context.Background()) {
		t.Fatal("the late analysis is not announced")
	}
	s.shadow.mu.Lock()
	out := s.shadow.ownForPeer(time.Now())
	s.shadow.mu.Unlock()
	if len(out) != 1 || out[0].PerfGen == "" {
		t.Fatalf("the peers do not hear of it: %+v", out)
	}
}

// A track on this unit's own drive that the other unit loads and analyses: this unit's Engine loads it when that
// analysis is in the library, never beside it. Until then the lane shows the track (maintainer, 2026-12-22).
func TestShadowOwnFileWaitsForThePeersAnalysis(t *testing.T) {
	const link = "11111111-2222-4333-8444-555555555555"
	_, root, db := testlibrary.Create(t)
	path := filepath.Join(root, "Contents/own.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, testaudio.WAV(testaudio.Song(4)), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 4, SampleRate: testaudio.Rate}, &rekordbox.Analysis{
		Beats:     []rekordbox.Beat{{TimeMS: 250, BPM: 120, Number: 1}, {TimeMS: 750, BPM: 120, Number: 2}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{100, 50, 25}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	analysed := func(have bool) {
		t.Helper()
		if _, err := db.Exec(`DELETE FROM Track WHERE filename='own.wav'`); err != nil || !have {
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		if _, err := db.Exec(`INSERT INTO Track(path,filename,bpmAnalyzed,isAnalyzed) VALUES('../Contents/own.wav','own.wav',120,1)`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=? WHERE trackId=(SELECT id FROM Track WHERE filename='own.wav')`, p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatal(err)
		}
	}
	no, yes := false, true
	unit := func(t *testing.T, state *bool) (*Server, func(*bool), func() deckState) {
		t.Helper()
		s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir(), LinkUUID: link}, nil)
		t.Cleanup(func() { s.Close() })
		s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), filepath.Dir(root)
		say := func(state *bool) {
			s.shadow.mu.Lock()
			defer s.shadow.mu.Unlock()
			s.shadow.peerDecks[1] = peerDeck{deckState: deckState{Deck: 1, Net: "net://" + link + "/" + filepath.Base(root) + "/Contents/own.wav", Title: "Own", Analysed: state,
				SampleRate: testaudio.Rate, TotalFrames: 4 * testaudio.Rate}, ip: "127.0.0.1", at: time.Now()}
		}
		say(state)
		return s, say, func() deckState { return timedDeck(t, s) }
	}
	t.Run("waits, then loads", func(t *testing.T) {
		analysed(false)
		s, _, deck := unit(t, &no)
		for end := time.Now().Add(700 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if d := deck(); d.Path != "" || !d.Loading || d.Error != shadowAnalysing || d.Key == "" || d.DisplayTrack == "" {
				t.Fatalf("while the other unit analyses: %+v", d)
			}
		}
		until(t, deck, "the first picture of the lane", func(d deckState) bool { return d.DisplayTiles > 0 || d.DisplayDetail })
		s.shadow.mu.Lock()
		ver := s.shadow.ver
		s.shadow.mu.Unlock()
		analysed(true)
		start := time.Now()
		d := until(t, deck, "the load", func(d deckState) bool { return d.Path != "" })
		// Before the wait for an analysis gives up: the load is the library's answer.
		if took := time.Since(start); took >= shadowStreamAnalysisWait || d.Path != path || d.Loading || d.Error != "" {
			t.Fatalf("%v after the analysis: %+v", took, d)
		}
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		if s.shadow.ver == ver {
			t.Fatal("the screen is not told")
		}
	})
	t.Run("an analysed track loads at once", func(t *testing.T) {
		analysed(true)
		// The first look finds it. With a minute between two looks, a load that had waited for a tick shows.
		every := ownAnalysisEvery
		t.Cleanup(func() { ownAnalysisEvery = every }) // runs after the server's Close
		ownAnalysisEvery = time.Minute
		_, say, deck := unit(t, &no) // the Engine says "analysed" when the track is loaded
		start := time.Now()
		until(t, deck, "the load", func(d deckState) bool { return d.Path == path })
		if took := time.Since(start); took >= ownAnalysisEvery {
			t.Fatalf("held back for %v", took)
		}
		analysed(false)
		say(&no) // analysed again on the other unit: a track that is on the deck stays
		if d := deck(); d.Path != path {
			t.Fatalf("taken off the deck: %+v", d)
		}
	})
	t.Run("a finished analysis that never arrives", func(t *testing.T) {
		analysed(false)
		_, say, deck := unit(t, &no)
		if d := deck(); d.Path != "" {
			t.Fatalf("not held: %+v", d)
		}
		say(&yes)
		start := time.Now()
		until(t, deck, "the load", func(d deckState) bool { return d.Path == path })
		// Not at once, and by the grace, not by giving up on the analysis.
		if took := time.Since(start); took < ownAnalysisGrace-ownAnalysisEvery || took >= shadowStreamAnalysisWait {
			t.Fatalf("let go after %v", took)
		}
	})
	t.Run("an older unit says nothing", func(t *testing.T) {
		analysed(false)
		_, _, deck := unit(t, nil)
		if d := deck(); d.Path != path {
			t.Fatalf("held: %+v", d)
		}
	})
}

// A track on another unit's drive has no key on the unit that loads it, but its state is told.
func TestShadowPostTellsTheAnalysisOfALinkedTrack(t *testing.T) {
	s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
	r := httptest.NewRequest("POST", "/v1/enginex/decks", strings.NewReader(`[{"deck":1,"net":"net://11111111-2222-4333-8444-555555555555/USB/Contents/a.wav","analysed":false},{"deck":2,"net":"","analysed":false}]`))
	r.RemoteAddr = "127.0.0.1:1"
	w := httptest.NewRecorder()
	s.decksPost(w, r)
	s.shadow.mu.Lock()
	defer s.shadow.mu.Unlock()
	for _, d := range s.shadow.own {
		if d.Deck == 1 && (d.Analysed == nil || *d.Analysed) || d.Deck == 2 && d.Analysed != nil {
			t.Fatalf("deck %d after %d %s: %v", d.Deck, w.Code, w.Body, d.Analysed)
		}
	}
	if len(s.shadow.own) == 0 {
		t.Fatalf("not taken: %d %s", w.Code, w.Body)
	}
}

// The cover of a track that is on its way is fetched when the track is heard of, and the screen is told when it is here:
// it asked too early, was refused, and asked again half a second later (bench, 2026-12-22).
func TestShadowCoverIsHereBeforeTheScreenAsks(t *testing.T) {
	src := newTimedPeer(t, []byte("AUDIO"))
	var asked atomic.Int32
	inner := src.Config.Handler
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/peer/decks/1/display" {
			inner.ServeHTTP(w, r)
			return
		}
		asked.Add(1)
		a := testDisplayAsset()
		a.Key = r.URL.Query().Get("key")
		_ = json.NewEncoder(w).Encode(a)
	}))
	t.Cleanup(front.Close)
	// The screen's own question is answered for a unit with a role: this one shows the source's deck 1.
	role, oldRole := filepath.Join(t.TempDir(), "role"), fourDeckRolePath
	if err := os.WriteFile(role, []byte("24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fourDeckRolePath = oldRole }) // runs after the server's Close
	fourDeckRolePath = role
	s, source := timedReceiver(t, src)
	if err := os.MkdirAll(s.cfg.UIDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.cfg.UIDir, "settings.conf"), []byte("four_deck_waveform=1\nfour_deck_role=24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(front.URL)
	s.shadow.peerPort, _ = strconv.Atoi(u.Port())
	source(true, "0123456789abcdef")
	// The track is heard of: this one look at the decks asks for the cover, and nothing has asked before.
	timedDeck(t, s)
	waitFor(t, "the cover to be asked for with the track", func() bool { return asked.Load() > 0 })
	d := until(t, func() deckState { return timedDeck(t, s) }, "the cover", func(d deckState) bool { return d.DisplayDetail })
	// Then the screen asks: the picture is here.
	w := httptest.NewRecorder()
	s.shadowDisplayGet(w, httptest.NewRequest("GET", "/v1/enginex/shadow/display?deck="+strconv.Itoa(d.Deck)+"&key="+url.QueryEscape(d.Key), nil))
	if w.Code != http.StatusOK || d.Key == "" {
		t.Fatalf("the screen's question: %d %s for %+v", w.Code, w.Body, d)
	}
	for range 20 {
		timedDeck(t, s)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked the source %d times", n)
	}
}

// A source that has no display data for a track (no row in its library) is asked a few times, not every 2 s for as long
// as the track is on the deck.
func TestShadowCoverIsNotAskedForEver(t *testing.T) {
	src := newTimedPeer(t, []byte("AUDIO"))
	var asked atomic.Int32
	inner := src.Config.Handler
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/peer/decks/1/display" {
			asked.Add(1)
			http.NotFound(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	s, source := timedReceiver(t, src)
	u, _ := url.Parse(front.URL)
	s.shadow.peerPort, _ = strconv.Atoi(u.Port())
	source(true, "0123456789abcdef")
	waitFor(t, "every try", func() bool {
		timedDeck(t, s)
		return asked.Load() >= shadowCoverTries
	})
	// Longer than the longest pause between two tries (2 s): no further one comes.
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		timedDeck(t, s)
	}
	if n := asked.Load(); n != shadowCoverTries {
		t.Fatalf("asked %d times, want %d", n, shadowCoverTries)
	}
}
