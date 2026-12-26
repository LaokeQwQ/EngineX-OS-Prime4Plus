//go:build linux

package usb4ch

import (
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
	"golang.org/x/sys/unix"
)

// Local values, so this test also builds against helpers from before the real-time switch.
const (
	wantRTPriority  = 10 // SCHED_FIFO priority the helper's threads run at while a role streams
	ioWhoProcess    = 1
	ioClassShift    = 13
	ioClassBE       = 2
	ioprioClassIdle = 3
)

func threadIDs(t *testing.T) []int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		t.Fatal(err)
	}
	var tids []int
	for _, e := range entries {
		if tid, err := strconv.Atoi(e.Name()); err == nil {
			tids = append(tids, tid)
		}
	}
	return tids
}

func ioprioClass(tid int) int {
	v, _, errno := unix.Syscall(unix.SYS_IOPRIO_GET, ioWhoProcess, uintptr(tid), 0)
	if errno != 0 {
		return -1
	}
	return int(v) >> ioClassShift
}

func vmLockedKB(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmLck:") {
			n, _ := strconv.Atoi(strings.Fields(line)[1])
			return n
		}
	}
	return 0
}

// threadStates returns "<policy>/<priority>/<ioclass>" per thread, so a failure shows all.
func threadStates(t *testing.T) map[int]string {
	t.Helper()
	out := map[int]string{}
	for _, tid := range threadIDs(t) {
		a, err := unix.SchedGetAttr(tid, 0)
		if err != nil {
			continue // thread exited
		}
		out[tid] = strconv.Itoa(int(a.Policy)) + "/" + strconv.Itoa(int(a.Priority)) + "/" + strconv.Itoa(ioprioClass(tid))
	}
	return out
}

// restoreTestProcess puts every test thread back to the default policy and I/O class.
func restoreTestProcess(t *testing.T) {
	t.Cleanup(func() {
		for _, tid := range threadIDs(t) {
			attr := unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_NORMAL}
			_ = unix.SchedSetAttr(tid, &attr, 0)
			_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, ioWhoProcess, uintptr(tid), 0)
		}
		_ = unix.Munlockall()
	})
}

func requireRealtimeAllowed(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root (CAP_SYS_NICE, CAP_IPC_LOCK), as the helper has on a deck")
	}
	probe := unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_FIFO, Priority: 1}
	tid := unix.Gettid()
	if err := unix.SchedSetAttr(tid, &probe, 0); err != nil {
		t.Skipf("this kernel or cgroup refuses SCHED_FIFO here: %v", err)
	}
	back := unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_NORMAL}
	_ = unix.SchedSetAttr(tid, &back, 0)
}

// The DJM-450 stream turned choppy while a USB stick mounted: the helper inherited stream-sync's
// cgroup (cpu.weight 10) and idle I/O class, and even in a normal-weight scope its nice -15 does
// not count against Engine's service. While the host role streams, the ALSA writer must run on
// its own SCHED_FIFO 10 thread (reset-on-fork) and only there: the Go runtime, its garbage
// collector and the HTTP handlers stay normal so they never run ahead of Engine's UI threads.
// Every thread gets best-effort I/O, memory is locked, and stopping the Mod undoes all of it.
func TestHostRoleRunsTheALSAWriterRealtimeAndStopRestores(t *testing.T) {
	requireRealtimeAllowed(t)
	restoreTestProcess(t)
	// As on a deck: the helper starts with stream-sync's idle I/O class on every thread.
	for _, tid := range threadIDs(t) {
		_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, ioWhoProcess, uintptr(tid), ioprioClassIdle<<ioClassShift)
	}

	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.clockPollFunc = func() *engineClockDeck { return nil }
	f.discoverDevices = func() []PCMDevice {
		return []PCMDevice{{Card: 3, ID: "DJM450", Name: "DJM-450", USBID: "2b73:0013",
			Device: "hw:3,0", HasPlayback: true, PlayChans: 8, IsDJM450: true}}
	}
	f.openPlaybackFunc = func(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (pcmPlayback, error) {
		return &pacedPlayback{}, nil
	}
	for _, a := range []map[string]any{
		{"action": "set_right_source", "rightSource": RightSourceOff},
		{"action": "set_role", "role": RoleLeftHost},
		{"action": "enable"},
	} {
		if _, err := f.Action(a); err != nil {
			t.Fatal(err)
		}
	}

	fifo := strconv.Itoa(unix.SCHED_FIFO) + "/" + strconv.Itoa(wantRTPriority) + "/"
	var states map[int]string
	var rt []int
	deadline := time.Now().Add(3 * time.Second)
	for {
		states, rt = threadStates(t), nil
		allBE := len(states) > 0
		for tid, s := range states {
			if strings.HasPrefix(s, fifo) {
				rt = append(rt, tid)
			}
			allBE = allBE && strings.HasSuffix(s, "/"+strconv.Itoa(ioClassBE))
		}
		if len(rt) == 1 && allBE {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("while the host role streams exactly one thread (the ALSA writer) must be SCHED_FIFO %d and every thread best-effort I/O (policy/prio/ioclass); got %v",
				wantRTPriority, states)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if a, err := unix.SchedGetAttr(rt[0], 0); err != nil || a.Flags&0x01 == 0 {
		t.Fatalf("the real-time writer thread must set SCHED_RESET_ON_FORK so the policy never spreads: %+v %v", a, err)
	}
	if kb := vmLockedKB(t); kb == 0 {
		t.Fatalf("helper memory is not locked while streaming (VmLck 0 kB)")
	}

	if _, err := f.Action(map[string]any{"action": "disable"}); err != nil {
		t.Fatal(err)
	}
	for tid, s := range threadStates(t) {
		if strings.HasPrefix(s, strconv.Itoa(unix.SCHED_FIFO)+"/") {
			t.Fatalf("thread %d still real-time after the Mod stopped: %s", tid, s)
		}
	}
	if kb := vmLockedKB(t); kb != 0 {
		t.Fatalf("memory still locked after the Mod stopped: VmLck %d kB", kb)
	}
}

// pacedPlayback stands in for the DJM-450: each period write takes a period of time.
type pacedPlayback struct{ xruns atomic.Uint64 }

func (p *pacedPlayback) WriteFrames(buf []byte, frames int, stop *atomic.Bool) (int, error) {
	time.Sleep(time.Duration(frames) * time.Second / SampleRate)
	return frames, nil
}
func (p *pacedPlayback) Xruns() uint64     { return p.xruns.Load() }
func (p *pacedPlayback) PeriodFrames() int { return 256 }
func (p *pacedPlayback) BufferFrames() int { return 1024 }
func (p *pacedPlayback) Format() int       { return sndPcmFormatS24_3LE }
func (p *pacedPlayback) Close() error      { return nil }
