package dbhealer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Round 3 P1 #3: FAT32/exFAT/FUSE mounts without quiet reject chmod with EPERM/EOPNOTSUPP/ENOTSUP/ENOSYS.
// Both writeDropboxCursor (now also calling tmp.Sync() before Close) and rebuildReserveFile must
// ignore unsupported chmod errors while propagating real I/O errors like EIO.
func TestR3_FATChmodErrorsIgnoredInDropboxCursorAndReserveRebuild(t *testing.T) {
	ignoredErrs := []struct {
		name  string
		errno syscall.Errno
	}{
		{"EPERM", syscall.EPERM},
		{"EOPNOTSUPP", syscall.EOPNOTSUPP},
		{"ENOTSUP", syscall.ENOTSUP},
		{"ENOSYS", syscall.ENOSYS},
	}

	oldDropboxChmod := dropboxChmodFile
	oldReserveChmod := reserveChmod
	t.Cleanup(func() {
		dropboxChmodFile = oldDropboxChmod
		reserveChmod = oldReserveChmod
	})

	for _, tc := range ignoredErrs {
		t.Run("dropbox_cursor_"+tc.name, func(t *testing.T) {
			mount := t.TempDir()
			dbDir := filepath.Join(mount, "Engine Library", "Database2")
			if err := os.MkdirAll(dbDir, 0o755); err != nil {
				t.Fatal(err)
			}
			dropboxChmodFile = func(f *os.File, _ os.FileMode) error {
				return &os.PathError{Op: "chmod", Path: f.Name(), Err: tc.errno}
			}
			writeDropboxCursor(mount, "lib-uuid-123", 99)
			gotID, ok := readDropboxCursor(mount, "lib-uuid-123")
			if !ok || gotID != 99 {
				t.Fatalf("readDropboxCursor after %s = (%d, %v), want (99, true)", tc.name, gotID, ok)
			}
		})

		t.Run("reserve_rebuild_"+tc.name, func(t *testing.T) {
			path := reserve12Library(t)
			reserveChmod = func(p string, _ os.FileMode) error {
				return &os.PathError{Op: "chmod", Path: p, Err: tc.errno}
			}
			fixed, err := NormalizeReserve(path)
			if err != nil || !fixed {
				t.Fatalf("NormalizeReserve after %s = (%v, %v), want (true, nil)", tc.name, fixed, err)
			}
			r, ok, err := readReserveHeaderIsolated(context.Background(), path)
			if err != nil || !ok || r != 0 {
				t.Fatalf("readReserveHeaderIsolated after %s = (%d, %v, %v), want (0, true, nil)", tc.name, r, ok, err)
			}
		})
	}

	t.Run("real_EIO_not_swallowed", func(t *testing.T) {
		mount := t.TempDir()
		dbDir := filepath.Join(mount, "Engine Library", "Database2")
		if err := os.MkdirAll(dbDir, 0o755); err != nil {
			t.Fatal(err)
		}
		dropboxChmodFile = func(f *os.File, _ os.FileMode) error {
			return &os.PathError{Op: "chmod", Path: f.Name(), Err: syscall.EIO}
		}
		writeDropboxCursor(mount, "lib-uuid-eio", 55)
		if _, ok := readDropboxCursor(mount, "lib-uuid-eio"); ok {
			t.Fatal("writeDropboxCursor should not publish cursor on EIO")
		}
		entries, err := os.ReadDir(dbDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("writeDropboxCursor leaked temp files on EIO: %v", entries)
		}

		path := reserve12Library(t)
		reserveChmod = func(p string, _ os.FileMode) error {
			return &os.PathError{Op: "chmod", Path: p, Err: syscall.EIO}
		}
		fixed, err := NormalizeReserve(path)
		if fixed || !errors.Is(err, syscall.EIO) {
			t.Fatalf("NormalizeReserve on EIO = (%v, %v), want (false, EIO)", fixed, err)
		}
		if _, statErr := os.Stat(path + ".reserve-rebuild"); !os.IsNotExist(statErr) {
			t.Fatalf("NormalizeReserve leaked .reserve-rebuild on EIO: %v", statErr)
		}
	})
}

// Round 3 P2 #5: writeArtworkFileAtomic must use os.CreateTemp (immune to predictable dst+".tmp"
// symlinks/collisions), sync before rename, and clean up temp files on error.
func TestR3_WriteArtworkFileAtomicCreateTempAndSync(t *testing.T) {
	artDir := filepath.Join(t.TempDir(), "Artwork")
	if err := os.MkdirAll(artDir, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(victim, []byte("untouched"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Plant a symlink at the old predictable dst+".tmp" path.
	if err := os.Symlink(victim, filepath.Join(artDir, "cover.jpg.tmp")); err != nil {
		t.Fatal(err)
	}

	payload := []byte("\xff\xd8\xff\xe0test-jpeg-data\xff\xd9")
	if err := writeArtworkFileAtomic(artDir, "cover.jpg", payload); err != nil {
		t.Fatalf("writeArtworkFileAtomic failed with symlink at cover.jpg.tmp: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(artDir, "cover.jpg"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("cover.jpg content = (%q, %v), want %q", got, err, payload)
	}
	victimBytes, err := os.ReadFile(victim)
	if err != nil || string(victimBytes) != "untouched" {
		t.Fatalf("symlink target was modified: %q err=%v", victimBytes, err)
	}

	// Destination symlink must still be rejected without leaking temp files.
	if err := os.Symlink(victim, filepath.Join(artDir, "sym.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := writeArtworkFileAtomic(artDir, "sym.jpg", payload); err == nil {
		t.Fatal("expected error writing to symlink destination")
	}

	entries, err := os.ReadDir(artDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".art-") {
			t.Fatalf("leaked temp artwork file: %s", e.Name())
		}
	}
}

func TestR3_ConcurrentArtworkWritersPublishWholeFiles(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "cover.jpg.tmp")
	if err := os.WriteFile(legacy, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	const writers = 8
	start := make(chan struct{})
	done := make(chan error, writers)
	var images [writers][]byte
	for i := range images {
		images[i] = bytes.Repeat([]byte{byte(i + 1)}, 8192+i)
		go func(data []byte) {
			<-start
			done <- writeArtworkFileAtomic(dir, "cover.jpg", data)
		}(images[i])
	}
	close(start)
	for range writers {
		if err := <-done; err != nil {
			t.Errorf("concurrent artwork write: %v", err)
		}
	}
	got, err := os.ReadFile(filepath.Join(dir, "cover.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	whole := false
	for _, image := range images {
		if bytes.Equal(got, image) {
			whole = true
			break
		}
	}
	if !whole {
		t.Fatal("published artwork is not a complete input")
	}
	if original, err := os.ReadFile(legacy); err != nil || string(original) != "unrelated" {
		t.Fatalf("legacy name overwritten: %q, %v", original, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("unexpected artwork files: %v, %v", entries, err)
	}
}
