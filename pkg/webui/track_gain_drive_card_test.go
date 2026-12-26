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
