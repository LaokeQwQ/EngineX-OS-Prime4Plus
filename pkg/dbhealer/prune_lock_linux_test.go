package dbhealer

import (
	"context"
	"errors"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

func TestStandaloneHistoryPruneRespectsVolumeAndOpenLibrary(t *testing.T) {
	mount, hm := historyMount(t, [][2]int{{10, 0}, {20, 0}})
	oldWait, oldUse := HealLockWait, mountLibraryInUse
	defer func() { HealLockWait = oldWait; mountLibraryInUse = oldUse }()
	HealLockWait = 0
	mountLibraryInUse = func(string) bool { return false }
	release, err := rbstate.LockVolume(mount, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = PruneHistoryDB(hm, 1)
	release()
	if !errors.Is(err, rbstate.ErrLocked) || historyCount(t, hm, "") != 2 {
		t.Errorf("held volume: err=%v, sessions=%d", err, historyCount(t, hm, ""))
	}

	mountLibraryInUse = func(dir string) bool { return dir == mount }
	if err := PruneHistoryDB(hm, 1); !errors.Is(err, errLibraryInUse) || historyCount(t, hm, "") != 2 {
		t.Errorf("library in use: err=%v, sessions=%d", err, historyCount(t, hm, ""))
	}
	mountLibraryInUse = func(string) bool { return false }
	ctx, unlock, err := rbstate.HoldVolume(context.Background(), mount, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := PruneHistoryDBContext(ctx, hm, 1); err != nil || historyCount(t, hm, "") != 1 {
		t.Errorf("holder should prune exactly one session: %v", err)
	}
}
