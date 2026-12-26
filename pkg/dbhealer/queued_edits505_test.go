package dbhealer

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeEdits stands for the queue: what the heal asks of it, in order.
type fakeEdits struct {
	calls   []string
	waiting bool
	apply   func()
	noRoom  int // how often the drive does not take the queue back
}

func (e *fakeEdits) hooks() *QueuedEdits {
	return &QueuedEdits{
		Waiting: func() bool { return e.waiting },
		Apply: func(context.Context) error {
			e.calls, e.waiting = append(e.calls, "apply"), false
			if e.apply != nil {
				e.apply()
			}
			return nil
		},
		NotApplied: func(why QueuedEditsWhy) {
			e.calls = append(e.calls, []string{"no time", "damaged", "not checked"}[why])
		},
		PutBack: func() error {
			if e.noRoom > 0 {
				e.noRoom--
				e.calls = append(e.calls, "no room")
				return errors.New("no space left on device")
			}
			e.calls, e.waiting = append(e.calls, "put back"), true
			return nil
		},
	}
}

func healWithEdits(t *testing.T, mount string, budget time.Duration, e *fakeEdits) Report {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	r, err := HealMountWithOptions(ctx, mount, MountOptions{DataOnly: true, QueuedEdits: e.hooks()})
	if err != nil {
		t.Fatalf("heal: %v (%v)", err, e.calls)
	}
	return r
}

// The edits were written, and then the library proves damaged and is restored from its snapshot,
// which does not have them. They go back into the queue before it is replaced and are applied again.
func TestQueuedEditsSurviveARestoreLaterInTheSameHeal(t *testing.T) {
	editsSurviveARestore(t, &fakeEdits{waiting: true}, "apply, put back, apply")
}

// The same, and the drive does not take the queue at that moment: with the older copy in place the edits
// stood nowhere any more. It is asked again behind the restore.
func TestQueuedEditsAreKeptAtTheSecondTry(t *testing.T) {
	editsSurviveARestore(t, &fakeEdits{waiting: true, noRoom: 1}, "apply, no room, put back, apply")
}

func editsSurviveARestore(t *testing.T, e *fakeEdits, want string) {
	t.Helper()
	mount, path := seedVerifiedS4Library(t, 30, 4)
	e.apply = func() {
		if len(e.calls) > 1 {
			return
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i := 4096; i < len(b); i++ {
			b[i] = 0xA5
		}
		b[27]++ // the file's change counter: the heal's own connection reads the pages again
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := healWithEdits(t, mount, time.Minute, e)
	if got := strings.Join(e.calls, ", "); got != want || !r.RestoredFromBackup {
		t.Fatalf("calls %q, restored %v", got, r.RestoredFromBackup)
	}
	if tracks, lists, _ := queryCounts(t, path); tracks != 30 || lists != 4 {
		t.Fatalf("%d songs, %d lists", tracks, lists)
	}
}

// A damaged library is restored first, and then gets the edits.
func TestQueuedEditsWaitForTheRestoreOfADamagedLibrary(t *testing.T) {
	mount, path := seedVerifiedS4Library(t, 30, 4)
	wipeS4Playlists(t, path)
	tracks := 0
	e := &fakeEdits{waiting: true, apply: func() { tracks, _, _ = queryCounts(t, path) }}
	r := healWithEdits(t, mount, time.Minute, e)
	if got := strings.Join(e.calls, ", "); got != "apply" || tracks != 30 || !r.RestoredFromBackup {
		t.Fatalf("calls %q on %d songs, restored %v", got, tracks, r.RestoredFromBackup)
	}
}

// A library that could not be compared with its snapshot may be restored at the next mount. Edits
// written into it now would be gone with it.
func TestQueuedEditsDoNotGoIntoALibraryThatWasNotCompared(t *testing.T) {
	mount, path := seedVerifiedS4Library(t, 30, 4)
	wipeS4Playlists(t, path)
	manifest := snapshotMetaPath(mount)
	if err := os.Rename(manifest, manifest+".kept"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(manifest, 0o755); err != nil {
		t.Fatal(err)
	}
	e := &fakeEdits{waiting: true}
	healWithEdits(t, mount, time.Minute, e)
	if got := strings.Join(e.calls, ", "); got != "not checked" {
		t.Fatalf("calls %q", got)
	}
}

// The path pass stopped at its own cap, with the mount's time hardly used. The library's upkeep
// runs all the same; before, it waited for the insertion that finished the paths (#505).
func TestPathPassAtItsCapDoesNotPutTheUpkeepOff(t *testing.T) {
	cleanPathProbeCap = time.Nanosecond
	t.Cleanup(func() { cleanPathProbeCap = 500 * time.Millisecond })
	root, libUUID := seedMissingNoCandidateMount(t, 300, 3, func(int) bool { return false })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := HealMountDataOnlyContext(ctx, root, 0)
	if err != nil || !r.Healthy {
		t.Fatalf("healthy=%v err=%v", r.Healthy, err)
	}
	if last := readCleanProbeCursor(root, libUUID).lastID; last <= 0 || last >= 300 {
		t.Fatalf("the path pass was meant to stop on the way, it is at %d", last)
	}
	if r.ReanalysisPending == 0 || r.BaseHealDeferred {
		t.Fatalf("the library's upkeep did not run: pending=%d deferred=%v steps=%+v", r.ReanalysisPending, r.BaseHealDeferred, r.Steps)
	}
}
