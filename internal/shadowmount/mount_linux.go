package shadowmount

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Cd1s/EngineX-OS/internal/apfsro"
)

// MapperPrefix starts the name of every device-mapper device this package creates.
const MapperPrefix = "enginex-apfs-"

const (
	dmIoctlSize      = 312
	dmDevCreate      = 0xc138fd03
	dmDevRemove      = 0xc138fd04
	dmDevSuspend     = 0xc138fd06
	dmDevStatus      = 0xc138fd07
	dmTableLoad      = 0xc138fd09
	dmReadonlyFlag   = 1 << 0
	dmDeferredRemove = 1 << 17
	dmNameOff        = 48
	dmUUIDOff        = 176
	dmOpenCountOff   = 24
	dmFlagsOff       = 28
	dmDevOff         = 40
	loopMajor        = 7
)

// Config is one mount.
type Config struct {
	Source       string        // the APFS partition (block device), or a disk or partition image
	Target       string        // an existing directory
	MetaDir      string        // where the metadata image lives while mounted; it is never visible there
	Timeout      time.Duration // scan and build budget; 0 = none
	ReserveBytes int64         // free space that must remain in MetaDir after the image is written
	NoExec       bool
	Limits       apfsro.Limits
}

// Mounted is a volume served on Config.Target. Nothing needs to be released: the mapper is removed
// by the kernel when the file system is unmounted, the loop device detaches itself, and the metadata
// image has no name.
type Mounted struct {
	Report       Report
	Major, Minor uint32 // the device-mapper device
}

func dmIoctl(ctl *os.File, cmd uintptr, name string, flags uint32, payload []byte) ([]byte, error) {
	buf := make([]byte, dmIoctlSize+len(payload))
	binary.LittleEndian.PutUint32(buf[0:], 4) // interface version 4.0.0
	binary.LittleEndian.PutUint32(buf[12:], uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[16:], dmIoctlSize)
	binary.LittleEndian.PutUint32(buf[dmFlagsOff:], flags)
	if len(name) >= 128 {
		return nil, fmt.Errorf("mapper name too long")
	}
	copy(buf[dmNameOff:], name)
	copy(buf[dmIoctlSize:], payload)
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, ctl.Fd(), cmd, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return nil, e
	}
	return buf, nil
}

// node makes sure a block or character device node exists at path. devtmpfs creates them on a deck;
// a container's /dev does not follow the kernel.
func node(path string, mode uint32, maj, min uint32) error {
	var st unix.Stat_t
	want := unix.Mkdev(maj, min)
	if err := unix.Stat(path, &st); err == nil {
		if st.Mode&unix.S_IFMT == mode && st.Rdev == want {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return unix.Mknod(path, mode|0o600, int(want))
}

func miscMinor(name string) (uint32, error) {
	raw, err := os.ReadFile("/proc/misc")
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			n, err := strconv.ParseUint(f[0], 10, 32)
			return uint32(n), err
		}
	}
	return 0, fmt.Errorf("the kernel has no %s", name)
}

func openControl() (*os.File, error) {
	min, err := miscMinor("device-mapper")
	if err != nil {
		return nil, err
	}
	if err := node("/dev/mapper/control", unix.S_IFCHR, 10, min); err != nil {
		return nil, err
	}
	return os.OpenFile("/dev/mapper/control", os.O_RDWR, 0)
}

// loopAttach attaches f read-only to a free loop device that detaches itself on its last close.
// The caller keeps the returned file open until something else (the mapper) holds the device.
func loopAttach(f *os.File) (*os.File, uint32, error) {
	min, err := miscMinor("loop-control")
	if err != nil {
		return nil, 0, err
	}
	if err := node("/dev/loop-control", unix.S_IFCHR, 10, min); err != nil {
		return nil, 0, err
	}
	ctl, err := os.OpenFile("/dev/loop-control", os.O_RDWR, 0)
	if err != nil {
		return nil, 0, err
	}
	defer ctl.Close()
	for try := 0; try < 16; try++ {
		n, err := unix.IoctlRetInt(int(ctl.Fd()), unix.LOOP_CTL_GET_FREE)
		if err != nil {
			return nil, 0, fmt.Errorf("no free loop device: %w", err)
		}
		path := "/dev/loop" + strconv.Itoa(n)
		if err := node(path, unix.S_IFBLK, loopMajor, uint32(n)); err != nil {
			return nil, 0, err
		}
		dev, err := os.OpenFile(path, os.O_RDONLY, 0)
		if err != nil {
			return nil, 0, err
		}
		cfg := unix.LoopConfig{Fd: uint32(f.Fd())}
		cfg.Info.Flags = unix.LO_FLAGS_READ_ONLY | unix.LO_FLAGS_AUTOCLEAR
		err = unix.IoctlLoopConfigure(int(dev.Fd()), &cfg)
		if err == nil {
			return dev, uint32(n), nil
		}
		dev.Close()
		if !errors.Is(err, unix.EBUSY) { // someone else took this one between the two calls
			return nil, 0, fmt.Errorf("loop attach: %w", err)
		}
	}
	return nil, 0, fmt.Errorf("loop attach: every free device was taken")
}

func tmpImage(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	fd, err := unix.Open(dir, unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0o600)
	if err == nil {
		return os.NewFile(uintptr(fd), filepath.Join(dir, "shadow-meta")), nil
	}
	f, err := os.CreateTemp(dir, "shadow-meta-*") // a file system without O_TMPFILE
	if err != nil {
		return nil, err
	}
	os.Remove(f.Name())
	return f, nil
}

func sourceSize(f *os.File) (int64, bool, error) {
	st, err := f.Stat()
	if err != nil {
		return 0, false, err
	}
	if st.Mode()&os.ModeDevice != 0 && st.Mode()&os.ModeCharDevice == 0 {
		n, err := unix.IoctlGetInt(int(f.Fd()), unix.BLKGETSIZE64)
		if err != nil { // the value does not fit an int on 32-bit; ask again
			var sz uint64
			if _, _, e := unix.Syscall(unix.SYS_IOCTL, f.Fd(), unix.BLKGETSIZE64, uintptr(unsafe.Pointer(&sz))); e != 0 {
				return 0, true, e
			}
			return int64(sz), true, nil
		}
		return int64(n), true, nil
	}
	if !st.Mode().IsRegular() {
		return 0, false, fmt.Errorf("%s is neither a block device nor a file", f.Name())
	}
	return st.Size(), false, nil
}

// Scan reads the volume and plans its shadow file system without touching the kernel.
func Scan(source string, lim apfsro.Limits) (*Report, error) {
	src, err := os.Open(source)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	size, _, err := sourceSize(src)
	if err != nil {
		return nil, err
	}
	rep := &Report{}
	t0 := time.Now()
	vol, err := apfsro.Open(src, size, lim)
	if err != nil {
		return nil, err
	}
	rep.ScanMs = time.Since(t0).Milliseconds()
	t1 := time.Now()
	im, err := Plan(vol, time.Now())
	if err != nil {
		return nil, err
	}
	rep.BuildMs = time.Since(t1).Milliseconds()
	fill(rep, vol, im.Layout())
	return rep, nil
}

// Mount serves the APFS volume in cfg.Source read-only on cfg.Target.
func Mount(cfg Config) (*Mounted, error) {
	deadline := time.Time{}
	if cfg.Timeout > 0 {
		deadline = time.Now().Add(cfg.Timeout)
	}
	late := func(what string) error {
		if !deadline.IsZero() && time.Now().After(deadline) {
			return fmt.Errorf("%s did not finish within %s", what, cfg.Timeout)
		}
		return nil
	}
	src, err := os.Open(cfg.Source)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	size, isBlock, err := sourceSize(src)
	if err != nil {
		return nil, err
	}
	m := &Mounted{}
	rep := &m.Report
	t0 := time.Now()
	vol, err := apfsro.Open(src, size, cfg.Limits)
	if err != nil {
		return nil, err
	}
	rep.ScanMs = time.Since(t0).Milliseconds()
	if err := late("the scan"); err != nil {
		return nil, err
	}
	t1 := time.Now()
	im, err := Plan(vol, time.Now())
	if err != nil {
		return nil, err
	}
	lay := im.Layout()
	fill(rep, vol, lay)
	var fs unix.Statfs_t
	if err := os.MkdirAll(cfg.MetaDir, 0o700); err != nil {
		return nil, err
	}
	if err := unix.Statfs(cfg.MetaDir, &fs); err != nil {
		return nil, err
	}
	if free, need := int64(fs.Bavail)*int64(fs.Bsize), lay.MetaBlocks*apfsro.BlockSize+cfg.ReserveBytes; free < need {
		return nil, fmt.Errorf("%s has %d MiB free, the metadata image and the reserve need %d MiB", cfg.MetaDir, free>>20, need>>20)
	}
	meta, err := tmpImage(cfg.MetaDir)
	if err != nil {
		return nil, err
	}
	defer meta.Close()
	if err := meta.Truncate(lay.MetaBlocks * apfsro.BlockSize); err != nil {
		return nil, err
	}
	if rep.MetaWritten, err = im.WriteTo(meta); err != nil {
		return nil, err
	}
	// No fsync: the loop device reads the image through the page cache, and an image that is gone
	// before writeback never has to reach the eMMC.
	rep.BuildMs = time.Since(t1).Milliseconds()
	if err := late("the build"); err != nil {
		return nil, err
	}

	t2 := time.Now()
	metaLoop, metaMinor, err := loopAttach(meta)
	if err != nil {
		return nil, err
	}
	defer metaLoop.Close()
	var srcStat unix.Stat_t
	if err := unix.Fstat(int(src.Fd()), &srcStat); err != nil {
		return nil, err
	}
	srcMaj, srcMin := unix.Major(srcStat.Rdev), unix.Minor(srcStat.Rdev)
	name := fmt.Sprintf("%s%d-%d", MapperPrefix, srcMaj, srcMin)
	if !isBlock { // an image file: tests and the lab
		srcLoop, n, err := loopAttach(src)
		if err != nil {
			return nil, err
		}
		defer srcLoop.Close()
		srcMaj, srcMin = loopMajor, n
		name = fmt.Sprintf("%sloop%d", MapperPrefix, n)
	}
	ctl, err := openControl()
	if err != nil {
		return nil, err
	}
	defer ctl.Close()
	// Two linear targets, in 512-byte sectors: the metadata image, then the APFS container.
	const spb = apfsro.BlockSize / 512
	var table bytes.Buffer
	target := func(start, length int64, params string) {
		p := append([]byte(params), 0)
		for len(p)%8 != 0 {
			p = append(p, 0)
		}
		spec := make([]byte, 40)
		binary.LittleEndian.PutUint64(spec[0:], uint64(start))
		binary.LittleEndian.PutUint64(spec[8:], uint64(length))
		binary.LittleEndian.PutUint32(spec[20:], uint32(40+len(p)))
		copy(spec[24:], "linear")
		table.Write(spec)
		table.Write(p)
	}
	if vol.PartOff < 0 || vol.PartOff%512 != 0 {
		return nil, fmt.Errorf("partition offset %d is not 512-byte aligned", vol.PartOff)
	}
	target(0, lay.MetaBlocks*spb, fmt.Sprintf("%d:%d 0", loopMajor, metaMinor))
	target(lay.MetaBlocks*spb, lay.DataBlocks*spb, fmt.Sprintf("%d:%d %d", srcMaj, srcMin, vol.PartOff/512))

	created, err := dmIoctl(ctl, dmDevCreate, name, dmReadonlyFlag, nil)
	if errors.Is(err, unix.EBUSY) { // a mapper of this name is left from an earlier mount of this device
		if _, rmErr := dmIoctl(ctl, dmDevRemove, name, 0, nil); rmErr != nil {
			return nil, fmt.Errorf("mapper %s is still in use: %w", name, rmErr)
		}
		created, err = dmIoctl(ctl, dmDevCreate, name, dmReadonlyFlag, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("mapper create: %w", err)
	}
	remove := func() { dmIoctl(ctl, dmDevRemove, name, 0, nil) }
	load := make([]byte, 0, table.Len())
	load = append(load, table.Bytes()...)
	buf := make([]byte, dmIoctlSize+len(load))
	binary.LittleEndian.PutUint32(buf[0:], 4)
	binary.LittleEndian.PutUint32(buf[12:], uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[16:], dmIoctlSize)
	binary.LittleEndian.PutUint32(buf[20:], 2) // target count
	binary.LittleEndian.PutUint32(buf[dmFlagsOff:], dmReadonlyFlag)
	copy(buf[dmNameOff:], name)
	copy(buf[dmIoctlSize:], load)
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, ctl.Fd(), dmTableLoad, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		remove()
		return nil, fmt.Errorf("mapper table: %w", e)
	}
	if _, err := dmIoctl(ctl, dmDevSuspend, name, dmReadonlyFlag, nil); err != nil { // without the suspend flag: resume
		remove()
		return nil, fmt.Errorf("mapper resume: %w", err)
	}
	dev := binary.LittleEndian.Uint64(created[dmDevOff:])
	m.Major, m.Minor = unix.Major(dev), unix.Minor(dev)
	devPath := "/dev/dm-" + strconv.Itoa(int(m.Minor))
	if err := node(devPath, unix.S_IFBLK, m.Major, m.Minor); err != nil {
		remove()
		return nil, err
	}
	flags := uintptr(unix.MS_RDONLY | unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOATIME)
	if cfg.NoExec {
		flags |= unix.MS_NOEXEC
	}
	if err := unix.Mount(devPath, cfg.Target, "ext4", flags, "noload"); err != nil {
		remove()
		return nil, fmt.Errorf("mount: %w", err)
	}
	// From here the kernel owns the cleanup: the mapper goes when the file system is unmounted (also
	// lazily, also if this process is killed), and with it the loop device and the nameless image.
	if _, err := dmIoctl(ctl, dmDevRemove, name, dmDeferredRemove, nil); err != nil {
		unix.Unmount(cfg.Target, 0)
		remove()
		return nil, fmt.Errorf("mapper deferred remove: %w", err)
	}
	rep.Mapper = name
	rep.MountMs = time.Since(t2).Milliseconds()
	return m, nil
}

// StillMounted reports whether the mapper device is mounted anywhere this process can see.
func (m *Mounted) StillMounted() bool {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return true
	}
	want := fmt.Sprintf("%d:%d", m.Major, m.Minor)
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) > 2 && f[2] == want {
			return true
		}
	}
	return false
}

// Wait returns when the volume is no longer mounted, or when stop is closed.
func (m *Mounted) Wait(stop <-chan struct{}) {
	mi, err := os.Open("/proc/self/mountinfo")
	if err == nil {
		defer mi.Close()
	}
	for m.StillMounted() {
		select {
		case <-stop:
			return
		default:
		}
		if mi == nil {
			time.Sleep(time.Second)
			continue
		}
		// The kernel flags the mount table file when a mount comes or goes.
		fds := []unix.PollFd{{Fd: int32(mi.Fd()), Events: unix.POLLPRI | unix.POLLERR}}
		unix.Poll(fds, 2000)
	}
}

// Cleanup removes mappers of ours that nothing has open: what a crash between creating a mapper and
// mounting it leaves behind. It returns their names.
func Cleanup() ([]string, error) {
	names, _ := filepath.Glob("/sys/block/dm-*/dm/name")
	var ctl *os.File
	var removed []string
	for _, p := range names {
		raw, err := os.ReadFile(p)
		name := strings.TrimSpace(string(raw))
		if err != nil || !strings.HasPrefix(name, MapperPrefix) {
			continue
		}
		if ctl == nil {
			if ctl, err = openControl(); err != nil {
				return removed, err
			}
			defer ctl.Close()
		}
		if _, err := dmIoctl(ctl, dmDevRemove, name, 0, nil); err == nil {
			removed = append(removed, name)
		}
	}
	return removed, nil
}
