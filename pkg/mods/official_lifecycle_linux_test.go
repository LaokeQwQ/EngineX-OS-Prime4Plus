//go:build linux

package mods

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// modProcesses lists live processes whose command line names something under dir.
func modProcesses(dir string) []int {
	var pids []int
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		cmd, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil || !bytes.Contains(cmd, []byte(dir)) {
			continue
		}
		if stat, err := os.ReadFile("/proc/" + e.Name() + "/stat"); err == nil {
			if _, rest, ok := strings.Cut(string(stat), ") "); ok && strings.HasPrefix(rest, "Z") {
				continue // exited, waiting to be reaped
			}
		}
		pids = append(pids, pid)
	}
	return pids
}

func waitNoModProcesses(t *testing.T, dir, step string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		left := modProcesses(dir)
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s left Mod processes running: %v", step, left)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func helperPID(t *testing.T, state string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(state, "usb-4ch-mixer", "helper.pid"))
	if err != nil {
		t.Fatalf("no helper PID file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// The official usb-4ch-mixer package, started by the real launcher (through the scope path, with
// a systemd-run stand-in) from a clean environment, starts and answers; its helper process has
// no cloud credential in its environment; and every way of stopping or pausing it works from a
// launcher that did not start it (as after a stream-sync restart, which the helper now survives):
// Performance mode (StopEnabled), the Mod Hub switch (SetModEnabled false) and uninstall. No Mod
// process is left behind after any of them.
func TestOfficialModStartsCleanAndStopsFromANewLauncherWithoutOrphans(t *testing.T) {
	if runtime.GOARCH != "arm64" && runtime.GOARCH != "arm" {
		t.Skip("runs the package's own static ARM helper natively")
	}
	if ln, err := net.Listen("tcp", "127.0.0.1:17844"); err != nil {
		t.Skipf("the helper's port 17844 is busy here: %v", err)
	} else {
		ln.Close()
	}
	pkg, err := os.ReadFile("../../docs/mods/packages/usb-4ch-mixer-1.2.1.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	withSystemdBooted(t, true)
	writeSystemdRunStandIn(t, standInExecAfterDashes)
	state := t.TempDir()
	t.Setenv("ENGINEX_MOD_STATE", state)
	t.Setenv("ENGINEX_CLOUD_TOKEN", "secret-from-cloud-env")
	t.Setenv("GOMEMLIMIT", "48MiB")

	ui := filepath.Join(t.TempDir(), "ui")
	launcher := func() *Manager { // a fresh launcher each time, as after a stream-sync restart
		m := NewManager("", ui)
		m.host = func() modHost { return modHost{"5.4.0", "jp07"} }
		return m
	}
	mod, err := launcher().InstallArchive(bytes.NewReader(pkg))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, pid := range modProcesses(mod.Dir) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	running := func(step string) {
		t.Helper()
		pid := helperPID(t, state)
		environ, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
		if err != nil {
			t.Fatalf("%s: helper %d is not running: %v", step, pid, err)
		}
		if bytes.Contains(environ, []byte("secret-from-cloud-env")) || bytes.Contains(environ, []byte("GOMEMLIMIT=")) {
			t.Fatalf("%s: the helper's environment has stream-sync's variables: %q", step, environ)
		}
		c, err := net.DialTimeout("tcp", "127.0.0.1:17844", time.Second)
		if err != nil {
			t.Fatalf("%s: helper does not answer: %v", step, err)
		}
		c.Close()
	}

	if err := launcher().SetModEnabled(mod.ID, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	running("enable")
	launcher().StopEnabled() // Performance mode Club / Minimal / Ultra
	waitNoModProcesses(t, mod.Dir, "Performance mode (StopEnabled)")
	launcher().StartEnabled() // back to Standard, or the next boot
	running("StartEnabled")
	if err := launcher().SetModEnabled(mod.ID, false); err != nil { // Mod Hub switch
		t.Fatalf("disable: %v", err)
	}
	waitNoModProcesses(t, mod.Dir, "the Mod Hub switch (SetModEnabled false)")
	if err := launcher().SetModEnabled(mod.ID, true); err != nil {
		t.Fatalf("enable again: %v", err)
	}
	running("enable again")
	if err := launcher().UninstallMod(mod.ID); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	waitNoModProcesses(t, mod.Dir, "uninstall")
	if _, err := os.Stat(mod.Dir); !os.IsNotExist(err) {
		t.Fatalf("uninstall left the Mod directory: %v", err)
	}
}
