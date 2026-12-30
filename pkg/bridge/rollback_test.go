package bridge

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// cutOff leaves the stick's library as a change that was cut off does: pages of the change are written, and the journal that undoes
// them lies beside it. Made by copying both while a change that does not fit into SQLite's memory is under way.
func cutOff(t *testing.T, mount string) {
	t.Helper()
	p := filepath.Join(dbDir(mount), "m.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=DELETE", "PRAGMA cache_size=1", "PRAGMA cache_spill=1", "BEGIN IMMEDIATE",
		"UPDATE Track SET comment = 'half of a change ' || hex(randomblob(4000))"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	held := t.TempDir()
	copyOne := func(from, to string) {
		in, err := os.Open(from)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		out, err := os.Create(to)
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		if _, err := io.Copy(out, in); err != nil {
			t.Fatal(err)
		}
	}
	copyOne(p, filepath.Join(held, "m.db"))
	copyOne(p+"-journal", filepath.Join(held, "m.db-journal"))
	if _, err := db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	copyOne(filepath.Join(held, "m.db"), p)
	copyOne(filepath.Join(held, "m.db-journal"), p+"-journal")
}

// A rekordbox stick pulled while its library was being updated: the journal beside the library has to be played back, and the window
// began with a look that only reads. Every insertion from then on failed with "attempt to write a readonly database".
func TestAChangeThatWasCutOffIsUndoneAtTheNextInsertion(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	before := query(t, mount, "SELECT path, comment FROM Track ORDER BY path")
	cutOff(t, mount)
	// Where Engine may have the library open (by hand, or behind the visible mount) the journal is left alone.
	_, _ = ConvertAtMount(context.Background(), mount, MountOptions{})
	if st, err := os.Stat(filepath.Join(dbDir(mount), "m.db-journal")); err != nil || st.Size() == 0 {
		t.Fatalf("the journal was touched although the drive may be in use: %v", err)
	}
	if _, err := ConvertAtMount(context.Background(), mount, MountOptions{Unseen: true}); err != nil {
		t.Fatalf("the next insertion: %v", err)
	}
	if st, err := os.Stat(filepath.Join(dbDir(mount), "m.db-journal")); err == nil && st.Size() > 0 {
		t.Errorf("a journal is left: %d bytes", st.Size())
	}
	if got := query(t, mount, "SELECT path, comment FROM Track ORDER BY path"); len(got) != len(before) || got[0][1] != before[0][1] {
		t.Errorf("the library after it: %v, want %v", got, before)
	}
}
