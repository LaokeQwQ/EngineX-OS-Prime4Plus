package bridge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Only an analysis variant witnessed on import can be a missing sibling.
// Do not make DAT-only exports wait for an EXT that never existed.
func TestWriteBackWitnessedCueVariants(t *testing.T) {
	for _, tc := range []struct {
		name, unavailable, neverExisted string
	}{
		{"EXT_returns", "EXT", ""},
		{"DAT_returns", "DAT", ""},
		{"DAT_only", "", "EXT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			m, _ := issue381Stick(t, 1, false, time.Unix(1700000100, 0))
			path := func(ext string) string { return filepath.Join(m, issue381ANLZRel(1, ext)) }
			if tc.neverExisted != "" {
				for _, ext := range []string{tc.neverExisted, "2EX"} {
					if err := os.Remove(path(ext)); err != nil {
						t.Fatal(err)
					}
				}
			}
			mountNow(t, m, MountOptions{Full: true, Publish: true})
			if _, err := FillInBackground(ctx, m, FillOptions{}); err != nil {
				t.Fatal(err)
			}
			mountNow(t, m, MountOptions{Full: true, Publish: true})
			var session CueSession
			pass := func(eject bool) WriteBackResult {
				t.Helper()
				out, err := WriteBackCues(ctx, m, WriteBackOptions{Session: &session, OnEject: eject})
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			tr := trackOf(t, snapshot(t, m), issue381TrackRel(1))
			issue381WriteDeckEditToDB(t, m, tr.EngineID, 1200, "Drop", 0)
			db := openStickDB(t, m)
			if _, err := db.Exec("UPDATE Track SET lastEditTime=? WHERE id=?", tr.Edit+43, tr.EngineID); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if tc.unavailable != "" {
				p := path(tc.unavailable)
				if err := os.Rename(p, p+".offline"); err != nil {
					t.Fatal(err)
				}
				if got := pass(false); got.FilesUpdated != 0 || got.PendingTargets != 0 || got.TracksRead != 1 {
					t.Errorf("unexpected first pass %+v", got)
				}
				skipped := trackOf(t, snapshot(t, m), issue381TrackRel(1))
				if skipped.Edit != tr.Edit || !bytes.Equal(skipped.Synced, tr.Synced) || !bytes.Equal(skipped.Written, tr.Written) {
					t.Errorf("advanced past missing %s", tc.unavailable)
				}
				if _, _, clean := session.cleanScan(); clean {
					t.Error("marked an incomplete cue clean")
				}
				if err := os.Rename(p+".offline", p); err != nil {
					t.Fatal(err)
				}
			}
			wantFiles := 2
			if tc.neverExisted != "" {
				wantFiles = 1
			}
			if got := pass(true); got.TracksChanged != 1 || got.FilesUpdated != wantFiles {
				t.Errorf("write pass: %+v", got)
			}
			for _, ext := range []string{"DAT", "EXT"} {
				if ext == tc.neverExisted {
					if _, err := os.Stat(path(ext)); !os.IsNotExist(err) {
						t.Errorf("unexpected %s: %v", ext, err)
					}
					continue
				}
				a, err := rekordbox.ReadAnalysis(path(ext))
				if err != nil {
					t.Fatal(err)
				}
				if len(a.Cues) != 1 || a.Cues[0].TimeMS != 1200 {
					t.Errorf("%s: expected 1200 ms, got %+v", ext, a.Cues)
				}
			}
			if got := pass(true); got.FilesUpdated != 0 || got.TracksRead != 0 || got.PendingTargets != 0 {
				t.Fatalf("not settled: %+v", got)
			}
		})
	}
}
