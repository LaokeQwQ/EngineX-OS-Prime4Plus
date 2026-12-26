package enginedb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A queued metadata edit set a column an old or foreign library lacks (#521), and a queued Hot
// Cue a table it lacks: the statement failed, the whole batch rolled back at every mount, and no
// queued edit of the drive was ever written.
func TestApplyPendingOnALibraryWithoutTheNewerColumns(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		edit func(*Pending)
	}{
		{"metadata", func(p *Pending) {}},
		{"metadata behind a Hot Cue", func(p *Pending) { p.HotCues = []PendingCue{{TrackID: 1, Index: 0, Label: "Drop"}} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			dbDir := filepath.Join(root, "Engine Library", "Database2")
			if err := os.MkdirAll(dbDir, 0o755); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, genre TEXT, comment TEXT, label TEXT);
				INSERT INTO Track (id,path,filename) VALUES (1,'../Music/a.mp3','a.mp3')`); err != nil {
				t.Fatal(err)
			}
			if err := QueuePending(ctx, root, func(p *Pending) {
				c.edit(p)
				p.TrackMetadata = []PendingTrackMetadata{{TrackID: 1, Genre: "House", Comment: "peak", Label: "L"}}
			}); err != nil {
				t.Fatal(err)
			}
			n, err := ApplyPending(ctx, root)
			if err != nil || n != 1 {
				t.Fatalf("apply: n=%d err=%v, want the metadata edit", n, err)
			}
			var got string
			if err := db.QueryRow(`SELECT genre||'/'||comment||'/'||label FROM Track WHERE id=1`).Scan(&got); err != nil || got != "House/peak/L" {
				t.Fatalf("row: %q %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(dbDir, PendingFile)); !os.IsNotExist(err) {
				t.Fatalf("queue still there: %v", err)
			}
		})
	}
}
