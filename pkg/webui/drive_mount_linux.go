package webui

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// A mount survives a directory rename, but even the same stick put back in
// the same socket gets a new unique ID. Keep the 64 bits out of JS numbers.
func driveMount(path string) string {
	return mountAt(unix.AT_FDCWD, path)
}

func dropRoot(f *os.File) string { return fmt.Sprintf("/proc/self/fd/%d", f.Fd()) }

func sameDropMount(f *os.File, mount string) bool {
	return mount == "internal" || mountAt(int(f.Fd()), "") == mount
}

func mountAt(fd int, path string) string {
	var st unix.Statx_t
	mask := unix.STATX_TYPE | unix.STATX_MNT_ID | unix.STATX_MNT_ID_UNIQUE
	if err := unix.Statx(fd, path, unix.AT_SYMLINK_NOFOLLOW|unix.AT_EMPTY_PATH, mask, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return ""
	}
	if st.Mask&unix.STATX_MNT_ID_UNIQUE != 0 {
		return fmt.Sprintf("u%d", st.Mnt_id)
	}
	// Older kernels can reuse a mount ID. Include the device and filesystem.
	var fs unix.Statfs_t
	if st.Mask&unix.STATX_MNT_ID == 0 {
		return ""
	}
	if path == "" {
		if unix.Fstatfs(fd, &fs) != nil {
			return ""
		}
	} else if unix.Statfs(path, &fs) != nil {
		return ""
	}
	return fmt.Sprintf("m%d-%d-%d-%x-%x", st.Mnt_id, st.Dev_major, st.Dev_minor, fs.Fsid.Val[0], fs.Fsid.Val[1])
}
