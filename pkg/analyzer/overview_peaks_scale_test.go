package analyzer

import (
	"math"
	"testing"
)

// A band within the fixed grid keeps its bytes exactly; a band past 127 is scaled so its loudest bin is 127 and
// keeps its peak differences (and reports it); a band without signal stays empty.
func TestPeakBandScaleKeepsRatiosAndSilence(t *testing.T) {
	var pk [OverviewEntries]float32
	for i := range pk {
		pk[i] = float32(i%100) / 400 // 0 .. 0.2475, far below the old clamp
	}
	var got [OverviewEntries]byte
	if peakBandBytes(&pk, &got) {
		t.Fatal("a band within the grid was scaled")
	}
	for i, v := range pk {
		if want := byte(peakQuantum(v)); got[i] != want {
			t.Fatalf("bin %d: drawn %d, want %d (a band within the grid is unchanged)", i, got[i], want)
		}
	}
	var loud [OverviewEntries]float32
	for i := range loud {
		loud[i] = 1.0 + float32(i%4)*0.1 // 1.0 .. 1.3
	}
	if !peakBandBytes(&loud, &got) {
		t.Fatal("a band past the grid was not reported scaled")
	}
	if got[0] == got[3] || got[3] != 127 || got[0] > 100 {
		t.Fatalf("loud band bytes %d..%d, want the 1.0 bins well under the 1.3 bins at 127", got[0], got[3])
	}
	var silent [OverviewEntries]float32
	silent[3] = float32(math.Inf(1))
	silent[4] = float32(math.NaN())
	silent[5] = -1
	peakBandBytes(&silent, &got)
	for i := range got {
		if got[i] != 0 {
			t.Fatalf("silent band bin %d = %d, want 0 (Inf, NaN and negative peaks count as no peak)", i, got[i])
		}
	}
}
