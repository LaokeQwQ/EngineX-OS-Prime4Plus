package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	sysPidfdSendSignal = 424
	sysPidfdOpen       = 434
)

func validateComponent(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("unsafe path component %q", name)
	}
	return nil
}

func openDirNoFollow(path string) (int, error) {
	return syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
}

func openDirNoFollowAt(parentFD int, name string) (int, error) {
	if err := validateComponent(name); err != nil {
		return -1, err
	}
	return syscall.Openat(parentFD, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
}

func mkdirAtAndOpen(parentFD int, name string, mode uint32) (int, error) {
	if err := validateComponent(name); err != nil {
		return -1, err
	}
	if err := syscall.Mkdirat(parentFD, name, mode); err != nil && !errors.Is(err, syscall.EEXIST) && !errors.Is(err, os.ErrExist) {
		return -1, err
	}
	return openDirNoFollowAt(parentFD, name)
}

// openOrCreateDirChain opens dirPath without following a symlink at dirPath,
// creating missing directory components from the nearest existing ancestor
// using mkdirat + openat(..., O_DIRECTORY|O_NOFOLLOW).
func openOrCreateDirChain(dirPath string, mode uint32) (int, error) {
	absPath, err := filepath.Abs(dirPath)
	if err != nil {
		return -1, err
	}
	fd, err := openDirNoFollow(absPath)
	if err == nil {
		return fd, nil
	}
	if !errors.Is(err, syscall.ENOENT) && !errors.Is(err, os.ErrNotExist) {
		return -1, err
	}

	var missing []string
	cur := absPath
	var ancFD = -1
	for {
		parent := filepath.Dir(cur)
		base := filepath.Base(cur)
		if cur == parent {
			return -1, err
		}
		missing = append(missing, base)
		ancFD, err = openDirNoFollow(parent)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.ENOENT) && !errors.Is(err, os.ErrNotExist) {
			return -1, err
		}
		cur = parent
	}

	for i := len(missing) - 1; i >= 0; i-- {
		nextFD, err := mkdirAtAndOpen(ancFD, missing[i], mode)
		_ = syscall.Close(ancFD)
		if err != nil {
			return -1, err
		}
		ancFD = nextFD
	}
	return ancFD, nil
}

func openFileNoFollowAt(dirFD int, name string) (int, error) {
	if err := validateComponent(name); err != nil {
		return -1, err
	}
	fd, err := syscall.Openat(dirFD, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return -1, err
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		_ = syscall.Close(fd)
		return -1, fmt.Errorf("non-regular file %q", name)
	}
	if err := syscall.SetNonblock(fd, false); err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func readFileNoFollowAt(dirFD int, name string) ([]byte, error) {
	fd, err := openFileNoFollowAt(dirFD, name)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	return io.ReadAll(f)
}

func checkTargetFileNoFollowAt(dirFD int, name string) error {
	fd, err := openFileNoFollowAt(dirFD, name)
	if err == nil {
		_ = syscall.Close(fd)
		return nil
	}
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func writeAllFD(fd int, data []byte) error {
	for len(data) > 0 {
		n, err := syscall.Write(fd, data)
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func writeFileAtomicAt(dirFD int, name string, data []byte, mode uint32) error {
	if err := checkTargetFileNoFollowAt(dirFD, name); err != nil {
		return err
	}

	var tmpName string
	var fd int
	var err error
	for attempt := 0; attempt < 16; attempt++ {
		var rnd [6]byte
		_, _ = rand.Read(rnd[:])
		tmpName = fmt.Sprintf(".tmp-%d-%s", os.Getpid(), hex.EncodeToString(rnd[:]))
		fd, err = syscall.Openat(dirFD, tmpName, syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, mode)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EEXIST) && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	if err != nil {
		return err
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = syscall.Unlinkat(dirFD, tmpName)
		}
	}()

	if err := writeAllFD(fd, data); err != nil {
		_ = syscall.Close(fd)
		return err
	}
	if err := syscall.Fchmod(fd, mode); err != nil {
		_ = syscall.Close(fd)
		return err
	}
	if err := syscall.Fsync(fd); err != nil {
		_ = syscall.Close(fd)
		return err
	}
	if err := syscall.Close(fd); err != nil {
		return err
	}
	if err := syscall.Renameat(dirFD, tmpName, dirFD, name); err != nil {
		return err
	}
	cleanup = false
	if err := syscall.Fsync(dirFD); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}

func unlinkAt(dirFD int, name string) error {
	if err := checkTargetFileNoFollowAt(dirFD, name); err != nil {
		return err
	}
	return syscall.Unlinkat(dirFD, name)
}

func readDirNamesAt(dirFD int) ([]string, error) {
	subFD, err := syscall.Openat(dirFD, ".", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(subFD), ".")
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names, nil
}

func walkDirNoFollowAt(rootFD int, parts []string, create bool, mode uint32) (int, error) {
	curFD, err := syscall.Dup(rootFD)
	if err != nil {
		return -1, err
	}
	syscall.CloseOnExec(curFD)
	for _, part := range parts {
		var nextFD int
		if create {
			nextFD, err = mkdirAtAndOpen(curFD, part, mode)
		} else {
			nextFD, err = openDirNoFollowAt(curFD, part)
		}
		_ = syscall.Close(curFD)
		if err != nil {
			return -1, err
		}
		curFD = nextFD
	}
	return curFD, nil
}

func checkDirChainNoFollowAt(rootFD int, parts []string) error {
	curFD, err := syscall.Dup(rootFD)
	if err != nil {
		return err
	}
	syscall.CloseOnExec(curFD)
	for _, part := range parts {
		nextFD, err := openDirNoFollowAt(curFD, part)
		_ = syscall.Close(curFD)
		if err != nil {
			if errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		curFD = nextFD
	}
	_ = syscall.Close(curFD)
	return nil
}

func pidfdOpen(pid int) (int, error) {
	r1, _, errno := syscall.Syscall(sysPidfdOpen, uintptr(pid), 0, 0)
	if errno != 0 {
		return -1, errno
	}
	return int(r1), nil
}

func pidfdSendSignal(pidfd int, sig syscall.Signal) error {
	_, _, errno := syscall.Syscall6(sysPidfdSendSignal, uintptr(pidfd), uintptr(sig), 0, 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
