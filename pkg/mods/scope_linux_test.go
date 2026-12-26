//go:build linux

package mods

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func probeMod(t *testing.T, body string) (Mod, string) {
	t.Helper()
	dir := t.TempDir()
	count := filepath.Join(dir, "runs")
	script := "#!/bin/sh\necho run >> " + count + "\n" + body
	if err := os.WriteFile(filepath.Join(dir, "start.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return Mod{ID: "probe-mod", Dir: dir, Script: "start.sh"}, count
}

func runsOf(t *testing.T, count string) int {
	t.Helper()
	b, _ := os.ReadFile(count)
	return strings.Count(string(b), "run")
}

func withSystemdBooted(t *testing.T, booted bool) {
	t.Helper()
	orig := systemdBooted
	systemdBooted = func() bool { return booted }
	t.Cleanup(func() { systemdBooted = orig })
}

// Without systemd as PID 1 (sandboxes) the script runs directly, as before, and systemd-run is
// never called.
func TestModScriptRunsDirectlyWithoutSystemd(t *testing.T) {
	withSystemdBooted(t, false)
	record := writeSystemdRunStandIn(t, standInExecAfterDashes)
	mod, count := probeMod(t, "")
	if err := (&Manager{}).lifecycle(mod, "start"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); err == nil {
		t.Fatal("systemd-run was called although systemd is not running")
	}
	if n := runsOf(t, count); n != 1 {
		t.Fatalf("script ran %d times, want 1", n)
	}
}

// When systemd-run cannot create the scope (no bus), the script still runs once, directly.
func TestModScriptFallsBackWhenTheScopeIsRefused(t *testing.T) {
	withSystemdBooted(t, true)
	writeSystemdRunStandIn(t, "echo 'Failed to connect to bus: No such file or directory' >&2\nexit 1\n")
	mod, count := probeMod(t, "")
	if err := (&Manager{}).lifecycle(mod, "start"); err != nil {
		t.Fatalf("a refused scope must fall back to a direct start, got %v", err)
	}
	if n := runsOf(t, count); n != 1 {
		t.Fatalf("script ran %d times, want 1", n)
	}
}

// A script that fails inside its scope reports the failure and is not run a second time.
func TestModScriptFailureInsideTheScopeIsNotRetried(t *testing.T) {
	withSystemdBooted(t, true)
	writeSystemdRunStandIn(t, standInExecAfterDashes)
	mod, count := probeMod(t, "echo 'the helper did not answer' >&2\nexit 3\n")
	if err := (&Manager{}).lifecycle(mod, "start"); err == nil {
		t.Fatal("a failing script must report its failure")
	}
	if n := runsOf(t, count); n != 1 {
		t.Fatalf("script ran %d times, want 1", n)
	}
}

// Each call gets its own scope name, so a stop script never collides with the running daemon's
// scope; names stay valid unit names for every Mod id the manifest rules allow.
func TestModScopeUnitNamesAreUniqueAndValid(t *testing.T) {
	a, b := modScopeUnit("usb-4ch-mixer", "start"), modScopeUnit("usb-4ch-mixer", "start")
	if a == b {
		t.Fatalf("scope names repeat: %s", a)
	}
	for _, name := range []string{a, modScopeUnit("A1._-x", "stop")} {
		if !strings.HasPrefix(name, "enginex-mod-") || !strings.HasSuffix(name, ".scope") || len(name) > 255 {
			t.Fatalf("bad scope name %q", name)
		}
		for _, r := range strings.TrimSuffix(name, ".scope") {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(":-_.\\", r)) {
				t.Fatalf("scope name %q has %q", name, r)
			}
		}
	}
}
