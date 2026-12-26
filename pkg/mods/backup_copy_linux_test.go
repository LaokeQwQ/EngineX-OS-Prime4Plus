package mods

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
)

// Exercise the actual copy, including its write failure, using only files in
// t.TempDir. Run the file-size limit and SIGXFSZ disposition in a subprocess:
// unrelated tests (and the go test driver) must never observe these changes.
func TestIssue401BackupCopyInterrupted(t *testing.T) {
	const child = "ENGINEX_TEST_BACKUP_COPY_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestIssue401BackupCopyInterrupted$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		t.Logf("isolated backup fixture:\n%s", out)
		if err != nil {
			t.Fatalf("child: %v", err)
		}
		return
	}

	media, ui, active := t.TempDir(), t.TempDir(), t.TempDir()
	const relative = "Skins/One.qml"
	const mod = "Item {}\n"
	base := bytes.Repeat([]byte("// base\n"), 512)
	createTestMod(t, filepath.Join(media, "DRIVE", "mods"), "mod-one", relative, mod)
	dst, bak := filepath.Join(active, relative), filepath.Join(active, modsBackupDir, relative)
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, base, 0644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(media, ui)
	if err := m.SetModEnabled("mod-one", true); err != nil {
		t.Fatal(err)
	}

	var original syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &original); err != nil {
		t.Fatal(err)
	}
	limit := original
	limit.Cur = 1024
	signal.Ignore(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	copyErr := m.ApplyActiveOverlay(active)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &original); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(copyErr, syscall.EFBIG) {
		t.Fatalf("first apply: got %v, want EFBIG", copyErr)
	}
	contents := func(path string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: size=%d, expected %d bytes matching fixture (%v)", filepath.Base(path), len(got), len(want), err)
		}
	}
	contents(dst, base)
	if _, err := os.Lstat(bak); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("partial backup published: Lstat=%v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(bak))
	if err != nil || len(entries) != 0 {
		t.Errorf("failed backup should leave an empty staging directory: entries=%v err=%v", entries, err)
	}
	for range 2 {
		if err := m.ApplyActiveOverlay(active); err != nil {
			t.Fatal(err)
		}
		contents(dst, []byte(mod))
		contents(bak, base)
	}
	if err := m.SetModEnabled("mod-one", false); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyActiveOverlay(active); err != nil {
		t.Fatal(err)
	}
	contents(dst, base)
	t.Logf("fault=%v, baseline=%d bytes, applied twice and disabled", copyErr, len(base))
}
