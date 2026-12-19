package beatgrid

import (
	"slices"
	"testing"
)

// At 50 frames/s the former 1024-point stride is exactly one beat on
// 120 BPM material from 512 to 532 seconds. It always lands in the same
// phase, which can look flat even if every beat has a strong peak.
func TestBeatContrastIndependentOfBeatPhase(t *testing.T) {
	for _, tc := range []struct{ period, frames int }{{25, 26001}, {30, 31001}, {20, 20801}} {
		x := make([]float64, tc.frames)
		rejected := 0
		for phase := 0; phase < tc.period; phase++ {
			for i := range x {
				x[i] = .05
				if i%tc.period == phase {
					x[i] = .9
				}
			}
			if !hasBeatContrast(x) {
				rejected++
			}
		}
		if rejected != 0 {
			t.Errorf("period %d: lost %d/%d phases", tc.period, rejected, tc.period)
		}
	}

	// Negative controls including the even-length tie; do not change the
	// threshold or let sorting destroy the solver's time axis.
	for _, n := range []int{32, 33, 1024, 26001} {
		x := make([]float64, n)
		for _, quiet := range []int{0, 1, n / 2, n/2 + 1, n - 1, n} {
			for i := range x {
				x[i] = .85
				if i < quiet {
					x[i] = .72
				}
			}
			// Determine the reference on ordered data, test with the order reversed.
			want := x[n-1]-x[n/2] >= .08
			slices.Reverse(x)
			orig := slices.Clone(x)
			if got := hasBeatContrast(x); got != want || !slices.Equal(orig, x) {
				t.Errorf("n=%d quiet=%d: got %v, want %v and unmodified solver input", n, quiet, got, want)
			}
		}
	}
}
