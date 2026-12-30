package resourceguard

import (
	"time"

	"golang.org/x/sys/unix"
)

// Punctual gives the calling thread the ordinary priority of a program, on the core it is on. It is for a goroutine that is locked to its
// thread (runtime.LockOSThread), does very little and has to do it in time, beside others of this process that compute at the lowest one.
// Without the right to it the thread stays as it is, and the error says so.
func Punctual() error {
	return unix.SchedSetAttr(0, &unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_NORMAL}, 0)
}

// Sleep waits in the kernel and not in the Go runtime, whose timers go off when one of its threads gets the core.
func Sleep(d time.Duration) {
	ts := unix.NsecToTimespec(int64(d))
	_ = unix.Nanosleep(&ts, nil)
}

// Ordinary gives a program that this one has started the ordinary priority. A child begins with its parent's, the lowest one.
func Ordinary(pid int) error {
	return unix.SchedSetAttr(pid, &unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_NORMAL}, 0)
}
