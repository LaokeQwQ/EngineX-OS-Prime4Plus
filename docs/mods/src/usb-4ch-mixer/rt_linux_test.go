//go:build linux

package usb4ch

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A kernel that refuses SCHED_FIFO (no CAP_SYS_NICE, or an RT_GROUP_SCHED cgroup without runtime)
// leaves the audio loop at SCHED_OTHER nice -15, and /status says why.
func TestRealtimeRefusedKeepsTheLoopAtNice(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to set nice -15")
	}
	restoreTestProcess(t)
	orig := rtSchedSetAttr
	t.Cleanup(func() { rtSchedSetAttr = orig })
	rtSchedSetAttr = func(pid int, attr *unix.SchedAttr, flags uint) error {
		if attr.Policy == unix.SCHED_FIFO {
			return unix.EPERM
		}
		return orig(pid, attr, flags)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tok, rep := enterRealtimeAudioThread()
	if rep.Policy != "SCHED_OTHER" || rep.Failed != 1 || !strings.Contains(rep.Error, "real-time scheduling refused") {
		t.Fatalf("fallback report = %+v", rep)
	}
	a, err := unix.SchedGetAttr(unix.Gettid(), 0)
	if err != nil || a.Policy != unix.SCHED_NORMAL || a.Nice != rtFallbackNice {
		t.Fatalf("refused loop thread is %+v (%v); want SCHED_OTHER nice %d", a, err, rtFallbackNice)
	}
	if rep := leaveRealtimeAudioThread(tok); rep.Failed != 0 || rep.Threads != 0 {
		t.Fatalf("after leave: %+v", rep)
	}
}

// The helper must never compete with Engine's audio threads (RR/FIFO 45-49) or the kernel's IRQ
// threads (FIFO 50), and must stay above every normal task.
func TestRealtimePriorityBelowEngineAudioAndIRQThreads(t *testing.T) {
	if rtAudioPriority < 1 || rtAudioPriority >= 45 {
		t.Fatalf("rtAudioPriority %d must be in 1..44", rtAudioPriority)
	}
}

// The sender's pacer sleeps on its own thread; after a stall it restarts from now instead of
// sending a burst of catch-up packets.
func TestLoopPacerRestartsAfterAStall(t *testing.T) {
	p := newLoopPacer(1500 * time.Microsecond)
	p.next = time.Now().Add(-time.Second) // as if the loop had stalled for a second
	now := p.Wait()
	if d := p.next.Sub(now); d > time.Millisecond || d < -time.Millisecond {
		t.Fatalf("after a stall the next tick must restart from now, got next-now = %v", d)
	}
	start := time.Now()
	p.Wait()
	if waited := time.Since(start); waited < time.Millisecond {
		t.Fatalf("the tick after a stall did not wait for its period (waited %v)", waited)
	}
}
