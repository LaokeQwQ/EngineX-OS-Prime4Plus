//go:build !linux

package mods

import (
	"io/fs"
	"syscall"
)

func statSignature(info fs.FileInfo) (dev, ino uint64, ctimSec, ctimNsec int64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), uint64(st.Ino), 0, 0
	}
	return 0, 0, 0, 0
}

func atomicSwapDir(stagingDir, targetDir string) error {
	return backupSwapDir(stagingDir, targetDir)
}
