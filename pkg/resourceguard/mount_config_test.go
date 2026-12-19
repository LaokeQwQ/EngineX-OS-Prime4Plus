//go:build linux

package resourceguard

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMountConfigUsesBatchPolicyOffAudioCores(t *testing.T) {
	cfg := MountConfig()
	if cfg.CPU != 3 || !cfg.SchedBatch || cfg.SchedIdle || cfg.Nice != 10 || !cfg.IOBestEffortLowest || cfg.IOIdle {
		t.Fatalf("MountConfig() = %+v, want CPU=3 SchedBatch=true Nice=10 IOBestEffortLowest=true", cfg)
	}
	if cfg.ThrottleWork != 0 || cfg.ThrottleSleep != 0 {
		t.Fatalf("MountConfig() should not throttle mount path: %+v", cfg)
	}

	g := New(cfg)
	var inside []int
	var policy uint32
	if err := g.Run(context.Background(), func(*Throttle) error {
		inside = currentCPUs(0)
		attr, err := unix.SchedGetAttr(0, 0)
		if err != nil {
			return err
		}
		policy = attr.Policy
		return nil
	}); err != nil {
		t.Fatalf("Run(MountConfig): %v", err)
	}

	if runtime.NumCPU() >= 4 {
		allowed := false
		for _, c := range currentCPUs(0) {
			if c == 3 {
				allowed = true
				break
			}
		}
		if allowed && (len(inside) != 1 || inside[0] != 3) {
			t.Fatalf("worker cpus = %v, want [3]", inside)
		}
	}
	if policy != schedPolicyBatch {
		t.Fatalf("policy = %d, want SCHED_BATCH (%d)", policy, schedPolicyBatch)
	}
	rep := g.LastReport()
	if !rep.SchedBatch || rep.Nice != 10 || !rep.IOBestEffortLowest {
		t.Fatalf("report = %+v", rep)
	}
	if s := rep.String(); !strings.Contains(s, "sched_batch=true") || !strings.Contains(s, "io_be_lowest=true") {
		t.Fatalf("unexpected report string %q", s)
	}
	before := currentCPUs(0)
	if len(before) == 0 {
		t.Fatal("caller cpuset unexpectedly empty")
	}
}

func TestInteractiveAnalysisConfig(t *testing.T) {
	cfg := InteractiveAnalysisConfig()
	if cfg.Disabled || cfg.StrictCPU || cfg.CPU != 3 || len(cfg.CPUs) != 0 ||
		cfg.SchedIdle || !cfg.SchedBatch || cfg.Nice != 10 || cfg.IOIdle || !cfg.IOBestEffortLowest ||
		cfg.ThrottleWork != 0 || cfg.ThrottleSleep != 0 {
		t.Fatalf("unexpected interactive analysis guard: %+v", cfg)
	}
	if len(DefaultConfig().CPUs) != 0 || len(MountConfig().CPUs) != 0 {
		t.Fatal("interactive affinity must not change background or mount jobs")
	}

	// A caller retaining the input or a Config snapshot cannot retarget a live guard.
	custom := Config{CPU: 3, CPUs: []int{2, 3}, SchedBatch: true, Nice: 10, IOBestEffortLowest: true}
	g := New(custom)
	custom.CPUs[0] = 0
	g.Config().CPUs[1] = 0
	if !slices.Equal(g.Config().CPUs, []int{2, 3}) {
		t.Fatal("guard configuration shares mutable CPU storage")
	}
}

func TestInteractiveAnalysisWorker(t *testing.T) {
	before := currentCPUs(0)
	if !slices.Contains(before, 3) {
		t.Skip("needs CPU3")
	}
	cfg := InteractiveAnalysisConfig()
	cfg.StrictCPU = true
	g := New(cfg)
	var inside []int
	var policy uint32
	err := g.Run(context.Background(), func(th *Throttle) error {
		inside = currentCPUs(0)
		if th.work != 0 || th.sleep != 0 {
			t.Errorf("unexpected throttle: %s/%s", th.work, th.sleep)
		}
		attr, err := unix.SchedGetAttr(0, 0)
		if err == nil {
			policy = attr.Policy
		}
		return err
	})
	rep := g.LastReport()
	wantCPUs := []int{3}
	if err != nil || !slices.Equal(inside, wantCPUs) || !slices.Equal(rep.CPUs, inside) ||
		policy != schedPolicyBatch || !rep.SchedBatch || rep.Nice != 10 || !rep.IOBestEffortLowest {
		t.Fatalf("worker cpus=%v policy=%d report=%s err=%v", inside, policy, rep, err)
	}
	if after := currentCPUs(0); !slices.Equal(before, after) {
		t.Fatalf("caller affinity changed: %v -> %v", before, after)
	}
}
