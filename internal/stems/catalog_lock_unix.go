//go:build unix

package stems

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

var (
	catalogProcLocksMu sync.Mutex
	catalogProcLocks   = map[string]*sync.Mutex{}
)

func procLockFor(path string) *sync.Mutex {
	clean := filepath.Clean(path)
	catalogProcLocksMu.Lock()
	defer catalogProcLocksMu.Unlock()
	m := catalogProcLocks[clean]
	if m == nil {
		m = &sync.Mutex{}
		catalogProcLocks[clean] = m
	}
	return m
}

func withFileLock(lockPath string, fn func() error) error {
	pm := procLockFor(lockPath)
	pm.Lock()
	defer pm.Unlock()

	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err == nil {
		defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}
	return fn()
}
