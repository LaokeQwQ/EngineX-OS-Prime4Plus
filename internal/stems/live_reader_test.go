//go:build unix

package stems

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func hasNonSilentPCM(pcm []int16) bool {
	for _, s := range pcm {
		if s > 500 || s < -500 {
			return true
		}
	}
	return false
}

func makeFormatFixture(t *testing.T, ffmpegBin, dir, name string, codecArgs ...string) string {
	t.Helper()
	out := filepath.Join(dir, name)
	args := []string{
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=5",
		"-f", "lavfi", "-i", "sine=frequency=660:sample_rate=44100:duration=5",
		"-filter_complex", "[0:a][1:a]amerge=inputs=2[a]",
		"-map", "[a]",
		"-ar", "44100",
	}
	args = append(args, codecArgs...)
	args = append(args, out)
	cmd := exec.Command(ffmpegBin, args...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg generate %s: %v\n%s", name, err, b)
	}
	return out
}

func verifySliceReaderFormats(t *testing.T, opener func(context.Context, string) (AudioSliceReader, int64, int, int, error), paths map[string]string, expectWAVType bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for ext, path := range paths {
		t.Run(ext, func(t *testing.T) {
			reader, total, rate, ch, err := opener(ctx, path)
			if err != nil {
				t.Fatalf("open %s: %v", ext, err)
			}
			defer closeLiveReader(reader)
			if expectWAVType && ext == "wav" {
				if _, ok := reader.(*WAVSliceReader); !ok {
					t.Fatalf("expected WAV fast path *WAVSliceReader, got %T", reader)
				}
			}
			if rate != 44100 || ch != 2 || total < 4*int64(rate) {
				t.Fatalf("unexpected geometry for %s: total=%d rate=%d ch=%d", ext, total, rate, ch)
			}

			// 1. Start of track (sequential path)
			pcmStart, sr, gotCh, err := reader.ReadSlice(ctx, 0, int64(rate/2))
			if err != nil {
				t.Fatalf("read start %s: %v", ext, err)
			}
			if sr != rate || gotCh != ch || len(pcmStart) != (rate/2)*ch || !hasNonSilentPCM(pcmStart) {
				t.Fatalf("bad start slice for %s: len=%d sr=%d ch=%d silent=%v", ext, len(pcmStart), sr, gotCh, !hasNonSilentPCM(pcmStart))
			}

			// 2. Past 2*sr (seek path)
			seekFrame := int64(3 * rate)
			pcmMid, sr, gotCh, err := reader.ReadSlice(ctx, seekFrame, int64(rate))
			if err != nil {
				t.Fatalf("read mid %s: %v", ext, err)
			}
			if sr != rate || gotCh != ch || len(pcmMid) != rate*ch || !hasNonSilentPCM(pcmMid) {
				t.Fatalf("bad mid slice for %s: len=%d sr=%d ch=%d silent=%v", ext, len(pcmMid), sr, gotCh, !hasNonSilentPCM(pcmMid))
			}

			// 3. Tail of track (container duration overrun padding tolerance)
			tailCount := int64(rate / 4)
			pcmTail, sr, gotCh, err := reader.ReadSlice(ctx, total-tailCount, tailCount)
			if err != nil {
				t.Fatalf("read tail %s: %v", ext, err)
			}
			if sr != rate || gotCh != ch || int64(len(pcmTail)) != tailCount*int64(ch) || !hasNonSilentPCM(pcmTail) {
				t.Fatalf("bad tail slice for %s: len=%d sr=%d ch=%d silent=%v", ext, len(pcmTail), sr, gotCh, !hasNonSilentPCM(pcmTail))
			}
		})
	}
}

func TestMultiFormatSliceOpenerAcrossFormats(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in test environment")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed in test environment")
	}

	dir := t.TempDir()
	paths := map[string]string{
		"wav":  makeFormatFixture(t, ffmpegBin, dir, "tone.wav", "-c:a", "pcm_s16le"),
		"flac": makeFormatFixture(t, ffmpegBin, dir, "tone.flac", "-c:a", "flac"),
		"mp3":  makeFormatFixture(t, ffmpegBin, dir, "tone.mp3", "-c:a", "libmp3lame", "-b:a", "192k"),
		"m4a":  makeFormatFixture(t, ffmpegBin, dir, "tone.m4a", "-c:a", "aac", "-b:a", "192k"),
		"ogg":  makeFormatFixture(t, ffmpegBin, dir, "tone.ogg", "-c:a", "libvorbis", "-q:a", "4"),
		"aiff": makeFormatFixture(t, ffmpegBin, dir, "tone.aiff", "-c:a", "pcm_s16be"),
	}

	t.Run("ffmpeg_fallback", func(t *testing.T) {
		t.Setenv("ENGINEX_AVDEC", "")
		verifySliceReaderFormats(t, newMultiFormatSliceOpener(""), paths, true)
	})

	if avdec := os.Getenv("ENGINEX_AVDEC"); avdec != "" {
		t.Run("enginex_avdec", func(t *testing.T) {
			if err := exec.Command(avdec, "--check").Run(); err != nil {
				t.Fatalf("ENGINEX_AVDEC=%q failed --check: %v", avdec, err)
			}
			verifySliceReaderFormats(t, NewMultiFormatSliceOpener(avdec), paths, true)
		})
	}

	// Verify open-time inode check rejects replaced files.
	ctx := context.Background()
	swappable := filepath.Join(dir, "swap.flac")
	srcBytes, err := os.ReadFile(paths["flac"])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(swappable, srcBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	opener := newMultiFormatSliceOpener("")
	if avdec := os.Getenv("ENGINEX_AVDEC"); avdec != "" {
		opener = NewMultiFormatSliceOpener(avdec)
	}
	reader, _, rate, _, err := opener(ctx, swappable)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLiveReader(reader)
	tmp := swappable + ".new"
	if err := os.WriteFile(tmp, srcBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, swappable); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := reader.ReadSlice(ctx, 0, int64(rate/4)); err == nil {
		t.Fatal("expected ReadSlice to reject file whose identity changed after open")
	}
}
