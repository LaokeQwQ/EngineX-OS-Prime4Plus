//go:build linux

package webui

// Noticing that Engine stopped (#451), the same way on every deck: the first generation's
// engine.service, the second generation's stock rootfs with the bundle in /data, and the 64-bit
// AZ04 all run one process of the program /usr/Engine/Engine (through engine-ui-guard, or the
// stock script in safe mode), whatever starts it and whatever ends it: a crash, a quit with a
// reason, a restart by the guardian, systemd or the stock script, the switch to update mode. So
// stream-sync follows that process and needs nothing from them. The program's path, not the
// process name: Engine renames its main thread ("EMain", then "SceneGraph"), and that is the
// process name; and not the base name, which any other program may have.
//
// Cheap: while Engine runs the watcher sleeps on a pidfd in Go's poller (no timer, no wake-up);
// it wakes once when Engine ends. Only when no Engine runs does it look through /proc, once a
// second (controller mode can keep Engine down for hours), so an Engine that starts and ends
// between two looks lived less than a second. Such an Engine is one that failed at its start (its
// UI is not up yet), and the guard records that exit (last-crash) as a crash: the watcher also
// follows that record, through inotify on its directory, at no cost until the guard writes it. A record already there when stream-sync starts is an Engine of this boot that
// ended before stream-sync watched. Kernels before 5.3 have no pidfd: there it reads one
// /proc/<pid>/stat a second.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

var (
	// The programs followed, by their path (/proc/<pid>/exe, argv[0] when exe is not ours to read):
	// the stock /usr/Engine/Engine on every family, which the guard, the stock script and safe mode
	// all start by that path. A var so tests can follow a stand-in of their own.
	enginePrograms = []string{"/usr/Engine/Engine"}
	// Tests turn pidfd off to run the fallback.
	enginePidfd = true
	// Where engine-ui-guard records an Engine exit it counts as a crash (mark_crash, right after the
	// exit; removed at the next start): /data, or /run while /data takes no writes.
	engineCrashMarkers = []string{defaultUIDir + "/last-crash", "/run/enginex/guard/last-crash"}
	// Tests hear each look through /proc that found no Engine.
	engineScanHook func()
)

const (
	// The look through /proc while no Engine runs: one readlink a process, about 2.5 µs each on a
	// build host core and so about 15 µs on a deck core; with 150 to 250 processes (half of them kernel
	// threads), 2 to 4 ms a look and 0.2 to 0.4 % of one deck core, only while no Engine runs.
	engineScanEvery = time.Second
	enginePollEvery = time.Second
	// A guard record this soon after a reported stop is that stop's (the guard writes it once Engine
	// has ended, or in its stop hook once the unit's processes are gone).
	engineMarkerSame = 10 * time.Second
	// USER_HZ: /proc/<pid>/stat counts start times in these ticks on every architecture.
	procTicks = 100
)

func init() {
	logEngineStops = watchEngineStops
	engineRanSince = engineRunningFor
	logMonotonicNow = func() int64 {
		var ts unix.Timespec
		if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil {
			return 0
		}
		return ts.Nano() / 1000
	}
}

// watchEngineStops reports each end of the Engine process until ctx ends. A report never waits
// for the reader: when it is still busy with earlier stops, the newest is dropped (the copy being
// saved reads up to now anyway). A stop known only from the guard's record has no PID and no start.
func watchEngineStops(ctx context.Context) <-chan engineStop {
	ch := make(chan engineStop, 4)
	programs, pidfd, markers, scanned := enginePrograms, enginePidfd, engineCrashMarkers, engineScanHook
	go func() {
		defer close(ch)
		records := watchCrashMarkers(ctx, markers)
		var last time.Time
		send := func(s engineStop) {
			last = s.At
			select {
			case ch <- s:
			default:
			}
		}
		if at, ok := crashMarkerThisBoot(markers); ok {
			send(engineStop{At: at, FromRecord: true})
		}
		for ctx.Err() == nil {
			pid, start, ok := findEngine(programs)
			if !ok {
				if scanned != nil {
					scanned()
				}
				records.retry()
				t := time.NewTimer(engineScanEvery)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				case at := <-records.times():
					t.Stop()
					if at.Sub(last) > engineMarkerSame {
						send(engineStop{At: at, FromRecord: true})
					}
				}
				continue
			}
			if err := waitEngineExit(ctx, pid, start, pidfd); err != nil {
				return
			}
			send(engineStop{PID: pid, Started: procStartTime(start), At: time.Now()})
		}
	}()
	return ch
}

// crashMarkers follows the guard's crash records: one inotify descriptor on their directories,
// parked in Go's poller. A directory that does not exist yet (the first boot after a flash, before
// the guard's first start) is watched from the next look through /proc after it appears.
type crashMarkers struct {
	file  *os.File
	names map[string]bool
	mu    sync.Mutex
	dirs  map[string]int // watch descriptor, -1 while not watched
	marks chan time.Time
}

func watchCrashMarkers(ctx context.Context, markers []string) *crashMarkers {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil
	}
	w := &crashMarkers{file: os.NewFile(uintptr(fd), "inotify"), names: map[string]bool{}, dirs: map[string]int{}, marks: make(chan time.Time, 4)}
	for _, m := range markers {
		w.names[filepath.Base(m)] = true
		w.dirs[filepath.Dir(m)] = -1
	}
	w.retry()
	context.AfterFunc(ctx, func() { w.file.Close() })
	go w.read()
	return w
}

// times is the channel of records; nil (never ready) without inotify.
func (w *crashMarkers) times() <-chan time.Time {
	if w == nil {
		return nil
	}
	return w.marks
}

func (w *crashMarkers) retry() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	rc, err := w.file.SyscallConn()
	if err != nil {
		return
	}
	for dir, wd := range w.dirs {
		if wd >= 0 {
			continue
		}
		rc.Control(func(fd uintptr) {
			if n, err := unix.InotifyAddWatch(int(fd), dir, unix.IN_CREATE|unix.IN_CLOSE_WRITE|unix.IN_MOVED_TO); err == nil {
				w.dirs[dir] = n
			}
		})
	}
}

func (w *crashMarkers) read() {
	buf := make([]byte, 4096)
	for {
		n, err := w.file.Read(buf)
		if err != nil {
			return // closed with ctx
		}
		now, hit := time.Now(), false
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			wd := int(int32(binary.NativeEndian.Uint32(buf[off:])))
			mask := binary.NativeEndian.Uint32(buf[off+4:])
			size := int(binary.NativeEndian.Uint32(buf[off+12:]))
			end := min(off+unix.SizeofInotifyEvent+size, n)
			name := string(bytes.TrimRight(buf[off+unix.SizeofInotifyEvent:end], "\x00"))
			switch {
			case mask&unix.IN_IGNORED != 0: // the directory went (a reset of /data): watched again once it is back
				w.mu.Lock()
				for dir, d := range w.dirs {
					if d == wd {
						w.dirs[dir] = -1
					}
				}
				w.mu.Unlock()
			case w.names[name]:
				hit = true
			}
			off = end
		}
		if hit {
			select {
			case w.marks <- now:
			default:
			}
		}
	}
}

// crashMarkerThisBoot is the time of a guard record written during this boot, if one is there.
func crashMarkerThisBoot(markers []string) (time.Time, bool) {
	boot := procStartTime(0)
	for _, m := range markers {
		if st, err := os.Stat(m); err == nil && st.Mode().IsRegular() && !boot.IsZero() && !st.ModTime().Before(boot) {
			return st.ModTime(), true
		}
	}
	return time.Time{}, false
}

type procStat struct {
	state byte
	ppid  int
	start uint64
}

// readProcStat reads a process's state and start time; ok is false once it is gone.
func readProcStat(pid int) (procStat, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return procStat{}, false
	}
	// "pid (comm) state ppid ...": comm may hold spaces and parentheses, so read after the last ')'.
	i := bytes.LastIndexByte(b, ')')
	if i < 0 || i+2 >= len(b) {
		return procStat{}, false
	}
	f := bytes.Fields(b[i+2:])
	// Fields after comm: state is the 1st, starttime the 20th (stat's 3rd and 22nd).
	if len(f) < 20 {
		return procStat{}, false
	}
	start, err := strconv.ParseUint(string(f[19]), 10, 64)
	ppid, perr := strconv.Atoi(string(f[1]))
	if err != nil || perr != nil || len(f[0]) != 1 {
		return procStat{}, false
	}
	return procStat{state: f[0][0], ppid: ppid, start: start}, true
}

func exited(st procStat, ok bool, start uint64) bool {
	return !ok || st.start != start || st.state == 'Z' || st.state == 'X'
}

// findEngine looks through /proc for the live Engine: a process of one of programs whose parent is
// not one too (a child Engine forked would be one), the oldest when there are several.
func findEngine(programs []string) (pid int, start uint64, ok bool) {
	d, err := os.Open("/proc")
	if err != nil {
		return 0, 0, false
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	type candidate struct {
		pid int
		st  procStat
	}
	var found []candidate
	buf := make([]byte, 256)
	for _, name := range names {
		if name == "" || name[0] < '0' || name[0] > '9' {
			continue
		}
		// One readlink per process (kernel threads have none); the command line when exe is not ours to read.
		n, err := unix.Readlink("/proc/"+name+"/exe", buf)
		var exe []byte
		if err == nil {
			exe = bytes.TrimSuffix(buf[:n], []byte(" (deleted)"))
		} else if err == unix.EACCES || err == unix.EPERM {
			if cmd, err := os.ReadFile("/proc/" + name + "/cmdline"); err == nil {
				exe, _, _ = bytes.Cut(cmd, []byte{0})
			}
		}
		if len(exe) == 0 || !isEngineProgram(exe, programs) {
			continue
		}
		p, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		if st, ok := readProcStat(p); ok && st.state != 'Z' && st.state != 'X' {
			found = append(found, candidate{p, st})
		}
	}
	best := -1
	for i, c := range found {
		child := false
		for _, o := range found {
			child = child || o.pid == c.st.ppid
		}
		if !child && (best < 0 || c.st.start < found[best].st.start) {
			best = i
		}
	}
	if best < 0 {
		return 0, 0, false
	}
	return found[best].pid, found[best].st.start, true
}

// engineRunningFor says whether the Engine that runs in this moment has run for d or longer. By the clock since boot, so
// a step of the wall clock changes nothing.
func engineRunningFor(d time.Duration) bool {
	_, start, ok := findEngine(enginePrograms)
	var now unix.Timespec
	if !ok || unix.ClockGettime(unix.CLOCK_BOOTTIME, &now) != nil {
		return false
	}
	return time.Duration(now.Nano())-time.Duration(start)*(time.Second/procTicks) >= d
}

// EngineRuns says whether the DJ software runs in this moment.
func EngineRuns() bool {
	_, _, ok := findEngine(enginePrograms)
	return ok
}

func isEngineProgram(exe []byte, programs []string) bool {
	for _, p := range programs {
		if string(exe) == p {
			return true
		}
	}
	return false
}

// procStartTime turns a start time in ticks since boot into wall-clock time.
func procStartTime(ticks uint64) time.Time {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	for _, line := range bytes.Split(b, []byte("\n")) {
		if v, ok := bytes.CutPrefix(line, []byte("btime ")); ok {
			if btime, err := strconv.ParseInt(string(bytes.TrimSpace(v)), 10, 64); err == nil {
				return time.Unix(btime, 0).Add(time.Duration(ticks) * time.Second / procTicks)
			}
		}
	}
	return time.Time{}
}

// waitEngineExit returns when the process pid that started at start has ended, or with ctx's error.
func waitEngineExit(ctx context.Context, pid int, start uint64, pidfd bool) error {
	if pidfd {
		if fd, err := unix.PidfdOpen(pid, 0); err == nil {
			// The PID may have been reused between the look through /proc and the open.
			if st, ok := readProcStat(pid); exited(st, ok, start) {
				unix.Close(fd)
				return nil
			}
			err := waitPidfd(ctx, fd)
			if err == nil || ctx.Err() != nil {
				return ctx.Err()
			}
			// Go's poller did not take the pidfd: follow the PID as on a kernel without one.
		}
	}
	t := time.NewTicker(enginePollEvery)
	defer t.Stop()
	for {
		if st, ok := readProcStat(pid); exited(st, ok, start) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// waitPidfd parks on the pidfd in Go's poller until the process ends (the pidfd turns readable
// as soon as it has exited, before its parent reaps it), or until ctx ends. It closes fd.
func waitPidfd(ctx context.Context, fd int) error {
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return err
	}
	f := os.NewFile(uintptr(fd), "pidfd")
	defer f.Close()
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { f.SetReadDeadline(time.Now()) })
	defer stop()
	ended := false
	err = rc.Read(func(fd uintptr) bool {
		p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, perr := unix.Poll(p, 0)
		ended = perr == nil && n > 0
		return ended
	})
	switch {
	case ended:
		return nil
	case err == nil:
		return errors.New("pidfd wait ended without an exit")
	}
	return err
}
