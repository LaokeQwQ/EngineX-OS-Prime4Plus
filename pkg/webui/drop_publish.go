package webui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func renameDropNoReplace(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}

// Publish an already closed sibling temp; saveDrop always unlinks its old name.
// Both primitives create the target iff absent, including against other
// processes. A mutex + Lstat/Rename cannot provide that guarantee. Never expose
// an empty reservation/partial file to Engine's library scanner on old FAT.
func publishDrop(tmp, dir, name string, rename, link func(string, string) error) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		final := name
		if i > 1 {
			suffix := fmt.Sprintf(" (%d)%s", i, ext)
			final = portableAudioStem(stem, 255-len(suffix)) + suffix
		}
		path := filepath.Join(dir, final)
		err := rename(tmp, path)
		if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
			err = link(tmp, path)
			if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EXDEV) {
				return "", fmt.Errorf("drive cannot safely publish without replacing files: %w", err)
			}
		}
		if err == nil {
			return final, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("too many files with this name")
}
