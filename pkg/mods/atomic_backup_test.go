package mods

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Cleanup after a hard interruption is independent of an overlay manifest.
func TestModsOldBackupStagingCleanup401(t *testing.T) {
	active := t.TempDir()
	dir := filepath.Join(active, modsBackupDir, "Skins")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	aged := now.Add(-48 * time.Hour)
	touch := func(name string, when time.Time) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("fixture"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old := touch(".mods-backup-1.part", aged)
	recent := touch(".mods-backup-2.part", now)
	unrelated := touch(".mods-backup-not-a-temp.part", aged)
	backup := touch("base.qml", aged)
	busy := touch(".mods-backup-5.part", aged)
	locked, err := os.Open(busy)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	if err := syscall.Flock(int(locked.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), ".mods-backup-4.part")
	if err := os.WriteFile(outside, []byte("not a staging file"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(outside, aged, aged); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".mods-backup-3.part")); err != nil {
		t.Fatal(err)
	}
	if err := NewManager(t.TempDir(), t.TempDir()).ApplyActiveOverlay(active); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("aged orphan remains: %v", err)
	}
	for _, p := range []string{recent, unrelated, backup, busy, outside, filepath.Join(dir, ".mods-backup-3.part")} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("not an aged regular staging file, must remain: %s: %v", p, err)
		}
	}
}
