//go:build !linux

package resourceguard

import "time"

// Punctual and Sleep: see punctual_linux.go.
func Punctual() error       { return nil }
func Sleep(d time.Duration) { time.Sleep(d) }
