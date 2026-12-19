package bridge

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// A non-track write must not block a finished import forever. Simulate a
// second write after the first read: the exclusive hold must still catch it.
func TestIssue418MirrorCarriesTheVersionItRead(t *testing.T) {
	issue418RetryMirror(t, false)
}

func TestIssue418MirrorKeepsAnUndoBeforeRetry(t *testing.T) {
	issue418RetryMirror(t, true)
}

func issue418RetryMirror(t *testing.T, undo bool) {
	t.Helper()
	mount := nextStick(t, 4)
	engineWrites(t, mount, "UPDATE Track SET lastEditTime=1700000000")
	makeNext(t, mount)
	engineWrites(t, mount, "UPDATE Information SET currentPlayedIndiciator=123")
	if undo {
		engineWrites(t, mount, "INSERT INTO PreparelistEntity(trackId,trackNumber) VALUES(1,1)")
	}
	original := mirrorLibrary
	defer func() { mirrorLibrary = original }()
	mirrorLibrary = func(ctx context.Context, live, next string, m *enginedb.Mirror, pace func(time.Duration) error) (enginedb.MirrorChange, error) {
		ch, err := original(ctx, live, next, m, pace)
		if err != nil || ch.Lists || len(ch.Tracks) > 0 {
			t.Fatalf("expected no Track or Playlist changes: %+v %v", ch, err)
		}
		if undo {
			// Roll back to the original table hash after the mirror has
			// already copied this entry into the pending library.
			engineWrites(t, mount, "DELETE FROM PreparelistEntity WHERE trackId=1")
		} else {
			engineWrites(t, mount, "INSERT INTO PreparelistEntity(trackId,trackNumber) VALUES(1,1)")
		}
		return ch, err
	}
	swap := func() bool {
		swapped, _ := swapNext(context.Background(), mount, dbDir(mount), newSteps(MountOptions{}), false, "")
		return swapped
	}
	if swap() {
		t.Fatal("accepted a Prepare edit made after the mirror read")
	}
	mirrorLibrary = original
	if !swap() {
		t.Fatal("stable non-track changes were carried but publication was refused")
	}
	got := query(t, mount, `SELECT currentPlayedIndiciator, (SELECT count(*) FROM PreparelistEntity WHERE trackId=1) FROM Information`)[0]
	want := "1"
	if undo {
		want = "0"
	}
	if got[0] != "123" || got[1] != want {
		t.Fatalf("lost deck changes during publication: %v", got)
	}
	nextLeftovers(t, mount)
}

// The worker built the first library entirely from the export. Engine
// created its own empty m.db between that build and the remount.
func issue418Skeleton(t *testing.T) string {
	t.Helper()
	mount := stick(t)
	fill, err := FillInBackground(context.Background(), mount, FillOptions{OnDemand: true})
	if err != nil || !fill.Publish {
		t.Fatalf("export-only fill: %+v, %v", fill, err)
	}
	h, err := rbstate.ReadHeaderFile(filepath.Join(dbDir(mount), rbstate.SwapName))
	if err != nil || h.Base != "" {
		t.Fatalf("export-only base=%q, %v", h.Base, err)
	}
	if _, _, _, err = enginedb.BuildLibrary(context.Background(), dbDir(mount), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	return mount
}

func issue418CheckSkeletonSwap(t *testing.T, mount string) {
	t.Helper()
	dir := dbDir(mount)
	// Too little time to rebuild: only a successful swap can publish now.
	inBubble(t, func(t *testing.T) {
		mountNow(t, mount, MountOptions{OnDemand: true, Publish: true, Deadline: time.Now().Add(spare + 100*time.Millisecond)})
	})
	if got := query(t, mount, "SELECT count(*) FROM Track")[0][0]; got != "5" {
		t.Fatalf("prepared library did not replace empty skeleton: tracks=%s", got)
	}
	if !rbstate.BrowseIndexMatches(dir, snapshot(t, mount).Header) {
		t.Fatal("browse index not promoted with library")
	}
	nextLeftovers(t, mount)
}

func TestIssue418DirectSwapRequiresAnEmptySkeleton(t *testing.T) {
	other := issue418Skeleton(t)
	engineWrites(t, other, `INSERT INTO Track(path,filename,title) VALUES('../Music/owned.wav','owned.wav','Deck track')`)
	if looked, err := TakeDeckRowsChecked(context.Background(), other); looked || err == nil {
		t.Fatalf("unmirrored native data accepted: %t, %v", looked, err)
	}
	if res := mountNow(t, other, MountOptions{OnDemand: true, Publish: true}); !res.Protected || query(t, other, "SELECT title FROM Track")[0][0] != "Deck track" {
		t.Fatalf("native row not protected: %+v", res)
	}
	issue418CheckSkeletonSwap(t, issue418Skeleton(t))
}

func TestIssue418SkeletonPreflightConverges(t *testing.T) {
	mount := issue418Skeleton(t)
	ctx := context.Background()
	if looked, err := TakeDeckRowsChecked(ctx, mount); !looked || err != nil {
		t.Fatalf("first pass: %t, %v", looked, err)
	}
	h, err := rbstate.ReadHeaderFile(filepath.Join(dbDir(mount), rbstate.SwapName))
	if err != nil || h.Base == "" || h.Base != enginedb.LibraryState(filepath.Join(dbDir(mount), "m.db")) {
		t.Fatalf("preflight saved stale swap base %q: %v", h.Base, err)
	}
	if looked, err := TakeDeckRowsChecked(ctx, mount); looked || err != nil {
		t.Fatalf("second pass must be a no-op: %t, %v", looked, err)
	}
	issue418CheckSkeletonSwap(t, mount)
}
