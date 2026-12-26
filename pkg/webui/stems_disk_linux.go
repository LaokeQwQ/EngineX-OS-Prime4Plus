package webui

import (
	"os"

	"golang.org/x/sys/unix"
)

// syncStemsRange writes this part of a file to its drive and waits for it. A file system that cannot do that writes it when it likes.
func syncStemsRange(f *os.File, at, n int64) error {
	err := unix.SyncFileRange(int(f.Fd()), at, n, unix.SYNC_FILE_RANGE_WAIT_BEFORE|unix.SYNC_FILE_RANGE_WRITE|unix.SYNC_FILE_RANGE_WAIT_AFTER)
	if err == unix.EIO || err == unix.ENOSPC {
		return err
	}
	return nil
}

func dropStemsCache(f *os.File, at, n int64) {
	_ = unix.Fadvise(int(f.Fd()), at, n, unix.FADV_DONTNEED)
}
