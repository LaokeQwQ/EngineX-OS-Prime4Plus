//go:build linux

package usb4ch

import "golang.org/x/sys/unix"

const quantizeMonoEpochDoc = "Linux CLOCK_MONOTONIC nanoseconds since system boot (monotonic, unaffected by NTP wall-clock jumps)"

func monoNowNs() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return int64(ts.Sec)*1_000_000_000 + int64(ts.Nsec)
}
