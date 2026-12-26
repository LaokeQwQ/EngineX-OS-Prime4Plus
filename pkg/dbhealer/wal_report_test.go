package dbhealer

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

// SQLite reports a blocked TRUNCATE in the first RESULT COLUMN, not as a
// statement error. A live reader must keep its snapshot and the mount report
// must distinguish a deferred checkpoint from a completed one.
func TestMountReportsDeferredWALCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dataOnly bool
	}{{"full", false}, {"data-only", true}} {
		t.Run(tc.name, func(t *testing.T) {
			mount, path := seedPopulatedS4Mount(t, 2, 1)
			w, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			mustExec(t, w, "PRAGMA journal_mode=WAL")
			read, err := w.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Rollback()
			var old string
			if err := read.QueryRow("SELECT COALESCE(title,'') FROM Track WHERE id=1").Scan(&old); err != nil {
				t.Fatal(err)
			}
			mustExec(t, w, "UPDATE Track SET title='new title' WHERE id=1")
			opts := MountOptions{DataOnly: tc.dataOnly, DeferSnapshot: true}
			r, err := HealMountWithOptions(context.Background(), mount, opts)
			if err != nil || !r.Healthy {
				t.Fatalf("heal: healthy=%v err=%v warnings=%v", r.Healthy, err, r.Warnings)
			}
			const msg = "WAL checkpoint deferred: database busy"
			if !slices.Contains(r.Warnings, msg) {
				t.Errorf("missing busy checkpoint warning in %v", r.Warnings)
			}
			var again string
			if err := read.QueryRow("SELECT COALESCE(title,'') FROM Track WHERE id=1").Scan(&again); err != nil || again != old {
				t.Fatalf("reader snapshot changed: %q, %v", again, err)
			}
			if err := read.Rollback(); err != nil {
				t.Fatal(err)
			}
			r, err = HealMountWithOptions(context.Background(), mount, opts)
			if err != nil || !r.Healthy || slices.Contains(r.Warnings, msg) {
				t.Fatalf("after release: healthy=%v warnings=%v err=%v", r.Healthy, r.Warnings, err)
			}
			var got string
			if err := w.QueryRow("SELECT title FROM Track WHERE id=1").Scan(&got); err != nil || got != "new title" {
				t.Fatalf("committed row = %q, %v", got, err)
			}
		})
	}
}
