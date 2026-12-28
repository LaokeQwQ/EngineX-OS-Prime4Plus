package mods

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A Mod script runs from stream-sync, which lives in enginex-background.slice (cpu.weight 10) with
// SCHED_IDLE, nice 19, CPU 3 and the idle I/O class. Mod daemons must not inherit any of that
// (lane djm450-usb-choppy: the DJM-450 Mod's helper, weighted a tenth of Engine, missed its audio
// deadlines whenever a USB stick mount kept every core busy). modResetShell resets what is per
// task: policy, nice, CPU mask and I/O class. The cgroup is per process tree, so the script also
// starts in a transient scope of its own in system.slice with the weights of an ordinary service.
// The deck kernels enforce cpu.weight only (no cpuset, io, memory or CPU-quota controllers), so
// nothing else changes: no memory or CPU limit is added or removed. The scope ends by itself when
// the Mod's last process exits (--collect), so stopping or removing the Mod leaves nothing behind.
// PRIME 4+: allow all three non-audio CPUs, not CPU 0 (ALSA). nproc would only see the inherited mask.
const modResetShell = `chrt -o -p 0 $$ 2>/dev/null; renice -n 0 -p $$ >/dev/null 2>&1; taskset -pc 1-3 $$ >/dev/null 2>&1; ionice -c 2 -n 4 -p $$ >/dev/null 2>&1; exec /bin/sh "$@"`

// modScopeWeight matches systemd's default CPUWeight and IOWeight for a service.
const modScopeWeight = "100"

var (
	// systemdBooted reports whether PID 1 is systemd (sd_booted(3)); tests replace it.
	systemdBooted = func() bool {
		st, err := os.Stat("/run/systemd/system")
		return err == nil && st.IsDir()
	}
	modScopeSeq atomic.Uint64
)

// modScopeRunner returns systemd-run when Mod scripts can start in a scope of their own. In a test
// binary only a stand-in under the test's temporary directory counts, so tests never create real
// units on the machine running them.
func modScopeRunner() (string, bool) {
	if !systemdBooted() {
		return "", false
	}
	path, err := exec.LookPath("systemd-run")
	if err != nil {
		return "", false
	}
	if testing.Testing() && !underTestTempDir(path) {
		return "", false
	}
	return path, true
}

// underTestTempDir: t.TempDir lives under $GOTMPDIR when the go command sets one, else under
// os.TempDir.
func underTestTempDir(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	for _, root := range []string{os.TempDir(), os.Getenv("GOTMPDIR")} {
		if root != "" && strings.HasPrefix(abs, filepath.Clean(root)+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// modScopeUnit names the transient scope: Mod id and action, unique per call so a script that
// runs while the Mod's daemon still holds an earlier scope never collides with it.
func modScopeUnit(id, action string) string {
	n := modScopeSeq.Add(1)
	return "enginex-mod-" + id + "-" + action + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + strconv.FormatUint(n, 36) + ".scope"
}

func modScriptArgs(mod Mod, action string) []string {
	return []string{"/bin/sh", "-c", modResetShell, "sh", filepath.Join(mod.Dir, mod.Script), action}
}

// modStartedMarker runs inside the scope before anything else: it writes one byte to fd 3 (a pipe
// only the launcher reads) and closes it, then the reset and the Mod script follow. A byte on the
// pipe is a fact the script can neither produce early nor take back: the scope started and the
// script was handed over (checked with systemd 252 and 257: systemd-run --scope keeps fd 3 and
// exits with the script's own status). If fd 3 cannot be written the wrapper exits before the
// script, so the direct fallback is still the script's only start.
const modStartedMarker = `printf s >&3 || exit 125; exec 3>&-; `

func modScopeArgs(runner string, mod Mod, action string) []string {
	return []string{runner, "--scope", "--quiet", "--collect", "--slice=system.slice",
		"--unit=" + modScopeUnit(mod.ID, action), "--description=EngineX Mod " + mod.ID + " (" + action + ")",
		"--property=CPUWeight=" + modScopeWeight, "--property=IOWeight=" + modScopeWeight, "--",
		"/bin/sh", "-c", modStartedMarker + modResetShell, "sh", filepath.Join(mod.Dir, mod.Script), action}
}

// scopeStarted reports whether the scope wrapper wrote its byte, waiting at most a second after
// systemd-run has exited (every writer of the pipe is closed by then).
func scopeStarted(r *os.File) bool {
	_ = r.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	n, _ := r.Read(b[:])
	return n == 1
}

// runModScript runs the Mod's lifecycle script with the given environment, in a scope of its
// own when systemd can give one, else directly. It falls back to a direct start only when the
// scope never started (no byte from modStartedMarker); a script that started is never run again,
// whatever it printed or returned.
func runModScript(ctx context.Context, mod Mod, action string, env []string, configure func(*exec.Cmd)) error {
	if runner, ok := modScopeRunner(); ok {
		if r, w, err := os.Pipe(); err == nil {
			args := modScopeArgs(runner, mod, action)
			cmd := exec.CommandContext(ctx, args[0], args[1:]...)
			cmd.Env = env
			configure(cmd)
			cmd.ExtraFiles = []*os.File{w}
			startErr := cmd.Start()
			w.Close()
			if startErr == nil {
				err := cmd.Wait()
				started := scopeStarted(r)
				r.Close()
				if started || err == nil {
					return err
				}
				logScopeFallback(mod.ID, []byte("systemd-run exited before the scope started: "+err.Error()))
			} else {
				r.Close()
				logScopeFallback(mod.ID, []byte(startErr.Error()))
			}
		}
	}
	args := modScriptArgs(mod, action)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = env
	configure(cmd)
	return cmd.Run()
}
