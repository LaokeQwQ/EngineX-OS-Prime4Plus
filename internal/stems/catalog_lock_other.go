//go:build !unix

package stems

import (
	"path/filepath"
	"sync"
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
	return fn()
}
