//go:build linux || darwin

package history

import (
	"os"
	"syscall"
)

func lockDir(f *os.File) (int, error) {
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &st); err != nil {
		return 0, err
	}
	return int(st.Bsize), syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
