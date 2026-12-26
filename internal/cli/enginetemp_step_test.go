package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A forward clock correction changes the boot epoch used to turn Engine's
// start ticks into an absolute time, not the mtime of a copy made before it.
func TestEngineTempClockStepKeepsCuedCopies(t *testing.T) {
	for _, tc := range []struct {
		name        string
		step        time.Duration
		wantRemoved int
	}{
		{"within grace", 5 * time.Minute, 0},
		{"past grace", time.Hour, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, proc := t.TempDir(), t.TempDir()
			boot := time.Unix(1800000000, 0)
			now := boot.Add(2 * time.Minute)
			pid := filepath.Join(proc, "123")
			if err := os.MkdirAll(filepath.Join(pid, "fd"), 0755); err != nil {
				t.Fatal(err)
			}
			write := func(p, data string) {
				t.Helper()
				if err := os.WriteFile(p, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(pid, "cmdline"), "/usr/Engine/Engine\x00")
			write(filepath.Join(pid, "stat"), "123 (EMain) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 9 0 6000 0 0")
			// A drive's file by name, never one in TMPDIR: a runner with its scratch in /dev/shm
			// would make it no source at all (isEngineSourceFD leaves out /dev/).
			sourceFD := filepath.Join(pid, "fd", "4")
			if err := os.Symlink("/media/STICK/Music/Cued.wav", sourceFD); err != nil {
				t.Fatal(err)
			}
			cued := filepath.Join(dir, "abc_Cued.wav")
			other := filepath.Join(dir, "def_Other.wav")
			for _, p := range []string{cued, other} {
				write(p, "audio") // separate files, not hard links to the source
				mtime := now.Add(-30 * time.Second)
				if err := os.Chtimes(p, mtime, mtime); err != nil {
					t.Fatal(err)
				}
			}
			sweep := func(elapsed, step time.Duration) int {
				t.Helper()
				write(filepath.Join(proc, "stat"), fmt.Sprintf("btime %d\n", boot.Add(step).Unix()))
				n, _ := cleanEngineTempAt(dir, proc, 1<<20, 0, now.Add(elapsed+step))
				_, e1 := os.Stat(cued)
				_, e2 := os.Stat(other)
				t.Logf("elapsed=%s step=%s removed=%d cued=%t other=%t", elapsed, step, n, e1 == nil, e2 == nil)
				return n
			}
			if n := sweep(0, 0); n != 0 {
				t.Fatal("unshifted control removed a current copy")
			}
			if n := sweep(5*time.Minute, tc.step); n != tc.wantRemoved {
				t.Fatalf("clock correction removed %d, want %d", n, tc.wantRemoved)
			}
			if _, err := os.Stat(cued); err != nil {
				t.Fatal("copy matching the open Engine source was lost")
			}
			if err := os.Remove(sourceFD); err != nil {
				t.Fatal(err)
			}
			if n := sweep(20*time.Minute, tc.step); n != 2-tc.wantRemoved {
				t.Fatal("copies not reclaimed after cue handoff and grace")
			}
		})
	}
}

func TestEngineTempUnreadableProcSkipsSweep(t *testing.T) {
	dir := t.TempDir()
	cached := filepath.Join(dir, "abc_Cued.wav")
	proc := filepath.Join(t.TempDir(), "proc")
	// A successful empty listing really does mean Engine is stopped.
	if err := os.WriteFile(cached, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if n, _ := cleanEngineTemp(dir, t.TempDir(), 1<<20, 0); n != 1 {
		t.Fatalf("removed %d after Engine stopped, want 1", n)
	}
	// ENOTDIR fails even when the test process is root.
	for _, p := range []string{cached, proc} {
		if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := cleanEngineTemp(dir, proc, 1<<20, 0); n != 0 {
		t.Fatalf("removed %d without a process listing", n)
	}
}
