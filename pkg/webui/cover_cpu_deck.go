//go:build linux && (arm || arm64)

package webui

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// Apply constraints to the current disposable OS thread only. Never widen
// the allowed cpuset or move Engine, Qt, a network request or the Go pool.
// There is no presumed substitute for CPU3 on an unfamiliar topology.
func runCoverCPU(f func()) {
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		// Do not unlock: Go retires this thread on goroutine exit.
		defer close(done)
		// Restrict only our own disposable thread, while keeping a permission
		// failure out of the result returned by the image codec.
		tuneCoverThread(unix.Gettid(), unix.SchedGetaffinity, unix.SchedSetaffinity, unix.Getpriority, unix.Setpriority)
		f()
	}()
	<-done
}
