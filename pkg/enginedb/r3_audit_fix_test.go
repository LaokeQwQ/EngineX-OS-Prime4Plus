package enginedb

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Round 3 P1 #3: FAT32/exFAT/FUSE mounts without quiet reject chmod with EPERM/EOPNOTSUPP/ENOTSUP/ENOSYS.
// Both writePending/QueuePending and writeRenamed must ignore those unsupported chmod errors while
// still failing on genuine I/O errors like EIO.
func TestR3_FATChmodErrorsIgnoredInPendingAndRGBOverview(t *testing.T) {
	ctx := context.Background()
	ignoredErrs := []struct {
		name  string
		errno syscall.Errno
	}{
		{"EPERM", syscall.EPERM},
		{"EOPNOTSUPP", syscall.EOPNOTSUPP},
		{"ENOTSUP", syscall.ENOTSUP},
		{"ENOSYS", syscall.ENOSYS},
	}

	oldPendingChmod := pendingChmod
	oldRGBChmod := rgbChmodFile
	t.Cleanup(func() {
		pendingChmod = oldPendingChmod
		rgbChmodFile = oldRGBChmod
	})

	for _, tc := range ignoredErrs {
		t.Run("pending_"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			dbDir := filepath.Join(root, "Engine Library", "Database2")
			if err := os.MkdirAll(dbDir, 0o755); err != nil {
				t.Fatal(err)
			}
			pendingChmod = func(path string, _ os.FileMode) error {
				return &os.PathError{Op: "chmod", Path: path, Err: tc.errno}
			}
			err := QueuePending(ctx, root, func(p *Pending) {
				p.TrackMetadata = append(p.TrackMetadata, PendingTrackMetadata{TrackID: 42, Genre: "Techno"})
			})
			if err != nil {
				t.Fatalf("QueuePending failed on FAT chmod %s: %v", tc.name, err)
			}
			got, err := readPending(pendingPath(root))
			if err != nil || len(got.TrackMetadata) != 1 || got.TrackMetadata[0].TrackID != 42 {
				t.Fatalf("readPending after %s = (%+v, %v)", tc.name, got, err)
			}
		})

		t.Run("rgb_writeRenamed_"+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			rgbChmodFile = func(f *os.File, _ os.FileMode) error {
				return &os.PathError{Op: "chmod", Path: f.Name(), Err: tc.errno}
			}
			payload := []byte("rgb-overview-payload-" + tc.name)
			if err := writeRenamed(dir, "10.rgb", payload); err != nil {
				t.Fatalf("writeRenamed failed on FAT chmod %s: %v", tc.name, err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "10.rgb"))
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("10.rgb content = (%q, %v), want %q", got, err, payload)
			}
		})
	}

	t.Run("real_EIO_not_swallowed", func(t *testing.T) {
		dir := t.TempDir()
		pendingChmod = func(path string, _ os.FileMode) error {
			return &os.PathError{Op: "chmod", Path: path, Err: syscall.EIO}
		}
		if err := writePending(filepath.Join(dir, PendingFile), Pending{}); !errors.Is(err, syscall.EIO) {
			t.Fatalf("writePending on EIO = %v, want EIO", err)
		}
		rgbChmodFile = func(f *os.File, _ os.FileMode) error {
			return &os.PathError{Op: "chmod", Path: f.Name(), Err: syscall.EIO}
		}
		if err := writeRenamed(dir, "11.rgb", []byte("x")); !errors.Is(err, syscall.EIO) {
			t.Fatalf("writeRenamed on EIO = %v, want EIO", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("leftover temp files after EIO: %v", entries)
		}
	})
}
