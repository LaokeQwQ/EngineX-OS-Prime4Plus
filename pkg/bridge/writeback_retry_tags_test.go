package bridge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// OneLibrary supplies m.db's comment; a classic-only tag is not a deck
// edit. A pending format after a cue edit must not authorize tag writes.
func TestWriteBackRetryKeepsIndependentTags(t *testing.T) {
	for _, tc := range []struct {
		name                string
		retryBusy, undoTags bool
	}{
		{"cue_recovered", false, false},
		{"cue_still_busy", true, false},
		{"undo_real_deck_tag_edit", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			m, _ := issue381Stick(t, 2, true, time.Unix(1700000100, 0))
			pdb := filepath.Join(m, "PIONEER", "rekordbox", "export.pdb")
			one := filepath.Join(filepath.Dir(pdb), "exportLibrary.db")
			original, err := os.ReadFile(pdb)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.undoTags {
				original, err = rekordbox.RewritePDBMetadata(original, map[uint32]rekordbox.Metadata{1: {Comment: "Classic only"}})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(pdb, original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			mountNow(t, m, MountOptions{Full: true, Publish: true})
			issue381StageTracks(t, m, 1, 2)
			mountNow(t, m, MountOptions{Full: true, Publish: true})
			pass := func() WriteBackResult {
				t.Helper()
				// Start cold each time: the decision has to survive a new session.
				res, err := WriteBackCues(ctx, m, WriteBackOptions{})
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			if res := pass(); res.FilesUpdated != 0 {
				t.Fatalf("baseline: %+v", res)
			}
			track := func() *rbstate.Track { return trackOf(t, snapshot(t, m), issue381TrackRel(1)) }
			tr := track()
			if tr.Synced == nil || len(tr.Refs) != 2 || len(tr.MetaDigest) == 0 {
				t.Fatal("expected settled dual-library track")
			}
			edit := func(stamp int64, comment string) {
				t.Helper()
				db := openStickDB(t, m)
				if tc.undoTags {
					if _, err := db.Exec("UPDATE Track SET comment=? WHERE id=?", comment, tr.EngineID); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := db.Exec("UPDATE Track SET lastEditTime=? WHERE id=?", stamp, tr.EngineID); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			issue381WriteDeckEditToDB(t, m, tr.EngineID, 1200, "Drop", 0)
			edit(tr.Edit+7, "Deck edited")
			if err := os.WriteFile(one+"-wal", []byte("busy"), 0600); err != nil {
				t.Fatal(err)
			}
			checkClassic := func(comment string) {
				t.Helper()
				lib, err := rekordbox.ReadPDB(pdb)
				if err != nil {
					t.Fatal(err)
				}
				if got := lib.Tracks[0].Comment; got != comment {
					t.Errorf("Device Library comment = %q, want %q", got, comment)
				}
				if !tc.undoTags {
					got, err := os.ReadFile(pdb)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(original, got) {
						t.Error("cue-only retry rewrote export.pdb")
					}
				}
			}
			for i := 0; i < 2; i++ {
				if i == 1 && !tc.retryBusy {
					break
				}
				res := pass()
				if res.PendingTargets != 1 || track().WriteBackPending != 1<<rbstate.OneLibrary || res.OneLibraryUpdated {
					t.Fatalf("pass %d: lost pending target: %+v", i, res)
				}
				if tc.undoTags {
					checkClassic("Deck edited")
				} else {
					checkClassic("Classic only")
				}
			}
			if tc.undoTags {
				edit(tr.Edit+8, "")
			}
			if err := os.Remove(one + "-wal"); err != nil {
				t.Fatal(err)
			}
			if res := pass(); res.PendingTargets != 0 || track().WriteBackPending != 0 || !res.OneLibraryUpdated {
				t.Fatalf("recovery: %+v", res)
			}
			if tc.undoTags {
				checkClassic("")
			} else {
				checkClassic("Classic only")
			}
			lib, err := rekordbox.ReadSQLite(ctx, one, nil)
			if err != nil {
				t.Fatal(err)
			}
			if row := lib.Tracks[0]; row.Comment != "" || len(row.Cues) != 1 || row.Cues[0].TimeMS != 1200 {
				t.Fatalf("OneLibrary after recovery: %+v", row)
			}
			if res := pass(); res.FilesUpdated != 0 || res.PendingTargets != 0 {
				t.Fatalf("not settled: %+v", res)
			}
		})
	}
}
