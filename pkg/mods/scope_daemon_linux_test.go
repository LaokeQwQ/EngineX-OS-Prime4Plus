//go:build linux

package mods

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

const (
	ioprioWhoProcess = 1
	ioprioClassShift = 13
	ioprioClassIdle  = 3
)

func setAllThreadsIOClass(t *testing.T, value int) {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if tid, err := strconv.Atoi(e.Name()); err == nil {
			_, _, _ = syscall.Syscall(syscall.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), uintptr(value))
		}
	}
}

// writeSystemdRunStandIn puts a systemd-run under the temporary directory, first in PATH, that
// records its arguments and then runs the command after "--" like `systemd-run --scope` does.
func writeSystemdRunStandIn(t *testing.T, body string) (record string) {
	t.Helper()
	bin := t.TempDir()
	record = filepath.Join(t.TempDir(), "systemd-run.args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + record + "\n" + body
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return record
}

const standInExecAfterDashes = `while [ $# -gt 0 ] && [ "$1" != "--" ]; do shift; done
shift
exec "$@"
`

// Mod daemons started from stream-sync inherited its cgroup (enginex-background.slice,
// cpu.weight 10) and idle I/O class: the DJM-450 Mod's audio broke up whenever a USB stick mount
// kept every core busy. A Mod script must run in a scope of its own in system.slice with the
// weights of an ordinary service, and with the best-effort I/O class.
func TestModScriptStartsInItsOwnNormalWeightScope(t *testing.T) {
	if st, err := os.Stat("/run/systemd/system"); err != nil || !st.IsDir() {
		t.Skip("needs a systemd-booted machine; the scope stand-in only replaces systemd-run")
	}
	if _, err := exec.LookPath("ionice"); err != nil {
		t.Skip("needs ionice")
	}
	record := writeSystemdRunStandIn(t, standInExecAfterDashes)
	// As inside stream-sync: every thread of the launching process has the idle I/O class.
	setAllThreadsIOClass(t, ioprioClassIdle<<ioprioClassShift)
	t.Cleanup(func() { setAllThreadsIOClass(t, 0) })

	dir := t.TempDir()
	out := filepath.Join(dir, "ran")
	script := "#!/bin/sh\nionice -p $$ > " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "start.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := &Manager{}
	if err := mgr.lifecycle(Mod{ID: "probe-mod", Dir: dir, Script: "start.sh"}, "start"); err != nil {
		t.Fatal(err)
	}

	argsRaw, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("the Mod script did not start through systemd-run --scope (no call recorded): %v", err)
	}
	args := strings.Split(strings.TrimSpace(string(argsRaw)), "\n")
	joined := strings.Join(args, " ")
	for _, want := range []string{"--scope", "--collect", "--slice=system.slice", "--property=CPUWeight=100", "--property=IOWeight=100", "--unit=enginex-mod-probe-mod-start-"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemd-run arguments %q lack %q", args, want)
		}
	}
	ran, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the Mod script did not run: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(ran)), "best-effort") {
		t.Fatalf("the Mod script kept stream-sync's I/O class: ionice says %q, want best-effort", strings.TrimSpace(string(ran)))
	}
}

// Review finding: the launcher used to decide "systemd-run refused the scope" from stderr text, so
// a script that started, printed a systemd-like phrase and failed was started a second time,
// directly. A script that started must never run again, whatever it prints or returns.
func TestModScriptThatFailsWithSystemdPhrasesStartsOnce(t *testing.T) {
	if st, err := os.Stat("/run/systemd/system"); err != nil || !st.IsDir() {
		t.Skip("needs a systemd-booted machine; the scope stand-in only replaces systemd-run")
	}
	writeSystemdRunStandIn(t, standInExecAfterDashes)
	dir := t.TempDir()
	count := filepath.Join(dir, "runs")
	script := "#!/bin/sh\necho run >> " + count + "\n" +
		"echo 'Failed to connect to bus: No such file or directory' >&2\n" +
		"echo 'Failed to start transient scope unit: Unit exists' >&2\n" +
		"echo 'Failed to create bus connection' >&2\n" +
		"echo 'System has not been booted with systemd as init system' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "start.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (&Manager{}).lifecycle(Mod{ID: "probe-mod", Dir: dir, Script: "start.sh"}, "start"); err == nil {
		t.Fatal("a failing script must report its failure")
	}
	b, _ := os.ReadFile(count)
	if n := strings.Count(string(b), "run"); n != 1 {
		t.Fatalf("the script started %d times, want exactly 1", n)
	}
}

// A systemd-run that does not hand fd 3 to the scope (the marker cannot be written): the wrapper
// stops before the script, and the direct fallback is the script's one and only start.
func TestModScriptStartsOnceWhenTheScopeCannotWriteTheMarker(t *testing.T) {
	if st, err := os.Stat("/run/systemd/system"); err != nil || !st.IsDir() {
		t.Skip("needs a systemd-booted machine; the scope stand-in only replaces systemd-run")
	}
	writeSystemdRunStandIn(t, "exec 3>&-\n"+standInExecAfterDashes)
	dir := t.TempDir()
	count := filepath.Join(dir, "runs")
	script := "#!/bin/sh\necho run >> " + count + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "start.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (&Manager{}).lifecycle(Mod{ID: "probe-mod", Dir: dir, Script: "start.sh"}, "start"); err == nil {
		t.Fatal("a failing script must report its failure")
	}
	b, _ := os.ReadFile(count)
	if n := strings.Count(string(b), "run"); n != 1 {
		t.Fatalf("the script started %d times, want exactly 1", n)
	}
}
