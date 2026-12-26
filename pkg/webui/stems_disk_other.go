//go:build !linux

package webui

import "os"

func syncStemsRange(*os.File, int64, int64) error { return nil }

func dropStemsCache(*os.File, int64, int64) {}
