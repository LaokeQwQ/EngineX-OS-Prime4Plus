package webui

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestInternalTrackIDResolvesUnicodePreservingIdentity(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const decomposed = "Cafe\u0301.mp3"
	const composed = "Café.mp3"
	if _, err = db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, filename TEXT, path TEXT);
 INSERT INTO Track VALUES (5,?,?),(9,?,?)`, decomposed, decomposed, decomposed, "Mix/"+decomposed); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	p := filepath.Join(root, composed)
	if err := os.WriteFile(p, []byte("target"), 0644); err != nil {
		t.Fatal(err)
	}
	check := func(want int64) {
		t.Helper()
		got, err := internalTrackID(context.Background(), db, root, p)
		if err != nil || got != want {
			t.Errorf("lookup returned %d, %v; want %d", got, err, want)
		}
	}
	check(5)
	// A filesystem may hold both spellings as entirely different files.
	if err := os.WriteFile(filepath.Join(root, decomposed), []byte("other"), 0644); err != nil {
		t.Fatal(err)
	}
	a, _ := os.Stat(p)
	b, _ := os.Stat(filepath.Join(root, decomposed))
	if !os.SameFile(a, b) {
		check(0)
	}
	if _, err = db.Exec(`INSERT INTO Track VALUES (1,?,?)`, composed, composed); err != nil {
		t.Fatal(err)
	}
	check(1)
}
