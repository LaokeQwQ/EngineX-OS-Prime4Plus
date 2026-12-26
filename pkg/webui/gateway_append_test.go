package webui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// afterSave waits past the save that follows a change.
func afterSave() { time.Sleep(trackSaveDelay + time.Second) }

func tableFiles(t *testing.T, s *Server) (file, journal []byte) {
	t.Helper()
	file, err := os.ReadFile(s.tidal.tracksPath())
	if err != nil {
		t.Fatal(err)
	}
	journal, _ = os.ReadFile(filepath.Join(s.cfg.StateDir, "gateway-tracks.journal"))
	return file, journal
}

// titleOf is the title of the row under a number.
func titleOf(s *Server, id int64) string {
	s.tidal.mu.Lock()
	defer s.tidal.mu.Unlock()
	return s.tidal.tracks[id].track.Title
}

// The maintainer, 2026-12-22: the longer it plays, the laggier it gets. Every list opened added its rows to the gateway's table, and
// 3 s later the whole table (up to 40,000 rows, 17 MiB) was sorted and written again: 6 s of one of the deck's cores and 125 MiB of
// memory for a few new rows. A change now goes to a journal, and every row keeps its number over a power cut.
func TestAChangedRowIsAppendedNotTheWholeTableWrittenAgain(t *testing.T) {
	floorLibrary(t)
	dir := t.TempDir()
	s := player(t, dir)
	crate := listed(s, "crate", 2000)
	s.tidal.saveTracks()
	before, _ := tableFiles(t, s)

	listed(s, "crate", 2000) // the same list opened again
	afterSave()
	file, journal := tableFiles(t, s)
	if !bytes.Equal(file, before) || len(journal) != 0 {
		t.Fatalf("a list opened again wrote %d bytes of the table and %d of the journal", len(file), len(journal))
	}

	more := listed(s, "more", 3)
	afterSave()
	file, journal = tableFiles(t, s)
	if !bytes.Equal(file, before) {
		t.Fatalf("the whole table (%d bytes) was written again for 3 new rows", len(file))
	}
	if n := bytes.Count(journal, []byte("\n")); n != 4 || len(journal) > 2048 {
		t.Fatalf("the journal of 3 new rows has %d lines, %d bytes: %s", n, len(journal), journal)
	}

	// No Close, as after a power cut: the next run has every row under its number, and gives a new song a new one.
	next := player(t, dir)
	if got := listed(next, "crate", 2000); got[0] != crate[0] || got[1999] != crate[1999] {
		t.Fatalf("the crate's numbers changed: %d..%d, were %d..%d", got[0], got[1999], crate[0], crate[1999])
	}
	if got := listed(next, "more", 3); got[0] != more[0] || got[2] != more[2] {
		t.Fatalf("the journal's rows have new numbers: %v, were %v", got, more)
	}
	if id := listed(next, "new", 1)[0]; id <= more[2] {
		t.Fatalf("a new song got %d, not above %d", id, more[2])
	}
}
