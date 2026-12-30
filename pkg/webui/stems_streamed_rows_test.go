package webui

import (
	"context"
	"database/sql"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// "it makes it impossible to see if a tidal track has been stem processed without loading it onto a deck" (#513): the deck is told which
// streamed rows have their Stems. A row counts when the file it swaps to is there, Engine has it as a track, and that track's Stems exist.
func TestStreamedRowsWithStemsAreNamed_513(t *testing.T) {
	data := t.TempDir()
	old := shadowDataRoot
	shadowDataRoot = data
	t.Cleanup(func() { shadowDataRoot = old })
	lib, state := internalLibrary(), t.TempDir()
	os.MkdirAll(filepath.Join(lib, "Database2"), 0o755)
	os.MkdirAll(filepath.Join(lib, "Stems"), 0o755)
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2/m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT)`); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: smToken, UIDir: t.TempDir(), StateDir: state}, nil)
	t.Cleanup(func() { s.Close() })
	numbers := map[string]string{}
	add := func(row int, scope string, tr providers.Track, file, imported, stemmed bool) {
		t.Helper()
		p := filepath.Join(data, "enginex/Stream/Stems", tr.Provider+tr.ID, tr.Title+".mp4")
		os.MkdirAll(filepath.Dir(p), 0o755)
		if file {
			os.WriteFile(p, []byte(p), 0o644)
		}
		if imported {
			if _, err := db.Exec(`INSERT INTO Track VALUES (?,?,?)`, row, p, filepath.Base(p)); err != nil {
				t.Fatal(err)
			}
		}
		if stemmed {
			os.WriteFile(filepath.Join(lib, "Stems", strconv.Itoa(row)+" 0a1b.stems"), []byte("stems"), 0o644)
		}
		if err := s.addStemmed(scope, stemmedTrack{Track: tr, Path: p}); err != nil {
			t.Fatal(err)
		}
		if tr.Provider != officialProvider && !isNASTrack(tr.Provider, tr.ID) {
			numbers[tr.Title] = strconv.FormatInt(s.tidal.addTrack(trackRef{track: tr}), 10)
		}
	}
	add(1, "tidal", providers.Track{Provider: officialProvider, ID: "tidal-77640617", Title: "Baby One", Artist: "A"}, true, true, true)
	add(2, "tidal", providers.Track{Provider: officialProvider, ID: "applemusic-5", Title: "Baby One", Artist: "A"}, true, true, true)
	add(3, "deezer", providers.Track{Provider: "deezer", ID: "3135556", Title: " Song ", Artist: "B"}, true, true, true)
	add(4, "deezer", providers.Track{Provider: "deezer", ID: "4", Title: "Still rendering", Artist: "B"}, true, true, false)
	add(5, "deezer", providers.Track{Provider: "deezer", ID: "5", Title: "Not imported", Artist: "B"}, true, false, true)
	add(6, "deezer", providers.Track{Provider: "deezer", ID: "6", Title: "File gone", Artist: "B"}, false, true, true)
	add(7, webdavScope, providers.Track{Provider: webdavScope, ID: "7", Title: "On the NAS", Artist: "B"}, true, true, true)

	want := map[string][]streamedRow{"Baby One": {{"applemusic-5", 2}, {"tidal-77640617", 1}}, "Song": {{numbers[" Song "], 3}}}
	if got, err := s.streamedStems(context.Background()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed rows with Stems: %v, %v; want %v", got, err, want)
	}
	// Under another login the same track is another row: both are marked.
	other := strconv.FormatInt(s.tidal.addTrack(trackRef{track: providers.Track{Provider: "deezer", ID: "3135556", Title: "Song", Artist: "B"}, session: "x"}), 10)
	want["Song"] = []streamedRow{{numbers[" Song "], 3}, {other, 3}}
	slices.SortFunc(want["Song"], func(a, b streamedRow) int { return strings.Compare(a.id, b.id) })
	if got, _ := s.streamedStems(context.Background()); !reflect.DeepEqual(got, want) {
		t.Fatalf("under another login: %v, want %v", got, want)
	}

	// What the deck asks for, end to end: the first question starts the look, a later one has the rows, and both a new streamed track and new
	// Stems make another look due. What made the Stems comes from the scan of the libraries.
	srv := httptest.NewServer(s)
	defer srv.Close()
	s.stemsSrc.scan = func(context.Context) ([]stems.StemFileInfo, error) {
		return []stems.StemFileInfo{{LibraryUUID: "USB-1", TrackID: 1, Engine: stems.EngineHPSS, DriveKind: "usb"},
			{LibraryUUID: "AAAA-1", TrackID: 1, Engine: stems.EngineHTDemucs, Model: "htdemucs_ft", DriveKind: "internal"},
			{LibraryUUID: "AAAA-1", TrackID: 3, Engine: stems.EngineStock, DriveKind: "internal"}}, nil
	}
	ask := func() (r struct {
		Version int
		Ready   bool
		Streams map[string]map[string]string
	}) {
		tidalGet(t, srv.URL, "/v1/enginex/stems/sources", 200, &r)
		return r
	}
	ask()
	told := map[string]map[string]string{"Baby One": {"applemusic-5": "", "tidal-77640617": "htdemucs:htdemucs_ft"}, "Song": {numbers[" Song "]: "stock", other: "stock"}}
	waitFor(t, "the deck to be told the rows", func() bool { r := ask(); return r.Ready && reflect.DeepEqual(r.Streams, told) })
	before := s.streamedStemsSignature()
	add(8, "tidal", providers.Track{Provider: officialProvider, ID: "tidal-8", Title: "New one", Artist: "A"}, true, true, false)
	added := s.streamedStemsSignature()
	if added == before {
		t.Error("a new streamed track makes no new look due")
	}
	os.WriteFile(filepath.Join(lib, "Stems", "8 0a1b.stems"), []byte("stems"), 0o644)
	os.Chtimes(filepath.Join(lib, "Stems"), time.Now(), time.Now().Add(time.Second)) // a coarse file system clock
	if s.streamedStemsSignature() == added {
		t.Error("new Stems make no new look due")
	}

	// Without the list or the library there is nothing to mark, and that is no error.
	os.Remove(filepath.Join(lib, "Database2/m.db"))
	if got, err := s.streamedStems(context.Background()); err != nil || got != nil {
		t.Fatalf("no internal library: %v, %v", got, err)
	}
}

// Rows that cannot be read just now keep their marks and are asked for again, at their own pace: the icon does not wait for a scan of every drive.
func TestStreamedRowsHaveTheirOwnPace_513(t *testing.T) {
	g := newSSRig(t)
	c := &g.s.stemsSrc
	rows, fail, sig, looks := map[string][]streamedRow{"Song": {{"9", 7}}}, error(nil), "1", 0
	c.rowsSig = func() string { g.mu.Lock(); defer g.mu.Unlock(); return sig }
	c.rows = func(context.Context) (map[string][]streamedRow, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		looks++
		return rows, fail
	}
	poll := func() (map[string][]streamedRow, int, int) {
		t.Helper()
		g.get(t, "")
		waitFor(t, "the look to end", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return !c.streamsBusy })
		c.mu.Lock()
		defer c.mu.Unlock()
		g.mu.Lock()
		defer g.mu.Unlock()
		return c.streams, c.version, looks
	}
	later := func(d time.Duration, change func()) { g.set(func() { g.now = g.now.Add(d); change() }) }
	got, _, _ := poll()
	g.waitScan(t)
	if !reflect.DeepEqual(got, rows) {
		t.Fatalf("after the first question: %v", got)
	}
	_, version, _ := poll()
	if _, _, n := poll(); n != 1 {
		t.Fatalf("nothing changed, and there were %d looks", n)
	}
	// A render ended three seconds later: the scan of the libraries is not due for a long time, this look is.
	later(streamedStemsMinGap, func() { sig, rows = "2", map[string][]streamedRow{"Song": {{"9", 7}}, "Next": {{"tidal-1", 8}}} })
	if got, v, n := poll(); len(got) != 2 || v != version+1 || n != 2 || g.calls.Load() != 1 {
		t.Fatalf("after the next render: %v, version %d (was %d), %d looks, %d scans", got, v, version, n, g.calls.Load())
	}
	later(time.Second, func() { sig = "3" })
	if _, _, n := poll(); n != 2 {
		t.Fatalf("a second look within %v", streamedStemsMinGap)
	}
	later(streamedStemsMinGap, func() { rows, fail = nil, errors.New("locked") })
	if got, v, n := poll(); len(got) != 2 || v != version+1 || n != 3 {
		t.Fatalf("after a failure: %v, version %d, %d looks", got, v, n)
	}
	later(streamedStemsMinGap, func() { fail = nil })
	if got, v, n := poll(); len(got) != 0 || v != version+2 || n != 4 {
		t.Fatalf("after it worked again: %v, version %d, %d looks", got, v, n)
	}
}

func TestStreamedCopyRejectsAnOldIDCollisionWithTidal(t *testing.T) {
	_, s := slotServer(t, "tidal", tidalAuth{AccessToken: "good", RefreshToken: "grant"})
	const id = int64(57)
	const title = "Gateway song"
	const artist = "Gateway artist"
	s.tidal.mu.Lock()
	s.tidal.tracks[id] = trackRef{track: providers.Track{Provider: "deezer", ID: "9", Title: title, Artist: artist, DurationMS: 200000}}
	s.tidal.mu.Unlock()
	dir := filepath.Join(s.shadow.dataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "stm.db")
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE Track (uri TEXT, title TEXT, artist TEXT, length INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track VALUES (?, ?, ?, ?)`, "streaming://TIDAL/Track/57", "Different song", "Someone else", 200); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if got := s.tidal.streamedCopy("streaming://TIDAL/Track/57", false); got != "" {
		t.Fatalf("collision returned copy %q", got)
	}

}
