//go:build linux

package bridge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// Checklist row 412 (the 2026-11-23 mount stall): a window over a re-export
// looks up no folder of a track it already has. On a cold FAT32 stick that walk
// of Contents/ alone outlasted the hook's time limit.
func TestMountReexportListsNoFolderOfKnownTracks(t *testing.T) {
	const tracks = 20
	mount := nextStick(t, tracks)
	mountNow(t, mount, MountOptions{Publish: true})

	// One more track, in a folder of its own.
	testfixture.Write(t, mount, "PIONEER/rekordbox/export.pdb", testfixture.LargePDB(tracks+1))
	testfixture.Write(t, mount, testfixture.LargeTrackPath(tracks+1), testfixture.MP3WithLAMETag())
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(mount, "PIONEER/rekordbox/export.pdb"), later, later); err != nil {
		t.Fatal(err)
	}

	known := map[string]bool{}
	for i := 1; i <= tracks; i++ {
		known[filepath.Dir(testfixture.LargeTrackPath(i))] = true
	}
	added := filepath.Dir(testfixture.LargeTrackPath(tracks + 1))
	if known[added] {
		t.Fatalf("fixture: the new track shares folder %s", added)
	}
	opened := map[string]int{}
	var watch func(dirs []string, step func())
	watch = func(dirs []string, step func()) {
		if len(dirs) == 0 {
			step()
			return
		}
		// watchANLZOpens reports files opened inside dir: a listing opens the
		// directory itself, so watch its parent for the directory's name.
		parent, name := filepath.Split(dirs[0])
		n := watchANLZOpens(t, filepath.Join(mount, parent), func() { watch(dirs[1:], step) })[name]
		if n > 0 {
			opened[dirs[0]] = n
		}
	}
	var folders []string
	for dir := range known {
		folders = append(folders, dir)
	}
	var res MountResult
	watch(folders, func() {
		var err error
		if res, err = ConvertAtMount(context.Background(), mount, MountOptions{}); err != nil {
			t.Fatalf("mount: %v", err)
		}
	})
	if res.Bypassed {
		t.Fatalf("the changed export was not read: %+v", res)
	}
	if len(opened) != 0 {
		t.Fatalf("the window listed folders of tracks it already had: %s", fmt.Sprint(opened))
	}
}
