//go:build !linux

package webui

import (
	"fmt"
	"os"
	"syscall"
)

// stemsMountInstance names the drive root by its filesystem device and inode. Off Linux (developer machines only) there is no
// mount id to add. "" when the system cannot say.
func stemsMountInstance(driveRoot string) string {
	fi, err := os.Lstat(driveRoot)
	if err != nil || !fi.IsDir() {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("dev=%d ino=%d", st.Dev, st.Ino)
}

// stemsFileCTime is 0 off Linux: the token then leaves the status-change time out.
func stemsFileCTime(os.FileInfo) int64 { return 0 }
