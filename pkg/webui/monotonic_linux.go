//go:build linux

package webui

import "golang.org/x/sys/unix"

// monotonicMillis returns the Linux CLOCK_MONOTONIC timestamp in milliseconds,
// matching oa_bgx_now_ms() in tools/ui-mod/engine_ui_hook.c.
func monotonicMillis() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return int64(ts.Sec)*1000 + int64(ts.Nsec)/1_000_000
}
