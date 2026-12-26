package webui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The deck's device tree is read once: the answer to every UI poll asked for it several times, each a file read.
// A test file named by deviceCompatiblePath is read every time (tests rewrite it between calls).
func TestDeviceCompatibleReadsSysfsOnce(t *testing.T) {
	oldPath, oldRead, oldCached := deviceCompatiblePath, readDeviceCompatible, deviceCompatibleCached
	t.Cleanup(func() {
		deviceCompatiblePath, readDeviceCompatible, deviceCompatibleCached = oldPath, oldRead, oldCached
	})
	deviceCompatiblePath, deviceCompatibleCached = sysfsCompatiblePath, nil
	reads := 0
	fail := true
	readDeviceCompatible = func(p string) ([]byte, error) {
		reads++
		if p != sysfsCompatiblePath {
			t.Fatalf("read %s", p)
		}
		if fail {
			return nil, os.ErrNotExist
		}
		return []byte("inmusic,jp07\x00rockchip,rk3288\x00"), nil
	}
	if got := deviceCompatible(); got != nil || reads != 1 {
		t.Fatalf("unreadable device tree: %q after %d reads", got, reads)
	}
	fail = false // not kept while it failed
	for i := 0; i < 10; i++ {
		got := deviceCompatible()
		if !slices.Equal(got, []string{"inmusic,jp07", "rockchip,rk3288"}) {
			t.Fatalf("call %d: %q", i, got)
		}
		got[0] = "changed by a caller"
	}
	if reads != 2 {
		t.Errorf("%d reads for 11 calls, want 2 (the failed one and the first that worked)", reads)
	}
	if b := imagePrefix(deviceCompatible()); b != "SC5000" {
		t.Errorf("board %q after a caller changed its copy", b)
	}

	// A test's own file is read at every call, so rewriting it between calls changes the answer.
	readDeviceCompatible = os.ReadFile
	cf := filepath.Join(t.TempDir(), "compatible")
	deviceCompatiblePath = cf
	for _, board := range []string{"jp07", "jc11", "jp21"} {
		if err := os.WriteFile(cf, []byte("inmusic,"+board+"\x00"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := deviceCompatible(); len(got) != 1 || got[0] != "inmusic,"+board {
			t.Errorf("after writing %s: %q", board, got)
		}
	}
}
