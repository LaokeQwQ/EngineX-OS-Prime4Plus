package compat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanRelativeRejectsUnsafeNames(t *testing.T) {
	for _, input := range []string{"../secret", "a/../../secret", `..\\secret`, "a\x00b", "/", "C:/secret"} {
		if got, err := CleanRelative(input); err == nil {
			t.Errorf("CleanRelative(%q) accepted as %q", input, got)
		}
	}
	if got, err := CleanRelative(`/PIONEER/USBANLZ/file.DAT`); err != nil || got != "PIONEER/USBANLZ/file.DAT" {
		t.Fatalf("valid volume path: got %q err=%v", got, err)
	}
}

func TestResolverRejectsEscapingSymlinkAndNUL(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "Music", "track.mp3")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "Music", "escape.mp3")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r, err := NewResolver(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"../outside.mp3", "Music/escape.mp3", "Music/\x00track.mp3"} {
		if _, err := r.Resolve(input); err == nil {
			t.Errorf("Resolve(%q) unexpectedly succeeded", input)
		}
	}
	if got, err := r.ResolveContext(context.Background(), "Music/TRACK.MP3"); err != nil || filepath.Base(got) != "track.mp3" {
		t.Fatalf("case-insensitive in-volume path: got %q err=%v", got, err)
	}
}

func TestSafeOutputDirRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := SafeOutputDir(root, "out/new"); err == nil {
		t.Fatal("SafeOutputDir followed a symlink")
	}
	if _, err := SafeOutputDir(root, "../escape"); err == nil {
		t.Fatal("SafeOutputDir accepted traversal")
	}
}

func TestResolverCancellation(t *testing.T) {
	r, err := NewResolver(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.ResolveContext(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func FuzzCleanRelative(f *testing.F) {
	for _, seed := range []string{"PIONEER/USBANLZ/a.DAT", "../x", "a\\b", "a\x00b", "bplist00"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) { _, _ = CleanRelative(input) })
}
