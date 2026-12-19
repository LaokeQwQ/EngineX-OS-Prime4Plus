package analyzer

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// TestRealHelperDecodesEveryFormat runs the real enginex-avdec (and so the stock libav of an Engine
// OS image) end to end through AnalyzeLocalFile. It needs ffmpeg to make the fixtures and the helper
// to read them, so it is skipped unless both are there:
//
//	ENGINEX_AVDEC=<enginex-avdec, or a script that runs it inside an Engine OS rootfs> \
//	ENGINEX_REAL_AVDEC_DIR=<a scratch directory the helper can also see> \
//	go test -run TestRealHelperDecodesEveryFormat ./pkg/analyzer/
//
// Each fixture is the 120 BPM, 8 s test song in one format; the analysis must read it back as such.
func TestRealHelperDecodesEveryFormat(t *testing.T) {
	dir := os.Getenv("ENGINEX_REAL_AVDEC_DIR")
	ffmpeg, ferr := exec.LookPath("ffmpeg")
	if dir == "" || os.Getenv("ENGINEX_AVDEC") == "" || FindAVDecBinary() == "" || ferr != nil {
		t.Skip("set ENGINEX_AVDEC and ENGINEX_REAL_AVDEC_DIR, and have ffmpeg, to run the real-helper check")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "source.wav")
	if err := os.WriteFile(src, testaudio.WAV(testaudio.Song(8)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		file   string
		format string // what the analysis reports; "" accepts any
		args   []string
	}{
		{"song.wav", "wav", []string{"-c:a", "pcm_s16le"}},
		{"song24.wav", "wav", []string{"-c:a", "pcm_s24le"}},
		{"songf32.wav", "wav", []string{"-c:a", "pcm_f32le"}},
		{"song.flac", "flac", []string{"-c:a", "flac"}},
		{"song.mp3", "mp3", []string{"-c:a", "libmp3lame", "-b:a", "192k"}},
		{"song.ogg", "ogg", []string{"-c:a", "libvorbis"}},
		{"song.opus", "ogg", []string{"-c:a", "libopus"}},
		{"song.aiff", "aiff", []string{"-c:a", "pcm_s16be"}},
		{"SONG24.AIF", "aiff", []string{"-c:a", "pcm_s24be", "-f", "aiff"}},
		{"mac.aifc", "aiff", []string{"-c:a", "pcm_s16le", "-f", "aiff"}},
		{"ima4.aifc", "", []string{"-c:a", "adpcm_ima_qt", "-f", "aiff"}},
		{"song.m4a", "aac", []string{"-c:a", "aac", "-b:a", "192k"}},
		{"UPPER.M4A", "aac", []string{"-c:a", "aac", "-b:a", "192k"}},
		{"video.mp4", "aac", []string{"-c:a", "aac", "-b:a", "192k", "-f", "mp4"}},
		{"raw.aac", "aac", []string{"-c:a", "aac", "-b:a", "192k", "-f", "adts"}},
		{"lossless.m4a", "alac", []string{"-c:a", "alac"}},
		{"lossless.alac", "alac", []string{"-c:a", "alac", "-f", "ipod"}},
	} {
		t.Run(c.file, func(t *testing.T) {
			out := filepath.Join(dir, c.file)
			args := append(append([]string{"-v", "error", "-y", "-i", src}, c.args...), out)
			if b, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
				t.Skipf("ffmpeg cannot make %s: %v %s", c.file, err, b)
			}
			a, res, err := AnalyzeLocalFile(out, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if c.format != "" && a.Format != c.format {
				t.Errorf("decoded as %q, want %q", a.Format, c.format)
			}
			if math.Abs(res.BPM-120) > 4 || res.Duration < 7.85 || res.Duration > 8.25 || len(res.Beatgrid) < 2 {
				t.Errorf("analysis: %.2f BPM, %.3f s, %d markers; want 120 BPM and about 8 s", res.BPM, res.Duration, len(res.Beatgrid))
			}
		})
	}
}
