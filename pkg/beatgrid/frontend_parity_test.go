package beatgrid

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestLogMelParity compares LogMel with Beat This!'s soxr + torchaudio LogMelSpect (golden files from the lead's
// export script). 22.05 kHz input checks the STFT/mel exactly; 44.1/48 kHz also include the resampler.
func TestLogMelParity(t *testing.T) {
	dir := os.Getenv("BGE_GOLDEN")
	if dir == "" {
		t.Skip("BGE_GOLDEN not set")
	}
	for _, sr := range []int{22050, 44100, 48000} {
		x := readF32(t, filepath.Join(dir, fmt.Sprintf("audio_%d.f32", sr)))
		want := readF32(t, filepath.Join(dir, fmt.Sprintf("mel_%d.f32", sr)))
		got, T, err := LogMel(x, sr, nil)
		if err != nil {
			t.Fatal(err)
		}
		if T*melBins != len(want) {
			t.Fatalf("sr %d: T=%d want %d", sr, T, len(want)/melBins)
		}
		var maxd, sum float64
		for i := range got {
			d := math.Abs(float64(got[i] - want[i]))
			maxd = math.Max(maxd, d)
			sum += d
		}
		worst := 0
		for i := range got {
			if math.Abs(float64(got[i]-want[i])) == maxd {
				worst = i
			}
		}
		t.Logf("sr %d: T=%d max abs diff %.2e mean %.2e at frame %d bin %d (got %.3f want %.3f)", sr, T, maxd, sum/float64(len(got)), worst/melBins, worst%melBins, got[worst], want[worst])
		if sr == FrontendRate && maxd > 1e-3 {
			t.Fatalf("exact path differs: %.3e", maxd)
		}
		// The resampler is a Kaiser windowed sinc, not soxr: only the bands next to 11 kHz differ.
		if mean := sum / float64(len(got)); maxd > 1.0 || mean > 0.02 {
			t.Fatalf("sr %d differs: max %.3e mean %.3e", sr, maxd, mean)
		}
	}
}
