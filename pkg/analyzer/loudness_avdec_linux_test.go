//go:build linux

package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func statFields(t *testing.T, path string) (nice, policy string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndex(s, ")")+1:]) // after "(comm)": field 3 is f[0]
	return f[19-3], f[41-3]
}

func cpusAllowed(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "Cpus_allowed_list:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// The helper is started from the guard's worker thread and must run with that thread's scheduling: SCHED_IDLE,
// nice and CPU set (a job that spawned its decoder at normal priority would compete with the audio threads).
func TestAVDecStereoChildInheritsGuardPriority(t *testing.T) {
	avdecChildInherits(t, resourceguard.Config{CPU: 0, SchedIdle: true, Nice: 19, IOIdle: true})
}

// The worker's real configuration (resourceguard.DefaultConfig: CPU 3, SCHED_IDLE, nice 19, idle I/O): the decoder child
// is pinned to CPU 3 too, so nothing the measurement starts runs on another core (the background slice's design).
func TestAVDecStereoChildInheritsCPU3(t *testing.T) {
	cfg := resourceguard.DefaultConfig()
	if cfg.CPU != 3 {
		t.Fatalf("the background worker is on CPU %d, want 3", cfg.CPU)
	}
	avdecChildInherits(t, cfg)
}

func avdecChildInherits(t *testing.T, cfg resourceguard.Config) {
	dir := t.TempDir()
	out := filepath.Join(dir, "child.txt")
	script := "#!/bin/sh\n" +
		"awk '{ s=$0; sub(/^.*\\) /, \"\", s); split(s, f, \" \"); print f[17], f[39] }' /proc/self/stat > '" + out + ".stat'\n" +
		"grep Cpus_allowed_list /proc/self/status > '" + out + ".cpus'\n" +
		"case \"$1\" in --framed-stereo) cat '" + filepath.Join(dir, "payload.bin") + "';; esac\n"
	l, r := loudProgramme(44100)
	writeFile(t, dir, "payload.bin", append(exaHeader("EXA3", 44100, 2, "aac"), f32le(interleave(l, r)...)...))
	sp := writeFile(t, dir, "avdec.sh", []byte(script))
	os.Chmod(sp, 0o755)
	t.Setenv("ENGINEX_AVDEC", sp)
	m4a := writeFile(t, dir, "song.m4a", ftypM4Atest())

	g := resourceguard.New(cfg)
	var parentNice, parentPolicy, parentCPUs string
	err := g.Run(t.Context(), func(th *resourceguard.Throttle) error {
		parentNice, parentPolicy = statFields(t, "/proc/thread-self/stat")
		parentCPUs = cpusAllowed(t, "/proc/thread-self/status")
		_, err := MeasureFileLoudness(m4a, th)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := g.LastReport()
	if !rep.SchedIdle {
		t.Skipf("this host does not let the test thread go SCHED_IDLE: %s", rep.String())
	}
	if cfg.CPU != 0 && (len(rep.CPUs) != 1 || rep.CPUs[0] != cfg.CPU) {
		t.Skipf("this host does not have CPU %d for the test thread: %s", cfg.CPU, rep.String())
	}
	if parentNice != "19" {
		t.Errorf("worker thread nice %q, want 19", parentNice)
	}
	b, _ := os.ReadFile(out + ".stat")
	childNice, childPolicy, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	if childPolicy != "5" || parentPolicy != "5" || childNice != parentNice {
		t.Errorf("child nice %q policy %q, worker thread nice %q policy %q (want both SCHED_IDLE = 5)", childNice, childPolicy, parentNice, parentPolicy)
	}
	c, _ := os.ReadFile(out + ".cpus")
	if !strings.Contains(string(c), parentCPUs) {
		t.Errorf("child %q, worker thread Cpus_allowed_list %q", strings.TrimSpace(string(c)), parentCPUs)
	}
}
