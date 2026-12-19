//go:build !linux

package webui

import "time"

var monotonicBase = time.Now()

// monotonicMillis returns elapsed monotonic milliseconds on non-Linux hosts
// for unit tests and local tooling.
func monotonicMillis() int64 {
	return time.Since(monotonicBase).Milliseconds() + 1
}
