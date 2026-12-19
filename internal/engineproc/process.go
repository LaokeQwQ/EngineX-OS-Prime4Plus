// Package engineproc identifies the player's process for background I/O guards.
package engineproc

import (
	"os"
	"path/filepath"
	"strings"
)

// IsEngine takes a /proc/<pid> directory. On current decks comm is typically
// EMain, not the executable name. Prefer argv[0] when present; do not match a
// different command that merely mentions Engine among its arguments.
func IsEngine(dir string) bool {
	if b, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil && len(b) > 0 {
		exe, rest, _ := strings.Cut(string(b), "\x00")
		if strings.HasPrefix(filepath.Base(exe), "qemu-") {
			// binfmt passes the program directly; the host gate can supply a sysroot.
			exe, rest, _ = strings.Cut(rest, "\x00")
			if exe == "-L" {
				_, rest, _ = strings.Cut(rest, "\x00")
				exe, _, _ = strings.Cut(rest, "\x00")
			}
		}
		return filepath.Base(exe) == "Engine"
	}
	b, err := os.ReadFile(filepath.Join(dir, "comm"))
	if err != nil {
		return false
	}
	name := strings.TrimSpace(string(b))
	return name == "Engine" || name == "EMain"
}
