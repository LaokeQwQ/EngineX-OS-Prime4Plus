package analyzer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func helperScript(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHelperEOFDeadline(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "song.m4a", []byte("\x00\x00\x00\x18ftypM4A "))
	fakeHelper(t, dir, "aac", 44100, []float32{0.25})
	// A complete, apparently successful PCM response is not a successful decode
	// until the helper has been reaped. The child exits on its own on broken builds.
	f, err := os.OpenFile(os.Getenv("ENGINEX_AVDEC"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("exec 1>&-\nexec sleep 0.7\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	a, err := DecodeLocalFile(path, resourceguard.NewThrottle(ctx, 0, 0))
	d := time.Since(start)
	t.Logf("80ms deadline at PCM EOF: elapsed=%v error=%v", d, err)
	if a != nil || !errors.Is(err, context.DeadlineExceeded) || d > 220*time.Millisecond {
		t.Fatalf("returned audio=%t in %v, err=%v", a != nil, d, err)
	}
}

func TestFFprobeSharesDecodeDeadline(t *testing.T) {
	for _, tc := range []struct {
		name, probe string
		decode      bool
	}{
		{"stalled-probe", "exec /bin/sleep 0.7", false},
		{"probe-then-stalled-decoder", "/bin/sleep 0.04\nprintf 'sample_rate=44100\\n'", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noHelper(t)
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			path := writeFile(t, dir, "song.m4a", []byte("\x00\x00\x00\x18ftypM4A "))
			probed, decoded := filepath.Join(dir, "probed"), filepath.Join(dir, "decoded")
			helperScript(t, filepath.Join(dir, "ffprobe"), ": > \""+probed+"\"\n"+tc.probe)
			helperScript(t, filepath.Join(dir, "ffmpeg"), ": > \""+decoded+"\"\nexec 1>&-\nexec /bin/sleep 0.7")
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			a, err := DecodeLocalFile(path, resourceguard.NewThrottle(ctx, 0, 0))
			d := time.Since(start)
			t.Logf("100ms shared deadline: elapsed=%v err=%v", d, err)
			if a != nil || !errors.Is(err, context.DeadlineExceeded) || d > 400*time.Millisecond {
				t.Fatalf("audio=%t elapsed=%v error=%v", a != nil, d, err)
			}
			if fileMissing(probed) || (!fileMissing(decoded)) != tc.decode {
				t.Fatalf("probe=%t decode=%t", !fileMissing(probed), !fileMissing(decoded))
			}
		})
	}
}

func TestHelperDeadlineWithInheritedStderr(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "song.m4a", []byte("\x00\x00\x00\x18ftypM4A "))
	payload := writeFakeEXADPayload(t, dir, "one.bin", 44100, 1)
	// The direct child exits but its finite descendant retains only stderr.
	// Reaping must neither block on that pipe nor turn the partial decode green.
	t.Setenv("ENGINEX_AVDEC", helperScript(t, filepath.Join(dir, "avdec"),
		"cat \""+payload+"\"\nexec 1>&-\nsleep 0.7 &\nexit 0"))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	s, err := OpenStream(path, resourceguard.NewThrottle(ctx, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n, err := s.ReadMono(make([]float32, 16))
	d := time.Since(start)
	t.Logf("inherited stderr: elapsed=%v err=%v", d, err)
	if n != 0 || !errors.Is(err, context.DeadlineExceeded) || d > 400*time.Millisecond {
		t.Fatalf("frames=%d elapsed=%v err=%v", n, d, err)
	}
	for range 2 {
		if err := s.Close(); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Close: %v", err)
		}
	}
}

func TestHelperCanceledHeaderDoesNotRetry(t *testing.T) {
	for _, open := range []bool{false, true} {
		name := "DecodeLocalFile"
		if open {
			name = "OpenStream"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeFile(t, dir, "song.m4a", []byte("\x00\x00\x00\x18ftypM4A "))
			t.Setenv("ENGINEX_AVDEC", helperScript(t, filepath.Join(dir, "avdec"), "exec /bin/sleep 0.7"))
			t.Setenv("PATH", dir)
			retried := filepath.Join(dir, "retried")
			helperScript(t, filepath.Join(dir, "ffmpeg"), ": > \""+retried+"\"")
			ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
			defer cancel()
			th := resourceguard.NewThrottle(ctx, 0, 0)
			var err error
			if open {
				var s MonoStream
				s, err = OpenStream(path, th)
				if s != nil {
					_ = s.Close()
				}
			} else {
				_, err = DecodeLocalFile(path, th)
			}
			if !errors.Is(err, context.DeadlineExceeded) || !fileMissing(retried) {
				t.Fatalf("error=%v, retried=%t", err, !fileMissing(retried))
			}
		})
	}
}
