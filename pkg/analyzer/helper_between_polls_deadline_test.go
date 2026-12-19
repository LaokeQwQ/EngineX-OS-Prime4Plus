package analyzer

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// #11: a complete buffer can arrive after the 250 ms poll but before the
// next one. The caller's old Tick-only deadline must still reject it instead
// of returning a late successful buffer.
func TestTickOnlyBetweenPollsRejectsLateCompleteBuffer(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "song.m4a", []byte("\x00\x00\x00\x18ftypM4A "))
	hdr := writeFakeEXADPayload(t, dir, "hdr.bin", 44100, 0)
	t.Setenv("ENGINEX_AVDEC", helperScript(t, filepath.Join(dir, "avdec"),
		"cat \""+hdr+"\"\n"+
			"i=0\n"+
			"while [ $i -lt 8 ]; do /usr/bin/head -c 8192 /dev/zero; /bin/sleep 0.05; i=$((i+1)); done\n"+
			"exit 0"))
	ticker := &clockTicker{deadline: time.Now().Add(time.Hour)}
	s, err := OpenStream(path, ticker)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now()
	ticker.deadline = start.Add(300 * time.Millisecond)
	n, err := s.ReadMono(make([]float32, 16384))
	d := time.Since(start)
	t.Logf("between polls: elapsed=%v frames=%d err=%v", d, n, err)
	if n != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ReadMono returned %d frames with err=%v after %v; want zero frames and the deadline error", n, err, d)
	}
	if d > 300*time.Millisecond+helperPollInterval+400*time.Millisecond {
		t.Fatalf("deadline error after %v, want near the 300 ms deadline", d)
	}
}
