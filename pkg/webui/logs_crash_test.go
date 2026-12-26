package webui

// #451: "the restart happens when I go to the search engine; it either restarts or goes into update
// mode". The user exported the log twice and neither export held the restart: the copy for the next
// boot was saved 2 minutes after the start, every 10 minutes and at a clean stop only, so an Engine
// crash between two saves (or in the first 2 minutes) followed by a hard reset left nothing.
// These tests drive KeepLogSnapshots with a fake clock, a fake Engine watcher and a journalctl whose
// answers change as the boot goes on, and "reset" the deck by keeping only what /data held.

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const crashBootT0 = int64(1797600000) // the boot's first second, in the fake journal and clock

type fakeLogClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []fakeLogWaiter
}

type fakeLogWaiter struct {
	at time.Time
	ch chan time.Time
}

func (c *fakeLogClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeLogClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, fakeLogWaiter{c.now.Add(d), ch})
	return ch
}

// set moves the clock to sec seconds after the boot and fires the timers due by then.
func (c *fakeLogClock) set(sec int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = time.Unix(crashBootT0+sec, 0)
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.at.After(c.now) {
			kept = append(kept, w)
		} else {
			w.ch <- c.now
		}
	}
	c.waiters = kept
}

func (c *fakeLogClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

// liveJournal is a journalctl whose answers the test changes as the boot goes on.
type liveJournal struct {
	t   testing.TB
	dir string
	n   int
}

func newLiveJournal(t testing.TB) *liveJournal {
	t.Helper()
	j := &liveJournal{t: t, dir: t.TempDir()}
	bin := filepath.Join(j.dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	// slowNext: the next read of the whole boot (a periodic copy or the copy at the stop) takes seconds,
	// as 30,000 lines do on a deck; short sleeps, so that a stopped read ends at once.
	script := fmt.Sprintf("#!/bin/sh\nd='%s'\ncase \"$*\" in\n*--dmesg*) cat \"$d/kernel.json\" ;;\n*--identifier=enginex-boot-activate*|*--unit=edisksd.service*) : ;;\n"+
		"*--lines=30000*) if [ -e \"$d/slow\" ]; then n=$(cat \"$d/slow\"); rm -f \"$d/slow\"; : > \"$d/slow-started\"; i=0; while [ $i -lt $n ]; do sleep 0.1; i=$((i+1)); done; fi; cat \"$d/units.json\" ;;\n"+
		"*) cat \"$d/units.json\" ;;\nesac\n", j.dir)
	if err := os.WriteFile(filepath.Join(bin, "journalctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	j.set(nil, nil)
	return j
}

// set replaces what the journal holds (newest line first), as journald would have it now.
func (j *liveJournal) set(units, kernel []journalLine) {
	j.t.Helper()
	j.n++
	tmp := filepath.Join(j.dir, fmt.Sprintf("w%d", j.n))
	for name, lines := range map[string][]journalLine{"units.json": units, "kernel.json": kernel} {
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			j.t.Fatal(err)
		}
		small, _ := writeJournal(j.t, tmp, lines)
		if err := os.Rename(small, filepath.Join(j.dir, name)); err != nil {
			j.t.Fatal(err)
		}
	}
}

// slowNext makes the next read of the whole boot take d.
func (j *liveJournal) slowNext(d time.Duration) {
	j.t.Helper()
	os.Remove(filepath.Join(j.dir, "slow-started"))
	if err := os.WriteFile(filepath.Join(j.dir, "slow"), []byte(strconv.Itoa(int(d/(100*time.Millisecond)))), 0o600); err != nil {
		j.t.Fatal(err)
	}
}

// waitSlow waits until that slow read has begun.
func (j *liveJournal) waitSlow() {
	j.t.Helper()
	for i := 0; i < 500; i++ {
		if _, err := os.Stat(filepath.Join(j.dir, "slow-started")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	j.t.Fatal("the slow read never began")
}

// engineLines is Engine at work from second from to second to after the boot (one line every 2 s,
// newest first); each line names tag so a test can tell which stretch of the boot a copy holds.
func engineLines(from, to int64, tag string) []journalLine {
	var out []journalLine
	for sec := to; sec >= from; sec -= 2 {
		out = append(out, journalLine{sec: crashBootT0 + sec, unit: "engine.service", message: "[ ] browse row " + tag + " " + letters(int(sec))})
	}
	return out
}

// crashLines is an Engine crash at second at: what Engine said just before it (a line no event
// filter keeps, so only a copy of the moments before the crash holds it), the kernel's line and the
// guard's exit line.
func crashLines(at int64, marker string) (units, kernel []journalLine) {
	units = []journalLine{
		{sec: crashBootT0 + at, unit: "engine.service", message: "engine-ui-guard: Engine exited with signal 11"},
		{sec: crashBootT0 + at - 1, unit: "engine.service", message: "[ ] search typed " + marker},
	}
	kernel = []journalLine{{sec: crashBootT0 + at, kernel: true, prio: "6", message: "Engine[1120]: unhandled level 2 translation fault (11) at 0x00000000, esr 0x92000006 " + marker}}
	return units, kernel
}

func joinLines(parts ...[]journalLine) []journalLine {
	var out []journalLine
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// crashBoot is one boot of a deck: stream-sync's KeepLogSnapshots on a fake clock, fed Engine stops
// by the test instead of the process watcher.
type crashBoot struct {
	t      *testing.T
	s      *Server
	state  string
	clock  *fakeLogClock
	stops  chan engineStop
	done   chan string
	cancel context.CancelFunc
	exited chan struct{}
	ended  bool
}

func startCrashBoot(t *testing.T, bootID, state string) *crashBoot {
	t.Helper()
	setBootID(t, bootID)
	b := &crashBoot{t: t, state: state, clock: &fakeLogClock{now: time.Unix(crashBootT0, 0)}, stops: make(chan engineStop, 8), done: make(chan string, 64), exited: make(chan struct{})}
	oldClock, oldStops, oldDone, oldPos, oldMono := logSnapshotClock, logEngineStops, logSnapshotDone, logWatchPosPath, logMonotonicNow
	logSnapshotClock = b.clock
	logEngineStops = func(context.Context) <-chan engineStop { return b.stops }
	logSnapshotDone = func(kind string, _ error) { b.done <- kind }
	// This deck's /run (it outlives a stream-sync restart, not a boot) and its journal's monotonic
	// clock, in the fake journal's scale.
	logWatchPosPath = strings.TrimRight(state, "/") + ".run-watch-pos"
	logMonotonicNow = func() int64 { return b.clock.Now().Unix() * 1e6 }
	b.s = New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: state}, nil)
	var ctx context.Context
	ctx, b.cancel = context.WithCancel(context.Background())
	go func() { b.s.KeepLogSnapshots(ctx); close(b.exited) }()
	t.Cleanup(func() {
		b.end()
		logSnapshotClock, logEngineStops, logSnapshotDone, logWatchPosPath, logMonotonicNow = oldClock, oldStops, oldDone, oldPos, oldMono
	})
	// The first save is armed before the test moves the clock.
	for i := 0; b.clock.pending() == 0; i++ {
		if i > 500 {
			t.Fatal("KeepLogSnapshots armed no timer")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return b
}

// wait reports whether a save of one of these kinds ended within a few seconds.
func (b *crashBoot) wait(kinds ...string) bool {
	b.t.Helper()
	return b.waitFor(5*time.Second, kinds...)
}

func (b *crashBoot) waitFor(d time.Duration, kinds ...string) bool {
	b.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case k := <-b.done:
			for _, kind := range kinds {
				if k == kind {
					return true
				}
			}
		case <-deadline:
			return false
		}
	}
}

// periodic moves the clock to sec and waits for the periodic save due then.
func (b *crashBoot) periodic(sec int64) {
	b.t.Helper()
	b.clock.set(sec)
	if !b.wait("periodic") {
		b.t.Fatalf("no periodic save at %d s", sec)
	}
}

// engineStopped tells KeepLogSnapshots that the Engine started at second started ended at second at.
func (b *crashBoot) engineStopped(started, at int64) {
	b.clock.set(at)
	b.stops <- engineStop{PID: 1120, Started: time.Unix(crashBootT0+started, 0), At: time.Unix(crashBootT0+at, 0)}
}

// hardReset is a power cut: what /data holds now is all the next boot gets; what the loop writes
// after this moment (its save at a clean stop) is lost with it.
func (b *crashBoot) hardReset() string {
	b.t.Helper()
	keep := b.t.TempDir()
	entries, err := os.ReadDir(b.state)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(b.state, e.Name()))
		if err != nil {
			b.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(keep, e.Name()), data, 0o600); err != nil {
			b.t.Fatal(err)
		}
	}
	b.end()
	return keep
}

func (b *crashBoot) end() {
	if b.ended {
		return
	}
	b.ended = true
	b.cancel()
	<-b.exited
	b.s.Close()
}

// nextBootExport boots again on what /data kept (stream-sync starts, so last boot's copy rotates)
// and downloads the log.
func nextBootExport(t *testing.T, state string, j *liveJournal) string {
	t.Helper()
	j.set([]journalLine{{sec: crashBootT0 + 900, unit: "engine.service", message: "Starting application ..."}}, nil)
	b := startCrashBoot(t, "boot-next", state)
	defer b.end()
	return downloadLogText(t, b.s)
}

func crashSections(body string) string {
	return section(body, "Last crash") + section(body, "Previous boot")
}

// A crash 60 s after the boot (before the first save at 2 minutes), then a hard reset: the old
// code left no copy at all.
func TestCrashLogSurvivesACrashBeforeTheFirstSave_451(t *testing.T) {
	j := newLiveJournal(t)
	j.set(engineLines(5, 58, "before"), nil)
	b := startCrashBoot(t, "boot-crash60", t.TempDir())
	b.clock.set(58)
	cu, ck := crashLines(60, "451-crash-at-60s")
	j.set(joinLines(cu, engineLines(5, 58, "before")), ck)
	b.engineStopped(5, 60)
	b.wait("crash")
	kept := b.hardReset()
	body := nextBootExport(t, kept, j)
	got := crashSections(body)
	for _, want := range []string{"search typed 451-crash-at-60s", "engine-ui-guard: Engine exited with signal 11", "kernel: Engine[1120]: unhandled level 2 translation fault"} {
		if !strings.Contains(got, want) {
			t.Fatalf("after a crash at 60 s and a hard reset the next export lacks %q:\n%.3000s", want, body)
		}
	}
}

// A crash at minute 5, between the first save (2 min) and the next one (12 min), then a hard reset:
// the old code kept only the 2-minute copy. The 2-minute copy still shows as the previous boot.
func TestCrashLogSurvivesACrashBetweenSaves_451(t *testing.T) {
	j := newLiveJournal(t)
	j.set(engineLines(5, 118, "first-minutes"), nil)
	b := startCrashBoot(t, "boot-crash5m", t.TempDir())
	b.periodic(120)
	b.clock.set(298)
	cu, ck := crashLines(300, "451-crash-at-5min")
	j.set(joinLines(cu, engineLines(5, 298, "first-minutes")), ck)
	b.engineStopped(5, 300)
	b.wait("crash")
	kept := b.hardReset()
	body := nextBootExport(t, kept, j)
	if !strings.Contains(section(body, "Previous boot"), "browse row first-minutes "+letters(118)) {
		t.Fatalf("the 2-minute copy is no longer the previous boot:\n%.2000s", body)
	}
	if got := crashSections(body); !strings.Contains(got, "search typed 451-crash-at-5min") || !strings.Contains(got, "Engine exited with signal 11") {
		t.Fatalf("after a crash at minute 5 and a hard reset the next export lacks the crash:\n%.3000s", body)
	}
}

// A crash loop: Engine crashes, restarts and crashes again while the boot goes on, and the copies
// saved every 10 minutes are clean. The first crash's lines stay (even once they have left the
// journal's newest lines), so does the newest crash, and a later clean save replaces neither.
func TestCrashLogLoopKeepsTheFirstCrash_451(t *testing.T) {
	j := newLiveJournal(t)
	j.set(engineLines(5, 58, "boot"), nil)
	b := startCrashBoot(t, "boot-loop", t.TempDir())
	b.clock.set(58)
	cu, ck := crashLines(60, "451-loop-first")
	j.set(joinLines(cu, engineLines(5, 58, "boot")), ck)
	b.engineStopped(5, 60)
	b.wait("crash")
	j.set(engineLines(70, 118, "restarted"), nil)
	b.periodic(120)
	// The second crash: the journal's newest lines no longer reach back to the first one.
	cu, ck = crashLines(200, "451-loop-second")
	j.set(joinLines(cu, engineLines(130, 198, "restarted")), ck)
	b.engineStopped(130, 200)
	b.wait("crash")
	// A third crash soon after: saved within the copy's pace, with its own lines.
	cu, ck = crashLines(230, "451-loop-third")
	j.set(joinLines(cu, engineLines(210, 228, "again")), ck)
	b.engineStopped(210, 230)
	b.wait("crash-deferred")
	b.clock.set(400)
	b.wait("crash")
	// Then Engine runs cleanly; the 12-minute save copies a journal without any crash in it.
	j.set(engineLines(600, 718, "clean"), nil)
	b.periodic(720)
	same := downloadLogText(t, b.s)
	for _, want := range []string{"search typed 451-loop-first", "search typed 451-loop-third"} {
		if !strings.Contains(section(same, "Last crash"), want) {
			t.Fatalf("the crash copy of this boot lacks %q after a clean save:\n%.4000s", want, same)
		}
	}
	kept := b.hardReset()
	body := nextBootExport(t, kept, j)
	got := crashSections(body)
	for _, want := range []string{"search typed 451-loop-first", "search typed 451-loop-third"} {
		if !strings.Contains(got, want) {
			t.Fatalf("after a crash loop and a hard reset the next export lacks %q:\n%.4000s", want, body)
		}
	}
}

// #451 review: a crash while a periodic copy was being read (the whole boot's lines, seconds on a
// deck) was saved only after that copy, so a hard reset in those seconds lost it. The crash copy now
// goes first, within the 2 s target, and the periodic copy runs again after it.
func TestCrashLogDoesNotWaitForAPeriodicCopy_451(t *testing.T) {
	j := newLiveJournal(t)
	j.set(engineLines(5, 118, "before"), nil)
	b := startCrashBoot(t, "boot-crash-in-periodic", t.TempDir())
	j.slowNext(8 * time.Second)
	b.clock.set(120)
	j.waitSlow()
	cu, ck := crashLines(121, "451-crash-during-periodic")
	j.set(joinLines(cu, engineLines(5, 119, "before")), ck)
	start := time.Now()
	b.engineStopped(5, 121)
	if !b.waitFor(2*time.Second, "crash") {
		t.Fatalf("no crash copy within 2 s of an Engine stop while a periodic copy was being read")
	}
	t.Logf("crash copy %s after the stop, a periodic copy being read", time.Since(start).Round(time.Millisecond))
	if !b.waitFor(15*time.Second, "periodic") {
		t.Fatal("the periodic copy did not run again after the crash copy")
	}
	kept := b.hardReset()
	body := nextBootExport(t, kept, j)
	if !strings.Contains(section(body, "Last crash"), "search typed 451-crash-during-periodic") {
		t.Fatalf("the next export lacks the crash:\n%.3000s", body)
	}
	if !strings.Contains(section(body, "Previous boot"), "search typed 451-crash-during-periodic") {
		t.Fatalf("the periodic copy that ran again lacks the newest lines:\n%.3000s", body)
	}
}

// #451 review: the same during the copy at stream-sync's stop (a reboot or power-off): the crash copy
// is saved side by side with it, within the 2 s target, and both reach /data.
func TestCrashLogDoesNotWaitForTheCopyAtTheStop_451(t *testing.T) {
	j := newLiveJournal(t)
	j.set(engineLines(5, 118, "before"), nil)
	b := startCrashBoot(t, "boot-crash-in-final", t.TempDir())
	b.periodic(120)
	j.slowNext(2500 * time.Millisecond) // within the copy's read window (4 s of its 5 s)
	b.cancel()
	j.waitSlow()
	cu, ck := crashLines(200, "451-crash-during-final")
	j.set(joinLines(cu, engineLines(130, 198, "later")), ck)
	start := time.Now()
	b.engineStopped(130, 200)
	if !b.waitFor(2*time.Second, "crash") {
		t.Fatalf("no crash copy within 2 s of an Engine stop during the copy at stream-sync's stop")
	}
	t.Logf("crash copy %s after the stop, the copy at the stop being read", time.Since(start).Round(time.Millisecond))
	if !b.waitFor(10*time.Second, "final") {
		t.Fatal("the copy at stream-sync's stop did not end")
	}
	b.end()
	body := nextBootExport(t, b.state, j)
	if !strings.Contains(section(body, "Last crash"), "search typed 451-crash-during-final") {
		t.Fatalf("the next export lacks the crash:\n%.3000s", body)
	}
	if !strings.Contains(section(body, "Previous boot"), "browse row later") {
		t.Fatalf("the copy at the stop lacks the boot's newest lines:\n%.3000s", body)
	}
}

// #451 re-check: an Engine stop while stream-sync itself was down (its own crash, or a restart after an
// update) was never saved: nothing watched Engine, and the guard leaves no record for a quit with a
// reason. stream-sync keeps the journal place it handled up to in /run; started again in the same boot
// it reads the newest lines back to that place and saves the stop it finds there, once. The crash it
// had already saved before the restart is not saved again.
func TestCrashLogCatchesUpAfterStreamSyncRestarts_451(t *testing.T) {
	j := newLiveJournal(t)
	args := filepath.Join(t.TempDir(), "args")
	script := filepath.Join(j.dir, "bin", "journalctl")
	old, _ := os.ReadFile(script)
	if err := os.WriteFile(script, bytes.Replace(old, []byte("#!/bin/sh\n"), []byte("#!/bin/sh\necho \"$*\" >> '"+args+"'\n"), 1), 0o755); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	j.set(engineLines(5, 58, "before"), nil)
	b := startCrashBoot(t, "boot-restart", state)
	b.clock.set(58)
	cu, ck := crashLines(60, "451-before-restart")
	j.set(joinLines(cu, engineLines(5, 58, "before")), ck)
	b.engineStopped(5, 60)
	if !b.wait("crash") {
		t.Fatal("no crash copy before the restart")
	}
	b.end() // stream-sync stops (an update of it); the place it handled up to stays in /run
	// While it is down, Engine quits with a reason nobody asked for: no crash record, only these lines.
	quit := []journalLine{
		{sec: crashBootT0 + 90, unit: "engine.service", message: "engine-ui-guard: Engine exited with status 1, quit reason SOFT RESET"},
		{sec: crashBootT0 + 90, unit: "engine.service", message: "[ ] Engine quit with reason: SOFT RESET"},
		{sec: crashBootT0 + 89, unit: "engine.service", message: "[ ] search typed 451-while-down"},
	}
	j.set(joinLines(quit, engineLines(70, 88, "after"), cu, engineLines(5, 58, "before")), ck)
	os.Remove(args)
	b2 := startCrashBoot(t, "boot-restart", state)
	if !b2.wait("crash") {
		t.Fatal("the quit while stream-sync was down was not saved after its restart")
	}
	body := downloadLogText(t, b2.s)
	got := section(body, "Last crash")
	for _, want := range []string{"quit reason SOFT RESET", "search typed 451-while-down", "search typed 451-before-restart"} {
		if !strings.Contains(got, want) {
			t.Fatalf("after the restart the crash copy lacks %q:\n%.4000s", want, body)
		}
	}
	if !strings.Contains(body, "2 Engine stops") {
		t.Fatalf("the crash before the restart was saved again, or the new stop not added:\n%.1500s", body)
	}
	read, _ := os.ReadFile(args)
	for _, want := range []string{"--lines=2000", "--until=@" + strconv.FormatInt(crashBootT0+92, 10)} {
		if !strings.Contains(string(read), want) {
			t.Fatalf("the catch-up's reads lack %s:\n%s", want, read)
		}
	}
	b2.end()
	// Once: a third start in the same boot finds nothing new.
	b3 := startCrashBoot(t, "boot-restart", state)
	if b3.waitFor(time.Second, "crash", "crash-skipped") {
		t.Fatal("a third start went through the same stop again")
	}
	if body := downloadLogText(t, b3.s); !strings.Contains(body, "2 Engine stops") {
		t.Fatalf("the third start changed the crash copy:\n%.1500s", body)
	}
}

// #451 re-check: a requested stop (a restart from the console) while stream-sync was down goes through
// the same verdict after the restart and writes nothing.
func TestCrashLogCatchUpWritesNothingForARequestedStop_451(t *testing.T) {
	j := newLiveJournal(t)
	state := t.TempDir()
	j.set(engineLines(5, 58, "before"), nil)
	b := startCrashBoot(t, "boot-restart-requested", state)
	b.end()
	restart := []journalLine{
		{sec: crashBootT0 + 91, unit: "systemd:engine.service", message: "Started Engine."},
		{sec: crashBootT0 + 90, unit: "systemd:engine.service", message: "engine.service: Deactivated successfully."},
		{sec: crashBootT0 + 90, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
		{sec: crashBootT0 + 89, unit: "systemd:engine.service", message: "Stopping Engine..."},
	}
	j.set(joinLines(restart, engineLines(5, 58, "before")), nil)
	b2 := startCrashBoot(t, "boot-restart-requested", state)
	if !b2.wait("crash-skipped") {
		t.Fatal("the catch-up did not go through the requested stop")
	}
	if got := section(downloadLogText(t, b2.s), "Last crash"); got != "" {
		t.Fatalf("a requested stop while stream-sync was down left a crash copy:\n%.2000s", got)
	}
}

// A read-only or full /data: no copy is written (neither the periodic one nor the crash one), and
// the log says so once, not at every attempt.
func TestCrashLogWritesNothingOnAReadOnlyOrFullData_451(t *testing.T) {
	for _, tc := range []struct {
		name string
		free int64
		ro   bool
		says string
	}{
		{"read-only", 1 << 30, true, "read-only"},
		{"full", 1 << 20, false, "free space"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out lockedLog
			log.SetOutput(&out)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			old := logSnapshotSpace
			logSnapshotSpace = func(string) (int64, int64, bool, error) { return tc.free, 1 << 31, tc.ro, nil }
			t.Cleanup(func() { logSnapshotSpace = old })
			j := newLiveJournal(t)
			state := t.TempDir()
			cu, ck := crashLines(60, "451-ro")
			j.set(joinLines(cu, engineLines(5, 58, "ro")), ck)
			b := startCrashBoot(t, "boot-ro", state)
			b.engineStopped(5, 60)
			b.wait("crash")
			b.periodic(120)
			b.engineStopped(130, 200)
			b.wait("crash")
			b.periodic(720)
			b.end()
			entries, _ := os.ReadDir(state)
			for _, e := range entries {
				if strings.Contains(e.Name(), "log-") {
					t.Fatalf("%s /data: wrote %s", tc.name, e.Name())
				}
			}
			lines := 0
			for _, l := range strings.Split(out.String(), "\n") {
				if strings.Contains(l, "log copy not saved") {
					lines++
					if !strings.Contains(l, tc.says) {
						t.Errorf("the line does not say why: %q", l)
					}
				}
			}
			if lines != 1 {
				t.Fatalf("%s /data: %d log lines, want 1:\n%s", tc.name, lines, out.String())
			}
		})
	}
}

// How Engine stopped decides whether the moments before it are kept: a stop systemd was asked for
// (a restart from the console, a shutdown, the second-generation boot replacing the stock Engine) and
// the deck's own power-off and USB mode are not crashes; a crash, any other quit reason (an update,
// a reboot nobody asked for), a restart by EngineX's guardian or an exit with no line about it are.
func TestCrashLogOnlyForUnexpectedStops_451(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []journalLine // newest first, at second 60 and before
		kept  bool
		says  string
	}{
		{"service stop", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 59, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, false, ""},
		{"stock Engine replaced at a second-generation boot", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Deactivated successfully."},
			{sec: crashBootT0 + 59, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, false, ""},
		// #475: seen with a systemd that was busy for a moment: every start of such a unit left a "Last crash".
		{"official Engine that made room before systemd came to stop it", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Scheduled restart job, restart counter is at 1."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'exit-code'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=exited, status=75/TEMPFAIL"},
			{sec: crashBootT0 + 59, unit: "engine.service", message: "Unknown exit code: (75)"},
			{sec: crashBootT0 + 57, unit: "engine.service", message: "engine-ui-hook: start: EngineX is ready, the official Engine makes room (2081 ms after our ALSA file was read)"},
		}, false, ""},
		{"status 75 out of nowhere", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'exit-code'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=exited, status=75/TEMPFAIL"},
		}, true, "status=75/TEMPFAIL"},
		{"power-off from the deck", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine exited with status 0, quit reason Poweroff"},
		}, false, ""},
		{"USB mode", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine exited with status 7 (USB mode)"},
		}, false, ""},
		{"crash, then systemd restarts the unit", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "Stopped Engine."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Scheduled restart job, restart counter is at 1."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'core-dump'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=dumped, status=6/ABRT"},
		}, true, "status=6/ABRT"},
		{"update mode", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine exited with status 0, quit reason UpdateFromUrl"},
		}, true, "quit reason UpdateFromUrl"},
		{"stock Engine's own quit reason", []journalLine{
			{sec: crashBootT0 + 59, unit: "engine.service", message: "[I] Engine quit with reason: Reboot"},
		}, true, "Reboot"},
		{"stock Engine's crash handler (safe mode: no guard line)", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "[ ] Engine quit with reason: SOFT RESET                [EMain ] [air.planck]"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "[C] Crash with signal 11"},
		}, true, "Engine: Crash with signal 11"},
		{"the guard after Engine's crash handler", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine exited with status 1, quit reason SOFT RESET"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "[ ] Engine quit with reason: SOFT RESET"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "[C] Crash with signal 11"},
		}, true, "Engine exited with status 1, quit reason SOFT RESET"},
		{"guardian restart", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 59, unit: "engine-guardian.service", message: "engine-ui-guard: no main view 180 s after the start: Engine restarts in safe mode"},
		}, true, "no main view"},
		// #451 review: PID 1's own lines on a requested stop. On the decks the stock script (no TERM trap)
		// dies of the signal, which systemd counts as clean and logs at debug level only; a main process
		// that traps TERM would exit 143 and PID 1 would log it, and the result, as a failure.
		{"service stop, main process exits 143", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'exit-code'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=exited, status=143/n/a"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 59, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, false, ""},
		{"service stop, PID 1's line before the guard's", []journalLine{
			{sec: crashBootT0 + 62, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'exit-code'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=exited, status=143/n/a"},
		}, false, ""},
		{"service stop, main process killed by TERM", []journalLine{
			// No 'signal' result follows: systemd counts the main process's death by SIGTERM as clean.
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=killed, status=15/TERM"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
		}, false, ""},
		{"service stop, PID 1 at debug level (the deck's systemd 255)", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Deactivated successfully."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Control process exited, code=exited, status=0/SUCCESS (success)"},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=killed, status=15/TERM (success)"},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "Stopping Engine..."},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
		}, false, ""},
		{"power-off from the deck, PID 1 at debug level", []journalLine{
			{sec: crashBootT0 + 61, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=exited, status=0/SUCCESS (success)"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine exited with status 0, quit reason Poweroff"},
		}, false, ""},
		{"exit 143 with no requested stop (someone else's SIGTERM)", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'exit-code'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=exited, status=143/n/a"},
		}, true, "status=143/n/a"},
		{"a crash while stopping", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'core-dump'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=dumped, status=11/SEGV"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 59, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, true, "status=11/SEGV"},
		{"exit 143 long after a requested stop", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=exited, status=143/n/a"},
			{sec: crashBootT0 + 10, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, true, "status=143/n/a"},
		// #451 re-check: a requested stop that ends in SIGKILL is not a clean stop. Engine hung while
		// stopping: PID 1 waited TimeoutStopSec=30 and killed what was left (the guard with it, so its
		// line is often missing); its 'timeout' result may come only after the stop hooks.
		{"a stop that timed out: PID 1 kills Engine", []journalLine{
			{sec: crashBootT0 + 61, unit: "systemd:engine.service", message: "engine.service: Failed with result 'timeout'."},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Killing process 1120 (SceneGraph) with signal SIGKILL."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: State 'stop-sigterm' timed out. Killing."},
			{sec: crashBootT0 + 30, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, true, "with signal SIGKILL"},
		{"a stop that timed out, before PID 1's result line", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Killing process 1120 (SceneGraph) with signal SIGKILL."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: State 'stop-sigterm' timed out. Killing."},
			{sec: crashBootT0 + 30, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, true, "with signal SIGKILL"},
		{"a stop whose main process was killed by KILL", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'signal'."},
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=killed, status=9/KILL"},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 59, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, true, "status=9/KILL"},
		{"result 'signal' next to a requested stop", []journalLine{
			{sec: crashBootT0 + 60, unit: "systemd:engine.service", message: "engine.service: Failed with result 'signal'."},
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 59, unit: "systemd:engine.service", message: "Stopping Engine..."},
		}, true, "result 'signal'"},
		{"no line about the exit", nil, true, "no exit line"},
		{"a requested stop long after an earlier crash", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
			{sec: crashBootT0 + 2, unit: "engine.service", message: "engine-ui-guard: Engine exited with signal 11"},
		}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newLiveJournal(t)
			lines := joinLines(tc.lines, []journalLine{{sec: crashBootT0 + 58, unit: "engine.service", message: "[ ] search typed 451-stop-kind"}}, engineLines(5, 56, "kind"))
			j.set(lines, nil)
			b := startCrashBoot(t, "boot-kind", t.TempDir())
			b.engineStopped(5, 60)
			b.wait("crash", "crash-skipped")
			body := downloadLogText(t, b.s)
			got := section(body, "Last crash")
			if !tc.kept {
				if got != "" {
					t.Fatalf("a %s left a crash copy:\n%.2000s", tc.name, got)
				}
				return
			}
			if !strings.Contains(got, "search typed 451-stop-kind") || !strings.Contains(got, tc.says) {
				t.Fatalf("a %s left no crash copy saying %q:\n%.3000s", tc.name, tc.says, body)
			}
		})
	}
}
