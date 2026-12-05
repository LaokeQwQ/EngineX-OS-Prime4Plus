//go:build linux

package mods

import (
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func statSignature(info fs.FileInfo) (dev, ino uint64, ctimSec, ctimNsec int64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), st.Ino, int64(st.Ctim.Sec), int64(st.Ctim.Nsec)
	}
	return 0, 0, 0, 0
}

// atomicSwapDir replaces targetDir with stagingDir without leaving a missing-directory
// window. When targetDir already exists as a directory, Linux RENAME_EXCHANGE swaps the
// two entries in one metadata operation and the caller's deferred RemoveAll(stagingDir)
// removes the previous directory.
func atomicSwapDir(stagingDir, targetDir string) error {
	st, err := os.Lstat(targetDir)
	if os.IsNotExist(err) {
		return os.Rename(stagingDir, targetDir)
	}
	if err != nil {
		return err
	}
	if st.IsDir() {
		if err := unix.Renameat2(unix.AT_FDCWD, stagingDir, unix.AT_FDCWD, targetDir, unix.RENAME_EXCHANGE); err == nil {
			return nil
		}
	}
	return backupSwapDir(stagingDir, targetDir)
}
