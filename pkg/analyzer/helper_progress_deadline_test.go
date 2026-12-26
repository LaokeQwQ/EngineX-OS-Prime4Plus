package analyzer

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// clockTicker is an older Tick-only caller (no Context method) whose deadline is a wall-clock time.
type clockTicker struct{ deadline time.Time }

func (c clockTicker) Tick() error {
	if time.Now().After(c.deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// #11 (3): a helper that keeps making progress (2048 bytes every 50 ms) finished every pipe read inside the 250 ms
// poll timeout, and each read started a fresh timeout, so a Tick-only caller was never asked again until the
// 16384-frame ReadMono had filled: about 1.6 s against a 300 ms deadline, then PCM with no error. The next poll time
// is now kept across reads and checked after successful reads too.
func TestTickOnlyDeadlineHoldsWhileHelperMakesProgress(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "song.m4a", []byte("\x00\x00\x00\x18ftypM4A "))
	hdr := writeFakeEXADPayload(t, dir, "hdr.bin", 44100, 0)
	t.Setenv("ENGINEX_AVDEC", helperScript(t, filepath.Join(dir, "avdec"),
		"cat \""+hdr+"\"\ni=0\nwhile [ $i -lt 200 ]; do head -c 2048 /dev/zero; /bin/sleep 0.05; i=$((i+1)); done\nexit 0"))
	ticker := &clockTicker{deadline: time.Now().Add(time.Hour)}
	s, err := OpenStream(path, ticker)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	buf := make([]float32, 16384)
	start := time.Now()
	ticker.deadline = start.Add(300 * time.Millisecond)
	n, err := s.ReadMono(buf)
	d := time.Since(start)
	t.Logf("Tick-only caller, helper writing 2048 bytes every 50 ms: elapsed=%v frames=%d err=%v", d, n, err)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ReadMono returned %d frames with err=%v after %v: the 300 ms deadline was not enforced", n, err, d)
	}
	// One poll interval (250 ms) after the deadline at most, plus slack for -race and a loaded host.
	if d > 300*time.Millisecond+helperPollInterval+400*time.Millisecond {
		t.Fatalf("deadline error after %v, want near 300 ms", d)
	}
}
