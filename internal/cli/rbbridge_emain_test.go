package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemountSeesHeldAudioOnEMain(t *testing.T) {
	old := procDir
	procDir = t.TempDir()
	defer func() { procDir = old }()
	pid := filepath.Join(procDir, "99")
	if err := os.MkdirAll(filepath.Join(pid, "fd"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pid, "comm"), []byte("EMain\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pid, "cmdline"), []byte("/usr/Engine/Engine\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	mount := t.TempDir()
	if err := os.Symlink(filepath.Join(mount, "cued.flac"), filepath.Join(pid, "fd", "8")); err != nil {
		t.Fatal(err)
	}
	if !deckHolds(mount) {
		t.Fatal("held audio was invisible to remount")
	}
}
