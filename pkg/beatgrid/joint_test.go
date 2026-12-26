package beatgrid

import (
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// A constant analyzer grid whose beat 0 is the 2nd beat of the bar is re-numbered from the downbeat
// activation; beat positions do not move, and weak evidence leaves the grid alone.
func TestRephaseMovesBarOneOnly(t *testing.T) {
	const sr, bpm = 44100, 128.0
	P := 60 / bpm
	first := 0.3 // a true downbeat
	// analyzer grid: beat 0 at first+P (wrong bar phase)
	ms := []analyzer.BeatMarker{
		{SampleOffset: (first + P - 4*P) * sr, BeatNumber: -4, NumBeats: 104},
		{SampleOffset: (first + P + 100*P) * sr, BeatNumber: 100},
	}
	g := GridFromBeatMarkers(ms, sr, 40)
	if g.Mode != "constant" || math.Abs(g.BPM-bpm) > 1e-9 {
		t.Fatalf("%+v", g)
	}
	down := make([]float32, int(40*FPS))
	for b := first; b < 40; b += 4 * P {
		down[int(math.Round(b*FPS))] = 0.9
	}
	ng, ok := rephase(g, down, 0.05)
	if !ok {
		t.Fatal("no rephase")
	}
	if math.Abs(ng.Downbeats[0]-first) > 1e-6 && math.Abs(ng.Downbeats[1]-(first+4*P)) > 1e-6 {
		t.Fatalf("downbeats %v", ng.Downbeats[:3])
	}
	for i := range g.Markers {
		if ng.Markers[i].Time != g.Markers[i].Time {
			t.Fatal("beat positions moved")
		}
	}
	weak := make([]float32, len(down))
	for i := range weak {
		weak[i] = 0.1
	}
	if _, ok := rephase(g, weak, 0.05); ok {
		t.Fatal("rephased on flat evidence")
	}
}
