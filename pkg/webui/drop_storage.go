package webui

import (
	"errors"
	"math"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// The inode's st_dev identifies the filesystem even when different playlists
// (or two bind paths to the same volume) hold the temporary files.
type dropVolume struct {
	alloc sync.Mutex
	users int
}

var dropVolumes = struct {
	sync.Mutex
	byDev map[uint64]*dropVolume
}{byDev: make(map[uint64]*dropVolume)}

func retainDropVolume(f *os.File) (*dropVolume, func(), error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return nil, nil, err
	}
	dev := uint64(st.Dev)
	dropVolumes.Lock()
	v := dropVolumes.byDev[dev]
	if v == nil {
		v = &dropVolume{}
		dropVolumes.byDev[dev] = v
	}
	v.users++
	dropVolumes.Unlock()
	return v, func() {
		dropVolumes.Lock()
		defer dropVolumes.Unlock()
		if v.users--; v.users == 0 {
			delete(dropVolumes.byDev, dev)
		}
	}, nil
}

// Read free space on the actual file's mount; do not use the path the client
// initially selected if it could resolve to another mount now.
var dropFreeBytes = func(f *os.File) (free, unit int64, err error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &st); err != nil {
		return 0, 0, err
	}
	unit = int64(st.Frsize)
	if unit <= 0 {
		unit = int64(st.Bsize)
	}
	if unit <= 0 || st.Flags&unix_ST_RDONLY != 0 {
		return 0, 0, errDropFull
	}
	if st.Bavail > uint64(math.MaxInt64/unit) {
		return math.MaxInt64, unit, nil
	}
	return int64(st.Bavail) * unit, unit, nil
}

type dropWriter struct {
	f       *os.File
	volume  *dropVolume
	written int64
}

func (d *dropWriter) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if int64(len(b)) > maxDropFile-d.written {
		return 0, errDropLarge
	}
	next := d.written + int64(len(b))
	// Charge the full request and check the extra whole allocation units it
	// needs. Another Drop writer on this volume must not admit a write from
	// the same sample before this write returns.
	d.volume.alloc.Lock()
	defer d.volume.alloc.Unlock()
	free, unit, err := dropFreeBytes(d.f)
	if err != nil || unit <= 0 || free < dropReserve || int64(len(b)) > free-dropReserve ||
		dropUnits(next, unit)-dropUnits(d.written, unit) > (free-dropReserve)/unit {
		return 0, errDropFull
	}
	n, err := d.f.Write(b)
	d.written += int64(n)
	return n, dropStorageError(err)
}

func dropUnits(bytes, unit int64) int64 {
	if bytes == 0 {
		return 0
	}
	return (bytes-1)/unit + 1
}

func dropStorageError(err error) error {
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
		return errDropFull
	}
	return err
}
