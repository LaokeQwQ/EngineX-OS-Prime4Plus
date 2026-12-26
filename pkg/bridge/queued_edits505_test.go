package bridge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// queueCue505 queues a hot cue for a song that has cue data and returns a look at whether it is there.
func queueCue505(t *testing.T, mount string) (applied func() bool) {
	t.Helper()
	id := query(t, mount, `SELECT min(trackId) FROM PerformanceData WHERE quickCues IS NOT NULL`)[0][0]
	path := query(t, mount, `SELECT path FROM Track WHERE id=`+id)[0][0]
	var n int64
	for _, c := range id {
		n = n*10 + int64(c-'0')
	}
	if err := enginedb.QueuePending(context.Background(), mount, func(p *enginedb.Pending) {
		p.HotCues = append(p.HotCues, enginedb.PendingCue{TrackID: n, Index: 7, Label: "asked for", Color: "#FF0000"})
	}); err != nil {
		t.Fatal(err)
	}
	return func() bool {
		t.Helper()
		db := p2OpenDB(t, mount)
		defer db.Close()
		var blob []byte
		if err := db.QueryRow(`SELECT p.quickCues FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.path=?`, path).Scan(&blob); err != nil {
			t.Fatal(err)
		}
		raw, err := enginedb.QUncompress(blob, 64<<10)
		return err == nil && bytes.Contains(raw, []byte("asked for"))
	}
}

// #505 for a stick with a rekordbox library: the time an insertion gives to optional work is over, the
// time to the kill is not. The DJ's edits are not optional work.
func TestQueuedEditsHaveTheWindowsTimeNotTheOptionalOne(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	stageAll(t, mount)
	mountNow(t, mount, MountOptions{Publish: true})
	applied := queueCue505(t, mount)
	windowNow = func() time.Time { return time.Now().Add(insertBudget) }
	t.Cleanup(func() { windowNow = time.Now })
	out := captureLog(t)
	mountNow(t, mount, MountOptions{Deadline: time.Now().Add(time.Minute)})
	if !applied() || queueLeft505(mount) {
		t.Fatalf("the queued edit was not applied\n%s", out)
	}
	if !strings.Contains(out.String(), "queued edits") || !strings.Contains(out.String(), "1 applied, 0 left") {
		t.Fatalf("the journal does not say it:\n%s", out)
	}
}

// The window that leaves a new export to the job, and the one that swaps the job's library in, gave
// queued edits no time at all. They get it in the first, and the swap does not lose them.
func TestQueuedEditsInAWindowThatLeavesTheExportToTheJob(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	stageAll(t, mount)
	mountNow(t, mount, MountOptions{Publish: true})
	applied := queueCue505(t, mount)

	export := filepath.Join(mount, "PIONEER/rekordbox/export.pdb")
	testfixture.Write(t, mount, "PIONEER/rekordbox/export.pdb", testfixture.PDBNamed([5]string{testfixture.UnicodeName, "two.flac", "three.wav", "four.wav", "five.wav"}, "Changed"))
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(export, later, later); err != nil {
		t.Fatal(err)
	}
	const slack = time.Minute
	windowNow = func() time.Time { return time.Now().Add(slack) }
	t.Cleanup(func() { windowNow = time.Now })
	short := func() MountOptions {
		return MountOptions{Deadline: time.Now().Add(slack + spare + 20*time.Millisecond), StartBackground: func() error { return nil }}
	}
	out := captureLog(t)
	mountNow(t, mount, short())
	if !strings.Contains(out.String(), "leaves the exports to the job") {
		t.Fatalf("the window did not leave the export to the job:\n%s", out)
	}
	if !applied() || queueLeft505(mount) {
		t.Fatalf("the queued edit waits for another insertion:\n%s", out)
	}
	mustFill(t, mount, FillOptions{})
	mountNow(t, mount, short())
	if !strings.Contains(out.String(), "swapped in") {
		t.Fatalf("the job's library was not swapped in:\n%s", out)
	}
	if !applied() {
		t.Fatalf("the edit is not in the library the job made:\n%s", out)
	}
}

func queueLeft505(mount string) bool {
	_, err := os.Stat(filepath.Join(dbDir(mount), enginedb.PendingFile))
	return err == nil
}
