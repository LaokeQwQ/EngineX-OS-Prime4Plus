//go:build !linux

package usb4ch

import "time"

const quantizeMonoEpochDoc = "Process-monotonic nanoseconds since helper process start (Go monotonic clock, unaffected by wall-clock jumps)"

var quantizeMonoStart = time.Now()

func monoNowNs() int64 {
	// Add 1 ns so valid timestamps are strictly positive (> 0).
	return time.Since(quantizeMonoStart).Nanoseconds() + 1
}
