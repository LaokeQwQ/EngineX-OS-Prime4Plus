package webui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// The file stays what an earlier version reads (the way back to v5.4.0.4-r3): the bytes json.Marshal gives for savedTracks.
func TestTheWholeTableIsStillThePlainFile(t *testing.T) {
	floorLibrary(t)
	s := player(t, t.TempDir())
	listed(s, "a <b> & \"c\" é ", 50)
	s.tidal.addPlaylist(playlistRef{provider: "deezer", list: providers.Playlist{ID: "1", Title: "One", Count: 2}})
	s.tidal.addAlbum(albumRef{provider: "deezer", listID: "9"})
	s.tidal.saveTracks()
	file, journal := tableFiles(t, s)
	var v savedTracks
	if err := json.Unmarshal(file, &v); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(file, want) || len(v.Tracks) != 50 || len(v.Lists) != 1 || len(v.Albums) != 1 || v.Journal == 0 || len(journal) != 0 {
		t.Fatalf("file (%d rows, %d lists, %d albums, journal %d):\n%.300s\njson.Marshal:\n%.300s", len(v.Tracks), len(v.Lists), len(v.Albums), v.Journal, file, want)
	}
	empty := player(t, t.TempDir())
	empty.tidal.saveTracks()
	file, _ = tableFiles(t, empty)
	if !strings.HasPrefix(string(file), `{"next":`) || !strings.Contains(string(file), `"tracks":[],"lists":null,`) || !strings.Contains(string(file), `,"journal":`) {
		t.Fatalf("empty table: %s", file)
	}
}

// Rows, lists and albums in the journal come back after a power cut, the newest copy of each.
func TestTheJournalHoldsListsAlbumsAndTheNewestRow(t *testing.T) {
	floorLibrary(t)
	dir := t.TempDir()
	s := player(t, dir)
	s.tidal.saveTracks()
	song := providers.Track{Provider: "deezer", ID: "1", Title: "First name", Artist: "D"}
	id := s.tidal.addTrack(trackRef{track: song})
	afterSave()
	song.Title = "Second name"
	s.tidal.addTrack(trackRef{track: song})
	list := s.tidal.addPlaylist(playlistRef{provider: "deezer", list: providers.Playlist{ID: "5", Title: "Five", Count: 1}})
	album := s.tidal.addAlbum(albumRef{provider: "deezer", listID: "7"})
	afterSave()

	next := player(t, dir)
	if got := titleOf(next, id); got != "Second name" {
		t.Fatalf("row %d is %q", id, got)
	}
	if ref, ok := next.tidal.list(list); !ok || ref.list.Title != "Five" {
		t.Fatalf("list: %v %+v", ok, ref)
	}
	next.tidal.mu.Lock()
	ref, ok := next.tidal.albums[album]
	next.tidal.mu.Unlock()
	if !ok || ref.listID != "7" {
		t.Fatalf("album: %v %+v", ok, ref)
	}
}

// A line a power cut tore does not count, and nothing is appended behind it.
func TestATornJournalLineIsDroppedAndTheTableWrittenWhole(t *testing.T) {
	floorLibrary(t)
	dir := t.TempDir()
	s := player(t, dir)
	s.tidal.saveTracks()
	ids := listed(s, "x", 2)
	afterSave()
	path := filepath.Join(dir, "gateway-tracks.journal")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"t":{"id":1999999999,"track":{"id":"torn"`); err != nil {
		t.Fatal(err)
	}
	f.Close()

	next := player(t, dir)
	if titleOf(next, ids[1]) != "x 1" || titleOf(next, 1999999999) != "" {
		t.Fatalf("rows after the tear: %q %q", titleOf(next, ids[1]), titleOf(next, 1999999999))
	}
	more := listed(next, "y", 1)[0]
	afterSave()
	file, journal := tableFiles(t, next)
	if len(journal) != 0 || !bytes.Contains(file, []byte(`"y 0"`)) || !bytes.Contains(file, []byte(`"x 1"`)) || more <= ids[1] {
		t.Fatalf("after a torn journal: %d bytes of journal, row %d", len(journal), more)
	}
}

// A journal belongs to one file: one left over by a power cut between a whole write and its removal, or by an earlier version that wrote
// the file since, is not laid over it.
func TestAJournalOfAnotherFileIsNotUsed(t *testing.T) {
	floorLibrary(t)
	dir := t.TempDir()
	s := player(t, dir)
	s.tidal.saveTracks()
	song := providers.Track{Provider: "deezer", ID: "1", Title: "Old name", Artist: "D"}
	id := s.tidal.addTrack(trackRef{track: song})
	afterSave()
	path := filepath.Join(dir, "gateway-tracks.journal")
	stale, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	song.Title = "New name"
	s.tidal.addTrack(trackRef{track: song})
	s.tidal.saveTracks()
	if err := os.WriteFile(path, stale, 0o600); err != nil {
		t.Fatal(err)
	}
	next := player(t, dir)
	if got := titleOf(next, id); got != "New name" {
		t.Fatalf("the old journal was laid over the file: %q", got)
	}

	// An earlier version rewrites the file without "journal".
	file, _ := tableFiles(t, s)
	var v savedTracks
	if err := json.Unmarshal(file, &v); err != nil {
		t.Fatal(err)
	}
	v.Journal, v.Tracks[0].Track.Title = 0, "Earlier version's name"
	if err := providers.SaveJSON(s.tidal.tracksPath(), v); err != nil {
		t.Fatal(err)
	}
	again := player(t, dir)
	if got := titleOf(again, id); got != "Earlier version's name" {
		t.Fatalf("a journal was laid over an earlier version's file: %q", got)
	}
}

// A new NAS root changes what the file's rows mean, also when no row goes: the next save writes the file whole.
func TestAnotherNASRootWritesTheTableWhole(t *testing.T) {
	floorLibrary(t)
	dir := t.TempDir()
	s := player(t, dir)
	s.tidal.saveTracks()
	s.tidal.resetNAS("other root")
	listed(s, "x", 2)
	afterSave()
	file, journal := tableFiles(t, s)
	if len(journal) != 0 || !bytes.Contains(file, []byte(`"nasRoot":"other root"`)) || !bytes.Contains(file, []byte(`"x 1"`)) {
		t.Fatalf("journal %d bytes, file %s", len(journal), file)
	}
}

// folded waits until the journal has gone into the file and a row is there: the save comes a moment after the change, a longer one beside other work.
func folded(t *testing.T, s *Server, row string) (file, journal []byte) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		file, journal = tableFiles(t, s)
		if len(journal) == 0 && bytes.Contains(file, []byte(row)) || time.Now().After(end) {
			return file, journal
		}
	}
}

// The journal does not grow without end, and a quiet deck folds it into the file.
func TestTheJournalIsFoldedIntoTheTable(t *testing.T) {
	floorLibrary(t)
	min, idle := gatewayJournalMin, gatewayJournalIdle
	t.Cleanup(func() { gatewayJournalMin, gatewayJournalIdle = min, idle })

	gatewayJournalMin = 600
	s := player(t, t.TempDir())
	s.tidal.saveTracks()
	listed(s, "x", 20) // a journal of many times the limit
	afterSave()
	listed(s, "y", 1)
	file, journal := folded(t, s, `"y 0"`)
	if len(journal) != 0 || !bytes.Contains(file, []byte(`"y 0"`)) || !bytes.Contains(file, []byte(`"x 19"`)) {
		t.Fatalf("a journal past its limit was not folded: %d bytes", len(journal))
	}

	gatewayJournalMin, gatewayJournalIdle = min, 200*time.Millisecond
	quiet := player(t, t.TempDir())
	quiet.tidal.saveTracks()
	listed(quiet, "z", 2)
	file, journal = folded(t, quiet, `"z 1"`)
	if len(journal) != 0 || !bytes.Contains(file, []byte(`"z 1"`)) {
		t.Fatalf("a quiet deck did not fold its journal: %d bytes", len(journal))
	}
}

// A journal that cannot be written costs nothing but time: the next change writes the file whole, with every row.
func TestAFailedAppendWritesTheTableWholeNext(t *testing.T) {
	floorLibrary(t)
	dir := t.TempDir()
	s := player(t, dir)
	s.tidal.saveTracks()
	path := filepath.Join(dir, "gateway-tracks.journal")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	listed(s, "x", 2)
	afterSave()
	listed(s, "y", 1)
	afterSave()
	file, _ := tableFiles(t, s)
	if !bytes.Contains(file, []byte(`"x 1"`)) || !bytes.Contains(file, []byte(`"y 0"`)) {
		t.Fatalf("rows lost after a failed append: %s", file)
	}
}

// Whole writes do not follow one another while the DJ browses on: rows that come during one are appended after it.
func TestRowsThatComeDuringAWholeWriteAreAppended(t *testing.T) {
	floorLibrary(t)
	s := player(t, t.TempDir())
	s.tidal.saveTracks()
	var whole atomic.Int32
	began, goOn := make(chan struct{}), make(chan struct{})
	stateIO.Store(&stateFiles{save: func(path string, v any) error {
		if path == s.tidal.tracksPath() && whole.Add(1) == 1 {
			close(began)
			<-goOn // a big table on a slow card
		}
		return providers.SaveJSON(path, v)
	}})
	t.Cleanup(func() { stateIO.Store(nil) })
	done := make(chan struct{})
	go func() { defer close(done); s.tidal.saveTracks() }()
	<-began
	listed(s, "x", 2)
	afterSave() // their own save is due while the whole write still runs
	close(goOn)
	<-done
	for range 50 {
		if _, journal := tableFiles(t, s); bytes.Contains(journal, []byte(`"x 1"`)) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, journal := tableFiles(t, s); whole.Load() != 1 || !bytes.Contains(journal, []byte(`"x 1"`)) {
		t.Fatalf("%d whole writes, journal %q", whole.Load(), journal)
	}
}
