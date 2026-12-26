package webui

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Radio and club edits often have the same display tags. Track.id is insertion
// order, not evidence that the newest edit's cues belong to the selected file.
func TestOfflineLibraryAnalysisFallbackIdentity(t *testing.T) {
	old := shadowDataRoot
	shadowDataRoot = t.TempDir()
	t.Cleanup(func() { shadowDataRoot = old })
	dir := offlineEngineDBDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	seed := func(name string) *sql.DB {
		db, err := sql.Open("sqlite", filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		for _, q := range []string{
			"CREATE TABLE Track(id INTEGER PRIMARY KEY,uri TEXT,path TEXT,title TEXT,artist TEXT,album TEXT,length INTEGER)",
			"CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY,trackData BLOB,overviewWaveFormData BLOB,beatData BLOB,quickCues BLOB,loops BLOB)",
			"INSERT INTO Track VALUES (10,'streaming://TIDAL/Track/10','../Set/Short.flac','Song','DJ','Radio Mixes',180)",
			"INSERT INTO Track VALUES (11,'streaming://TIDAL/Track/11','../Set/Long.flac','Song','DJ','Club Mixes',360)",
			"INSERT INTO PerformanceData VALUES (10,'Track','Waveform','Beat grid','Short cues','Loops')",
			"INSERT INTO PerformanceData VALUES (11,'Track','Waveform','Beat grid','Long cues','Loops')",
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return db
	}
	update := func(db *sql.DB, q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	stream := t.TempDir()
	file := filepath.Join(stream, "1001.flac")
	if err := os.WriteFile(file, buildTestFLAC("Song", "DJ", "Radio Mixes", 44100, 180), 0644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), StreamDir: stream}, nil)
	defer s.Close()
	check := func(step, want string) {
		t.Helper()
		w := offlineReq(t, s, "POST", "/v1/enginex/offline/prepare", "{\"service\":\"deezer\",\"id\":\"1001\"}", "127.0.0.1:8080", nil)
		var r offlinePrepareResp
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || !r.OK {
			t.Fatal(w.Code, w.Body.String())
		}
		b, err := os.ReadFile(r.Path + ".analysis")
		if want == "" && !r.HasAnalysis && os.IsNotExist(err) {
			return
		}
		if err != nil || !r.HasAnalysis {
			t.Errorf("%s: missing sidecar for %q: %v", step, want, err)
			return
		}
		if got := string(decodeTestRBXA1(t, b)[3]); got != want {
			t.Errorf("%s: wrong sidecar for radio edit: got %q want %q", step, got, want)
		}
	}
	stm := seed("stm.db")
	check("two streaming edits", "")
	if p, ok := lookupOfflinePerfData([]int64{10}, file, "Song", "DJ"); !ok || string(p.QuickCues) != "Short cues" {
		t.Error("exact gateway URI lost")
	}
	update(stm, "UPDATE PerformanceData SET quickCues='Short cues'")
	check("equivalent streaming duplicates", "Short cues")
	lib := seed("m.db")
	check("conflicting weak matches across stores", "")
	update(stm, "DELETE FROM Track")
	check("two local edits", "")
	update(lib, "UPDATE Track SET path='../'||id||'/1001.flac', title='Other song'")
	check("competing basename matches", "")
	rel, err := filepath.Rel(filepath.Dir(dir), file)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.ToSlash(rel), file} {
		update(lib, "UPDATE Track SET path=? WHERE id=10", path)
		check("full path wins over another basename", "Short cues")
	}
	update(lib, "UPDATE Track SET path='../10/1001.flac' WHERE id=10")
	update(lib, "DELETE FROM Track WHERE id=11")
	check("unique legacy basename", "Short cues")
	update(lib, "UPDATE Track SET path='../Set/Short.flac',title='Song',artist=NULL")
	if p, ok := lookupOfflinePerfData(nil, file, "Song", ""); !ok || string(p.QuickCues) != "Short cues" {
		t.Error("legacy missing artist lost")
	}
}
