//go:build linux

package webui

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// stemsMountInstance names the mount a drive root belongs to, as this kernel names it now: the filesystem's device number,
// the drive root's inode and the mount's id. The id is the kernel's 64-bit unique mount id where the kernel has one (Linux 6.8
// and later, never reused while the system runs), else the classic mount id. A stick that is pulled and another one (or the
// same one) mounted at the same path, or a folder moved away and another one made in its place, differs in at least one of
// them on a kernel with unique ids. "" when the kernel cannot say.
func stemsMountInstance(driveRoot string) string {
	var st unix.Statx_t
	mask := unix.STATX_INO | unix.STATX_MNT_ID | unix.STATX_MNT_ID_UNIQUE
	if err := unix.Statx(unix.AT_FDCWD, driveRoot, unix.AT_SYMLINK_NOFOLLOW, mask, &st); err != nil {
		return ""
	}
	if st.Mask&unix.STATX_INO == 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return ""
	}
	mnt := ""
	switch {
	case st.Mask&unix.STATX_MNT_ID_UNIQUE != 0:
		mnt = fmt.Sprintf("u%d", st.Mnt_id)
	case st.Mask&unix.STATX_MNT_ID != 0:
		mnt = fmt.Sprintf("m%d", st.Mnt_id)
	default:
		return ""
	}
	return fmt.Sprintf("dev=%d:%d ino=%d mnt=%s", st.Dev_major, st.Dev_minor, st.Ino, mnt)
}

// stemsFileCTime is the kernel's status-change time in nanoseconds, or 0 when
// unavailable. Its precision and update rules vary by filesystem; it is not a
// creation ID or a substitute for comparing the audio fingerprint.
func stemsFileCTime(fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Ctim.Nano()
	}
	return 0
}
