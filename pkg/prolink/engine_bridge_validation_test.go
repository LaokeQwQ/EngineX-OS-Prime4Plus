package prolink

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestBuildPDBRejectsInvalidAudioMetadata(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*rekordbox.Track)
	}{
		{"bpm", func(t *rekordbox.Track) { t.BPM = 1001 }},
		{"legacy_bpm_sentinel", func(t *rekordbox.Track) { t.BPM = float64(uint32(0xffffffff)) / 100 }},
		{"nan_bpm", func(t *rekordbox.Track) { t.BPM = math.NaN() }},
		{"duration", func(t *rekordbox.Track) { t.Duration = 1e7 + 1 }},
		{"sample_rate", func(t *rekordbox.Track) { t.SampleRate = 768001 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			track := rekordbox.Track{ID: 1, Path: "/Music/test.wav", BPM: 120, Duration: 180, SampleRate: 48000}
			tc.set(&track)
			data, err := buildPDB([]rekordbox.Track{track}, nil)
			if err == nil || !strings.Contains(err.Error(), "invalid audio metadata") || data != nil {
				t.Fatalf("expected export validation error and no PDB, got %v (%d bytes)", err, len(data))
			}
		})
	}
	if _, err := buildPDB([]rekordbox.Track{{ID: 1, Path: "/Music/test.wav"}}, nil); err != nil {
		t.Fatalf("zero/unknown metadata must remain valid: %v", err)
	}
}

func TestWriteEngineExportFileToleratesFATChmodErrors(t *testing.T) {
	origChmod := engineExportChmod
	t.Cleanup(func() { engineExportChmod = origChmod })

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"EPERM", syscall.EPERM},
		{"EOPNOTSUPP", syscall.EOPNOTSUPP},
		{"ENOTSUP", syscall.ENOTSUP},
		{"ENOSYS", syscall.ENOSYS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engineExportChmod = func(f *os.File, _ os.FileMode) error {
				return &os.PathError{Op: "chmod", Path: f.Name(), Err: tc.err}
			}
			dir := t.TempDir()
			outPath := filepath.Join(dir, "export.pdb")
			payload := []byte("PIONEER-PDB-BYTES-" + tc.name)
			if err := writeEngineExportFile(outPath, payload, 0o644); err != nil {
				t.Fatalf("writeEngineExportFile failed on FAT chmod %s: %v", tc.name, err)
			}
			got, err := os.ReadFile(outPath)
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("written content = %q err=%v, want %q", got, err, payload)
			}
			if left, _ := filepath.Glob(filepath.Join(dir, ".enginex-*")); len(left) != 0 {
				t.Fatalf("temp files left behind: %v", left)
			}
		})
	}

	t.Run("unexpected_chmod_error_fails_closed", func(t *testing.T) {
		engineExportChmod = func(f *os.File, _ os.FileMode) error {
			return &os.PathError{Op: "chmod", Path: f.Name(), Err: syscall.EIO}
		}
		dir := t.TempDir()
		outPath := filepath.Join(dir, "export.pdb")
		err := writeEngineExportFile(outPath, []byte("should-not-commit"), 0o644)
		if !errors.Is(err, syscall.EIO) {
			t.Fatalf("expected EIO error, got %v", err)
		}
		if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
			t.Fatalf("destination file should not exist on chmod EIO: %v", statErr)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, ".enginex-*")); len(left) != 0 {
			t.Fatalf("temp files left behind on error: %v", left)
		}
	})
}
