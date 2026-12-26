package webui

import (
	"context"
	"database/sql"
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
)

// Two linked SC5000, 2026-12-23: the lane of a track that was analysed on the other player stayed empty for 49 s, until that
// player loaded something else. Its Engine had stored the analysis without the row's mark; and a source that names an analysis
// and cannot read it at that moment must not end the copy's wait for good either.

// namedSource is a peer whose deck 1 names analysis gen; status is asked for the answer to every EXPF request.
func namedSource(t *testing.T, status func(n int32) int) (s *Server, asks *atomic.Int32, feed func(gen string) deckState) {
	t.Helper()
	oldWait, oldTries, oldBoard := perfRetryWait, perfRetries, shadowIsPlayerBoard
	oldMaxFails, oldTimeout := shadowPendingMaxFails, shadowPendingTimeout
	perfRetryWait, perfRetries, shadowIsPlayerBoard = time.Millisecond, 1, func() bool { return true }
	expf, native := validTestEXPF(128), validTestNativeAnalysis(t)
	asks = new(atomic.Int32)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(shadowPerfFormatsHeader, "expf,native")
		switch format := r.URL.Query().Get("format"); {
		case strings.HasSuffix(r.URL.Path, "/audio"):
			_, _ = w.Write([]byte("AUDIO"))
		case !strings.HasSuffix(r.URL.Path, "/perf") || format == "rgb":
			http.NotFound(w, r)
		case format == "native":
			w.Header().Set(shadowPerfGenHeader, "1111111111111111")
			_, _ = w.Write(native)
		default:
			if code := status(asks.Add(1)); code != http.StatusOK {
				http.Error(w, "not analysed", code)
				return
			}
			w.Header().Set(shadowPerfGenHeader, "1111111111111111")
			_, _ = w.Write(expf)
		}
	}))
	s = New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	s.shadow.copyRetry = 2 * time.Millisecond
	u, _ := url.Parse(peer.URL)
	s.shadow.peerPort, _ = strconv.Atoi(u.Port())
	t.Cleanup(func() {
		s.Close()
		peer.Close()
		perfRetryWait, perfRetries, shadowIsPlayerBoard = oldWait, oldTries, oldBoard
		shadowPendingMaxFails, shadowPendingTimeout = oldMaxFails, oldTimeout
	})
	analysed := true
	return s, asks, func(gen string) deckState {
		s.shadow.mu.Lock()
		s.shadow.peerDecks[1] = peerDeck{deckState: deckState{Deck: 1, Key: "named-1", Ext: ".flac", Name: "Song.flac", PerfGen: gen, Analysed: &analysed}, ip: "127.0.0.1", at: time.Now()}
		s.shadow.mu.Unlock()
		out := s.shadowComposeLegacy("24", time.Now())
		if len(out) != 1 {
			t.Fatalf("one lane, got %+v", out)
		}
		return out[0]
	}
}

func waitLane(feed func(string) deckState, gen string, within time.Duration, ok func(deckState) bool) (d deckState, met bool) {
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		if d = feed(gen); ok(d) {
			return d, true
		}
	}
	return d, false
}

func TestShadowCopyAsksAgainWhenASourceThatNamedItsAnalysisSaysNone(t *testing.T) {
	_, asks, feed := namedSource(t, func(n int32) int {
		if n <= 3 {
			return http.StatusNotFound
		}
		return http.StatusOK
	})
	d, ok := waitLane(feed, "1111111111111111", 2*time.Second, func(d deckState) bool { return d.Path != "" })
	if !ok || d.Error != "" {
		t.Fatalf("the lane stayed empty after %d request(s): %+v", asks.Load(), d)
	}
}

func TestShadowCopyOfATrackWithoutAnAnalysisEndsAtOnce(t *testing.T) {
	_, asks, feed := namedSource(t, func(int32) int { return http.StatusNotFound })
	d, ok := waitLane(feed, "", 2*time.Second, func(d deckState) bool { return d.Error != "" })
	if !ok || d.Error != "no analysis" {
		t.Fatalf("a source that names no analysis and has none: %+v", d)
	}
	n := asks.Load()
	for i := 0; i < 20; i++ {
		feed("")
		time.Sleep(2 * time.Millisecond)
	}
	if got := asks.Load(); got != n || n != 1 {
		t.Fatalf("asked %d times, then %d: want once and no more", n, got)
	}
	if d, ok = waitLane(feed, "1111111111111111", 2*time.Second, func(d deckState) bool { return d.Error == "" || asks.Load() > n }); !ok {
		t.Fatalf("a named analysis did not wake the copy: %+v", d)
	}
}

func TestShadowCopyStopsWaitingForAnAnalysisThatIsOnlyNamed(t *testing.T) {
	_, asks, feed := namedSource(t, func(int32) int { return http.StatusNotFound })
	shadowPendingTimeout = 60 * time.Millisecond
	if d, ok := waitLane(feed, "1111111111111111", 2*time.Second, func(d deckState) bool { return d.Error == "no analysis yet" }); !ok {
		t.Fatalf("the wait has an end the DJ can read: %+v", d)
	}
	n := asks.Load()
	for i := 0; i < 20; i++ {
		feed("1111111111111111")
		time.Sleep(2 * time.Millisecond)
	}
	if got := asks.Load(); got != n {
		t.Fatalf("asks on after giving up: %d, then %d", n, got)
	}
}

// sourceStick is a player whose deck 1 plays Track.flac from a stick; the row's analysis is what the test makes it.
type sourceStick struct {
	t        *testing.T
	src      *Server
	srv      *httptest.Server
	mdb      string
	real, no [3][]byte // trackData, overview, beatData: the analysis, and Engine's stand-in while it works
}

func newSourceStick(t *testing.T) *sourceStick {
	t.Helper()
	noOtherTestsDecks(t)
	oldEvery, oldMedia, oldData, oldBeacon, oldAfter := perfGenEveryNs.Swap(0), shadowMediaRoot, shadowDataRoot, shadowBeaconOn, shadowUnmarkedAfter
	shadowBeaconOn = false
	media := t.TempDir()
	shadowMediaRoot = media
	t.Cleanup(func() {
		perfGenEveryNs.Store(oldEvery)
		shadowMediaRoot, shadowDataRoot, shadowBeaconOn, shadowUnmarkedAfter = oldMedia, oldData, oldBeacon, oldAfter
	})
	dir := filepath.Join(media, "USB1", "Engine Library/Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(media, "USB1", "Track.flac"), []byte("AUDIO"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath, _, db := testlibrary.Create(t)
	if _, err := db.Exec(`INSERT INTO Track (path, filename, bpmAnalyzed, isAnalyzed) VALUES ('../Track.flac', 'Track.flac', 126, 1)`); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	s := &sourceStick{t: t, mdb: filepath.Join(dir, "m.db")}
	if err := os.WriteFile(s.mdb, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	qc := func(b []byte) []byte { c, _ := enginedb.QCompress(b); return c }
	track, beats, overview := validTestPerformanceBlobs(126)
	s.real = [3][]byte{qc(track), qc(overview), qc(beats)}
	track, beats, _ = validTestPerformanceBlobs(120)
	s.no = [3][]byte{qc(track), qc(make([]byte, 3099)), qc(beats)}
	s.row(1, 126, s.real)
	s.src = New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), MediaRoot: media, RekordboxOnDemandSock: "-"}, nil)
	s.srv = httptest.NewServer(s.src)
	t.Cleanup(func() { s.srv.Close(); s.src.Close() })
	return s
}

// row writes the track's row as Engine does.
func (s *sourceStick) row(marked int, bpm float64, blobs [3][]byte) {
	s.t.Helper()
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: s.mdb}).String()+"?_pragma=busy_timeout(2000)")
	if err != nil {
		s.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE Track SET isAnalyzed=?, bpmAnalyzed=?`, marked, bpm); err != nil {
		s.t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?`, blobs[0], blobs[1], blobs[2]); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sourceStick) post(analysed, loading bool) deckState {
	s.t.Helper()
	body := `[{"deck":1,"net":"net://u/USB1/Track.flac","playing":false,"bpm":126,"analysed":` + strconv.FormatBool(analysed) + `,"songLoading":` + strconv.FormatBool(loading) + `}]`
	resp, err := http.Post(s.srv.URL+"/v1/enginex/decks", "application/json", strings.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusOK {
		s.t.Fatalf("post: %v %v", resp, err)
	}
	resp.Body.Close()
	s.src.shadow.mu.Lock()
	defer s.src.shadow.mu.Unlock()
	return s.src.shadow.own[0]
}

func (s *sourceStick) ask(d deckState) int {
	s.t.Helper()
	resp, err := http.Get(s.srv.URL + "/peer/decks/1/perf?key=" + url.QueryEscape(d.Key))
	if err != nil {
		s.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// The real case: the whole analysis is stored, the deck says "analysed", the row's mark never comes.
func TestShadowSourceGivesAnAnalysisEngineLeftWithoutItsMark(t *testing.T) {
	s := newSourceStick(t)
	shadowUnmarkedAfter = 80 * time.Millisecond
	s.row(0, 126, s.real)
	if d := s.post(false, false); d.PerfGen != "" || s.ask(d) != http.StatusServiceUnavailable {
		t.Fatalf("Engine still works on the track: gen=%q", d.PerfGen)
	}
	d := s.post(true, false)
	if code := s.ask(d); d.PerfGen != "" || code != http.StatusServiceUnavailable {
		t.Fatalf("at the deck's word the mark may still come: gen=%q http %d, want none and 503", d.PerfGen, code)
	}
	time.Sleep(100 * time.Millisecond)
	if d = s.post(true, false); d.PerfGen == "" || d.GridGen == "" {
		t.Fatalf("the analysis is there and the peers are never told: gen=%q grid=%q", d.PerfGen, d.GridGen)
	}
	if code := s.ask(d); code != http.StatusOK {
		t.Fatalf("http %d", code)
	}
}

// While Engine works, the row holds a stand-in, and right after a load the deck still says what the last track was.
func TestShadowSourceNeverGivesEnginesStandIn(t *testing.T) {
	s := newSourceStick(t)
	shadowUnmarkedAfter = 40 * time.Millisecond
	s.row(0, 120, s.no)
	for i, say := range [][2]bool{{true, true}, {true, true}, {false, false}, {false, false}, {true, true}, {false, false}} {
		d := s.post(say[0], say[1])
		if code := s.ask(d); d.PerfGen != "" || d.GridGen != "" || code != http.StatusServiceUnavailable {
			t.Fatalf("step %d: gen=%q grid=%q http %d", i, d.PerfGen, d.GridGen, code)
		}
		time.Sleep(60 * time.Millisecond)
	}
	s.row(0, 126, s.real) // done; only now the clock starts
	if d := s.post(true, false); d.PerfGen != "" {
		t.Fatalf("the time before the deck's word counted: %q", d.PerfGen)
	}
}

func TestShadowSourceWithoutAnyAnalysisSaysSo(t *testing.T) {
	s := newSourceStick(t)
	shadowUnmarkedAfter = 40 * time.Millisecond
	s.row(0, 0, [3][]byte{})
	d := s.post(true, false)
	time.Sleep(60 * time.Millisecond)
	if d = s.post(true, false); d.PerfGen != "" || s.ask(d) != http.StatusNotFound {
		t.Fatalf("no analysis stored: gen=%q http %d, want 404", d.PerfGen, s.ask(d))
	}
}

// What the source has named is never "not analysed".
func TestShadowSourceSaysNotReadyWhileItsLibraryCannotBeRead(t *testing.T) {
	s := newSourceStick(t)
	d := s.post(true, false)
	if d.PerfGen == "" || s.ask(d) != http.StatusOK {
		t.Fatalf("before: gen=%q http %d", d.PerfGen, s.ask(d))
	}
	// Engine writes: the file has changed (what was read before is not trusted) and is locked.
	w, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: s.mdb}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	conn, err := w.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, q := range []string{`UPDATE Track SET rating=1`, `BEGIN EXCLUSIVE`} {
		if _, err := conn.ExecContext(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if code := s.ask(d); code != http.StatusServiceUnavailable {
		t.Fatalf("while Engine writes: http %d, want 503 (asked again), not a final answer", code)
	}
	if _, err := conn.ExecContext(context.Background(), `COMMIT`); err != nil {
		t.Fatal(err)
	}
	if code := s.ask(d); code != http.StatusOK {
		t.Fatalf("after: http %d", code)
	}
}
