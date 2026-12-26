//go:build linux

package analyzer

import "golang.org/x/sys/unix"

type workerSchedKey struct {
	policy int
	nice   int
	ioprio int
	cpuLo  uint64
	cpuHi  uint64
}

func currentWorkerSchedKey() workerSchedKey {
	pol, _, _ := unix.Syscall(unix.SYS_SCHED_GETSCHEDULER, 0, 0, 0)
	// getpriority(PRIO_PROCESS, 0) via x/sys/unix already adjusts for kernel's 20 - nice offset.
	nice, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		nice = 0
	}
	io, _, ioErr := unix.Syscall(unix.SYS_IOPRIO_GET, 1 /* IOPRIO_WHO_PROCESS */, 0, 0)
	if ioErr != 0 {
		io = 0
	}
	var k workerSchedKey
	k.policy = int(pol)
	k.nice = nice
	k.ioprio = int(io)
	var cs unix.CPUSet
	if unix.SchedGetaffinity(0, &cs) == nil {
		for i := 0; i < 64; i++ {
			if cs.IsSet(i) {
				k.cpuLo |= 1 << i
			}
		}
		for i := 64; i < 128; i++ {
			if cs.IsSet(i) {
				k.cpuHi |= 1 << (i - 64)
			}
		}
	}
	return k
}
