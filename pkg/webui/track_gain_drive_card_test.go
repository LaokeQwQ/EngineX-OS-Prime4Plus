package webui

import (
	"database/sql"
	"fmt"
	"hash/crc32"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// #504: a deck with an empty /data gets a card that carries another deck's loudness reading of a track (written by
// hand here, byte for byte the documented drive format: this test also pins it). Loading the track must take that
// reading from the card instead of measuring the file again. Before the drive copy existed every deck measured
// every track itself.
func TestTrackGainSecondDeckTakesTheCardsReading(t *testing.T) {
	const uuid = "9b8c7d6e-5040-4b2c-9d3e-0123456789bb"
	media := t.TempDir()
	vol := filepath.Join(media, "CARD")
	song := filepath.Join(vol, "Engine Library", "Music", "a.wav")
	dbDir := filepath.Join(vol, "Engine Library", "Database2")
	for _, d := range []string{filepath.Dir(song), dbDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(song, tgTone(-20, 1, false), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE Information(id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE Track(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, filename TEXT)`,
		`INSERT INTO Information(uuid) VALUES('` + uuid + `')`,
		`INSERT INTO Track VALUES(1, 'Music/a.wav', 'a.wav')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	fi, err := os.Stat(song)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"enginex":"loudness","v":1,"uuid":"%s"}`+"\n"+`{"t":1,"l":-9.5,"p":-0.5,"s":%d,"m":%d,"w":1766300000}`+"\n", uuid, fi.Size(), fi.ModTime().Unix())
	card := body + fmt.Sprintf(`{"end":1,"crc32":"%08x"}`+"\n", crc32.ChecksumIEEE([]byte(body)))
	readings := filepath.Join(vol, "Engine Library", ".enginex", "loudness", uuid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(readings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(readings, []byte(card), 0o644); err != nil {
		t.Fatal(err)
	}

	oldDir, oldFeed := analyzer.LoudnessDir, trackGainFeedPath
	analyzer.LoudnessDir = t.TempDir() // this deck's /data: empty
	trackGainFeedPath = filepath.Join(t.TempDir(), "track-gain")
	tgResetState()
	t.Cleanup(func() { analyzer.LoudnessDir, trackGainFeedPath = oldDir, oldFeed; tgResetState() })
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	s.shadow.mediaRoot = media
	s.shadow.dataRoot = t.TempDir()
	q := s.trackGainQueue()
	var measured atomic.Int32
	q.guard = func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) }
	q.busy = func(bool) (bool, string) { return false, "" }
	q.holdPoll = 5 * time.Millisecond
	q.measure = func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		measured.Add(1)
		return analyzer.MeasureFileLoudness(p, tk)
	}
	srv := httptest.NewServer(s)
	t.Cleanup(func() { srv.Close(); s.Close() })

	if code, _ := tgPost(t, srv.URL, "deck=1&play=0&line=0&databaseUuid="+uuid+"&trackId=1"); code != 200 {
		t.Fatalf("load: %d", code)
	}
	var e analyzer.LoudnessEntry
	ok := false
	for i := 0; i < 1000 && !ok; i++ {
		time.Sleep(10 * time.Millisecond)
		e, ok = analyzer.LookupLoudnessEntry(uuid, 1)
	}
	if !ok {
		t.Fatal("no reading after the load")
	}
	if n := measured.Load(); n != 0 || e.LUFS != -9.5 || e.PeakDB != -0.5 {
		t.Fatalf("the deck measured the track %d times (reading %.2f LUFS); the card carried -9.50", n, e.LUFS)
	}
}

// A card is exported anew on a computer and comes back: a library with another uuid, and its m.db stands at the same place and has the same number in
// the file system as the one before. The new library gets its own copy at once. Before, the unit went by the number and the copy waited for the next start.
func TestTrackGainNewLibraryInTheOldFileHasItsOwnCopy(t *testing.T) {
	f := newTdFix(t, 3)
	d := f.deck(t, "unit")
	for id := int64(1); id <= 3; id++ {
		f.measure(t, d, id, -8-float64(id))
	}
	if d.sync(t, f); len(f.driveCopy(t)) != 3 {
		t.Fatal("the first library has no copy")
	}
	const uuid = "3f2e1d0c-1111-4222-8333-444455556666"
	mdb := filepath.Join(f.vol, "Engine Library", "Database2", "m.db")
	before := fileSigOf(mdb)
	other := t.TempDir()
	tdLibrary(t, other, uuid, 3, nil)
	b, err := os.ReadFile(filepath.Join(other, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, make([]byte, 4096)...) // SQLite does not mind; the size tells the two apart whatever the clock says
	if err := os.WriteFile(mdb, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if now := fileSigOf(mdb); now.dev != before.dev || now.ino != before.ino {
		t.Fatal("the file has another number: this test shows nothing")
	}
	fi, err := os.Stat(f.files[2])
	if err != nil {
		t.Fatal(err)
	}
	if err := analyzer.RecordFileLoudness(uuid, 2, analyzer.FileLoudness{LUFS: -7.5, PeakDB: -1}, analyzer.StampOf(fi)); err != nil {
		t.Fatal(err)
	}
	if !d.s.loudnessDriveDue(mdb) {
		t.Error("the periodic pass skipped the replacement library at the same device and inode")
	}
	if got := d.sync(t, f); got.uuid != uuid {
		t.Errorf("the pass took the library for %q", got.uuid)
	}
	m, st, err := analyzer.ReadDriveLoudness(analyzer.DriveLoudnessPath(f.vol, uuid), uuid)
	if err != nil || st != analyzer.DriveOK || m[2].LUFS != -7.5 {
		t.Errorf("the new library's copy: %v %v %+v", st, err, m)
	}
	// An ordinary write to the same library must not make the timer run forever or export the copy again.
	changed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(mdb, changed, changed); err != nil {
		t.Fatal(err)
	}
	if !d.s.loudnessDriveDue(mdb) {
		t.Error("the changed m.db timestamp was not checked")
	}
	if res := d.sync(t, f); res.wrote || d.s.loudnessDriveDue(mdb) {
		t.Errorf("after checking ordinary m.db activity: %+v, still due %v", res, d.s.loudnessDriveDue(mdb))
	}
}
