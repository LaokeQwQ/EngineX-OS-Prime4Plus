//go:build linux

package webui

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// dropPageCache evicts one file's pages from the page cache, so the next read of it comes from the disk.
func dropPageCache(b *testing.B, path string) {
	f, err := os.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	if err := unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
		b.Fatal(err)
	}
}
