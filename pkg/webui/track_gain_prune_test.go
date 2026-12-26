package webui

import (
	"bytes"
	"database/sql"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

const (
	tgOtherUUID = "2c8f1e0a-5040-4b1d-9a77-0123456789ab"
	tgEmptyUUID = "3d9a2f1b-5040-4c2e-8b66-0123456789cd"
)

func tgReading(t *testing.T, uuid string, id int64) {
	t.Helper()
	if err := analyzer.RecordFileLoudness(uuid, id, analyzer.FileLoudness{LUFS: -14, PeakDB: -1}, analyzer.FileStamp{Size: 1, MTime: 1}); err != nil {
		t.Fatal(err)
	}
}

func tgHas(uuid string, id int64) bool {
	_, ok := analyzer.LookupLoudnessEntry(uuid, id)
	return ok
}

// tgCopy puts on another drive a library with the uuid given and the Track ids given (no audio).
func tgCopy(t *testing.T, media, drive, uuid string, ids ...int64) {
	t.Helper()
	dir := filepath.Join(media, drive, "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE Information(id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE Track(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, filename TEXT)`, // as Engine's
		`INSERT INTO Information(uuid) VALUES('` + uuid + `')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		if _, err := db.Exec(`INSERT INTO Track VALUES(?, '', '')`, id); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) > 0 { // Engine's mark: tracks up to 1000 were in this library once
		if _, err := db.Exec(`UPDATE sqlite_sequence SET seq = 1000 WHERE name = 'Track'`); err != nil {
			t.Fatal(err)
		}
	}
}

func tgRunBackfill(t *testing.T, f *tgFix) trackGainBackfillStatus {
	t.Helper()
	if code, _ := tgBackfill(t, f.srv.URL, "POST"); code != http.StatusAccepted {
		t.Fatalf("backfill start: %d", code)
	}
	return tgWaitBackfill(t, f.srv.URL, "done")
}

// #504: a reading whose track left the library stayed in the deck's loudness sidecar for good. The backfill reads
// every row of every mounted library: it drops those readings, keeps every track still in a mounted copy of the
// library (row without a path included), and leaves the sidecars of libraries that are not mounted alone.
func TestTrackGainBackfillDropsReadingsOfTracksThatLeft(t *testing.T) {
	var logs syncBuffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := newTgFix(t, nil)
	for _, id := range []int64{5, 8, 99, 100, 101} { // 5 streaming, 8 a row without a path: both still in the library
		tgReading(t, tgLibUUID, id)
	}
	tgReading(t, tgOtherUUID, 99)              // a library whose drive is not plugged in
	tgCopy(t, f.media, "COPY", tgLibUUID, 101) // a second copy of the library on another drive has track 101
	tgReading(t, tgEmptyUUID, 7)
	tgCopy(t, f.media, "EMPTY", tgEmptyUUID) // a mounted library without a single track keeps what it had

	tgRunBackfill(t, f)
	for id, want := range map[int64]bool{5: true, 8: true, 99: false, 100: false, 101: true} {
		if got := tgHas(tgLibUUID, id); got != want {
			t.Errorf("track %d reading kept=%v, want %v", id, got, want)
		}
	}
	if !tgHas(tgOtherUUID, 99) {
		t.Error("the reading of a library that is not mounted was dropped")
	}
	if !tgHas(tgEmptyUUID, 7) {
		t.Error("the reading of a mounted library without tracks was dropped")
	}
	if !strings.Contains(logs.String(), "dropped the readings of 2 tracks no longer in library "+tgLibUUID) {
		t.Errorf("no log line for the dropped readings:\n%s", logs.String())
	}
}

// A library that cannot be read (here a damaged m.db) may be a copy holding the rows: nothing is dropped.
func TestTrackGainBackfillKeepsReadingsWhenALibraryIsUnreadable(t *testing.T) {
	f := newTgFix(t, nil)
	tgReading(t, tgLibUUID, 99)
	bad := filepath.Join(f.media, "BAD", "Engine Library", "Database2", "m.db")
	if err := os.MkdirAll(filepath.Dir(bad), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, bytes.Repeat([]byte("not a database "), 400), 0o644); err != nil {
		t.Fatal(err)
	}
	st := tgRunBackfill(t, f)
	if !tgHas(tgLibUUID, 99) {
		t.Error("a reading was dropped while a library could not be read")
	}
	if st.Libraries != 1 || len(st.ScanError) != 0 {
		t.Errorf("the damaged library changed the scan: %+v", st)
	}
}

// Without a backfill, the queue drops them once per library and process, after the first reading it writes for the
// library while the decks are free.
func TestTrackGainQueuePrunesOncePerLibrary(t *testing.T) {
	f := newTgFix(t, nil)
	f.s.trackGainQ.prune = f.s.trackGainPruneLibrary
	tgReading(t, tgLibUUID, 99)
	tgReading(t, tgOtherUUID, 99)
	f.post(t, "deck=1&play=0&line=0&"+tgByID(1))
	f.waitDone(t, 1)
	// The prune follows the reading on the worker, after the deck is told.
	for i := 0; i < 500 && tgHas(tgLibUUID, 99); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if tgHas(tgLibUUID, 99) {
		t.Fatal("the reading of track 99 (not in the library) is still there after the first measurement")
	}
	if !tgHas(tgLibUUID, 1) || !tgHas(tgOtherUUID, 99) {
		t.Error("a reading that must stay was dropped")
	}
	// Once per library and process: a later reading does not read the library again.
	tgReading(t, tgLibUUID, 98)
	f.post(t, "deck=2&play=0&line=0&"+tgByID(2))
	f.waitDone(t, 2)
	time.Sleep(300 * time.Millisecond)
	if !tgHas(tgLibUUID, 98) {
		t.Error("the library was pruned a second time in the same process")
	}
}
