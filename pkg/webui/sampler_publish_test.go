package webui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSamplerFailedReplacementKeepsExistingPad(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "source.mp3"), filepath.Join(dir, "pad.wav")
	if err := os.WriteFile(src, []byte("mocked compressed track"), 0600); err != nil {
		t.Fatal(err)
	}
	const prev = "previous pad"
	if err := os.WriteFile(dst, []byte(prev), 0644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	defer SetSamplerRunner(nil)
	for _, failure := range []error{errors.New("interrupted"), nil} {
		SetSamplerRunner(func(_ context.Context, _ string, args ...string) ([]byte, error) {
			createSyntheticWav(t, args[len(args)-1], 44100, 1)
			return nil, failure
		})
		if err := s.sliceLoop(context.Background(), src, dst, 0, 100, 44100); err == nil {
			t.Fatal("failed or truncated decoder output accepted")
		}
		if got, err := os.ReadFile(dst); err != nil || string(got) != prev {
			t.Errorf("failed conversion (%v) destroyed previously assigned sample: %v", failure, err)
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
			t.Errorf("unexpected leftovers: %v %v", files, err)
		}
	}
}

func TestSamplerWriteProbePreservesExistingFiles(t *testing.T) {
	media := t.TempDir()
	dir := filepath.Join(media, "USB", "Samples from loops")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	prev := filepath.Join(dir, ".writable_test")
	if err := os.WriteFile(prev, []byte("in use"), 0644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{MediaRoot: media, StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	got := s.determineSampleOutputPath(filepath.Join(media, "USB", "song.wav"), 1, 1)
	if filepath.Dir(got) != dir {
		t.Fatal("writable media was not selected")
	}
	if b, err := os.ReadFile(prev); err != nil || string(b) != "in use" {
		t.Fatalf("write probe destroyed an existing file: %v", err)
	}
}
