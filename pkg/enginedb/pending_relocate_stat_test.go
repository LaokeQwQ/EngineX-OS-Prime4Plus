package enginedb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestApplyPendingRelocateStatErrors(t *testing.T) {
	t.Run("permanent_errors_are_dropped", func(t *testing.T) {
		f := newPortions505(t, 4)
		if err := os.WriteFile(filepath.Join(f.root, "NotDir"), []byte("file"), 0o644); err != nil {
			t.Fatal(err)
		}
		long := "../" + strings.Repeat("x", 300) + "/3.mp3"
		if err := writePending(pendingPath(f.root), Pending{Relocate: []Move{
			{ID: 1, OldPath: f.old(1), NewPath: "../Missing/1.mp3"},
			{ID: 2, OldPath: f.old(2), NewPath: "../NotDir/2.mp3"},
			{ID: 3, OldPath: f.old(3), NewPath: long},
			{ID: 4, OldPath: f.old(4), NewPath: f.new(4)},
		}}); err != nil {
			t.Fatal(err)
		}
		res, err := ApplyPendingEdits(context.Background(), f.root)
		if err != nil || res.Applied != 1 || res.Left.Total() != 0 || HasPending(f.root) {
			t.Fatalf("result=%+v err=%v pending=%v", res, err, HasPending(f.root))
		}
		var got string
		db, err := sql.Open("sqlite", filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.QueryRow(`SELECT path FROM Track WHERE id=4`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != f.new(4) {
			t.Fatalf("track 4 path=%q, want %q", got, f.new(4))
		}
	})

	for _, transient := range []error{syscall.EIO, syscall.EACCES} {
		t.Run(transient.Error(), func(t *testing.T) {
			oldStat := statRelocate
			t.Cleanup(func() { statRelocate = oldStat })
			f := newPortions505(t, 1)
			if err := writePending(pendingPath(f.root), Pending{Relocate: []Move{{ID: 1, OldPath: f.old(1), NewPath: f.new(1)}}}); err != nil {
				t.Fatal(err)
			}
			wantPath := filepath.Join(f.root, "Engine Library", filepath.FromSlash(f.new(1)))
			statRelocate = func(path string) (os.FileInfo, error) {
				if path == wantPath {
					return nil, &os.PathError{Op: "stat", Path: path, Err: transient}
				}
				return os.Stat(path)
			}
			res, err := ApplyPendingEdits(context.Background(), f.root)
			if err != nil || res.Applied != 0 || res.Left.Relocate != 1 || res.Why != PendingFailed || !strings.Contains(res.Detail, transient.Error()) || !HasPending(f.root) {
				t.Fatalf("transient result=%+v err=%v pending=%v", res, err, HasPending(f.root))
			}
			statRelocate = os.Stat
			res, err = ApplyPendingEdits(context.Background(), f.root)
			if err != nil || res.Applied != 1 || res.Left.Total() != 0 || HasPending(f.root) {
				t.Fatalf("retry result=%+v err=%v pending=%v", res, err, HasPending(f.root))
			}
		})
	}

	t.Run("transient_keeps_only_failing_move", func(t *testing.T) {
		f := newPortions505(t, 3)
		posMS := 2000.0
		if err := writePending(pendingPath(f.root), Pending{
			HotCues: []PendingCue{{TrackID: 1, Index: 0, Label: "mine", Color: "#123456", PositionMS: &posMS}},
			Relocate: []Move{
				{ID: 2, OldPath: f.old(2), NewPath: f.new(2)},
				{ID: 3, OldPath: f.old(3), NewPath: f.new(3)},
			},
		}); err != nil {
			t.Fatal(err)
		}
		badPath := filepath.Join(f.root, "Engine Library", filepath.FromSlash(f.new(2)))
		oldStat := statRelocate
		t.Cleanup(func() { statRelocate = oldStat })
		statRelocate = func(path string) (os.FileInfo, error) {
			if path == badPath {
				return nil, &os.PathError{Op: "stat", Path: path, Err: syscall.EIO}
			}
			return os.Stat(path)
		}
		res, err := ApplyPendingEdits(context.Background(), f.root)
		if err != nil || res.Applied != 2 || res.Left.Relocate != 1 || res.Left.Total() != 1 || res.Why != PendingFailed || !strings.Contains(res.Detail, syscall.EIO.Error()) || !HasPending(f.root) {
			t.Fatalf("mixed result=%+v err=%v pending=%v", res, err, HasPending(f.root))
		}
		counts, note, err := ReadPendingState(f.root)
		if err != nil || counts.Relocate != 1 || note == nil || note.Why != PendingFailed || !strings.Contains(note.Detail, syscall.EIO.Error()) {
			t.Fatalf("pending state counts=%+v note=%+v err=%v", counts, note, err)
		}
		db, err := sql.Open("sqlite", filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		var path2, path3 string
		if err := db.QueryRow(`SELECT path FROM Track WHERE id=2`).Scan(&path2); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT path FROM Track WHERE id=3`).Scan(&path3); err != nil {
			db.Close()
			t.Fatal(err)
		}
		var cues []byte
		if err := db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=1`).Scan(&cues); err != nil {
			db.Close()
			t.Fatal(err)
		}
		db.Close()
		if path2 != f.old(2) || path3 != f.new(3) || cueSlotPos(t, cues, 0) != 88200 {
			t.Fatalf("partial apply: path2=%q path3=%q cue=%v", path2, path3, cueSlotPos(t, cues, 0))
		}
		statRelocate = os.Stat
		res, err = ApplyPendingEdits(context.Background(), f.root)
		if err != nil || res.Applied != 1 || res.Left.Total() != 0 || HasPending(f.root) {
			t.Fatalf("retry result=%+v err=%v pending=%v", res, err, HasPending(f.root))
		}
	})
}

func TestApplyPendingRelocateDestinationValidation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		setup       func(*testing.T, portions505)
		wantApplied int
		wantPath    func(portions505) string
	}{
		{
			name: "folder", setup: func(t *testing.T, f portions505) {
				if err := os.Remove(filepath.Join(f.root, "New", "001.mp3")); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(f.root, "New", "001.mp3"), 0o755); err != nil {
					t.Fatal(err)
				}
			}, wantPath: func(f portions505) string { return f.old(1) },
		},
		{
			name: "other_size", setup: func(t *testing.T, f portions505) {
				if err := os.WriteFile(filepath.Join(f.root, "New", "001.mp3"), make([]byte, 200), 0o644); err != nil {
					t.Fatal(err)
				}
			}, wantPath: func(f portions505) string { return f.old(1) },
		},
		{
			name: "old_file_back", setup: func(t *testing.T, f portions505) {
				if err := os.WriteFile(filepath.Join(f.root, "New", "001.mp3"), make([]byte, 100), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(f.root, "Music"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(f.root, "Music", "001.mp3"), make([]byte, 100), 0o644); err != nil {
					t.Fatal(err)
				}
			}, wantPath: func(f portions505) string { return f.old(1) },
		},
		{
			name: "unchanged", setup: func(t *testing.T, f portions505) {
				if err := os.WriteFile(filepath.Join(f.root, "New", "001.mp3"), make([]byte, 100), 0o644); err != nil {
					t.Fatal(err)
				}
			}, wantApplied: 1, wantPath: func(f portions505) string { return f.new(1) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPortions505(t, 1)
			db, err := sql.Open("sqlite", filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE Track SET fileBytes=100 WHERE id=1`); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, f)
			if err := writePending(pendingPath(f.root), Pending{Relocate: []Move{{ID: 1, OldPath: f.old(1), NewPath: f.new(1), Tier: TierExact}}}); err != nil {
				t.Fatal(err)
			}
			res, err := ApplyPendingEdits(context.Background(), f.root)
			if err != nil || res.Applied != tc.wantApplied || res.Left.Total() != 0 || HasPending(f.root) {
				t.Fatalf("result=%+v err=%v pending=%v", res, err, HasPending(f.root))
			}
			db, err = sql.Open("sqlite", filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			var got string
			if err := db.QueryRow(`SELECT path FROM Track WHERE id=1`).Scan(&got); err != nil {
				db.Close()
				t.Fatal(err)
			}
			db.Close()
			if got != tc.wantPath(f) {
				t.Fatalf("path=%q, want %q", got, tc.wantPath(f))
			}
		})
	}
}
