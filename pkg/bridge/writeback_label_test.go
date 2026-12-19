package bridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestR2_CleanWriteBackLeftoversUnderBracketMountLabelPrimeParity(t *testing.T) {
	parent := t.TempDir()
	mount := filepath.Join(parent, "[2026] DJ SET")
	dbDir := filepath.Join(mount, "Engine Library", "Database2")
	anlzDir := filepath.Join(mount, "PIONEER", "USBANLZ")
	for _, d := range []string{dbDir, anlzDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tmp1 := filepath.Join(anlzDir, ".enginex-12345.tmp")
	tmp2 := filepath.Join(anlzDir, ".bak-999.tmp")
	keep := filepath.Join(anlzDir, "ANLZ0000.DAT")
	for _, p := range []string{tmp1, tmp2, keep} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mark := filepath.Join(dbDir, writeBackMarkName)
	if err := os.WriteFile(mark, []byte("PIONEER/USBANLZ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed := CleanWriteBackLeftovers(mount)
	if removed != 2 {
		t.Fatalf("CleanWriteBackLeftovers under bracket mount removed %d files, want 2", removed)
	}
	for _, gone := range []string{tmp1, tmp2, mark} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, stat err=%v", gone, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("non-tmp file removed: %v", err)
	}
}
