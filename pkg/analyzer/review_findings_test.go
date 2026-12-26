package analyzer

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type deadlineTicker struct{ end time.Time }

func (d deadlineTicker) Tick() error {
	if time.Now().After(d.end) {
		return errors.New("deadline passed")
	}
	return nil
}

func TestStalledHelperIsInterruptedByTicker(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "avdec-stall.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf 'EXAD\\104\\254\\0\\0\\1\\0\\0\\0\\20\\0\\0\\0aac\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0'\nexec sleep 313\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", helper)
	path := filepath.Join(dir, "stall.m4a")
	if err := os.WriteFile(path, []byte("\x00\x00\x00\x18ftypM4A "), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, _, err := AnalyzeLocalFile(path, Options{Ticker: deadlineTicker{end: time.Now().Add(time.Second)}})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "deadline passed") {
			t.Fatalf("helper returned after %v with wrong error: %v", time.Since(start), err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stalled helper was not interrupted")
	}
}

type pausingTicker struct{}

func (pausingTicker) Tick() error {
	time.Sleep(20 * time.Millisecond)
	return nil
}

func TestHelperReadHonorsTickerBackpressure(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "avdec-progress.sh")
	script := "#!/bin/sh\nprintf 'EXAD\\104\\254\\0\\0\\1\\0\\0\\0\\20\\0\\0\\0aac\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0\\0'\ndd if=/dev/zero bs=1024 count=1024 2>/dev/null\n"
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", helper)
	stream, err := OpenAVDecFramed(filepath.Join(dir, "audio.m4a"), 0, pausingTicker{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	buf := make([]float32, 16384)
	start := time.Now()
	for {
		n, rerr := stream.ReadMono(buf)
		if n == 0 && rerr != nil {
			break
		}
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			t.Fatal(rerr)
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
	}
	if elapsed := time.Since(start); elapsed < 300*time.Millisecond {
		t.Fatalf("ticker did not back-pressure helper reads: elapsed=%v", elapsed)
	}
}

func TestAppendMonoSamplesUsesBoundedGrowth(t *testing.T) {
	dst := make([]float32, 0, 1<<20)
	for i := 0; i < 32; i++ {
		dst = appendMonoSamples(dst, make([]float32, 1<<20))
	}
	if len(dst) != 32<<20 {
		t.Fatalf("len=%d, want %d", len(dst), 32<<20)
	}
	if cap(dst) > 36<<20 {
		t.Fatalf("cap=%d, bounded growth exceeded 1.125x target", cap(dst))
	}
}

func TestAIFFClaimedFrameCountDoesNotPreallocateWholeHeader(t *testing.T) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := decodeAIFFData(bytes.NewReader(make([]byte, 2)), 1<<30, "NONE", 1, 16, 44100, MaxDecodedSamples)
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "truncated AIFF") {
		t.Fatalf("decodeAIFFData error=%v, want truncated data", err)
	}
	if after.TotalAlloc-before.TotalAlloc > 16<<20 {
		t.Fatalf("claimed frame count allocated %d bytes before truncation", after.TotalAlloc-before.TotalAlloc)
	}
}
