package webui

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// INTERFACE.md: with timeout_ms=0 the deadline is max(20s, duration*0.10 + 20s); a
// nonzero timeout_ms keeps its meaning. The production deadline has no global cap.
func TestAnalyzerDeadlineScalesWithDuration(t *testing.T) {
	for _, c := range []struct {
		dur  float64
		ms   int
		want time.Duration
	}{
		{0, 0, 20 * time.Second},
		{30, 0, 23 * time.Second},
		{180, 0, 38 * time.Second},
		{360, 0, 56 * time.Second},
		{1000, 0, 120 * time.Second},
		{7200, 0, 740 * time.Second},
		{-5, 0, 20 * time.Second},
		{360, 1, time.Millisecond},
		{360, 5000, 5 * time.Second},
		{10, 90000, 90 * time.Second},
		{10, 600000, 10 * time.Minute},
		{3600, 0, 380 * time.Second},
	} {
		if got := analyzerDeadline(c.dur, c.ms); got != c.want {
			t.Errorf("analyzerDeadline(%v, %d) = %v, want %v", c.dur, c.ms, got, c.want)
		}
	}
}

func TestAnalyzerDurationEstimate(t *testing.T) {
	dir := t.TempDir()
	wav := filepath.Join(dir, "three.wav")
	writeBarredWAV(t, wav, 180)
	st, _ := os.Stat(wav)
	if d := estimateAnalyzerDuration(wav, st.Size()); d < 179.9 || d > 180.1 {
		t.Fatalf("WAV length from the header: %.2f s, want 180", d)
	}
	if d := estimateAnalyzerDuration(filepath.Join(dir, "x.mp3"), 7_200_000); d < 180 {
		t.Fatalf("a lossy estimate must not undershoot a 320 kbit/s 3 min file: %.1f", d)
	}
	bad := filepath.Join(dir, "bad.wav")
	os.WriteFile(bad, []byte("RIFFxxxxWAVEjunk"), 0o600)
	if d := estimateAnalyzerDuration(bad, 16); d < 0 || d > 1 {
		t.Fatalf("damaged WAV header: %.2f", d)
	}
}

// waitSlotFree waits until no request holds the one analysis slot. A reply is flushed before its handler frees
// the slot, and a request that finds it taken is "analyzer busy" (503) once its deadline ends: a test that
// expects 408 from a deadline of a millisecond asks only after this.
func (h *analyzerSocketHarness) waitSlotFree() {
	h.ui.analyzerMu.Lock()
	slot := h.ui.analyzer.sem
	h.ui.analyzerMu.Unlock()
	slot <- struct{}{}
	<-slot
}

// A track whose derived deadline is shorter than its analysis (floor forced to 1 ms here) is a 408
// for timeout_ms=0 too, and the library is untouched.
func TestAnalyzerSocketDerivedDeadlineIs408(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "d.wav")
	writeBarredWAV(t, file, 24)
	lib := filepath.Join(h.root, "Engine Library")
	req := map[string]any{"library": lib, "path": file, "source": "engine-load", "timeout_ms": 0}
	if code, body := h.post(req); code != 200 {
		t.Fatalf("derived deadline on a 24 s track: %d %s", code, body)
	}
	h.waitSlotFree()
	oldMin, oldMax := analyzerMinTimeout, analyzerMaxTimeout
	analyzerMinTimeout, analyzerMaxTimeout = time.Millisecond, time.Millisecond
	t.Cleanup(func() { analyzerMinTimeout, analyzerMaxTimeout = oldMin, oldMax })
	if code, body := h.post(req); code != 408 {
		t.Fatalf("expired derived deadline: %d %s", code, body)
	}
	var n int
	h.db.QueryRow(`SELECT COUNT(*) FROM PerformanceData`).Scan(&n)
	if n != 0 {
		t.Fatalf("a 408 left %d PerformanceData rows", n)
	}
}
