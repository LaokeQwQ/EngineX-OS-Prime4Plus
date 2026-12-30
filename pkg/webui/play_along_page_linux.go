package webui

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The page of tools/ui-mod/play_along.h: which files in Engine's download folder still come in, and how much of them is there. Engine's
// hook makes it when Engine starts, and lets a read of what is missing wait.
const (
	alongMagic = 0x314c4150 // "PAL1"
	alongSlots = 15
)

const (
	alongFree uint32 = iota
	alongComes
	alongWhole
	alongBroken
	alongClaimed // private until all slot fields are published
)

type alongSlot struct {
	state, turn          uint32
	dev, ino, size, here uint64
	name                 [40]byte
	waited               uint32 // when a deck last waited for a part of it; the hook's
	frame                uint32 // bytes of a sample of all channels
	tail                 uint64 // the sound ends here; what follows is there from the start
	sound                uint32 // and begins here
	_                    [28]byte
}

type alongHead struct {
	magic, engine, busy, beat uint32
	streamers                 uint32 // how many of the decks' readers the hook knows; the highest bit: one is not what it takes it for
	_                         [108]byte
	slots                     [alongSlots]alongSlot
}

type alongPage struct {
	mem  []byte
	head *alongHead
	file os.FileInfo // whether it is still the page of the Engine that runs
}

// openAlongPage maps the page of the Engine pid; nil: there is none, or it is of another Engine or another version.
func openAlongPage(path string, pid int) *alongPage {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	size := int(unsafe.Sizeof(alongHead{}))
	if err != nil || !st.Mode().IsRegular() || st.Size() < int64(size) {
		return nil
	}
	mem, err := unix.Mmap(int(f.Fd()), 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return nil
	}
	p := &alongPage{mem, (*alongHead)(unsafe.Pointer(&mem[0])), st}
	if atomic.LoadUint32(&p.head.magic) != alongMagic || int(p.head.engine) != pid {
		p.close()
		return nil
	}
	return p
}

func (p *alongPage) close() { _ = unix.Munmap(p.mem) }

// still says that the file at path is this page.
func (p *alongPage) still(path string) bool {
	st, err := os.Stat(path)
	return err == nil && os.SameFile(st, p.file)
}

// known says that the hook knows the readers of a deck at least, and has met none that it does not know: such a one would wait for a missing part, and
// its deck be silent. Songs that come in already go on.
func (p *alongPage) known() bool { return int32(atomic.LoadUint32(&p.head.streamers)) >= 2 }

func (p *alongPage) beat() { atomic.StoreUint32(&p.head.beat, uint32(monotonicMillis())) }

// take has a file stand in the page under Engine's name for it; -1: all places are taken, or no song may come in.
func (p *alongPage) take(st os.FileInfo, name string, here, tail, frame int64) int {
	dev, ino, ok := fileNumber(st)
	if !ok || !p.known() {
		return -1
	}
	for i := range p.head.slots {
		s := &p.head.slots[i]
		if !atomic.CompareAndSwapUint32(&s.state, alongFree, alongClaimed) {
			continue
		}
		atomic.AddUint32(&s.turn, 1)
		s.dev, s.ino, s.size, s.tail, s.frame = dev, ino, uint64(st.Size()), uint64(tail), uint32(frame)
		atomic.StoreUint32(&s.waited, 0)
		s.sound = uint32(alongWAVHead)
		s.name = [40]byte{}
		copy(s.name[:], name)
		atomic.StoreUint64(&s.here, uint64(here))
		p.beat()
		atomic.StoreUint32(&s.state, alongComes)
		atomic.AddUint32(&p.head.busy, 1)
		return i
	}
	return -1
}

// waits says whether a deck has got to where the song in place i is not here yet.
func (p *alongPage) waits(i int) bool {
	at := atomic.LoadUint32(&p.head.slots[i].waited)
	return at != 0 && int32(uint32(monotonicMillis())-at) < 600 // it says so every 50 ms; the hook's time can be a moment ahead
}

func (p *alongPage) grown(i int, here int64) {
	atomic.StoreUint64(&p.head.slots[i].here, uint64(here))
}

// end: the song in place i is whole, or it will never be. A broken one keeps its place, or a read would take the missing part for silence.
func (p *alongPage) end(i int, whole bool) {
	if whole {
		atomic.StoreUint32(&p.head.slots[i].state, alongWhole)
		atomic.AddUint32(&p.head.busy, ^uint32(0))
		return
	}
	atomic.StoreUint32(&p.head.slots[i].state, alongBroken)
}

// left is what another run of this service has left behind: songs that nobody brings to their end. They stand as broken off from now on.
func (p *alongPage) left() (places []int, names []string) {
	for i := range p.head.slots {
		s := &p.head.slots[i]
		switch atomic.LoadUint32(&s.state) {
		case alongComes, alongBroken:
			atomic.StoreUint32(&s.state, alongBroken)
			places, names = append(places, i), append(names, string(bytes.TrimRight(s.name[:], "\x00")))
		case alongWhole, alongClaimed:
			p.free(i)
		}
	}
	atomic.StoreUint32(&p.head.busy, uint32(len(places)))
	return places, names
}

// A broken file has no name left, but a deck or OfflineAnalyzer can still
// seek in its open descriptor. Keep returning EIO until the last such close.
// Check off the page keeper's thread, at most once a minute per broken file.
func (p *alongPage) releaseBroken(i int) {
	if p.hasReader(i) {
		time.AfterFunc(alongStays, func() { p.releaseBroken(i) })
		return
	}
	p.free(i)
}

func (p *alongPage) hasReader(i int) bool {
	slot := &p.head.slots[i]
	engine := strconv.Itoa(int(p.head.engine))
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	for _, proc := range procs {
		if name := proc.Name(); name[0] < '0' || name[0] > '9' {
			continue
		}
		dir := filepath.Join("/proc", proc.Name())
		if proc.Name() != engine {
			comm, _ := os.ReadFile(filepath.Join(dir, "comm"))
			if !bytes.Equal(bytes.TrimSpace(comm), []byte("OfflineAnalyzer")) {
				continue
			}
		}
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil && !os.IsNotExist(err) {
			return true
		}
		for _, fd := range fds {
			st, err := os.Stat(filepath.Join(dir, "fd", fd.Name()))
			if err == nil && st.Mode().IsRegular() {
				if dev, ino, ok := fileNumber(st); ok && dev == slot.dev && ino == slot.ino {
					return true
				}
			}
		}
	}
	return false
}

// free gives place i back.
func (p *alongPage) free(i int) {
	if state := atomic.SwapUint32(&p.head.slots[i].state, alongFree); state == alongComes || state == alongBroken {
		atomic.AddUint32(&p.head.busy, ^uint32(0))
	}
}

func fileNumber(st os.FileInfo) (dev, ino uint64, ok bool) {
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return uint64(s.Dev), uint64(s.Ino), true
}

// reserveFile makes f size bytes long and keeps the room for them; what is not written reads as zeros.
func reserveFile(f *os.File, size int64) error {
	if err := unix.Fallocate(int(f.Fd()), 0, 0, size); err != nil && err != unix.EOPNOTSUPP && err != unix.ENOSYS {
		return err
	}
	return f.Truncate(size)
}

// keepFileTime sets the time of an open file's last change.
func keepFileTime(f *os.File, t time.Time) {
	ts := unix.NsecToTimespec(t.UnixNano())
	_ = unix.UtimesNanoAt(unix.AT_FDCWD, "/proc/self/fd/"+strconv.Itoa(int(f.Fd())), []unix.Timespec{ts, ts}, 0)
}
