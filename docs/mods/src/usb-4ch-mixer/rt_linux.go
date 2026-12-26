//go:build linux

package usb4ch

import (
	"errors"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Mod loader started this helper from stream-sync, so it inherited stream-sync's cgroup
// (enginex-background.slice, cpu.weight 10) and idle I/O class; pkg/mods now starts Mods in a
// scope of their own (weight 100), but a nice level still only counts inside its own cgroup, so
// against Engine's service the helper's nice -15 is worth nothing either way. Measured with the
// USB stick load (lane djm450-usb-choppy): the ALSA ring (16 ms) still ran dry in a weight-100
// scope, never with the audio loop at SCHED_FIFO.
//
// So each audio loop (the ALSA writer, the LAN receiver, the LAN sender, the USB capture reader)
// runs on its own locked OS thread at SCHED_FIFO rtAudioPriority: above every normal task, below
// Engine's audio threads (RR/FIFO 45-49) and the kernel's IRQ threads (FIFO 50). Only those threads:
// the Go runtime, its garbage collector and the HTTP handlers stay normal, so they never run ahead
// of Engine's UI threads; a runaway real-time thread would starve a CPU-pinned UI thread for as
// long as it spins (measured: 2.5 s of frames lost on a 3 s spin with 950 ms/s RT throttling).
// The real-time thread sets SCHED_RESET_ON_FORK and Go starts new threads for a locked thread from
// its template thread, so the policy never spreads.
const (
	rtAudioPriority = 10
	// Normal threads keep the earlier nice -15; it is also the fallback for an audio loop when the
	// kernel refuses a real-time policy.
	rtFallbackNice = -15
	// IOPRIO_CLASS_BE level 4: the kernel default, instead of an inherited idle class.
	ioprioWhoProcess = 1
	ioprioClassBE    = 2
	ioprioClassShift = 13
	ioprioBENormal   = ioprioClassBE<<ioprioClassShift | 4
	schedResetOnFork = 0x01 // SCHED_FLAG_RESET_ON_FORK
)

// Hooks for tests.
var (
	rtSchedSetAttr = unix.SchedSetAttr
	rtMlockall     = unix.Mlockall
	rtMunlockall   = unix.Munlockall
)

var (
	rtMu        sync.Mutex
	rtThreads   atomic.Int32 // audio loops currently at SCHED_FIFO
	rtRefused   atomic.Int32 // audio loops the kernel kept at SCHED_OTHER
	rtLockCount int          // audio loops holding the memory lock
	rtLastError atomic.Value // string
)

// rtToken records what enterRealtimeAudioThread changed, for the matching leave.
type rtToken struct{ rt, locked bool }

// rtReport is the scheduling state shown in /status.
type rtReport struct {
	Policy       string `json:"policy"`
	Priority     int    `json:"priority,omitempty"`
	Threads      int    `json:"threads"`
	Failed       int    `json:"failed"`
	MemoryLocked bool   `json:"memoryLocked"`
	Error        string `json:"error,omitempty"`
}

func helperThreadIDs() []int {
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return []int{0}
	}
	tids := make([]int, 0, len(entries))
	for _, e := range entries {
		if tid, err := strconv.Atoi(e.Name()); err == nil && tid > 0 {
			tids = append(tids, tid)
		}
	}
	return tids
}

func currentRTReport() rtReport {
	rtMu.Lock()
	locked := rtLockCount > 0
	rtMu.Unlock()
	rep := rtReport{Policy: "SCHED_OTHER", Threads: int(rtThreads.Load()), Failed: int(rtRefused.Load()), MemoryLocked: locked}
	if rep.Threads > 0 {
		rep.Policy, rep.Priority = "SCHED_FIFO", rtAudioPriority
	}
	if s, _ := rtLastError.Load().(string); s != "" && rep.Failed > 0 {
		rep.Error = s
	}
	return rep
}

// enterRealtimeAudioThread puts the calling OS thread at SCHED_FIFO rtAudioPriority. The caller
// must hold runtime.LockOSThread until the matching leave. It also gives every helper thread the
// best-effort I/O class (Mods started from stream-sync inherit the idle class) and locks the
// memory mapped now, so a busy eMMC never stalls the loop on a page fault in the binary.
func enterRealtimeAudioThread() (rtToken, rtReport) {
	var tok rtToken
	for _, tid := range helperThreadIDs() {
		_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), ioprioBENormal)
	}
	attr := unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_FIFO, Priority: rtAudioPriority, Flags: schedResetOnFork}
	if err := rtSchedSetAttr(unix.Gettid(), &attr, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		rtRefused.Add(1)
		rtLastError.Store("real-time scheduling refused: " + err.Error())
		back := unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_NORMAL, Nice: rtFallbackNice}
		_ = rtSchedSetAttr(unix.Gettid(), &back, 0)
	} else {
		rtThreads.Add(1)
		tok.rt = true
	}
	rtMu.Lock()
	if rtMlockall(unix.MCL_CURRENT) == nil {
		rtLockCount++
		tok.locked = true
	} else {
		rtLastError.Store("memory lock refused")
	}
	rtMu.Unlock()
	return tok, currentRTReport()
}

// leaveRealtimeAudioThread returns the calling thread to SCHED_OTHER nice -15 (call it before
// runtime.UnlockOSThread) and drops the memory lock with the last audio loop.
func leaveRealtimeAudioThread(tok rtToken) rtReport {
	back := unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_NORMAL, Nice: rtFallbackNice}
	_ = rtSchedSetAttr(unix.Gettid(), &back, 0)
	if tok.rt {
		rtThreads.Add(-1)
	} else {
		rtRefused.Add(-1)
	}
	rtMu.Lock()
	if tok.locked {
		rtLockCount--
		if rtLockCount == 0 {
			_ = rtMunlockall()
		}
	}
	rtMu.Unlock()
	return currentRTReport()
}

// sleepThread blocks the calling OS thread in nanosleep(2).
func sleepThread(d time.Duration) {
	ts := unix.NsecToTimespec(int64(d))
	for unix.Nanosleep(&ts, &ts) == unix.EINTR {
	}
}

// udpDest is the peer address the sender's loop passes to sendto(2) (reused, never reallocated).
type udpDest = unix.SockaddrInet4

func newUDPDest(ip net.IP, port int) *udpDest {
	d := &udpDest{Port: port}
	copy(d.Addr[:], ip.To4())
	return d
}

// sockSource waits and reads on the receiver's UDP socket with plain system calls on the calling
// thread; its poll and sockaddr buffers are reused, so a read allocates nothing.
type sockSource struct {
	fd   int
	rsa  unix.RawSockaddrInet4
	rlen uint32
	pfd  [1]unix.PollFd
}

func (s *sockSource) Wait() bool {
	s.pfd[0] = unix.PollFd{Fd: int32(s.fd), Events: unix.POLLIN}
	n, err := unix.Poll(s.pfd[:], 100)
	if err != nil && err != unix.EINTR {
		sleepThread(100 * time.Millisecond) // never spin on a broken socket at real-time priority
		return false
	}
	return n > 0
}

func (s *sockSource) Recv(p []byte) (int, uint32, bool) {
	s.rlen = unix.SizeofSockaddrInet4
	r, _, e := unix.Syscall6(unix.SYS_RECVFROM, uintptr(s.fd), uintptr(unsafe.Pointer(&p[0])), uintptr(len(p)),
		unix.MSG_DONTWAIT, uintptr(unsafe.Pointer(&s.rsa)), uintptr(unsafe.Pointer(&s.rlen)))
	if e != 0 {
		return 0, 0, false
	}
	a := s.rsa.Addr
	return int(r), uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3]), true
}

// sockSink sends with sendto(2) on the target's socket without blocking.
type sockSink struct{}

func (sockSink) Send(t *senderTarget, p []byte) bool {
	return unix.Sendto(t.fd, p, unix.MSG_DONTWAIT, t.dst) == nil
}
