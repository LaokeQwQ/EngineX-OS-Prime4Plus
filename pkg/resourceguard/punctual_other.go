//go:build !linux

package resourceguard

import "time"

// Punctual, Sleep and Ordinary: see punctual_linux.go.
func Punctual() error       { return nil }
func Sleep(d time.Duration) { time.Sleep(d) }
func Ordinary(int) error    { return nil }
