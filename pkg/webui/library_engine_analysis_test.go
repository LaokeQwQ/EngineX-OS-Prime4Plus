package webui

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

// The tests of the library job's mechanics run it with the quick DSP analyzer and Engine selected; a
// player never does. Tests of the rule call needBeatGridX.
func init() { libraryJobNeedsBeatGridX = false }

func needBeatGridX(t *testing.T) {
	t.Helper()
	old := libraryJobNeedsBeatGridX
	libraryJobNeedsBeatGridX = true
	t.Cleanup(func() { libraryJobNeedsBeatGridX = old })
}

// fakeQueue stands for the UI hook and Engine's analysis queue: it takes one id per datagram and stores
// an analysis for it, the way Engine does, except for the ids in ignore.
type fakeQueue struct {
	mu     sync.Mutex
	ids    []int64
	ignore map[int64]bool
}

const testIndex = int64(3) << engineIDBits

func newEngineQueue(t *testing.T, h *analyzerHarness, s *Server) *fakeQueue {
	t.Helper()
	q := &fakeQueue{ignore: map[int64]bool{}}
	sock := shortSockPath(t, "library-analyze.sock")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	s.libraryAnalysis.engineSock, s.libraryAnalysis.enginePoll = sock, 5*time.Millisecond
	if code, v := uiPost(t, h.srv.URL, "analyzePlaylist=1"); code != 200 || !v.AnalyzePlaylist {
		t.Fatal(code)
	}
	go func() {
		buf := make([]byte, 64)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				return
			}
			var id int64
			fmt.Sscan(string(buf[:n]), &id)
			q.mu.Lock()
			q.ids = append(q.ids, id)
			skip := q.ignore[id]
			q.mu.Unlock()
			if !skip && id>>engineIDBits == 3 {
				_, _ = h.db.Exec("UPDATE Track SET isAnalyzed=1,bpmAnalyzed=128 WHERE id=?", id&(1<<engineIDBits-1))
			}
		}
	}()
	return q
}

func (q *fakeQueue) got() []int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]int64(nil), q.ids...)
}

// enginePlaylist fills playlist "Set": 1 and 2 never analyzed, 3 analyzed, 4 a rekordbox row, 5 a locked
// grid, 6 a streaming row, 7 never analyzed.
func enginePlaylist(t *testing.T, h *analyzerHarness) {
	t.Helper()
	exec := func(q string, args ...any) {
		if _, err := h.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("DELETE FROM PlaylistEntity")
	exec("DELETE FROM Playlist")
	exec("DELETE FROM Track")
	exec("INSERT INTO Playlist(id,title,parentListId) VALUES(1,'Set',0)")
	dir := filepath.Join(h.root, "Music")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 7; i++ {
		path := fmt.Sprintf("../Music/%d.wav", i)
		if i == 6 {
			path = "streaming://tidal/6"
		} else if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.wav", i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO Track(id,path,length,isAnalyzed,pdbImportKey,isBeatGridLocked) VALUES(?,?,180,?,?,?)", i, path, i == 3, map[bool]int{true: 9}[i == 4], i == 5)
		exec("INSERT INTO PlaylistEntity(listId,trackId,databaseUuid) VALUES(1,?,'test-library-uuid')", i)
	}
}

func engineServer(t *testing.T) (*analyzerHarness, *Server) {
	t.Helper()
	needBeatGridX(t)
	h := newAnalyzerHarness(t)
	return h, h.srv.Config.Handler.(*Server)
}

func waitJob(t *testing.T, h *analyzerHarness, body map[string]any) libraryAnalyzeStatus {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var st libraryAnalyzeStatus
	if resp.StatusCode != http.StatusAccepted || json.Unmarshal(raw, &st) != nil {
		t.Fatalf("%d %s", resp.StatusCode, raw)
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if now, ok := h.srv.Config.Handler.(*Server).libraryAnalysis.get(st.ID); ok && (now.State == "done" || now.State == "error" || now.State == "canceled") {
			return now
		}
	}
	t.Fatal("the job did not end")
	return st
}

// The button names the tracks to Engine's own queue, one at a time and only those Engine would analyze
// at their next load. Nothing here writes the library.
func TestAnalyzePlaylistAsksEngine(t *testing.T) {
	h, s := engineServer(t)
	enginePlaylist(t, h)
	q := newEngineQueue(t, h, s)
	keep := func() string {
		var v string
		if err := h.db.QueryRow("SELECT group_concat(id||':'||COALESCE(isAnalyzed,0)||':'||COALESCE(pdbImportKey,0)||':'||COALESCE(bpmAnalyzed,0)) FROM Track WHERE id IN (3,4,5,6)").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := keep()
	st := waitJob(t, h, map[string]any{"path": h.root, "playlist_path": []string{"Set"}, "track_id": fmt.Sprint(testIndex | 4)})
	if got, want := fmt.Sprint(q.got()), fmt.Sprint([]int64{testIndex | 1, testIndex | 2, testIndex | 7}); got != want {
		t.Fatalf("asked for %s, want %s", got, want)
	}
	if st.State != "done" || st.Total != 3 || st.Analyzed != 3 || st.Skipped != 3 || st.Unreachable != 1 || st.Analyzer != "engine" {
		t.Fatalf("%+v", st)
	}
	if after := keep(); after != before {
		t.Fatalf("other rows changed: %s -> %s", before, after)
	}
	var blobs int
	if err := h.db.QueryRow("SELECT count(*) FROM PerformanceData WHERE beatData IS NOT NULL OR trackData IS NOT NULL").Scan(&blobs); err != nil || blobs != 0 {
		t.Fatalf("something other than Engine wrote %d analyses (%v)", blobs, err)
	}
}

// A row of another list (another drive's id) must never be turned into an id here.
func TestAnalyzePlaylistRefusesAForeignRow(t *testing.T) {
	h, s := engineServer(t)
	enginePlaylist(t, h)
	q := newEngineQueue(t, h, s)
	st := waitJob(t, h, map[string]any{"path": h.root, "playlist_path": []string{"Set"}, "track_id": fmt.Sprint(testIndex | 99)})
	if st.State != "error" || st.Reason != "playlist" || len(q.got()) != 0 {
		t.Fatalf("%+v asked for %v", st, q.got())
	}
	for _, id := range []string{"abc", "-5", fmt.Sprint(testIndex), "99999999999999999999"} {
		b, _ := json.Marshal(map[string]any{"path": h.root, "playlist_path": []string{"Set"}, "track_id": id})
		resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("track_id %q: %d", id, resp.StatusCode)
		}
	}
}

// A deck another test left playing or loading stopped TestAnalyzePlaylistWaitsForTheDecks and TestAnalyzePlaylistAsksEngine.
func TestAnalyzePlaylistFixtureIgnoresAnotherTestsDecks(t *testing.T) {
	noOtherTestsDecks(t) // this test's own leftovers stay out of the others' way too
	bridge.NewPriorityQueue().UpdateDeckState(true, true, time.Now())
	if active, loading, fresh := bridge.DeckActivityState(); !active || !loading || !fresh {
		t.Fatal("the other test's deck is not there")
	}
	_, s := engineServer(t)
	if playing, loading := s.deckBusy(""); playing || loading {
		t.Fatalf("the library job waits for another test's deck (playing %v, loading %v)", playing, loading)
	}
}

// Nothing is queued while a deck plays or loads or the DJ is browsing.
func TestAnalyzePlaylistWaitsForTheDecks(t *testing.T) {
	h, s := engineServer(t)
	enginePlaylist(t, h)
	q := newEngineQueue(t, h, s)
	a := &s.libraryAnalysis.activity
	set := func(d ...deckState) { a.Lock(); a.at, a.decks = time.Now().Add(time.Hour), d; a.Unlock() }
	set(deckState{Playing: true, Path: "file:///elsewhere.wav"})
	b, _ := json.Marshal(map[string]any{"path": h.root, "playlist_path": []string{"Set"}, "track_id": fmt.Sprint(testIndex | 1)})
	resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	var st libraryAnalyzeStatus
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	reason := func(want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			now, _ := s.libraryAnalysis.get(st.ID)
			if now.State == "waiting" && now.Reason == want {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("want waiting/%s, got %+v", want, now)
			}
		}
	}
	reason("playing")
	set(deckState{SongLoading: true})
	reason("deck")
	time.Sleep(300 * time.Millisecond)
	if n := q.got(); len(n) != 0 {
		t.Fatalf("queued %v while a deck was busy", n)
	}
	s.MarkUIBusy("scroll")
	set()
	time.Sleep(300 * time.Millisecond)
	if n := q.got(); len(n) != 0 {
		t.Fatalf("queued %v while the DJ was scrolling", n)
	}
	a.Lock()
	a.uiBusyUntil = time.Time{}
	a.Unlock()
	for end := time.Now().Add(5 * time.Second); len(q.got()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never went on")
		}
	}
}

// The player shows the button only where it has something to do.
func TestAnalyzePlaylistCount(t *testing.T) {
	h, s := engineServer(t)
	enginePlaylist(t, h)
	count := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, libraryAnalyzeRoute+"?"+url.Values{"path": {h.root}, "list": {"Set"}}.Encode(), nil)
		s.handleLibraryAnalyzeCount(w, r)
		var v map[string]int
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v["tracks"] != want {
			t.Fatalf("%d %s, want %d", w.Code, w.Body, want)
		}
	}
	count(0) // this Engine cannot be asked
	newEngineQueue(t, h, s)
	count(3)
	uiPost(t, h.srv.URL, "analyzePlaylist=0")
	count(0) // switched off
	b, _ := json.Marshal(map[string]any{"path": h.root, "playlist_path": []string{"Set"}, "track_id": fmt.Sprint(testIndex | 1)})
	resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("a job while the setting is off: %d", resp.StatusCode)
	}
	uiPost(t, h.srv.URL, "analyzePlaylist=1")
	if _, err := h.db.Exec("UPDATE Track SET pdbImportKey=id"); err != nil {
		t.Fatal(err)
	}
	count(0) // a rekordbox stick
}

// With Engine selected nothing of ours may write a grid: not a new job, not a result left from before.
func TestEngineSelectedNeverGetsOurGrid(t *testing.T) {
	h, _ := engineServer(t)
	enginePlaylist(t, h)
	for _, body := range []map[string]any{{"path": filepath.Join(h.root, "Music")}, {"path": h.root, "playlist": "Set"}, {"path": h.root, "playlist_path": []string{"Set"}}} {
		b, _ := json.Marshal(body)
		resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("%v: %d, want 409", body, resp.StatusCode)
		}
	}
	h.setAnalysisEngine("beatgridx")
	b, _ := json.Marshal(map[string]any{"path": h.root, "playlist": "Set"})
	resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("BeatGridX: %d", resp.StatusCode)
	}
}

// What an earlier version left in its queue is not taken up again.
func TestOldPendingAnalysesAreNotResumed(t *testing.T) {
	needBeatGridX(t)
	state := t.TempDir()
	old := filepath.Join(state, "batch-analysis-v1")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, batchKey("/media/USB/a.wav")), []byte("left"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: state}, nil)
	defer s.Close()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old queue is still there: %v", err)
	}
}

// A result waiting for the library to be free is dropped once Engine is selected.
func TestPendingAnalysisIsDroppedWhenEngineIsSelected(t *testing.T) {
	h, s := engineServer(t)
	path := filepath.Join(h.root, "a.wav")
	put := func() {
		if err := s.saveBatch(batchKey(path), batchRecord{Root: h.root, BGX: true, Audio: &analyzer.BatchResult{Path: path}}); err != nil {
			t.Fatal(err)
		}
	}
	left := func() bool {
		_, err := os.Stat(filepath.Join(s.batchDir(), batchKey(path)))
		return err == nil
	}
	put()
	s.replayBatch()
	if left() {
		t.Fatal("kept with Engine selected")
	}
}

// The Web Console's page says in every language what it does and when it is not available.
func TestAnalyzeCardSaysWhatItDoes(t *testing.T) {
	page, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	indexHTML := string(page)
	for _, key := range []string{"analyzeHint", "analyzeEngineNote", "analyzePlaylistHint"} {
		_, line, ok := strings.Cut(indexHTML, "\n"+key+":[")
		if !ok {
			t.Fatalf("no text %s", key)
		}
		line, _, _ = strings.Cut(line, "\n")
		if n := strings.Count(line, "','") + 1; n != 4 {
			t.Errorf("%s: %d languages", key, n)
		}
		want := map[string]int{"analyzeHint": 4, "analyzePlaylistHint": 4}[key]
		if n := strings.Count(line, "BeatGridX"); n < want {
			t.Errorf("%s names the analyzer in %d of 4 languages: %s", key, n, line)
		}
		if key == "analyzeEngineNote" && strings.Count(line, "Engine") < 4 {
			t.Errorf("%s: %s", key, line)
		}
	}
	for _, want := range []string{
		`<small id="analyzeEngineNote" data-i18n="analyzeEngineNote" hidden>`,
		`$('analyzeEngineNote').hidden=ownAnalysis;for(const id of ['analyzeBtn','analyzePlaylistBtn'])$(id).disabled=!ownAnalysis;`,
		`[/^the Analysis Engine is Engine:/,'analyzeEngineNote']`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if !strings.HasPrefix(errEngineSelected.Error(), "the Analysis Engine is Engine:") {
		t.Error("the page does not know the server's message")
	}
}
