package mods

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInstallArchiveRejectsOversizedManifestWithoutOrphan(t *testing.T) {
	base := t.TempDir()
	mgr := NewManager("", filepath.Join(base, "ui"))
	mgr.runScript = func(Mod, string) error { return nil }

	// Manifest > 64 KiB (maxManifestBytes) must be rejected by InstallArchive before rename.
	pad := strings.Repeat("a", maxManifestBytes+1024)
	bigManifest := `{"id":"big-man","version":"1.0.0","description":"` + pad + `","script":"run.sh"}`
	archive := testArchive(t, map[string]string{
		"mod.json": bigManifest,
		"run.sh":   "exit 0",
	}, "")
	if _, err := mgr.InstallArchive(bytes.NewReader(archive)); err == nil {
		t.Fatal("InstallArchive accepted >64 KiB manifest")
	}
	if _, err := os.Stat(filepath.Join(base, "mods", "big-man")); !os.IsNotExist(err) {
		t.Fatalf("oversized manifest left orphaned directory: %v", err)
	}
}

func TestInstallArchiveAcceptsAbsoluteNamedPaxGlobalHeader(t *testing.T) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	// Standard POSIX/GNU PAX global headers can have empty or absolute paths.
	if err := tw.WriteHeader(&tar.Header{Name: "/tmp/GlobalHead.0.1", Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "ok"}}); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"pax-abs","version":"1.0.0","script":"run.sh"}`
	_ = tw.WriteHeader(&tar.Header{Name: "mod.json", Mode: 0644, Size: int64(len(body))})
	_, _ = tw.Write([]byte(body))
	_ = tw.WriteHeader(&tar.Header{Name: "run.sh", Mode: 0644, Size: 6})
	_, _ = tw.Write([]byte("exit 0"))
	tw.Close()
	gz.Close()

	mgr := NewManager("", filepath.Join(t.TempDir(), "ui"))
	mgr.runScript = func(Mod, string) error { return nil }
	mod, err := mgr.InstallArchive(&b)
	if err != nil || mod.ID != "pax-abs" {
		t.Fatalf("InstallArchive rejected PAX global header: mod=%+v err=%v", mod, err)
	}
}

func TestCopyFileRejectsSymlinkFIFOAndOversized(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.qml")

	// Symlink
	target := filepath.Join(dir, "real.qml")
	_ = os.WriteFile(target, []byte("Item {}\n"), 0644)
	link := filepath.Join(dir, "link.qml")
	if err := os.Symlink(target, link); err == nil {
		if err := copyFile(link, dst); err == nil {
			t.Fatal("copyFile followed symlink")
		}
	}

	// FIFO must fail immediately without blocking
	fifo := filepath.Join(dir, "pipe.qml")
	if err := syscall.Mkfifo(fifo, 0644); err == nil {
		done := make(chan error, 1)
		go func() { done <- copyFile(fifo, dst) }()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("copyFile accepted FIFO")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("copyFile blocked on FIFO")
		}
	}

	// Oversized (> 512 KiB)
	big := filepath.Join(dir, "big.qml")
	_ = os.WriteFile(big, bytes.Repeat([]byte("a"), maxOverlayCopyBytes+1), 0644)
	if err := copyFile(big, dst); err == nil {
		t.Fatal("copyFile accepted >512 KiB file")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("failed copyFile left destination behind: %v", err)
	}
}

func TestUpgradeDoesNotStartPerModQuarantinedMod(t *testing.T) {
	base := t.TempDir()
	mgr := NewManager("", filepath.Join(base, "ui"))
	var actions []string
	mgr.runScript = func(mod Mod, action string) error {
		actions = append(actions, mod.Version+":"+action)
		return nil
	}
	pkg := func(ver string) []byte {
		return testArchive(t, map[string]string{
			"mod.json": `{"id":"qmod","version":"` + ver + `","script":"start.sh"}`,
			"start.sh": "exit 0",
		}, "")
	}
	if _, err := mgr.InstallArchive(bytes.NewReader(pkg("1.0.0"))); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetModEnabled("qmod", true); err != nil {
		t.Fatal(err)
	}
	// Mark per-mod quarantined in state without global safe-mode quarantine.
	mgr.mu.Lock()
	st := mgr.loadStateLocked()
	ms := st.Mods["qmod"]
	ms.Quarantined = true
	st.Mods["qmod"] = ms
	if err := mgr.saveStateLocked(st); err != nil {
		mgr.mu.Unlock()
		t.Fatal(err)
	}
	mgr.mu.Unlock()

	actions = nil
	mod, err := mgr.InstallArchive(bytes.NewReader(pkg("1.1.0")))
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	if !mod.Quarantined {
		t.Fatalf("upgraded mod lost quarantine flag: %+v", mod)
	}
	for _, act := range actions {
		if strings.HasSuffix(act, ":start") {
			t.Fatalf("upgrade started per-mod quarantined mod: actions=%v", actions)
		}
	}
}

func TestModDigestDetectsContentChangeWithSameSizeAndMtime(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "start.sh")
	fixedTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := os.WriteFile(file, []byte("echo AAA\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}
	d1, err := modDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Replace content with identical length and restore exact same mtime; ctime/inode changes.
	time.Sleep(15 * time.Millisecond)
	if err := os.WriteFile(file, []byte("echo BBB\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}
	d2, err := modDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d1 == d2 {
		t.Fatalf("modDigest returned stale cached digest %s after same-size same-mtime rewrite", d1)
	}
}

func TestAtomicOverlaySwapPreservesDirectoryAndReplacesContents(t *testing.T) {
	mediaRoot := t.TempDir()
	uiDir := t.TempDir()
	modsDir := filepath.Join(mediaRoot, "USB", "mods")
	createTestMod(t, modsDir, "mod-swap", "Skins/Swap.qml", "Item { Text { text: \"V1\" } }\n")

	mgr := NewManager(mediaRoot, uiDir)
	if err := mgr.SetModEnabled("mod-swap", true); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	overlayFile := filepath.Join(uiDir, "mods-overlay", "Skins", "Swap.qml")
	if b, err := os.ReadFile(overlayFile); err != nil || !strings.Contains(string(b), "V1") {
		t.Fatalf("first apply: %q %v", b, err)
	}

	// Update mod and re-enable (removable content changed), then re-apply overlay.
	createTestMod(t, modsDir, "mod-swap", "Skins/Swap.qml", "Item { Text { text: \"V2\" } }\n")
	if err := mgr.SetModEnabled("mod-swap", true); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(overlayFile); err != nil || !strings.Contains(string(b), "V2") {
		t.Fatalf("second apply: %q %v", b, err)
	}
	// Ensure no leftover staging directories remain.
	entries, _ := os.ReadDir(uiDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".mods-overlay-stage-") {
			t.Fatalf("staging directory left behind: %s", e.Name())
		}
	}
}

func TestLifecycleScriptStaysOffCPU0(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.NumCPU() < 2 {
		t.Skip("needs linux with >= 2 CPUs")
	}
	base := t.TempDir()
	mgr := NewManager("", filepath.Join(base, "ui"))
	archive := testArchive(t, map[string]string{
		"mod.json": `{"id":"cpu-check","version":"1.0.0","script":"run.sh"}`,
		"run.sh":   `grep '^Cpus_allowed_list:' /proc/self/status > "$ENGINEX_MOD_DIR/cpus.txt"`,
	}, "")
	mod, err := mgr.InstallArchive(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetModEnabled(mod.ID, true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(mod.Dir, "cpus.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// If taskset is installed and allowed, CPU0 should not be in the allowed list.
	if _, err := os.Stat("/usr/bin/taskset"); err == nil {
		val := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "Cpus_allowed_list:"))
		if val == "0" || strings.HasPrefix(val, "0-") || strings.HasPrefix(val, "0,") {
			t.Fatalf("mod script allowed on CPU0: %q", string(b))
		}
	}
}
