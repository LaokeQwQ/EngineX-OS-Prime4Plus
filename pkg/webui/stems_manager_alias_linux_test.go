package webui

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Like /data and /media/az01-internal: identical directory, distinct mount IDs.
func TestStemsManagerVerifyRemovedInternalAlias(t *testing.T) {
	g := newSMRig(t)
	data := t.TempDir()
	media := filepath.Join(g.media, "USB_DJ")
	if err := syscall.Mount(media, data, "", syscall.MS_BIND, ""); err != nil {
		if err == syscall.EPERM {
			t.Skip("needs bind mount permission")
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := syscall.Unmount(data, syscall.MNT_DETACH); err != nil {
			t.Error(err)
		}
	})
	g.s.cfg.DataRoot = data
	if a, b := stemsMountInstance(media), stemsMountInstance(data); a == "" || b == "" || a == b {
		t.Fatalf("mounts: %q %q", a, b)
	}
	req := g.recalculateAndRemove(t, 2, smOwnStem)
	if req.Pin == nil || req.Pin.Drive != media || len(req.Pin.Places) != 2 {
		t.Fatalf("wrong alias: %+v", req.Pin)
	}
	if _, err := os.Stat(filepath.Join(data, "Music", "Two.mp3")); err != nil {
		t.Fatal(err)
	}
	if code, ok, why := g.smVerify(t, req.ID); code != 200 || !ok {
		t.Fatalf("alias verify: %d %t %q", code, ok, why)
	}
}
