package bridge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

func TestDiscoveryCleanupRespectsActiveWriteBack(t *testing.T) {
	mount := t.TempDir()
	db := filepath.Join(mount, "Engine Library", "Database2")
	stage := filepath.Join(mount, "PIONEER", "USBANLZ", "P001")
	for _, dir := range []string{db, stage} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	partial := filepath.Join(stage, ".enginex-wb-active.tmp")
	marker := filepath.Join(db, writeBackMarkName)
	if err := os.WriteFile(partial, []byte("staged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("PIONEER/USBANLZ/P001\n"), 0600); err != nil {
		t.Fatal(err)
	}
	unlock, err := rbstate.LockVolume(mount, 0)
	if err != nil {
		t.Fatal(err)
	}
	removedWhileLocked := CleanWriteBackLeftoversWithKeys(mount, nil)
	for _, file := range []string{partial, marker} {
		if _, err := os.Stat(file); err != nil {
			t.Errorf("active write lost %s: %v", filepath.Base(file), err)
		}
	}
	unlock()
	if removedWhileLocked != 0 {
		t.Errorf("removed %d active temporary files", removedWhileLocked)
	}
	if n := CleanWriteBackLeftoversWithKeys(mount, nil); n != 1 {
		t.Errorf("idle recovery removed %d files, want 1", n)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("idle recovery left the marker: %v", err)
	}
}

func TestIssue394WatcherWaitsForWriterLock(t *testing.T) {
	mount := p4ImportedStick(t)
	locked, release, err := rbstate.HoldVolume(context.Background(), mount, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !rbstate.VolumeHeld(locked, mount) {
		t.Fatal("test lacks writer lock")
	}
	tmp := filepath.Join(mount, "PIONEER", "USBANLZ", "P001", ".enginex-wb-inflight.tmp")
	if err := os.WriteFile(tmp, []byte("live writer"), 0600); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(dbDir(mount), writeBackMarkName)
	if err := os.WriteFile(mark, []byte("PIONEER/USBANLZ/P001\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w, _, cancel, done := p4StartWatcher(t, mount, time.Second)
	defer func() { cancel(); <-done }()
	w.mu.Lock()
	st := w.sticks[mount]
	w.mu.Unlock()
	if st == nil {
		t.Fatal("watcher did not discover the stick")
	}
	time.Sleep(120 * time.Millisecond)
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("watcher touched active staging before the writer released: %v", err)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("watcher touched active marker: %v", err)
	}
	// Simulate the writer finishing its atomic publish while its lock is held.
	if err := os.Rename(tmp, tmp+".published"); err != nil {
		t.Fatalf("writer could not publish: %v", err)
	}
	orphan := filepath.Join(filepath.Dir(tmp), ".enginex-wb-abandoned.tmp")
	if err := os.WriteFile(orphan, []byte("orphan"), 0600); err != nil {
		t.Fatal(err)
	}
	release()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(orphan); os.IsNotExist(err) {
			if _, err := os.Stat(tmp + ".published"); err != nil {
				t.Fatalf("published file removed: %v", err)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("watcher did not clean the abandoned staging file after release")
}

func TestCleanupEntryPointsRespectHeldVolume(t *testing.T) {
	mount := t.TempDir()
	dir := filepath.Join(mount, "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	ctx, release, err := rbstate.HoldVolume(context.Background(), mount, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, tc := range []struct {
		name  string
		clean func() int
	}{
		{"plain", func() int { return CleanWriteBackLeftovers(mount) }},
		{"context", func() int { return CleanWriteBackLeftoversCtx(context.Background(), mount) }},
		{"contextKeys", func() int { return CleanWriteBackLeftoversCtxKeys(context.Background(), mount, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(dir, ".enginex-rb-pending.tmp")
			if err := os.WriteFile(file, []byte("live"), 0600); err != nil {
				t.Fatal(err)
			}
			if got := tc.clean(); got != 0 {
				t.Errorf("other owner cleanup removed %d files", got)
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != "live" {
				t.Fatalf("live transaction file = %q, %v", b, err)
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			if got := CleanWriteBackLeftoversCtxKeys(canceled, mount, nil); got != 0 {
				t.Fatal("canceled owner removed files")
			}
			if got := CleanWriteBackLeftoversCtxKeys(ctx, mount, nil); got != 1 {
				t.Fatalf("nested owner removed %d, want 1", got)
			}
		})
	}
}

// Exercise the actual writer after staging and before its first atomic publish.
// The synchronous discovery call makes the interleaving deterministic.
func TestIssue394ProductionWriterCanPublishAfterDiscovery(t *testing.T) {
	mount := p4ImportedStick(t)
	const cue = "survives overlapping discovery"
	p4DeckEdit(t, mount, cue, "", "", "")
	checked := false
	res, err := WriteBackCues(context.Background(), mount, WriteBackOptions{
		SkipPreparingCheck: true,
		BeforeRename: func(string) error {
			if checked {
				return nil
			}
			checked = true
			mark := filepath.Join(dbDir(mount), writeBackMarkName)
			if _, e := os.Stat(mark); e != nil {
				t.Fatalf("no live marker at pre-rename hook: %v", e)
			}
			if n := CleanWriteBackLeftoversWithKeys(mount, nil); n != 0 {
				t.Errorf("discovery removed %d live staging files", n)
			}
			return nil
		},
	})
	if !checked || err != nil || res.FilesUpdated < 2 || !p4AnalysisHas(t, mount, cue) {
		t.Fatalf("checked=%v files published=%d err=%v; expected cue in export", checked, res.FilesUpdated, err)
	}
}

// Drive the identity-change eviction path, not forget(). The writer keeps
// the real attach cleaner from finishing unless exclusive cancels it.
func TestIssue394ExclusiveJoinsCleanerOnReplacedStick(t *testing.T) {
	mount := p4ImportedStick(t)
	t.Cleanup(SetCueRunDirForTest(t.TempDir()))
	_, release, err := rbstate.HoldVolume(context.Background(), mount, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	w := CueWatcherForTest([]string{mount}, time.Hour, time.Hour)
	w.rescan()
	old := w.sticks[mount]
	if old == nil {
		t.Fatal("missing attach session")
	}
	cleaned := old.cleanupDone
	defer func() { old.cleanupCancel(); <-cleaned }()
	// A controlled join gate models the interval between the cleaner's
	// last key use and its deferred close; never depend on timer ordering.
	joined := make(chan struct{})
	old.cleanupDone = joined
	old.identity += "-replaced"
	passed := make(chan struct{})
	w.pass = func(context.Context, string, WriteBackOptions) (WriteBackResult, error) {
		close(passed)
		return WriteBackResult{}, nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.exclusive(context.Background(), mount, WriteBackOptions{OnEject: true})
	}()
	defer func() { close(joined); <-done }()
	select {
	case <-passed:
		t.Fatal("exclusive reused session before cleaner canceled and joined")
	case <-cleaned:
	case <-time.After(2 * time.Second):
		t.Fatal("attach cleaner was left waiting on a writer after eviction")
	}
	// The cleaner's context is canceled while exclusive still holds w.mu, so cleaned can close a moment before
	// exclusive unlocks and starts the join. The join itself blocks on the joined gate until this test closes it, so a
	// mutex held across the join stays held for the whole window below; a brief hold before the unlock does not.
	locked := false
	for deadline := time.Now().Add(time.Second); !locked && time.Now().Before(deadline); {
		if locked = w.mu.TryLock(); !locked {
			time.Sleep(time.Millisecond)
		}
	}
	if !locked {
		t.Fatal("watcher mutex held across cleaner join")
	}
	w.mu.Unlock()
	select {
	case <-passed:
		t.Fatal("replacement pass started before cleaner join")
	default:
	}
}
