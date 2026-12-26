package bridge_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/bridge/bridgetest"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestWriteBackRetriesUnavailableOneLibrary(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		busy bool
	}{{"control", false}, {"one_temporarily_unavailable", true}} {
		t.Run(tc.name, func(t *testing.T) {
			mount := t.TempDir()
			testfixture.LargeExport(t, mount, 2)
			p3EncryptedOneLibrary(t, mount)
			bridgetest.Import(t, mount)
			db := p3OpenDB(t, mount)
			want := testfixture.LargeTrackPath(1)
			dir := filepath.Join(mount, "Engine Library", "Database2")
			initial, err := rbstate.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			tr := initial.Tracks[rbstate.FoldPath(want)]
			if tr == nil || tr.EngineID == 0 || len(tr.Refs) != 2 {
				t.Fatalf("missing dual-library row for %s: %v", want, tr)
			}
			refs := map[rbstate.LibraryKind]uint32{}
			for _, r := range tr.Refs {
				refs[r.Kind] = r.ID
			}
			if refs[rbstate.DeviceLibrary] == 0 || refs[rbstate.OneLibrary] == 0 {
				t.Fatal("missing export references", refs)
			}
			id := tr.EngineID
			var matchedID int64
			if err := db.QueryRow("SELECT id FROM Track WHERE path=?", "../"+want).Scan(&matchedID); err != nil || matchedID != id {
				t.Fatal("snapshot/Engine row mismatch", matchedID, id, err)
			}
			t.Logf("shared path=%s Engine id=%d PDB id=%d OneLibrary id=%d", want, id, refs[rbstate.DeviceLibrary], refs[rbstate.OneLibrary])
			if _, err := db.Exec("UPDATE Track SET comment=? WHERE id=?", "Edited comment", id); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE Track SET lastEditTime=lastEditTime+7 WHERE id=?", id); err != nil {
				t.Fatal(err)
			}
			var edited int64
			if err := db.QueryRow("SELECT CAST(lastEditTime AS INTEGER) FROM Track WHERE id=?", id).Scan(&edited); err != nil || edited == tr.Edit {
				t.Fatal("unchanged or unknown edit time", tr.Edit, edited, err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			export := filepath.Join(mount, "PIONEER", "rekordbox")
			onePath := filepath.Join(export, "exportLibrary.db")
			if tc.busy {
				if err := os.WriteFile(onePath+"-wal", []byte("synthetic busy sidecar"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for pass := 1; pass <= 3; pass++ {
				res, err := bridge.WriteBackCues(ctx, mount, bridge.WriteBackOptions{SkipPreparingCheck: true})
				if err != nil {
					t.Fatalf("pass %d: %v", pass, err)
				}
				t.Logf("pass=%d checked=%d read=%d changed=%d files=%d one_updated=%v skipped=%q", pass, res.TracksChecked, res.TracksRead, res.TracksChanged, res.FilesUpdated, res.OneLibraryUpdated, res.SkippedReason)
				if pass == 1 && tc.busy {
					if err := os.Remove(onePath + "-wal"); err != nil {
						t.Fatal(err)
					}
				}
				pdb, err := rekordbox.ReadPDB(filepath.Join(export, "export.pdb"))
				if err != nil {
					t.Fatal(err)
				}
				keys := rekordbox.NewKeyCache()
				one, err := rekordbox.ReadSQLiteKeys(ctx, onePath, nil, keys)
				keys.Clear()
				if err != nil {
					t.Fatal(err)
				}
				var a, b string
				for _, tr := range pdb.Tracks {
					if tr.ID == refs[rbstate.DeviceLibrary] {
						a = tr.Comment
					}
				}
				for _, tr := range one.Tracks {
					if tr.ID == refs[rbstate.OneLibrary] {
						b = tr.Comment
					}
				}
				snap, err := rbstate.Load(dir)
				if err != nil {
					t.Fatal(err)
				}
				saved := snap.Tracks[rbstate.FoldPath(want)].Edit
				t.Logf("after pass=%d DeviceLibrary.comment=%q OneLibrary.comment=%q snapshot_at_edited_time=%v", pass, a, b, saved == edited)
				wantOne := "Edited comment"
				if tc.busy && pass == 1 {
					wantOne = "Old Comment"
				}
				if a != "Edited comment" || b != wantOne {
					t.Fatalf("pass %d: Device Library=%q, OneLibrary=%q, want %q", pass, a, b, wantOne)
				}
				complete := !tc.busy || pass > 1
				if (saved == edited) != complete {
					t.Fatalf("pass %d: snapshot edit=%v, complete=%v", pass, saved, complete)
				}
				if pass == 3 && res.FilesUpdated != 0 {
					t.Fatal("write-back did not settle")
				}

			}
		})
	}
}
