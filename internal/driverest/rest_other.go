//go:build !linux

// Package driverest takes the "in use" mark off a drive that is at rest (Linux only).
package driverest

import "context"

// Watch does nothing here.
func Watch(context.Context, func(target string) bool) {}

// Release does nothing here.
func Release(context.Context, string, func() bool) {}
