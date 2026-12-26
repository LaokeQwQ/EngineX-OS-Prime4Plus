package stems

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	_ "modernc.org/sqlite"
)

// #507: a lookup of one track reads only the files named after it or after its origin.
func TestScanLibraryOnlyTracks_507(t *testing.T) {
	const own, desktop = "11111111-1111-1111-1111-111111111111", "99999999-aaaa-bbbb-cccc-000000000000"
	lib := t.TempDir()
	for _, d := range []string{"Stems", "Database2"} {
		if err := os.Mkdir(filepath.Join(lib, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, title TEXT, artist TEXT, album TEXT, originTrackId INTEGER, originDatabaseUuid TEXT)`,
		`INSERT INTO Information VALUES(1, '` + own + `')`,
		`INSERT INTO Track VALUES(1, 'a.mp3', 'a.mp3', 'A', '', '', 1, '` + own + `'),
			(2, 'b.mp3', 'b.mp3', 'B', '', '', 88, '` + desktop + `')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	for _, n := range []string{"1 " + own, "2 " + own, "88 " + desktop, "77 " + desktop} {
		if err := os.WriteFile(filepath.Join(lib, "Stems", n+".stems"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	names := func(only []int64) []string {
		files, err := ScanLibrary(context.Background(), ScanOptions{LibraryRoot: lib, OnlyTracks: only})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range files {
			out = append(out, f.Filename)
		}
		slices.Sort(out)
		return out
	}
	if got, want := names([]int64{2}), []string{"2 " + own + ".stems", "88 " + desktop + ".stems"}; !slices.Equal(got, want) {
		t.Fatalf("track 2: %q, want %q", got, want)
	}
	if got := names(nil); len(got) != 4 {
		t.Fatalf("a full scan lists %q", got)
	}
}
