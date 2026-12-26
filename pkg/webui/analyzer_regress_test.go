package webui

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// Regression tests for the review of lane/analyzer-app 1a3e0399: a playlist title that is digits, the
// 503-or-408 answer of an expired deadline, and the row guard when `library` is not sent. They use no
// API added by the fix, so they run unchanged against the code before it.

// --- playlist title and id ---------------------------------------------------------------------------

// A playlist titled with digits is a normal DJ playlist name, and the deck's Analyze Playlist button
// sends the playlist's title: it must find that playlist, and not the one whose id is that number.
func TestPlaylistAnalyzeNumericTitleIsATitleNotAnID(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.importTrack("Set/a1.wav", "Alpha")
	var alphaID int64
	if err := h.db.QueryRow(`SELECT id FROM Playlist WHERE title='Alpha'`).Scan(&alphaID); err != nil {
		t.Fatal(err)
	}
	title := fmt.Sprint(alphaID) // another playlist whose TITLE equals Alpha's id
	h.importTrack("Set/b1.wav", title)
	h.importTrack("Set/c1.wav", "128") // a title that is no playlist's id at all
	for _, p := range []string{"a1", "b1", "c1"} {
		if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0 WHERE path=?`, "../Set/"+p+".wav"); err != nil {
			t.Fatal(err)
		}
	}
	analyzed := func(p string) (n int) {
		h.db.QueryRow(`SELECT isAnalyzed FROM Track WHERE path=?`, "../Set/"+p+".wav").Scan(&n)
		return
	}
	if st := h.run(map[string]any{"path": h.root, "playlist": title}); st.State != "done" || st.Analyzed != 1 {
		t.Fatalf("playlist %q: %+v", title, st)
	}
	if analyzed("b1") != 1 || analyzed("a1") != 0 || analyzed("c1") != 0 {
		t.Fatalf("title %q analyzed a1=%d b1=%d c1=%d: only the playlist of that title (b1) may be", title, analyzed("a1"), analyzed("b1"), analyzed("c1"))
	}
	if st := h.run(map[string]any{"path": h.root, "playlist": "128"}); st.State != "done" || st.Analyzed != 1 || analyzed("c1") != 1 || analyzed("a1") != 0 {
		t.Fatalf("playlist \"128\": %+v c1=%d a1=%d", st, analyzed("c1"), analyzed("a1"))
	}
	// A title no playlist carries is an error that says how to address a playlist by id; it is never
	// resolved to the playlist whose id equals the number.
	if st := h.run(map[string]any{"path": h.root, "playlist": "99"}); st.State != "error" || !strings.Contains(st.Error, `no playlist named "99"`) || !strings.Contains(st.Error, "playlist_id") {
		t.Fatalf("unknown numeric title: %+v", st)
	}
}

// The id has its own field.
func TestPlaylistAnalyzeByExplicitID(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.importTrack("Set/a1.wav", "Alpha")
	h.importTrack("Set/b1.wav", "Beta")
	for _, p := range []string{"a1", "b1"} {
		if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0 WHERE path=?`, "../Set/"+p+".wav"); err != nil {
			t.Fatal(err)
		}
	}
	var betaID int64
	if err := h.db.QueryRow(`SELECT id FROM Playlist WHERE title='Beta'`).Scan(&betaID); err != nil {
		t.Fatal(err)
	}
	if st := h.run(map[string]any{"path": h.root, "playlist_id": betaID}); st.State != "done" || st.Analyzed != 1 {
		t.Fatalf("playlist_id %d: %+v", betaID, st)
	}
	var a, b int
	h.db.QueryRow(`SELECT isAnalyzed FROM Track WHERE path='../Set/a1.wav'`).Scan(&a)
	h.db.QueryRow(`SELECT isAnalyzed FROM Track WHERE path='../Set/b1.wav'`).Scan(&b)
	if a != 0 || b != 1 {
		t.Fatalf("playlist_id %d analyzed a1=%d b1=%d", betaID, a, b)
	}
	if st := h.run(map[string]any{"path": h.root, "playlist_id": 987654}); st.State != "error" || !strings.Contains(st.Error, "no playlist with id 987654") {
		t.Fatalf("unknown id: %+v", st)
	}
	// An ambiguous title is an error that points to the id, and the id still picks each playlist.
	h.importTrack("Set/c1.wav", "GammaOne")
	h.importTrack("Set/c2.wav", "GammaTwo")
	// Engine allows one title once per folder: the second "Gamma" sits inside Beta.
	if _, err := h.db.Exec(`UPDATE Playlist SET title='Gamma' WHERE title='GammaOne'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`UPDATE Playlist SET title='Gamma',parentListId=? WHERE title='GammaTwo'`, betaID); err != nil {
		t.Fatal(err)
	}
	if st := h.run(map[string]any{"path": h.root, "playlist": "gamma"}); st.State != "error" || !strings.Contains(st.Error, "2 playlists") || !strings.Contains(st.Error, "playlist_id") {
		t.Fatalf("ambiguous title: %+v", st)
	}
	// Bad requests are refused at once, nothing is queued.
	post := func(body string) int {
		resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, body := range []string{
		fmt.Sprintf(`{"path":%q,"playlist":"Alpha","playlist_id":%d}`, h.root, betaID),
		fmt.Sprintf(`{"path":%q,"playlist_id":0}`, h.root),
		fmt.Sprintf(`{"path":%q,"playlist_id":-4}`, h.root),
	} {
		if code := post(body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, code)
		}
	}
}

// --- the analysis slot and the deadline -------------------------------------------------------------------

// INTERFACE.md: 408 means the analysis deadline passed. With the slot free, an expired deadline is a 408
// every time: a select over a ready slot and a done context used to pick one at random and answered 503
// about one request in ten.
func TestAnalyzerExpiredDeadlineIs408EveryTime(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := writeTestFile(t, filepath.Join(h.root, "Music", "r.wav"), testaudio.WAV(testaudio.Song(8)))
	lib := filepath.Join(h.root, "Engine Library")
	res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES('../Music/r.wav','r.wav','r',0,1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	oldMin, oldMax := analyzerMinTimeout, analyzerMaxTimeout
	analyzerMinTimeout, analyzerMaxTimeout = time.Millisecond, time.Millisecond
	t.Cleanup(func() { analyzerMinTimeout, analyzerMaxTimeout = oldMin, oldMax })
	for name, req := range map[string]map[string]any{
		"track id":            {"library": lib, "track_id": id, "path": file, "source": "engine-load"},
		"by path":             {"library": lib, "path": file, "source": "engine-load"},
		"library from path":   {"path": file, "source": "engine-load"},
		"explicit timeout_ms": {"library": lib, "path": file, "source": "engine-load", "timeout_ms": 1},
	} {
		counts := map[int]int{}
		for i := 0; i < 60; i++ {
			code, _ := h.post(req)
			counts[code]++
		}
		if counts[408] != 60 {
			t.Errorf("%s: expired-deadline answers %v, want 60 x 408", name, counts)
		}
	}
	// With the slot held by another analysis, a request waits for it and answers 503 when its own
	// deadline ends first; once the slot is free again the same request is served.
	analyzerMinTimeout, analyzerMaxTimeout = oldMin, oldMax
	h.ui.analyzerMu.Lock()
	svc := h.ui.analyzer
	h.ui.analyzerMu.Unlock()
	svc.sem <- struct{}{}
	start := time.Now()
	if code, body := h.post(map[string]any{"library": lib, "path": file, "source": "engine-load", "timeout_ms": 300}); code != 503 || !strings.Contains(string(body), "busy") {
		t.Fatalf("busy slot: %d %s", code, body)
	}
	if time.Since(start) < 250*time.Millisecond {
		t.Fatalf("the request did not wait for the slot: %v", time.Since(start))
	}
	<-svc.sem
	if code, body := h.post(map[string]any{"library": lib, "path": file, "source": "engine-load"}); code != 200 {
		t.Fatalf("free slot: %d %s", code, body)
	}
}

// --- the row guard needs no `library` field ------------------------------------------------------------------

// INTERFACE.md makes `library` optional. The guard that keeps analyzed, rekordbox, locked and
// third-party rows as they are must not depend on it: the owning Engine Library is found from the
// file's own path, and a file that no library holds is left to stock Engine (404).
func TestAnalyzerSocketRowGuardWorksWithoutALibraryField(t *testing.T) {
	other := t.TempDir() // an approved root that holds no Engine Library
	h := newAnalyzerSocketHarness(t, other)
	file := filepath.Join(h.root, "Music", "known.wav")
	writeBarredWAV(t, file, 12)
	res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked) VALUES('../Music/known.wav','known.wav','known',1,1,1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	lib := filepath.Join(h.root, "Engine Library")
	for _, c := range []struct{ name, setup string }{
		{"analyzed and locked", `UPDATE Track SET isAnalyzed=1,isBeatGridLocked=1 WHERE id=%d`},
		{"analyzed", `UPDATE Track SET isAnalyzed=1 WHERE id=%d`},
		{"rekordbox", `UPDATE Track SET pdbImportKey=9 WHERE id=%d`},
		{"locked", `UPDATE Track SET isBeatGridLocked=1 WHERE id=%d`},
		{"third-party", `INSERT INTO PerformanceData(trackId,thirdPartySourceId) SELECT %d,1`},
	} {
		// Each case starts from a clean, analyzable row.
		for _, q := range []string{
			`UPDATE Track SET isAnalyzed=0,pdbImportKey=NULL,isBeatGridLocked=0 WHERE id=%d`,
			`DELETE FROM PerformanceData WHERE trackId=%d`,
			c.setup,
		} {
			if _, err := h.db.Exec(fmt.Sprintf(q, id)); err != nil {
				t.Fatal(err)
			}
		}
		with, _ := h.post(map[string]any{"library": lib, "path": file, "source": "engine-load"})
		without, body := h.post(map[string]any{"path": file, "source": "engine-load"})
		if with != 409 || without != 409 {
			t.Errorf("%s row: with library %d, without %d %s; want 409 both", c.name, with, without, body)
		}
	}
	if _, err := h.db.Exec(`DELETE FROM PerformanceData WHERE trackId=?`, id); err != nil {
		t.Fatal(err)
	}
	// The row released: the same request now analyzes, library field or not.
	if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0,pdbImportKey=NULL,isBeatGridLocked=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	for _, req := range []map[string]any{
		{"library": lib, "path": file, "source": "engine-load"},
		{"path": file, "source": "engine-load"},
	} {
		if code, body := h.post(req); code != 200 {
			t.Errorf("%v: %d %s", req, code, body)
		}
	}
	// A track the library does not know yet is analyzed as a new one.
	fresh := filepath.Join(h.root, "Music", "fresh.wav")
	writeBarredWAV(t, fresh, 12)
	if code, body := h.post(map[string]any{"path": fresh, "source": "engine-load"}); code != 200 {
		t.Errorf("new track without library: %d %s", code, body)
	}
	// A file in a root that holds no Engine Library is refused, not analyzed unchecked.
	loose := writeTestFile(t, filepath.Join(other, "loose.wav"), testaudio.WAV(testaudio.Song(8)))
	if code, body := h.post(map[string]any{"path": loose, "source": "engine-load"}); code != 404 || !strings.Contains(string(body), "library not found") {
		t.Errorf("file without a library: %d %s", code, body)
	}
}

func writeTestFile(t *testing.T, path string, b []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
