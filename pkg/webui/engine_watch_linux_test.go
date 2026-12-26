//go:build linux

package webui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// standInEngine runs a copy of sleep under a program path of its own (a build host runs other
// sandboxes' real Engines) and makes the watcher follow that program, and a guard record of its
// own. It renames itself the way Engine renames its main thread, so only the program can find it.
// The copy keeps the name sleep: where all commands are one program (Ubuntu 26.04), that program
// goes by the name it is started with, and one it does not know ends at once.
// No core file: the shell sets the limit to 0 before it becomes the stand-in, as engine.service's
// LimitCORE=0 does for Engine.
func standInEngine(t *testing.T) func() *exec.Cmd {
	t.Helper()
	bin := copySleep(t, t.TempDir())
	oldPrograms, oldMarkers := enginePrograms, engineCrashMarkers
	enginePrograms = []string{bin}
	engineCrashMarkers = []string{filepath.Join(t.TempDir(), "last-crash")}
	t.Cleanup(func() { enginePrograms, engineCrashMarkers = oldPrograms, oldMarkers })
	return func() *exec.Cmd { return startProgram(t, bin) }
}

func copySleep(t *testing.T, dir string) string {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	data, err := os.ReadFile(sleep)
	if err != nil {
		t.Skip(err)
	}
	bin := filepath.Join(dir, "sleep")
	if err := os.WriteFile(bin, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// startProgram starts bin as the guard starts Engine and renames its main thread as Engine does.
func startProgram(t *testing.T, bin string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sh", "-c", `ulimit -c 0; exec "$0" 60`, bin)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	// What Engine does to its main thread (its process name), once the program runs.
	for i := 0; ; i++ {
		if exe, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", cmd.Process.Pid)); exe == bin {
			break
		}
		if i == 500 {
			t.Fatalf("the stand-in %s does not run", bin)
		}
		time.Sleep(10 * time.Millisecond)
	}
	os.WriteFile(fmt.Sprintf("/proc/%d/comm", cmd.Process.Pid), []byte("SceneGraph"), 0)
	return cmd
}

// scanLooks makes the watcher started next tell each look through /proc that found no Engine.
func scanLooks(t *testing.T) <-chan time.Time {
	looks := make(chan time.Time, 256)
	old := engineScanHook
	engineScanHook = func() {
		select {
		case looks <- time.Now():
		default:
		}
	}
	t.Cleanup(func() { engineScanHook = old })
	return looks
}

func nextLook(t *testing.T, looks <-chan time.Time) time.Time {
	t.Helper()
	for {
		select {
		case <-looks:
			continue // the older ones
		default:
		}
		break
	}
	select {
	case at := <-looks:
		return at
	case <-time.After(3 * time.Second):
		t.Fatal("the watcher made no look through /proc")
	}
	return time.Time{}
}

func noStop(t *testing.T, stops <-chan engineStop, d time.Duration, why string) {
	t.Helper()
	select {
	case s := <-stops:
		t.Fatalf("%s: stop of PID %d at %s", why, s.PID, s.At.Format(time.StampMilli))
	case <-time.After(d):
	}
}

// endWatch stops the watcher and waits until it has ended (it reads the test's seams no more).
func endWatch(cancel context.CancelFunc, stops <-chan engineStop) {
	cancel()
	for range stops {
	}
}

func waitStop(t *testing.T, stops <-chan engineStop, within time.Duration) (engineStop, time.Duration) {
	t.Helper()
	start := time.Now()
	select {
	case s := <-stops:
		return s, time.Since(start)
	case <-time.After(within):
		t.Fatalf("no Engine stop reported within %s", within)
	}
	return engineStop{}, 0
}

func watchedEngineCrash(t *testing.T, within time.Duration) {
	start := standInEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stops := watchEngineStops(ctx)
	began := time.Now()
	cmd := start()
	time.Sleep(1500 * time.Millisecond)
	cmd.Process.Signal(syscall.SIGSEGV)
	stop, took := waitStop(t, stops, within+time.Second)
	cmd.Wait()
	if stop.PID != cmd.Process.Pid {
		t.Fatalf("stop of PID %d, want %d", stop.PID, cmd.Process.Pid)
	}
	if d := stop.Started.Sub(began); d < -2*time.Second || d > 3*time.Second {
		t.Fatalf("start time %s is %s from the real start", stop.Started, d)
	}
	if took > within {
		t.Fatalf("the stop was reported %s after the crash, want under %s", took, within)
	}
	t.Logf("crash reported %s after the signal", took)
	cancel()
	for range stops {
	}
}

// With a pidfd (kernel 5.3 and later, every deck's EngineX base) the stop is reported at once.
func TestEngineWatchSeesACrashAtOnce_451(t *testing.T) {
	watchedEngineCrash(t, 300*time.Millisecond)
}

// Without one, a /proc/<pid>/stat a second.
func TestEngineWatchWithoutPidfd_451(t *testing.T) {
	old := enginePidfd
	enginePidfd = false
	t.Cleanup(func() { enginePidfd = old })
	watchedEngineCrash(t, 1500*time.Millisecond)
}

// Engine restarted (by systemd, the stock script or the guardian) is followed again.
func TestEngineWatchFollowsTheNextEngine_451(t *testing.T) {
	start := standInEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stops := watchEngineStops(ctx)
	for i := 0; i < 2; i++ {
		cmd := start()
		time.Sleep(1500 * time.Millisecond)
		cmd.Process.Kill()
		stop, _ := waitStop(t, stops, time.Second)
		cmd.Wait()
		if stop.PID != cmd.Process.Pid {
			t.Fatalf("Engine %d: stop of PID %d, want %d", i+1, stop.PID, cmd.Process.Pid)
		}
	}
	// Stopping stream-sync ends the watcher.
	cancel()
	select {
	case _, ok := <-stops:
		if ok {
			t.Fatal("a stop reported after the watcher ended")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the watcher did not end with its context")
	}
}

// While Engine runs the watcher costs nothing: one look through /proc found it, and then no more.
//
// It measures the CPU time of a whole process, so that process must hold nothing but the watcher: the test runs itself
// once more as a program of its own (in the package's process, earlier tests and their garbage counted as well).
func TestEngineWatchIsQuietWhileEngineRuns_451(t *testing.T) {
	const alone = "ENGINEX_TEST_WATCH_ALONE"
	if os.Getenv(alone) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.count=1")
		cmd.Env = append(os.Environ(), alone+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "3 s of watching a running Engine") && !strings.Contains(string(out), "--- SKIP") {
			t.Fatalf("%v\n%s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	start := standInEngine(t)
	cmd := start()
	time.Sleep(100 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	stops := watchEngineStops(ctx)
	time.Sleep(200 * time.Millisecond)
	var before, after syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &before)
	time.Sleep(3 * time.Second)
	syscall.Getrusage(syscall.RUSAGE_SELF, &after)
	cancel()
	for range stops {
	}
	cpu := time.Duration(after.Utime.Nano()+after.Stime.Nano()-before.Utime.Nano()-before.Stime.Nano()) * time.Nanosecond
	// The whole test process, Go runtime included, in 3 s of watching a live Engine.
	if cpu > 50*time.Millisecond {
		t.Fatalf("watching a running Engine for 3 s cost %s of CPU", cpu)
	}
	t.Logf("3 s of watching a running Engine: %s CPU for the whole test process", cpu)
	cmd.Process.Kill()
}

// What one look through /proc costs (the watcher's only work while no Engine runs).
func BenchmarkFindEngine(b *testing.B) {
	for i := 0; i < b.N; i++ {
		findEngine([]string{"/usr/Engine/enxw-none"})
	}
}

// A child an Engine forks (same program) is not the Engine; the parent is.
func TestEngineWatchPicksTheParentEngine_451(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	data, _ := os.ReadFile(shell)
	name := fmt.Sprintf("enxp%d", os.Getpid()%1000000)
	bin := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(bin, data, 0o755); err != nil {
		t.Fatal(err)
	}
	// The program forks two children of itself, which stay (their sleep is not their last command).
	cmd := exec.Command(bin, "-c", `"$0" -c "sleep 60; :" & "$0" -c "sleep 60; :" & wait`, bin)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	time.Sleep(300 * time.Millisecond)
	pid, _, ok := findEngine([]string{bin})
	if !ok || pid != cmd.Process.Pid {
		t.Fatalf("found PID %d (%v), want the parent %d", pid, ok, cmd.Process.Pid)
	}
}

// #451 review: only Engine's own program is followed, not another program of the same base name (a
// Mod's helper, a copy in /tmp): following one wrote a false crash copy, or waited on the wrong
// process while the real Engine crashed.
func TestEngineWatchFollowsOnlyEnginesPath_451(t *testing.T) {
	start := standInEngine(t)
	impostor := copySleep(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	stops := watchEngineStops(ctx)
	defer endWatch(cancel, stops)
	other := startProgram(t, impostor)
	time.Sleep(1500 * time.Millisecond)
	other.Process.Signal(syscall.SIGSEGV)
	other.Wait()
	noStop(t, stops, time.Second, "a program of Engine's base name at another path was followed")
	cmd := start()
	time.Sleep(1500 * time.Millisecond)
	cmd.Process.Signal(syscall.SIGSEGV)
	stop, _ := waitStop(t, stops, time.Second)
	cmd.Wait()
	if stop.PID != cmd.Process.Pid {
		t.Fatalf("stop of PID %d, want Engine's %d", stop.PID, cmd.Process.Pid)
	}
}

// #451 review: an Engine that started and ended between two looks through /proc (a second apart
// while no Engine runs) was never reported. One that lives 0.8 s after a look ends before the next
// look; the guard's crash record, written right after that exit, reports it (no PID: no look saw it).
func TestEngineWatchCatchesAnEngineBetweenTwoLooksFromTheGuardRecord_451(t *testing.T) {
	start := standInEngine(t)
	looks := scanLooks(t)
	ctx, cancel := context.WithCancel(context.Background())
	stops := watchEngineStops(ctx)
	defer endWatch(cancel, stops)
	look := nextLook(t, looks)
	cmd := start()
	time.Sleep(time.Until(look.Add(800 * time.Millisecond)))
	cmd.Process.Signal(syscall.SIGSEGV)
	cmd.Wait()
	// What engine-ui-guard does after an exit it counts as a crash.
	written := time.Now()
	if err := os.WriteFile(engineCrashMarkers[0], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stop, took := waitStop(t, stops, time.Second)
	if stop.PID != 0 {
		t.Fatalf("stop of PID %d: a look through /proc saw the 0.8 s Engine, want the stop from the guard's record", stop.PID)
	}
	if d := stop.At.Sub(written); d < -time.Second || d > time.Second {
		t.Fatalf("stop at %s, the record was written at %s", stop.At, written)
	}
	noStop(t, stops, 1500*time.Millisecond, "a second stop for one crash")
	t.Logf("an Engine of 0.8 s, between two looks: stop reported %s after the guard's record", took)
}

// #451 review: an Engine that fails at its start lives a few ms, too short for any look through
// /proc. The guard records such an exit (last-crash) right after it; the watcher reports the stop
// from that record, once.
func TestEngineWatchSeesAnEngineTooShortToFind_451(t *testing.T) {
	start := standInEngine(t)
	looks := scanLooks(t)
	ctx, cancel := context.WithCancel(context.Background())
	stops := watchEngineStops(ctx)
	defer endWatch(cancel, stops)
	nextLook(t, looks)
	cmd := start()
	cmd.Process.Signal(syscall.SIGSEGV)
	cmd.Wait()
	// What engine-ui-guard does after an exit it counts as a crash.
	written := time.Now()
	if err := os.WriteFile(engineCrashMarkers[0], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stop, took := waitStop(t, stops, time.Second)
	if stop.PID != 0 && stop.PID != cmd.Process.Pid {
		t.Fatalf("stop of PID %d, want %d or none (known from the record)", stop.PID, cmd.Process.Pid)
	}
	if d := stop.At.Sub(written); d < -time.Second || d > time.Second {
		t.Fatalf("stop at %s, the record was written at %s", stop.At, written)
	}
	noStop(t, stops, 700*time.Millisecond, "a second stop for one crash")
	t.Logf("an Engine of a few ms: stop reported %s after the guard's record", took)
}

// #451 review: an Engine of this boot that crashed before stream-sync watched (engine.service starts
// after stream-sync's process does, not after its watcher; stream-sync restarts after an update) is
// reported from the guard's record when the watcher starts. A record older than this boot is not.
func TestEngineWatchSeesACrashBeforeItStarted_451(t *testing.T) {
	standInEngine(t)
	marker := engineCrashMarkers[0]
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stops := watchEngineStops(ctx)
	stop, _ := waitStop(t, stops, time.Second)
	endWatch(cancel, stops)
	if stop.PID != 0 || time.Since(stop.At) > 5*time.Second {
		t.Fatalf("stop %+v, want one from the record written just now", stop)
	}
	old := procStartTime(0).Add(-time.Hour)
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	stops = watchEngineStops(ctx)
	defer endWatch(cancel, stops)
	noStop(t, stops, 700*time.Millisecond, "a record from an earlier boot was reported")
}

// The guard's record of a crash the watcher saw (it writes it right after the exit) is the same stop.
func TestEngineWatchOneStopPerCrash_451(t *testing.T) {
	start := standInEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	stops := watchEngineStops(ctx)
	defer endWatch(cancel, stops)
	cmd := start()
	time.Sleep(1500 * time.Millisecond)
	cmd.Process.Signal(syscall.SIGSEGV)
	stop, _ := waitStop(t, stops, time.Second)
	cmd.Wait()
	if stop.PID != cmd.Process.Pid {
		t.Fatalf("stop of PID %d, want %d", stop.PID, cmd.Process.Pid)
	}
	if err := os.WriteFile(engineCrashMarkers[0], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	noStop(t, stops, 700*time.Millisecond, "the guard's record of a reported stop came as a second stop")
}
