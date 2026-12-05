package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	defaultTimesyncClockPath  = "/var/lib/systemd/timesync/clock"
	clockPollInterval         = 15 * time.Second
	clockPeriodicInterval     = 10 * time.Minute
	clockForwardStepThreshold = 5 * time.Second
	minSaneClockUnix          = 1735689600 // 2025-01-01T00:00:00Z
)

var (
	timesyncOwnerOnce sync.Once
	timesyncUID       = -1
	timesyncGID       = -1
)

func lookupTimesyncOwner() (int, int) {
	timesyncOwnerOnce.Do(func() {
		b, err := os.ReadFile("/etc/passwd")
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.HasPrefix(line, "systemd-timesync:") {
				continue
			}
			fields := strings.Split(line, ":")
			if len(fields) < 4 {
				return
			}
			uid, errU := strconv.Atoi(fields[2])
			gid, errG := strconv.Atoi(fields[3])
			if errU == nil && errG == nil {
				timesyncUID, timesyncGID = uid, gid
			}
			return
		}
	})
	return timesyncUID, timesyncGID
}

func chownTimesyncFD(fd int) {
	if uid, gid := lookupTimesyncOwner(); uid >= 0 && gid >= 0 {
		_ = unix.Fchown(fd, uid, gid)
	}
}

func defaultTimesyncClockFile() string {
	if p := strings.TrimSpace(os.Getenv("ENGINEX_TIMESYNC_CLOCK")); p != "" {
		return p
	}
	for _, marker := range []string{"/data/enginex", migration.DataDir} {
		if _, err := os.Stat(marker); err == nil {
			return defaultTimesyncClockPath
		}
	}
	return ""
}

func ensureNotSymlink(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink path: %s", path)
	}
	return nil
}

func setFDModTime(fd int, dirFD int, name string, wall time.Time) error {
	ts := unix.NsecToTimespec(wall.UnixNano())
	times := []unix.Timespec{ts, ts}
	err := unix.UtimesNanoAt(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd), times, 0)
	if err != nil && errors.Is(err, unix.ENOENT) {
		err = unix.UtimesNanoAt(dirFD, name, times, unix.AT_SYMLINK_NOFOLLOW)
	}
	return err
}

// advanceClockFile updates path's mtime to wall if wall is strictly newer than
// the existing mtime, creating the file atomically when absent. It never moves
// mtime backwards and refuses symlinks without path-based TOCTOU races.
func advanceClockFile(path string, wall time.Time) (bool, error) {
	wall = wall.Round(0)
	if path == "" || wall.Unix() < minSaneClockUnix {
		return false, nil
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	for _, p := range []string{filepath.Dir(dir), dir} {
		if err := ensureNotSymlink(p); err != nil {
			return false, err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	dirFD, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return false, fmt.Errorf("refusing symlink path: %s", dir)
		}
		return false, err
	}
	defer unix.Close(dirFD)

	fd, err := unix.Openat(dirFD, base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err == nil {
		defer unix.Close(fd)
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return false, err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return false, fmt.Errorf("refusing non-regular clock file: %s", path)
		}
		existing := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
		if !wall.After(existing) {
			return false, nil
		}
		if err := setFDModTime(fd, dirFD, base, wall); err != nil {
			return false, err
		}
		return true, nil
	}
	if errors.Is(err, unix.ELOOP) {
		return false, fmt.Errorf("refusing non-regular clock file: %s", path)
	}
	if !errors.Is(err, unix.ENOENT) {
		return false, err
	}

	chownTimesyncFD(dirFD)
	tmp, err := os.CreateTemp(dir, ".clock-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	tmpBase := filepath.Base(tmpName)
	cleanup := true
	defer func() {
		if cleanup {
			_ = unix.Unlinkat(dirFD, tmpBase, 0)
		}
	}()
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return false, err
	}
	chownTimesyncFD(int(tmp.Fd()))
	if err := setFDModTime(int(tmp.Fd()), dirFD, tmpBase, wall); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	var dstSt unix.Stat_t
	if err := unix.Fstatat(dirFD, base, &dstSt, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if dstSt.Mode&unix.S_IFMT == unix.S_IFLNK {
			return false, fmt.Errorf("refusing symlink path: %s", path)
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return false, err
	}
	if err := unix.Renameat(dirFD, tmpBase, dirFD, base); err != nil {
		return false, err
	}
	cleanup = false
	return true, nil
}

type clockTracker struct {
	path            string
	periodic        time.Duration
	stepThreshold   time.Duration
	initialized     bool
	lastWall        time.Time
	lastMono        time.Duration
	lastPersistMono time.Duration
}

func newClockTracker(path string) *clockTracker {
	return &clockTracker{
		path:          path,
		periodic:      clockPeriodicInterval,
		stepThreshold: clockForwardStepThreshold,
	}
}

func (t *clockTracker) step(wall time.Time, mono time.Duration) (bool, error) {
	wall = wall.Round(0)
	if !t.initialized {
		t.initialized = true
		t.lastWall = wall
		t.lastMono = mono
		t.lastPersistMono = mono
		return advanceClockFile(t.path, wall)
	}
	monoDelta := mono - t.lastMono
	if monoDelta < 0 {
		monoDelta = 0
	}
	wallDelta := wall.Sub(t.lastWall)
	t.lastWall = wall
	t.lastMono = mono

	forwardStep := wallDelta-monoDelta >= t.stepThreshold
	duePeriodic := mono-t.lastPersistMono >= t.periodic
	if !forwardStep && !duePeriodic {
		return false, nil
	}
	updated, err := advanceClockFile(t.path, wall)
	if err == nil {
		t.lastPersistMono = mono
	}
	return updated, err
}

// watchPersistentClock advances /var/lib/systemd/timesync/clock every 10 minutes
// and immediately on a forward wall-clock step (manual SetTime or NTP jump), so
// offline sessions retain elapsed time without touching any Engine thread.
func watchPersistentClock(ctx context.Context) {
	path := defaultTimesyncClockFile()
	if path == "" {
		return
	}
	tracker := newClockTracker(path)
	start := time.Now()
	_, _ = tracker.step(start, 0)

	ticker := time.NewTicker(clockPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			_, _ = tracker.step(now, now.Sub(start))
		}
	}
}
