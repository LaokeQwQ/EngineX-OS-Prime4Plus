package bridge

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// A write-back pass that fails before its renames (a full stick) left its staged copies beside rekordbox's files. The next
// pass writes a new mark that does not name them, so nothing ever removed them, and every try on a full stick added a set.
func TestAFailedWriteBackPassLeavesNoStagedCopies(t *testing.T) {
	mount, _ := issue381Stick(t, 2, true, time.Unix(1700000000, 0))
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	tr := trackOf(t, s, issue381TrackRel(1))
	if !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), rbstate.Rules) {
		t.Fatal("the load filled nothing")
	}
	rules8Edit(t, mount, tr.EngineID, 1, 1000, 1700001001)
	staged := func() (out []string) {
		if err := filepath.WalkDir(filepath.Join(mount, "PIONEER"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && stagedName(d.Name()) {
				out = append(out, d.Name())
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	full := errors.New("no space left on device")
	_, err := WriteBackCues(context.Background(), mount, WriteBackOptions{DateDir: "2026-12-23", SkipPreparingCheck: true,
		BeforeRename: func(string) error { return full }})
	if !errors.Is(err, full) {
		t.Fatalf("the pass: %v", err)
	}
	if left := staged(); len(left) != 0 {
		t.Fatalf("staged copies left on the stick: %v", left)
	}
	if res := passNow(t, mount); res.TracksChanged != 1 || res.FilesUpdated == 0 || len(staged()) != 0 {
		t.Fatalf("the next pass: %+v, staged %v", res, staged())
	}
}
