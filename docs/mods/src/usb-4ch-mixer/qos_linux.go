//go:build linux

package usb4ch

import (
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// setUDPAudioQoS marks real-time PCM UDP packets with DSCP EF (46 -> IP_TOS 0xB8),
// mapping to WMM AC_VO on Wi-Fi and priority queues on managed switches.
func setUDPAudioQoS(conn *net.UDPConn) {
	if conn == nil {
		return
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_TOS, 0xb8)
	})
}

// boostProcessNice raises CFS scheduling priority uniformly across every OS thread
// in this helper process (/proc/self/task/*). Unlike per-thread SCHED_FIFO, uniform
// negative nice preserves balanced scheduling across Go's runtime threads (timers,
// netpoller, GC, ALSA/UDP workers) with zero priority inversion while preempting
// nice-0 UI rendering (SceneGraph / EMain) cleanly on low-latency USB audio periods.
func boostProcessNice(nice int) {
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		_ = unix.Setpriority(unix.PRIO_PROCESS, 0, nice)
		return
	}
	for _, e := range entries {
		if tid, err := strconv.Atoi(e.Name()); err == nil && tid > 0 {
			_ = unix.Setpriority(unix.PRIO_PROCESS, tid, nice)
		}
	}
}
