//go:build linux

package mods

import (
	"io/fs"
	"syscall"
)

func statSignature(info fs.FileInfo) (dev, ino uint64, ctimSec, ctimNsec int64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), st.Ino, int64(st.Ctim.Sec), int64(st.Ctim.Nsec)
	}
	return 0, 0, 0, 0
}
