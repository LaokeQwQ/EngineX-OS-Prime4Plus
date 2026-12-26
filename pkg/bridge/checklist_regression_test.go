package bridge

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// Checklist rows 262 and 383 (#253, #272): what the bridge keeps on the stick
// about each track stays small. The old state database held a waveform per
// track and reached gigabytes, past FAT32's file limit and slow to copy.
func TestSnapshotStaysSmallPerTrack(t *testing.T) {
	const tracks = 200
	mount := nextStick(t, tracks)
	mountNow(t, mount, MountOptions{Publish: true})
	if s := snapshot(t, mount); len(s.Tracks) != tracks {
		t.Fatalf("snapshot has %d tracks, want %d", len(s.Tracks), tracks)
	}
	entries, err := os.ReadDir(dbDir(mount))
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".rb-bridge") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
		names = append(names, e.Name())
	}
	if total == 0 {
		t.Fatalf("no bridge state in %s", dbDir(mount))
	}
	if per := total / tracks; per > 1024 {
		t.Fatalf("bridge state is %d bytes a track (%v), want at most 1024", per, names)
	}
}

// Checklist row 496: the deck's Library View choice is read from settings.conf,
// and anything else is the default three folders.
func TestReadLayoutFromSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.conf")
	if got := ReadLayout(path); got != rbstate.LayoutFolders {
		t.Fatalf("no file: %q", got)
	}
	for conf, want := range map[string]string{
		"lang=en\nrb_library_view=merged\n":  rbstate.LayoutMerged,
		"rb_library_view=device\n":           rbstate.LayoutDevice,
		"  rb_library_view=onelibrary \r\n":  rbstate.LayoutOneLibrary,
		"rb_library_view=folders\n":          rbstate.LayoutFolders,
		"rb_library_view=nonsense\n":         rbstate.LayoutFolders,
		"xrb_library_view=merged\nlang=en\n": rbstate.LayoutFolders,
	} {
		if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ReadLayout(path); got != want {
			t.Errorf("%q: %q, want %q", conf, got, want)
		}
	}
}

// Checklist row 297 (#301): the first insert already gives every track the export's own hot
// cues and loops, before the background job has read any audio or analysis file, and so does a
// re-export for a track it adds.
func TestMountPublishesTheExportsOwnCues(t *testing.T) {
	t.Setenv(rbstate.StageEnv, filepath.Join(t.TempDir(), "stage"))
	mount := filepath.Join(t.TempDir(), "stick")
	testfixture.LargeExport(t, mount, 2)
	fix3WritePlainOneLibrary(t, mount)
	cue := func(content int, name string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err = db.Exec(`INSERT INTO cue(content_id,kind,colorTableIndex,cueComment,isActiveLoop,beatLoopNumerator,beatLoopDenominator,inUsec,outUsec)
			VALUES(?,1,0,?,0,0,0,5000000,-1)`, content, name); err != nil {
			t.Fatal(err)
		}
	}
	check := func(track int, name string) {
		t.Helper()
		rows := query(t, mount, `SELECT hex(p.quickCues),p.thirdPartySourceId,p.beatData IS NULL FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.path=?`,
			"../"+testfixture.LargeTrackPath(track))
		if len(rows) != 1 {
			t.Fatalf("track %d: %d rows", track, len(rows))
		}
		blob, err := hex.DecodeString(rows[0][0])
		if err != nil {
			t.Fatal(err)
		}
		raw, err := enginedb.QUncompress(blob, 1<<20)
		if err != nil || !bytes.Contains(raw, []byte(name)) {
			t.Fatalf("track %d published without the export's cue %q: %v", track, name, err)
		}
		if rows[0][1] != "1" || rows[0][2] != "1" {
			t.Fatalf("track %d: not marked as the export's import, or already staged: %v", track, rows[0][1:])
		}
	}

	cue(1, "first insert cue")
	mountNow(t, mount, MountOptions{})
	check(1, "first insert cue")

	// A re-export with one more track, which has a cue of its own.
	testfixture.LargeExport(t, mount, 3)
	db, err := sql.Open("sqlite", filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO content(content_id,title,bpmx100,length,path,samplingRate) VALUES(3,'Track 3',12400,4,?,44100)`, "/"+testfixture.LargeTrackPath(3))
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	cue(3, "added track cue")
	later := time.Now().Add(time.Hour)
	for _, name := range []string{"export.pdb", "exportLibrary.db"} {
		if err := os.Chtimes(filepath.Join(mount, "PIONEER", "rekordbox", name), later, later); err != nil {
			t.Fatal(err)
		}
	}
	mountNow(t, mount, MountOptions{})
	check(3, "added track cue")
}
