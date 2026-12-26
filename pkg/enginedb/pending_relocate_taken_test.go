package enginedb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A queued relocation whose new path Engine has given to another row meanwhile
// (the DJ loaded the moved file from the Files view) broke Track's UNIQUE(path):
// the whole batch rolled back at every mount, and every later queued edit with it.
func TestApplyPendingSkipsARelocationEngineAlreadyHas(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbDir := filepath.Join(root, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Music"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.mp3", "b.mp3"} {
		if err := os.WriteFile(filepath.Join(root, "Music", n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, genre TEXT, comment TEXT, label TEXT, isMetadataOfPackedTrackChanged BOOLEAN, CONSTRAINT C_path UNIQUE (path))`,
		`INSERT INTO Track (id,path,filename) VALUES (1,'../Old/a.mp3','a.mp3'), (2,'../Old/b.mp3','b.mp3'), (3,'../Music/a.mp3','a.mp3')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := QueuePending(ctx, root, func(p *Pending) {
		p.Relocate = []Move{
			{ID: 1, OldPath: "../Old/a.mp3", NewPath: "../Music/a.mp3"},
			{ID: 2, OldPath: "../Old/b.mp3", NewPath: "../Music/b.mp3"},
		}
		p.TrackMetadata = []PendingTrackMetadata{{TrackID: 1, Genre: "House"}}
	}); err != nil {
		t.Fatal(err)
	}
	n, err := ApplyPending(ctx, root)
	if err != nil || n != 2 {
		t.Fatalf("apply: n=%d err=%v, want the other move and the genre", n, err)
	}
	var path1, path2, genre string
	if err := db.QueryRow(`SELECT (SELECT path FROM Track WHERE id=1),(SELECT path FROM Track WHERE id=2),(SELECT genre FROM Track WHERE id=1)`).Scan(&path1, &path2, &genre); err != nil {
		t.Fatal(err)
	}
	if path1 != "../Old/a.mp3" || path2 != "../Music/b.mp3" || genre != "House" {
		t.Fatalf("rows: %q %q %q", path1, path2, genre)
	}
	if _, err := os.Stat(filepath.Join(dbDir, PendingFile)); !os.IsNotExist(err) {
		t.Fatalf("queue still there: %v", err)
	}
}
