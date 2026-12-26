package deemixclient

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func cacheFile(t *testing.T, dir, name string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	return path
}

func wantFiles(t *testing.T, there, gone []string) {
	t.Helper()
	for _, p := range there {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("removed: %s", p)
		}
	}
	for _, p := range gone {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("kept: %s", p)
		}
	}
}

// Engine loads an Offline Library or Stems file by its path: a cache file that
// another process has open must stay, not only one this process serves.
func TestTrimKeepsAFileAnotherProcessHoldsOpen(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("open files are read from /proc")
	}
	dir := t.TempDir()
	held := cacheFile(t, dir, "1.flac", time.Hour)
	other := cacheFile(t, dir, "2.flac", time.Hour)
	f, err := os.Open(held)
	if err != nil {
		t.Fatal(err)
	}
	reader := exec.Command("sleep", "30")
	reader.Stdin = f
	if err := reader.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Process.Kill(); _, _ = reader.Process.Wait() }()
	f.Close()
	(&Client{DownloadDir: dir, MaxCache: 1}).Trim()
	wantFiles(t, []string{held}, []string{other})
}

// A track loaded from the Offline Library is hard-linked under Offline/, a Stems
// source under Stems/. Removing the cache name frees nothing and drops the track
// from the Offline Library for good.
func TestTrimLeavesAFileAnotherFolderHolds(t *testing.T) {
	dir := t.TempDir()
	linked := cacheFile(t, dir, "1.flac", 3*time.Hour)
	plain := cacheFile(t, dir, "2.flac", time.Hour)
	if err := os.MkdirAll(filepath.Join(dir, "Offline", "deezer-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	prepared := filepath.Join(dir, "Offline", "deezer-1", "Artist - Title.flac")
	if err := os.Link(linked, prepared); err != nil {
		t.Fatal(err)
	}
	// No volume has this much free.
	(&Client{DownloadDir: dir, MaxCache: 1 << 30, MinFree: 1 << 62}).Trim()
	wantFiles(t, []string{linked, prepared}, []string{plain})
	// Nor does it use up the limit.
	plain = cacheFile(t, dir, "3.flac", time.Hour)
	(&Client{DownloadDir: dir, MaxCache: 150}).Trim()
	wantFiles(t, []string{linked, prepared, plain}, nil)
}

// LinkAs gives one file two cache names: it takes its space once, and goes as a whole.
func TestTrimCountsAFileWithTwoCacheNamesOnce(t *testing.T) {
	dir := t.TempDir()
	first := cacheFile(t, dir, "123.flac", 2*time.Hour)
	second := filepath.Join(dir, "soundcloud-77.flac")
	if err := os.Link(first, second); err != nil {
		t.Fatal(err)
	}
	newer := cacheFile(t, dir, "2.flac", time.Hour)
	(&Client{DownloadDir: dir, MaxCache: 200}).Trim()
	wantFiles(t, []string{first, second, newer}, nil)
	(&Client{DownloadDir: dir, MaxCache: 100}).Trim()
	wantFiles(t, []string{newer}, []string{first, second})
}
