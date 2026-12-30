package dbhealer

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type historySong struct {
	analysed, edited int64
	bpm              sql.NullFloat64
	key              sql.NullInt64
	track, overview  []byte
	beats, cues      []byte
}

func songOf(t *testing.T, path string, id int) (s historySong) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow(`SELECT IFNULL(t.isAnalyzed,0),t.lastEditTime,t.bpmAnalyzed,t.key,p.trackData,p.overviewWaveFormData,p.beatData,p.quickCues
		FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, id).Scan(&s.analysed, &s.edited, &s.bpm, &s.key, &s.track, &s.overview, &s.beats, &s.cues); err != nil {
		t.Fatal(path, id, err)
	}
	return s
}

// After thirty seconds of a song Engine copies its row into the history, once. When the analysis comes later, the next mount brings it: BPM, key, beat
// grid and waveform of the library's row, and nothing else of it. A row that is no copy of an analysed song of this library stays as it is, and the
// mount after it writes nothing.
func TestASongThatWasAnalysedAfterItWasPlayedIsAnalysedInTheHistory(t *testing.T) {
	mount, hm := stockHistoryMount(t)
	library := filepath.Join(filepath.Dir(hm), "m.db")
	full, bare := rawTrack(441000), rawTrack(0)
	grid, none := []byte("a grid that the library has"), []byte("a grid of nothing")
	for _, path := range []string{library, hm} {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		inHistory := path == hm
		if inHistory {
			mustExec(t, db, "INSERT OR IGNORE INTO Historylist(id,title,startTime,timezone,isDeleted) VALUES(1,'An evening',1700000000,'UTC',0)")
		}
		for i, c := range []struct {
			analysed bool   // in the library
			uuid     string // what the history says it is a copy of
			uri      string // the history's
		}{
			{true, "test-library", "streaming://TIDAL/Track/100"},
			{false, "test-library", "streaming://TIDAL/Track/101"},   // the library has none either
			{true, "another-library", "streaming://TIDAL/Track/102"}, // a song of another drive under the same number
			{true, "test-library", "streaming://TIDAL/Track/9"},      // another song has that number now
		} {
			id, uuid, uri := 100+i, "test-library", fmt.Sprintf("streaming://TIDAL/Track/%d", 100+i)
			analysed, bpm, key, blob, beats, cues := 1, any(127.5), 23, full, grid, []byte("cues of today")
			if inHistory {
				id, uuid, uri = 200+i, c.uuid, c.uri
			}
			if inHistory || !c.analysed {
				analysed, bpm, key, blob, beats = 0, nil, -1, bare, none
			}
			if inHistory {
				cues = []byte("cues of that evening")
			}
			mustExec(t, db, "INSERT INTO Track(id,uri,length,isAnalyzed,bpmAnalyzed,key,originTrackId,originDatabaseUuid) VALUES(?,?,60,?,?,?,?,?)", id, uri, analysed, bpm, key, 100+i, uuid)
			mustExec(t, db, "UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=? WHERE trackId=?", blob, append([]byte("overview "), blob...), beats, cues, id)
			if inHistory {
				mustExec(t, db, "INSERT INTO HistorylistEntity(listId,trackId,startTime) VALUES(1,?,?)", id, 1700000000+id)
			}
		}
		mustExec(t, db, "UPDATE Track SET lastEditTime=id")
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// What the rest of the heal makes of such a row is not this test's: only what this step does.
	heal := func() int {
		t.Helper()
		db, err := Open(hm, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		n, err := healHistoryAnalysis(t.Context(), db, songsOf{library: library})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := []historySong{songOf(t, hm, 200), songOf(t, hm, 201), songOf(t, hm, 202), songOf(t, hm, 203)}
	if n := heal(); n != 1 {
		t.Fatalf("%d songs, want one", n)
	}
	got, has := songOf(t, hm, 200), songOf(t, library, 100)
	if got.analysed != 1 || got.bpm != has.bpm || got.key != has.key || !bytes.Equal(got.track, has.track) || !bytes.Equal(got.overview, has.overview) || !bytes.Equal(got.beats, has.beats) {
		t.Errorf("not the library's analysis: %+v", got)
	}
	if !bytes.Equal(got.cues, before[0].cues) || got.edited != before[0].edited {
		t.Errorf("more than the analysis has changed: %q, last edit %d", got.cues, got.edited)
	}
	for i := 1; i < 4; i++ {
		if now := songOf(t, hm, 200+i); fmt.Sprint(now) != fmt.Sprint(before[i]) {
			t.Errorf("song %d has changed: %+v, it was %+v", i, now, before[i])
		}
	}
	bytesOf := func() []byte { b, _ := os.ReadFile(hm); return b }
	if was := bytesOf(); heal() != 0 || !bytes.Equal(was, bytesOf()) {
		t.Error("the second time wrote the history")
	}
	// As a part of the mount's heal it is reported.
	db, err := sql.Open("sqlite", hm)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE Track SET isAnalyzed=0,bpmAnalyzed=NULL,key=-1 WHERE id=200")
	db.Close()
	if r, err := HealMountDataOnly(mount, 1); err != nil || r.HistoryAnalysed != 1 || songOf(t, hm, 200).analysed != 1 {
		t.Fatalf("the mount: %+v, %v", r, err)
	}
}

func TestHealInternalHistorySkipsUnsupportedSchemaVersion(t *testing.T) {
	root, hm := stockHistoryMount(t)
	dir := filepath.Dir(hm)
	m := filepath.Join(dir, "m.db")
	mdb, err := sql.Open("sqlite", m)
	if err != nil {
		t.Fatal(err)
	}
	mdb.SetMaxOpenConns(1)
	mustExec(t, mdb, `INSERT INTO Track(id,uri,path,length,isAnalyzed,bpmAnalyzed,key,lastEditTime,originTrackId,originDatabaseUuid) VALUES(110,'in-its-memory.mp3','in-its-memory.mp3',60,1,127.5,23,5,110,'test-library')`)
	mustExec(t, mdb, `UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=? WHERE trackId=110`, rawTrack(441000), append([]byte("overview "), rawTrack(441000)...), []byte("a grid"))
	if err := mdb.Close(); err != nil {
		t.Fatal(err)
	}
	hdb, err := sql.Open("sqlite", hm)
	if err != nil {
		t.Fatal(err)
	}
	hdb.SetMaxOpenConns(1)
	mustExec(t, hdb, `INSERT INTO Track(id,uri,path,length,isAnalyzed,bpmAnalyzed,key,lastEditTime,originTrackId,originDatabaseUuid) VALUES(203,'in-its-memory.mp3','in-its-memory.mp3',60,0,NULL,-1,5,110,'test-library')`)
	mustExec(t, hdb, `UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=? WHERE trackId=203`, rawTrack(0), []byte("old overview"), []byte("old grid"))
	mustExec(t, hdb, `UPDATE Information SET schemaVersionMajor=99`)
	if err := hdb.Close(); err != nil {
		t.Fatal(err)
	}
	n, err := HealInternalHistory(t.Context(), root)
	if err == nil || n != 0 {
		t.Fatalf("unsupported history schema was updated: n=%d err=%v", n, err)
	}
	s := songOf(t, hm, 203)
	if s.analysed != 0 || s.bpm.Valid {
		t.Fatalf("history row changed: %+v", s)
	}
}

// The history in the unit's own memory has no mount: the same step, before Engine starts. Engine keeps a streamed song that is played from a drive in
// stm.db, and its row in the history names itself as its origin (rows of the real Engine 5.4.0). A damaged history is not written, and none is no fault.
func TestTheInternalHistoryGetsItsAnalysisToo(t *testing.T) {
	root, hm := stockHistoryMount(t)
	dir := filepath.Dir(hm)
	change := func(name string, statements ...string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		for _, s := range statements {
			mustExec(t, db, s)
		}
	}
	song := func(id int, uri string, length int, analysis, origin string) string {
		return fmt.Sprintf("INSERT INTO Track(id,uri,path,length,isAnalyzed,bpmAnalyzed,key,lastEditTime,originTrackId,originDatabaseUuid) VALUES(%d,'%s','%[2]s',%d,%s,5,%s)", id, uri, length, analysis, origin)
	}
	const address, bare = "streaming://TIDAL/Track/", "0,NULL,-1"
	blobs := "UPDATE PerformanceData SET trackData=x'0102',beatData=x'0304' WHERE trackId>=100"
	library, err := os.ReadFile(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stm.db"), library, 0o644); err != nil {
		t.Fatal(err)
	}
	change("stm.db", song(106, address+"7", 60, "1,127.5,23", "106,'streamed-library'"), song(107, address+"8", 60, "1,99,1", "107,'streamed-library'"),
		song(108, "of-the-unit.mp3", 60, "1,99,1", "108,'streamed-library'"), blobs)
	change("m.db", song(110, "in-its-memory.mp3", 60, "1,101,4", "110,'test-library'"), blobs)
	change("hm.db", song(200, address+"7", 60, bare, "200,'the-history'"), // streamed
		song(201, address+"8", 61, bare, "201,'the-history'"),          // of another length: another song
		song(202, "of-the-unit.mp3", 60, bare, "202,'the-history'"),    // no address of a streamed song
		song(203, "in-its-memory.mp3", 60, bare, "110,'test-library'")) // a file in the unit's own memory
	sound, err := os.ReadFile(hm)
	if err != nil {
		t.Fatal(err)
	}
	var page, size int64
	db, err := sql.Open("sqlite", hm)
	if err != nil {
		t.Fatal(err)
	}
	err = db.QueryRow("SELECT rootpage,(SELECT page_size FROM pragma_page_size) FROM sqlite_schema WHERE name='Historylist'").Scan(&page, &size)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Clone(sound)
	copy(damaged[(page-1)*size:page*size], bytes.Repeat([]byte{0xee}, int(size)))
	if err := os.WriteFile(hm, damaged, 0o644); err != nil {
		t.Fatal(err)
	}
	if n, err := HealInternalHistory(t.Context(), root); n != 0 || err == nil {
		t.Errorf("a damaged history: %d songs, %v", n, err)
	}
	if now, _ := os.ReadFile(hm); !bytes.Equal(now, damaged) {
		t.Error("a damaged history was written")
	}
	if err := os.WriteFile(hm, sound, 0o644); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{2, 0} {
		if n, err := HealInternalHistory(t.Context(), root); n != want || err != nil {
			t.Errorf("start %d: %d songs, %v", i, n, err)
		}
	}
	for id, want := range map[int]float64{200: 127.5, 201: 0, 202: 0, 203: 101} {
		if s := songOf(t, hm, id); s.bpm.Float64 != want || (s.analysed == 1) != (want > 0) || bytes.Equal(s.beats, []byte{3, 4}) != (want > 0) || s.edited != 5 {
			t.Errorf("song %d: %+v, want BPM %v", id, s, want)
		}
	}
	for _, name := range []string{"stm.db", "hm.db"} { // a unit that has never streamed, and one that has never played
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if n, err := HealInternalHistory(t.Context(), root); n != 0 || err != nil {
			t.Errorf("without %s: %d, %v", name, n, err)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s was made", name)
		}
	}
}

// A library that cannot be read is no reason to touch the history: it stays where it is, and the songs wait.
func TestAHistoryIsNotPutAsideForItsLibrary(t *testing.T) {
	_, hm := stockHistoryMount(t)
	db, err := Open(hm, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mustExec(t, db, "INSERT INTO Track(id,uri,length,isAnalyzed,originTrackId,originDatabaseUuid) VALUES(200,'streaming://TIDAL/Track/100',60,0,100,'test-library')")
	broken := filepath.Join(t.TempDir(), "m.db")
	if err := os.WriteFile(broken, append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte{0xee}, 8000)...), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, library := range []string{broken, filepath.Join(t.TempDir(), "none.db")} {
		var r Report
		historyAnalysis(t.Context(), db, library, &r)
		if r.HistoryAnalysed != 0 || len(r.Warnings) != 1 || len(r.QuarantinedDBs) != 0 {
			t.Errorf("%s: %+v", library, r)
		}
		var n int
		if err := db.QueryRow("SELECT count(*) FROM Track WHERE id=200 AND isAnalyzed=0").Scan(&n); err != nil || n != 1 {
			t.Errorf("the history: %d, %v", n, err)
		}
	}
}

func TestMountHealDoesNotCopyPlaceholderOverviewIntoHistory(t *testing.T) {
	root, hm := stockHistoryMount(t)
	dir := filepath.Dir(hm)
	points := func(have int) []byte {
		raw := make([]byte, 24+3*(have+1))
		binary.BigEndian.PutUint64(raw, uint64(have))
		binary.BigEndian.PutUint64(raw[8:], 1024)
		putBEFloat(raw[16:], 6459.96)
		return EncodeQCompress(raw)
	}
	mdb, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, mdb, `INSERT INTO Track(id,uri,path,length,isAnalyzed,bpmAnalyzed,key,lastEditTime,originTrackId,originDatabaseUuid) VALUES(110,'placeholder.mp3','placeholder.mp3',60,0,120,4,5,110,'test-library')`)
	mustExec(t, mdb, `UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=? WHERE trackId=110`, []byte{1, 2, 3, 4, 5}, points(568), []byte{3, 4, 5, 6, 7})
	if err := mdb.Close(); err != nil {
		t.Fatal(err)
	}
	hdb, err := sql.Open("sqlite", hm)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, hdb, `INSERT OR IGNORE INTO Historylist(id,title,startTime,timezone,isDeleted) VALUES(1,'An evening',1700000000,'UTC',0)`)
	mustExec(t, hdb, `INSERT INTO Track(id,uri,path,length,isAnalyzed,bpmAnalyzed,key,lastEditTime,originTrackId,originDatabaseUuid) VALUES(203,'placeholder.mp3','placeholder.mp3',60,0,NULL,-1,5,110,'test-library')`)
	mustExec(t, hdb, `INSERT INTO HistorylistEntity(listId,trackId,startTime) VALUES(1,203,1700000203)`)
	mustExec(t, hdb, `UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=? WHERE trackId=203`, []byte{1}, []byte{2}, []byte{3})
	if err := hdb.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := HealMountDataOnlyContext(t.Context(), root, 0); err != nil {
		t.Fatal(err)
	}
	if got := songOf(t, hm, 203); got.analysed != 0 || got.bpm.Valid {
		t.Fatalf("placeholder overview was copied into History: %+v", got)
	}
	mdb, err = sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, mdb, `UPDATE Track SET isAnalyzed=1,bpmAnalyzed=127.5 WHERE id=110`)
	mustExec(t, mdb, `UPDATE PerformanceData SET overviewWaveFormData=? WHERE trackId=110`, points(1024))
	if err := mdb.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := HealMountDataOnlyContext(t.Context(), root, 0); err != nil {
		t.Fatal(err)
	}
	got := songOf(t, hm, 203)
	if got.analysed != 1 || !got.bpm.Valid || got.bpm.Float64 != 127.5 {
		t.Fatalf("real analysis did not reach History: %+v", got)
	}
}

// Engine stores a whole analysis and now and then leaves the row unmarked (3 of 50 loads). When it came after thirty seconds of the song, the song stood in
// the history without BPM and key for good (#606). A row that only holds the stand-in of an analysis that was never finished gives nothing.
func TestAnAnalysisWithoutItsMarkComesIntoTheHistoryToo(t *testing.T) {
	root, hm := stockHistoryMount(t)
	dir := filepath.Dir(hm)
	library, err := os.ReadFile(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stm.db"), library, 0o644); err != nil {
		t.Fatal(err)
	}
	change := func(name string, statements ...string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		for _, s := range statements {
			mustExec(t, db, s)
		}
	}
	song := func(id int, uri, analysis, origin string) string {
		return fmt.Sprintf("INSERT INTO Track(id,uri,path,length,isAnalyzed,bpmAnalyzed,key,lastEditTime,originTrackId,originDatabaseUuid) VALUES(%d,'%s','%[2]s',60,%s,5,%s)", id, uri, analysis, origin)
	}
	data := func(id int, overview string) string {
		return fmt.Sprintf("UPDATE PerformanceData SET trackData=x'0102030405',overviewWaveFormData=%s,beatData=x'0304050607' WHERE trackId=%d", overview, id)
	}
	points := func(have int) string { // as the real Engine writes them: 568 of 1024 points while it works, with a grid beside it
		raw := make([]byte, 24+3*(have+1))
		binary.BigEndian.PutUint64(raw, uint64(have))
		binary.BigEndian.PutUint64(raw[8:], 1024)
		putBEFloat(raw[16:], 6459.96)
		return fmt.Sprintf("x'%x'", EncodeQCompress(raw))
	}
	const address = "streaming://TIDAL/Track/"
	whole := points(1024)
	change("stm.db", song(106, address+"7", "0,127.5,23", "106,'streamed-library'"), data(106, whole),
		song(107, address+"8", "0,120,-1", "107,'streamed-library'"), data(107, points(568)), // stopped in the middle
		song(108, address+"9", "0,NULL,-1", "108,'streamed-library'"), data(108, whole), // a grid without a tempo
		song(109, address+"10", "0,120,-1", "109,'streamed-library'"), data(109, points(0))) // stopped before the first point
	change("m.db", song(110, "unmarked.mp3", "0,101,4", "110,'test-library'"), data(110, whole))
	change("hm.db", song(200, address+"7", "0,NULL,-1", "200,'the-history'"), song(201, address+"8", "0,NULL,-1", "201,'the-history'"),
		song(202, address+"9", "0,NULL,-1", "202,'the-history'"), song(203, "unmarked.mp3", "0,NULL,-1", "110,'test-library'"),
		song(204, address+"10", "0,NULL,-1", "204,'the-history'"))
	for i, want := range []int{2, 0} {
		if n, err := HealInternalHistory(t.Context(), root); n != want || err != nil {
			t.Errorf("start %d: %d songs, %v", i, n, err)
		}
	}
	for id, want := range map[int]float64{200: 127.5, 201: 0, 202: 0, 203: 101, 204: 0} {
		if s := songOf(t, hm, id); s.bpm.Float64 != want || (s.analysed == 1) != (want > 0) || (len(s.beats) == 5) != (want > 0) || s.edited != 5 {
			t.Errorf("song %d: %+v, want BPM %v", id, s, want)
		}
	}
}
