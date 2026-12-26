//go:build linux && (arm || arm64)

package webui

import (
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCoverCPUUsesAnotherThread(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	caller := unix.Gettid()
	var worker int
	runCoverCPU(func() { worker = unix.Gettid() })
	if worker == 0 || worker == caller || caller != unix.Gettid() {
		t.Fatalf("worker/caller thread not isolated: %d/%d", worker, caller)
	}
}
