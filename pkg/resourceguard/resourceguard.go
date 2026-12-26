// Package resourceguard 默认把后台下载/分析工作隔离到 SC5000 的 CPU3 上，
// 以 SCHED_IDLE + nice 19 + IOPRIO_CLASS_IDLE 运行，并提供节流睡眠，
// 保证前台 CPU0（ALSA 实时音频）与 CPU1-2（Qt UI / 波形渲染）不受干扰。
//
// 默认配置允许降级。StrictCPU 要求精确匹配；交互式分析同样留在 CPU3（与
// enginex-background.slice 的 AllowedCPUs=3 一致，不抢占 CPU0-2），
// 仅关闭周期性睡眠节流；无法确认已避开 CPU0 时不执行。
package resourceguard

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Config 描述后台工作线程的资源护栏。
type Config struct {
	// StrictCPU requires the exact requested CPU or ascending CPU list.
	StrictCPU bool
	// Disabled 为 true 时不做任何系统调用（开发机调试用）。
	Disabled bool
	// CPU 是隔离核编号，SC5000 (RK3288) 上默认 3。
	CPU int
	// CPUs, when nonempty, overrides CPU. CPU0 is reserved for audio.
	// A partial or fallback mask is allowed unless StrictCPU is set.
	CPUs []int
	// SchedIdle 设置 SCHED_IDLE 调度策略。
	SchedIdle bool
	// SchedBatch selects SCHED_BATCH (3) instead of SCHED_IDLE.
	SchedBatch bool
	// Nice 值（0..19），默认 19。
	Nice int
	// IOIdle 设置 IOPRIO_CLASS_IDLE。
	IOIdle bool
	// IOBestEffortLowest selects IOPRIO_CLASS_BE at lowest priority (7).
	IOBestEffortLowest bool
	// ThrottleWork/ThrottleSleep：每连续工作 ThrottleWork 就睡 ThrottleSleep。
	// 任一为 0 表示不节流。
	ThrottleWork  time.Duration
	ThrottleSleep time.Duration
}

// Equal reports whether c matches other in all fields, including requested CPUs.
func (c Config) Equal(other Config) bool {
	return c.StrictCPU == other.StrictCPU &&
		c.Disabled == other.Disabled &&
		c.CPU == other.CPU &&
		slices.Equal(c.CPUs, other.CPUs) &&
		c.SchedIdle == other.SchedIdle &&
		c.SchedBatch == other.SchedBatch &&
		c.Nice == other.Nice &&
		c.IOIdle == other.IOIdle &&
		c.IOBestEffortLowest == other.IOBestEffortLowest &&
		c.ThrottleWork == other.ThrottleWork &&
		c.ThrottleSleep == other.ThrottleSleep
}

// DefaultConfig 是 SC5000 上的推荐配置：CPU3 / SCHED_IDLE / nice 19 / IO idle，
// 并以约 80% 占空比节流，给 CPU3 上的内核软中断留出余量。
func DefaultConfig() Config {
	return Config{
		CPU:           3,
		SchedIdle:     true,
		Nice:          19,
		IOIdle:        true,
		ThrottleWork:  40 * time.Millisecond,
		ThrottleSleep: 10 * time.Millisecond,
	}
}

// MountConfig keeps mount-path database healing off the audio cores (CPU3) with
// SCHED_BATCH, nice 10, and best-effort lowest I/O priority so boot mount stays
// responsive without preempting real-time playback.
func MountConfig() Config {
	return Config{
		CPU:                3,
		SchedBatch:         true,
		Nice:               10,
		IOBestEffortLowest: true,
	}
}

// InteractiveAnalysisConfig is for live deck loads only. Stay on CPU3 (matching
// enginex-background.slice AllowedCPUs=3 and keeping CPUs 0-2 free for audio/UI)
// at batch priority without the background worker's periodic sleeps.
func InteractiveAnalysisConfig() Config {
	return Config{
		CPU:                3,
		SchedBatch:         true,
		Nice:               10,
		IOBestEffortLowest: true,
	}
}

// Report 记录某个线程/进程实际生效的护栏，以及发生的降级。
type Report struct {
	TID                int      `json:"tid"`
	CPUs               []int    `json:"cpus"`
	SchedIdle          bool     `json:"schedIdle"`
	SchedBatch         bool     `json:"schedBatch,omitempty"`
	Nice               int      `json:"nice"`
	IOIdle             bool     `json:"ioIdle"`
	IOBestEffortLowest bool     `json:"ioBestEffortLowest,omitempty"`
	Degraded           []string `json:"degraded,omitempty"`
}

func (r Report) String() string {
	sched := fmt.Sprintf("sched_idle=%v", r.SchedIdle)
	if r.SchedBatch {
		sched = fmt.Sprintf("sched_batch=%v", r.SchedBatch)
	}
	io := fmt.Sprintf("io_idle=%v", r.IOIdle)
	if r.IOBestEffortLowest {
		io = fmt.Sprintf("io_be_lowest=%v", r.IOBestEffortLowest)
	}
	s := fmt.Sprintf("tid=%d cpus=%v %s nice=%d %s", r.TID, r.CPUs, sched, r.Nice, io)
	if len(r.Degraded) > 0 {
		s += " degraded=[" + strings.Join(r.Degraded, "; ") + "]"
	}
	return s
}

// Guard 在独立的、锁定 OS 线程的 goroutine 中执行工作函数。
type Guard struct {
	cfg Config
	mu  sync.Mutex
	// last 保存最近一次 Run 的护栏报告，供 Web UI 展示。
	last Report
}

// New 创建 Guard。
func New(cfg Config) *Guard {
	cfg.CPUs = slices.Clone(cfg.CPUs)
	return &Guard{cfg: cfg}
}

// Config 返回当前配置。
func (g *Guard) Config() Config {
	cfg := g.cfg
	cfg.CPUs = slices.Clone(cfg.CPUs)
	return cfg
}

// LastReport 返回最近一次 Run 的护栏报告。
func (g *Guard) LastReport() Report {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last
}

// Check the actual kernel mask, not the one passed to sched_setaffinity.
// A failed request can leave an unsafe inherited mask even without StrictCPU.
func (cfg Config) checkAffinity(rep Report) error {
	if len(cfg.CPUs) != 0 {
		if !cfg.Disabled && (len(rep.CPUs) == 0 || slices.Contains(rep.CPUs, 0)) {
			return fmt.Errorf("resourceguard: cannot confirm CPU0 isolation: %s", rep)
		}
		if cfg.StrictCPU && !slices.Equal(rep.CPUs, cfg.CPUs) {
			return fmt.Errorf("resourceguard: dedicated CPUs %v unavailable: %s", cfg.CPUs, rep)
		}
	} else if cfg.StrictCPU && (len(rep.CPUs) != 1 || rep.CPUs[0] != cfg.CPU) {
		return fmt.Errorf("resourceguard: dedicated CPU%d unavailable: %s", cfg.CPU, rep)
	}
	return nil
}

// Run 在一个新的、专属的 OS 线程上执行 fn。线程在 fn 返回后随 goroutine 一起
// 退出（不调用 UnlockOSThread），因此亲和性/调度策略不会泄漏给其它 goroutine。
//
// 注意：fn 内部再起的 goroutine 不保证落在同一线程上，重活必须在 fn 自身里做。
func (g *Guard) Run(ctx context.Context, fn func(t *Throttle) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		// 故意不 Unlock：让 runtime 在 goroutine 结束时销毁这个线程。
		rep := applyCurrentThread(g.cfg)
		err := g.cfg.checkAffinity(rep)
		g.mu.Lock()
		g.last = rep
		g.mu.Unlock()
		if err != nil {
			done <- err
			return
		}
		done <- fn(NewThrottle(ctx, g.cfg.ThrottleWork, g.cfg.ThrottleSleep))
	}()
	return <-done
}

// ApplyToProcess 把护栏应用到 pid 的所有线程（例如本地 Deemix 进程）。
// pid 为 0 表示当前进程。
// With StrictCPU, a live thread that could not be bound to the dedicated CPU
// is an error, as in Run (#36).
func (g *Guard) ApplyToProcess(pid int) ([]Report, error) {
	reps, err := applyProcess(g.cfg, pid)
	if err != nil || g.cfg.Disabled {
		return reps, err
	}
	for _, rep := range reps {
		if err := g.cfg.checkAffinity(rep); err != nil {
			return reps, err
		}
	}
	return reps, nil
}

// Throttle 是协作式节流器：工作循环里频繁调用 Tick，
// 累计工作时间达到阈值后就睡一会儿，并检查 ctx 取消。
type Throttle struct {
	ctx   context.Context
	work  time.Duration
	sleep time.Duration
	start time.Time
	// Slept 累计节流睡眠时长（用于测试与诊断）。
	Slept time.Duration
	// hold, when set, is called on every Tick after the cancellation check and blocks while the worker must give
	// way (a library job while a deck load holds the analysis slot). Its time is not counted as work.
	hold func(ctx context.Context) error
	let  time.Time // when others were last let go first
}

// throttleLet is how long the work runs before others of the process go first. stream-sync has one Go processor (GOMAXPROCS 1) on the
// background core; the runtime takes it from a computing goroutine only after 10 to 20 ms, and a beat for a CDJ, or an answer to Engine,
// came that much late while a song was analysed.
const throttleLet = 2 * time.Millisecond

// SetHold makes every later Tick wait in fn while fn blocks. Call it on the worker before the work starts; nil
// removes it. The receiver may be nil (nothing to set).
func (t *Throttle) SetHold(fn func(ctx context.Context) error) {
	if t != nil {
		t.hold = fn
	}
}

// NewThrottle 创建节流器；work 或 sleep 为 0 时只检查取消。
func NewThrottle(ctx context.Context, work, sleep time.Duration) *Throttle {
	if ctx == nil {
		ctx = context.Background()
	}
	return &Throttle{ctx: ctx, work: work, sleep: sleep, start: time.Now()}
}

// Context exposes only the job's cancellation signal to blocking I/O. Tick and
// its mutable pacing state belong to the worker, not to a helper watchdog.
func (t *Throttle) Context() context.Context {
	if t == nil || t.ctx == nil {
		return context.Background()
	}
	return t.ctx
}

// Tick 检查取消并按需睡眠。nil 接收者合法（不节流）。
func (t *Throttle) Tick() error {
	if t == nil {
		return nil
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if t.hold != nil {
		held := time.Now()
		if err := t.hold(t.ctx); err != nil {
			return err
		}
		if d := time.Since(held); d > time.Millisecond {
			t.start = t.start.Add(d) // a pause is not work
		}
	}
	now := time.Now()
	if now.Sub(t.let) >= throttleLet {
		runtime.Gosched()
		t.let = time.Now()
	}
	if t.work <= 0 || t.sleep <= 0 || now.Sub(t.start) < t.work {
		return nil
	}
	timer := time.NewTimer(t.sleep)
	defer timer.Stop()
	select {
	case <-t.ctx.Done():
		return t.ctx.Err()
	case <-timer.C:
	}
	t.Slept += t.sleep
	t.start = time.Now()
	return nil
}
