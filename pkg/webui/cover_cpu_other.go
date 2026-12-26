//go:build !linux || (!arm && !arm64)

package webui

// Host development and unfamiliar platforms: do not change thread policy.
func runCoverCPU(f func()) { f() }
