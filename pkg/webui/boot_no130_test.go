package webui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBootResetUsesGuardRunDirWhenDataFull(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fullAtStart bool
		restartFail bool
	}{
		{name: "retry succeeds", fullAtStart: true},
		{name: "retry fails and restores fallback", fullAtStart: true, restartFail: true},
		{name: "data fills during failed restart", restartFail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, dir, restarts := bootTestServer(t)
			runDir := filepath.Join(t.TempDir(), "guard")
			t.Setenv("ENGINEX_GUARD_RUN_DIR", runDir)
			if err := os.Mkdir(runDir, 0o700); err != nil {
				t.Fatal(err)
			}
			putBootTestFile(t, runDir, "safe-mode", "ui-ready-timeout\n")
			putBootTestFile(t, runDir, "boot-ready", "old\n")
			putBootTestFile(t, dir, "boot-count", "4\n")
			putBootTestFile(t, dir, "mods-quarantined", "keep\n")

			// Use the existing marker-write fault hook, with /data writes out of space
			// and /run available (deletions and the report lock are still available).
			full := tc.fullAtStart
			prev := writeBootErrForTest
			writeBootErrForTest = func(targetDir, _ string) error {
				if targetDir == dir && full {
					return unix.ENOSPC
				}
				return nil
			}
			t.Cleanup(func() { writeBootErrForTest = prev })
			s.cfg.RestartEngine = func() error {
				*restarts++
				if bootMarker(dir, "safe-mode") || bootMarker(dir, "boot-ready") || bootMarker(dir, "boot-count") {
					t.Error("retry asked Engine to restart before clearing safety state")
				}
				if tc.restartFail {
					full = true
					return errors.New("simulated restart failure")
				}
				return nil
			}

			w := bootRequest(s, "POST", "/api/boot-reset", "", "192.0.2.9:7", "TEST-CODE")
			if *restarts != 1 {
				t.Fatalf("restart attempts=%d; response %d %s", *restarts, w.Code, w.Body)
			}
			if tc.restartFail {
				if w.Code != 500 || !strings.Contains(w.Body.String(), "Engine did not restart") {
					t.Fatalf("restart failure not reported after restoring safety: %d %s", w.Code, w.Body)
				}
				if !bootMarker(dir, "safe-mode") {
					t.Fatal("fallback lost after restart failure")
				}
				if _, err := os.Stat(filepath.Join(runDir, "safe-mode")); err != nil {
					t.Fatalf("failed restart must restore the /run marker: %v", err)
				}
			} else if w.Code != 200 || bootMarker(dir, "safe-mode") {
				t.Fatalf("safe mode not cleared on successful retry: %d %s", w.Code, w.Body)
			}
			if bootMarker(dir, "boot-ready") || bootMarker(dir, "boot-count") {
				t.Fatal("old boot state survived retry")
			}
			if b, err := os.ReadFile(filepath.Join(dir, "mods-quarantined")); err != nil || string(b) != "keep\n" {
				t.Fatalf("quarantine changed: %q %v", b, err)
			}
		})
	}
}

func TestBootReportDoesNotBypassHeldDataLockViaRunDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ui")
	runDir := filepath.Join(root, "guard")
	media := filepath.Join(root, "media")
	for _, p := range []string{dir, runDir, media} {
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ENGINEX_GUARD_RUN_DIR", runDir)
	fd, err := lockBootReports(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if fd >= 0 {
			unix.Close(fd)
		}
	}()
	if other, err := lockBootReports(dir); !errors.Is(err, unix.EWOULDBLOCK) {
		if other >= 0 {
			unix.Close(other)
		}
		t.Fatalf("held lock did not produce EWOULDBLOCK: %v", err)
	}

	in, _, calls := reportTestInputs(t)
	if err := writeBootReport(dir, media, in); err == nil {
		t.Error("report publication bypassed the held /data lock")
	}
	if *calls != 0 {
		t.Errorf("captured %d commands while the boot-report lock was held", *calls)
	}
	if bootMarker(dir, "boot-report-latest") {
		t.Error("published a report while the boot-report lock was held")
	}
	if err := unix.Close(fd); err != nil {
		t.Fatal(err)
	}
	fd = -1
	if err := writeBootReport(dir, media, in); err != nil {
		t.Fatalf("report not available after lock released: %v", err)
	}
	if *calls != 2 || !bootMarker(dir, "boot-report-latest") {
		t.Fatalf("report publication did not run once after release (capture calls %d)", *calls)
	}
}
