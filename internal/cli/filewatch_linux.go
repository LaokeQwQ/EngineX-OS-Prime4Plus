//go:build linux

package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// watchFileDirs runs onChange whenever any of the watched paths (or their parents,
// up to three levels up for directories created later) experience file creation, modification,
// rename, or deletion. Uses a single inotify FD and a wake pipe: zero polling timers.
func watchFileDirs(ctx context.Context, paths []string, onChange func()) {
	if len(paths) == 0 || onChange == nil {
		return
	}
	ifd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return
	}
	defer unix.Close(ifd)

	var wake [2]int
	if err := unix.Pipe2(wake[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		return
	}
	var closeWakeOnce sync.Once
	closeWakeWriter := func() {
		closeWakeOnce.Do(func() {
			var b [1]byte
			_, _ = unix.Write(wake[1], b[:])
			_ = unix.Close(wake[1])
		})
	}
	defer func() {
		closeWakeWriter()
		_ = unix.Close(wake[0])
	}()

	go func() {
		<-ctx.Done()
		closeWakeWriter()
	}()

	const mask = unix.IN_CLOSE_WRITE | unix.IN_MOVED_TO | unix.IN_MOVED_FROM |
		unix.IN_CREATE | unix.IN_DELETE | unix.IN_ATTRIB |
		unix.IN_DELETE_SELF | unix.IN_MOVE_SELF
	wdToDir := map[int32]string{}
	dirToWD := map[string]int32{}
	dropWD := func(wd int32) {
		if dir, ok := wdToDir[wd]; ok {
			delete(wdToDir, wd)
			if dirToWD[dir] == wd {
				delete(dirToWD, dir)
			}
		}
	}
	syncWatches := func() bool {
		added := false
		for _, p := range paths {
			if p == "" {
				continue
			}
			d1 := filepath.Dir(p)
			d2 := filepath.Dir(d1)
			d3 := filepath.Dir(d2)
			for _, dir := range []string{d1, d2, d3} {
				if dir == "" || dir == "." || dir == "/" {
					continue
				}
				if _, ok := dirToWD[dir]; ok {
					continue
				}
				if st, err := os.Stat(dir); err == nil && st.IsDir() {
					if wd, err := unix.InotifyAddWatch(ifd, dir, mask); err == nil {
						w := int32(wd)
						if prev, existed := wdToDir[w]; existed && prev != dir && dirToWD[prev] == w {
							delete(dirToWD, prev)
						}
						wdToDir[w] = dir
						dirToWD[dir] = w
						added = true
					}
				}
			}
		}
		return added
	}
	syncWatches()

	baseNames := make([]string, 0, len(paths))
	dirNames := make([]string, 0, len(paths)*2)
	for _, p := range paths {
		if p != "" {
			baseNames = append(baseNames, filepath.Base(p))
			d1 := filepath.Dir(p)
			d2 := filepath.Dir(d1)
			dirNames = append(dirNames, filepath.Base(d1), filepath.Base(d2))
		}
	}

	var buf [4096]byte
	pfds := []unix.PollFd{
		{Fd: int32(ifd), Events: unix.POLLIN},
		{Fd: int32(wake[0]), Events: unix.POLLIN},
	}
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := unix.Poll(pfds, -1)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		if n <= 0 || pfds[1].Revents != 0 {
			return
		}
		if pfds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return
		}
		if pfds[0].Revents&unix.POLLIN == 0 {
			continue
		}
		notify := false
		for {
			rn, rerr := unix.Read(ifd, buf[:])
			if rn <= 0 {
				if rerr == unix.EINTR {
					continue
				}
				break
			}
			off := 0
			for off+unix.SizeofInotifyEvent <= rn {
				ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
				nameEnd := off + unix.SizeofInotifyEvent + int(ev.Len)
				if nameEnd > rn {
					break
				}
				if ev.Mask&(unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0 {
					if ev.Mask&unix.IN_MOVE_SELF != 0 {
						_, _ = unix.InotifyRmWatch(ifd, uint32(ev.Wd))
					}
					dropWD(ev.Wd)
					if ev.Mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0 {
						notify = true
					}
				}
				if ev.Mask&unix.IN_Q_OVERFLOW != 0 {
					notify = true
				}
				name := ""
				if ev.Len > 0 {
					raw := buf[off+unix.SizeofInotifyEvent : nameEnd]
					for i, ch := range raw {
						if ch == 0 {
							raw = raw[:i]
							break
						}
					}
					name = string(raw)
				}
				if name == "" || slices.Contains(baseNames, name) || slices.Contains(dirNames, name) {
					notify = true
				}
				off = nameEnd
			}
		}
		if syncWatches() {
			notify = true
		}
		if notify {
			onChange()
		}
	}
}
