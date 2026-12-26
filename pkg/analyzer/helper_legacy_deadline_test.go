package analyzer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// markerTicker is an older Tick-only caller (no Context method). Its deadline passes the moment
// the helper creates the marker file, which the helper does just before it writes its PCM. That
// puts the deadline between two of the decoder's polls on every run, without timing guesses.
type markerTicker struct{ path string }

func (m markerTicker) Tick() error {
	if _, err := os.Stat(m.path); err == nil {
		return context.DeadlineExceeded
	}
	return nil
}

// #7 P2: with only a Tick function, the last read and the helper's exit can both finish between
// two polls after the caller's deadline. Complete PCM that arrives after the deadline is a deadline
// error, not a successful decode, on both the whole-file and the streaming path.
func TestTickOnlyHelperSuccessAfterDeadline(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "DecodeLocalFile"
		if stream {
			name = "OpenStream"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeFile(t, dir, "song.m4a", []byte("\x00\x00\x00\x18ftypM4A "))
			payload := writeFakeEXADPayload(t, dir, "pcm.bin", 44100, 4410)
			expired := filepath.Join(dir, "deadline-passed")
			// Header first, so the first read starts before the deadline; then the deadline
			// passes and the whole PCM follows at once, well inside one 250 ms poll interval.
			t.Setenv("ENGINEX_AVDEC", helperScript(t, filepath.Join(dir, "avdec"),
				"head -c 32 \""+payload+"\"\n/bin/sleep 0.1\n: > \""+expired+"\"\ntail -c +33 \""+payload+"\"\nexit 0"))
			ticker := markerTicker{path: expired}
			start := time.Now()
			var frames int
			var err error
			if stream {
				var s MonoStream
				if s, err = OpenStream(path, ticker); err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				buf := make([]float32, 16384)
				for {
					n, rerr := s.ReadMono(buf)
					frames += n
					if rerr != nil {
						if !errors.Is(rerr, io.EOF) {
							err = rerr
						}
						break
					}
				}
			} else {
				var a *Audio
				a, err = DecodeLocalFile(path, ticker)
				if a != nil {
					frames = len(a.Samples)
				}
			}
			d := time.Since(start)
			t.Logf("Tick-only caller, PCM after the deadline: elapsed=%v frames=%d err=%v", d, frames, err)
			if fileMissing(expired) {
				t.Fatal("the helper never reached its PCM")
			}
			if err == nil || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("complete PCM after the deadline was accepted: frames=%d err=%v", frames, err)
			}
			if d > 3*time.Second {
				t.Fatalf("took %v", d)
			}
		})
	}
}
