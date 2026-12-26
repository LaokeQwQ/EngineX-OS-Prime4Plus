//go:build linux

package resourceguard

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"runtime"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRunPinsWorkerToCPU3WithIdlePolicy(t *testing.T) {
	if runtime.NumCPU() < 4 {
		t.Skip("needs >= 4 CPUs")
	}
	before := currentCPUs(0)
	allowed := false
	for _, c := range before {
		allowed = allowed || c == 3
	}
	if !allowed {
		t.Skip("CPU3 excluded by the host cpuset; fallback is covered separately")
	}
	g := New(DefaultConfig())
	var inside []int
	var policy uint32
	err := g.Run(context.Background(), func(*Throttle) error {
		inside = currentCPUs(0)
		attr, err := unix.SchedGetAttr(0, 0)
		if err != nil {
			return err
		}
		policy = attr.Policy
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(inside) != 1 || inside[0] != 3 {
		t.Fatalf("worker cpus = %v, want [3]", inside)
	}
	if policy != unix.SCHED_IDLE {
		t.Fatalf("policy = %d, want SCHED_IDLE", policy)
	}
	rep := g.LastReport()
	if !rep.SchedIdle || rep.Nice != 19 || !rep.IOIdle {
		t.Fatalf("report = %s", rep)
	}
	// 护栏不能泄漏到调用方线程。
	if after := currentCPUs(0); len(after) != len(before) {
		t.Fatalf("caller affinity changed: %v -> %v", before, after)
	}
}

func TestStrictCPURefusesWorkAfterAffinityDegradation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CPU = 1000
	cfg.StrictCPU = true
	ran := false
	err := New(cfg).Run(context.Background(), func(*Throttle) error { ran = true; return nil })
	if err == nil || ran {
		t.Fatalf("unsafe work ran: ran=%v err=%v", ran, err)
	}
}

func TestRunDegradesWhenCPUMissing(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CPU = 1000 // 不存在的核：模拟单核/少核设备或 CPU3 被 isolcpus 拿走。
	g := New(cfg)
	ran := false
	err := g.Run(context.Background(), func(*Throttle) error { ran = true; return nil })
	if err != nil || !ran {
		t.Fatalf("job must still run: ran=%v err=%v", ran, err)
	}
	rep := g.LastReport()
	if len(rep.Degraded) == 0 {
		t.Fatalf("expected degradation, got %s", rep)
	}
	if len(rep.CPUs) == 0 {
		t.Fatal("expected cpus to be reported")
	}
	for _, c := range rep.CPUs {
		if c == 1000 {
			t.Fatal("impossible cpu reported")
		}
	}
	if runtime.NumCPU() > 1 && len(rep.CPUs) != 1 {
		t.Fatalf("expected single fallback cpu, got %v", rep.CPUs)
	}
}

func TestDisabledGuardDoesNothing(t *testing.T) {
	g := New(Config{Disabled: true})
	if err := g.Run(context.Background(), func(*Throttle) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if rep := g.LastReport(); rep.SchedIdle || rep.IOIdle {
		t.Fatalf("disabled guard applied settings: %s", rep)
	}
}

func TestDisabledGuardWithStrictCPURunsWork(t *testing.T) {
	cfg := Config{Disabled: true, StrictCPU: true, CPU: 1000}
	ran := false
	if err := New(cfg).Run(context.Background(), func(*Throttle) error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("Disabled+StrictCPU failed: ran=%v err=%v", ran, err)
	}
}

func TestApplyToProcessCoversAllThreads(t *testing.T) {
	if runtime.NumCPU() < 4 {
		t.Skip("needs >= 4 CPUs")
	}
	// 只设亲和性/nice 会影响整个测试进程，这里用子线程验证 /proc 枚举即可：
	// Disabled 模式下只读取不修改。
	reps, err := New(Config{Disabled: true}).ApplyToProcess(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(reps) < 2 {
		t.Fatalf("expected multiple go runtime threads, got %d", len(reps))
	}
}

func TestThrottleSleepsAndCancels(t *testing.T) {
	th := NewThrottle(context.Background(), time.Millisecond, 2*time.Millisecond)
	deadline := time.Now().Add(30 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := th.Tick(); err != nil {
			t.Fatal(err)
		}
	}
	if th.Slept == 0 {
		t.Fatal("throttle never slept")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := NewThrottle(ctx, 0, 0).Tick(); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancel, got %v", err)
	}
	var nilT *Throttle
	if nilT.Tick() != nil {
		t.Fatal("nil throttle must be no-op")
	}
}

func TestApplyToProcessHonoursStrictCPU(t *testing.T) {
	// A child process, so the test binary's own affinity stays untouched.
	child := exec.Command("sleep", "5")
	if err := child.Start(); err != nil {
		t.Skip(err)
	}
	defer child.Process.Kill()
	cfg := DefaultConfig()
	cfg.CPU = 1000
	cfg.StrictCPU = true
	if _, err := New(cfg).ApplyToProcess(child.Process.Pid); err == nil {
		t.Fatal("StrictCPU accepted a thread off the dedicated CPU")
	}
}

func TestMultiCPUExcludesAudioAndHonoursStrictCPU(t *testing.T) {
	cpu := fallbackCPU(0, -1)
	if cpu < 0 {
		t.Skip("needs a non-audio CPU")
	}
	// CPU matches the surviving member. A stale single-CPU strict check
	// would wrongly accept either the partial mask or the fallback.
	for _, cpus := range [][]int{{0, cpu, -1, maxCPUs}, {0, maxCPUs}} {
		for _, strict := range []bool{false, true} {
			g := New(Config{CPU: cpu, CPUs: cpus, StrictCPU: strict})
			ran := false
			err := g.Run(context.Background(), func(*Throttle) error {
				ran = true
				if mask := currentCPUs(0); !slices.Equal(mask, []int{cpu}) {
					t.Errorf("request %v: unexpected worker mask %v", cpus, mask)
				}
				return nil
			})
			rep := g.LastReport()
			if ran == strict || (err != nil) != strict || !slices.Equal(rep.CPUs, []int{cpu}) || len(rep.Degraded) == 0 {
				t.Fatalf("request %v strict=%v ran=%v report=%s err=%v", cpus, strict, ran, rep, err)
			}
		}
	}
}

func TestMultiCPUProcessCanWidenInheritedAffinity(t *testing.T) {
	hi := fallbackCPU(0, -1)
	lo := fallbackCPU(0, hi)
	if lo < 0 {
		t.Skip("needs two non-audio CPUs")
	}
	child := exec.Command("sleep", "10")
	if err := child.Start(); err != nil {
		t.Skip(err)
	}
	defer child.Wait()
	defer child.Process.Kill()
	pid := child.Process.Pid
	// This fixture narrows initial affinity only. A production cpuset may
	// separately impose a hard ceiling on the CPUs Linux can grant.
	if err := setAffinity(pid, hi); err != nil {
		t.Fatal(err)
	}
	cfg := Config{CPU: hi, CPUs: []int{lo, hi}, StrictCPU: true}
	reps, err := New(cfg).ApplyToProcess(pid)
	if err != nil || len(reps) == 0 || !slices.Equal(currentCPUs(pid), cfg.CPUs) {
		t.Fatalf("expected widened mask %v: reports=%v err=%v", cfg.CPUs, reps, err)
	}
	cfg.CPUs = []int{0, hi}
	if _, err := New(cfg).ApplyToProcess(pid); err == nil || !slices.Equal(currentCPUs(pid), []int{hi}) {
		t.Fatalf("partial mask must exclude CPU0 and fail strict check: %v", err)
	}

	// No requested or fallback CPU is safe. Never accept an unchanged
	// audio-core mask, even if the caller permits a degraded result.
	if slices.Contains(currentCPUs(0), 0) {
		if err := setAffinity(pid, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := New(Config{CPUs: []int{maxCPUs}}).ApplyToProcess(pid); err == nil {
			t.Fatal("accepted an audio-only affinity")
		}
	}
}

// The process has one Go processor. While a song is analysed, somebody who has to do something at a certain moment (a beat for a CDJ) does it
// then, not when the runtime takes the processor from the analysis after 10 to 20 ms.
func TestThrottleLetsOthersGoFirst(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- New(Config{Disabled: true, ThrottleWork: time.Hour, ThrottleSleep: time.Millisecond}).Run(ctx, func(th *Throttle) error {
			sum := 0.0
			for {
				for i := range 20000 { // some tens of microseconds of work, as between two ticks of an analysis
					sum += math.Sqrt(float64(i))
				}
				if err := th.Tick(); err != nil {
					if sum < 0 {
						t.Log(sum)
					}
					return err
				}
			}
		})
	}()
	var late []time.Duration
	for range 60 {
		at := time.Now().Add(7 * time.Millisecond)
		time.Sleep(time.Until(at))
		late = append(late, time.Since(at))
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	slices.Sort(late)
	if half := late[len(late)/2]; half > 6*time.Millisecond {
		t.Fatalf("beside an analysis everything is %v late (most %v)", half, late[len(late)-1])
	}
	t.Logf("late: half of them %v, most %v", late[len(late)/2], late[len(late)-1])
}

// A thread that has to do something in time has the ordinary priority again beside the others of a process that has the lowest one.
func TestPunctualLeavesTheLowestPriority(t *testing.T) {
	if unix.Geteuid() != 0 {
		t.Skip("needs the right to it")
	}
	done := make(chan string, 1)
	go func() {
		runtime.LockOSThread() // the thread ends with this
		applyCurrentThread(Config{CPU: 3, SchedIdle: true, Nice: 19})
		was, err := unix.SchedGetAttr(0, 0)
		if err != nil || was.Policy != unix.SCHED_IDLE {
			done <- "not at the lowest priority to begin with"
			return
		}
		if err := Punctual(); err != nil {
			t.Errorf("no ordinary priority: %v", err)
		}
		is, err := unix.SchedGetAttr(0, 0)
		if err != nil || is.Policy != unix.SCHED_NORMAL || is.Nice != 0 {
			done <- fmt.Sprintf("%+v %v", is, err)
			return
		}
		from := time.Now()
		if Sleep(20 * time.Millisecond); time.Since(from) < 19*time.Millisecond {
			done <- "it did not sleep"
			return
		}
		done <- ""
	}()
	if bad := <-done; bad != "" {
		t.Fatal(bad)
	}
}
