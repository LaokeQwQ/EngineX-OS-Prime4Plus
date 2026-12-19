package analyzer_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid"
)

func TestShiftOverviewBeatBlobAlignment(t *testing.T) {
	// Put a transient and a downbeat at the centre of the same decoded bin.
	const sr, spe, src = 48000, 1024, 217
	const pos = (src + 0.5) * spe
	for _, shift := range []int64{-2048, -2112, -1152, 1152, 2048} {
		r := &analyzer.Result{
			SampleRate: sr, TotalSamples: spe * analyzer.OverviewEntries,
			Duration:                float64(spe*analyzer.OverviewEntries) / sr,
			OverviewSamplesPerEntry: spe, Overview: make([]analyzer.WavePoint, analyzer.OverviewEntries),
			BandPeaks: [3]float64{0.2, 0.4, 0.8},
		}
		r.Overview[src] = analyzer.WavePoint{LowValue: 240, MidValue: 120, HighValue: 80}
		grid := beatgrid.Grid{Markers: []beatgrid.Marker{{Time: pos / sr}}}
		beatgrid.ApplyTimelineShift(&grid, float64(shift)/sr, r.Duration)
		r.Beatgrid = grid.BeatMarkers(sr)
		track, _, beats := analyzer.PerformanceBlobsRaw(r)
		analyzer.ShiftOverview(r, shift)
		gotTrack, overview, gotBeats := analyzer.PerformanceBlobsRaw(r)
		if !bytes.Equal(track, gotTrack) || !bytes.Equal(beats, gotBeats) {
			t.Fatalf("shift %d: track or beat metadata changed", shift)
		}
		// beatData: sample rate, length, flag, marker count, then LE sample offset.
		beat := math.Float64frombits(binary.LittleEndian.Uint64(gotBeats[25:]))
		scale := math.Float64frombits(binary.BigEndian.Uint64(overview[16:]))
		if math.Abs(beat-(pos+float64(shift))) > 1e-6 || scale != spe {
			t.Fatalf("shift %d: beat = %g samples, scale = %g", shift, beat, scale)
		}
		bin := int(beat / scale)
		// overviewWaveFormData: 24-byte header, RGB triplets, and band maxima.
		peak := overview[24+3*bin : 24+3*(bin+1)]
		if peak[0] == 0 || !bytes.Equal(peak, overview[len(overview)-3:]) || r.Overview[src].LowValue != 0 {
			t.Errorf("shift %d: expected the RGB peak at beat bin %d, got %v; old bin = %v", shift, bin, peak, r.Overview[src])
		}
	}
}

func TestShiftOverviewFractionAndEdges(t *testing.T) {
	// 205 samples is 40% of a bin. Include both edges to catch wrapping,
	// and different opacity bytes to catch a shift of values only.
	for _, dir := range []int{-1, 1} {
		r := &analyzer.Result{OverviewSamplesPerEntry: 512.5, Overview: make([]analyzer.WavePoint, analyzer.OverviewEntries)}
		want := make([]analyzer.WavePoint, len(r.Overview))
		for _, i := range []int{0, 87, len(r.Overview) - 1} {
			r.Overview[i] = analyzer.WavePoint{LowValue: 250, LowOpacity: 5, MidValue: 45, MidOpacity: 135, HighValue: 240, HighOpacity: 50}
			want[i] = analyzer.WavePoint{LowValue: 150, LowOpacity: 3, MidValue: 27, MidOpacity: 81, HighValue: 144, HighOpacity: 30}
			if j := i + dir; j >= 0 && j < len(want) {
				want[j] = analyzer.WavePoint{LowValue: 100, LowOpacity: 2, MidValue: 18, MidOpacity: 54, HighValue: 96, HighOpacity: 20}
			}
		}
		analyzer.ShiftOverview(r, int64(dir*205))
		if !slices.Equal(r.Overview, want) || r.OverviewSamplesPerEntry != 512.5 {
			t.Errorf("direction %d: wrong interpolation, padding or scale; centre = %+v, adjacent = %+v", dir, r.Overview[87], r.Overview[87+dir])
		}
	}
}

func TestShiftOverviewOutsideTrack(t *testing.T) {
	analyzer.ShiftOverview(nil, -1)
	analyzer.ShiftOverview(&analyzer.Result{}, 1)
	const span = 256 * analyzer.OverviewEntries
	for _, shift := range []int64{span, -span, math.MinInt64, math.MaxInt64} {
		r := &analyzer.Result{Overview: make([]analyzer.WavePoint, analyzer.OverviewEntries)}
		r.Overview[0].LowValue = 55
		r.Overview[len(r.Overview)-1].HighValue = 99
		before := slices.Clone(r.Overview)
		for _, scale := range []float64{0, -1, math.Inf(1), math.NaN()} {
			r.OverviewSamplesPerEntry = scale
			analyzer.ShiftOverview(r, shift)
		}
		r.OverviewSamplesPerEntry = 256
		analyzer.ShiftOverview(r, 0)
		if !slices.Equal(r.Overview, before) {
			t.Fatal("invalid scale or zero shift changed the overview")
		}
		analyzer.ShiftOverview(r, shift)
		if !slices.Equal(r.Overview, make([]analyzer.WavePoint, analyzer.OverviewEntries)) {
			t.Errorf("shift %d: expected silence throughout", shift)
		}
	}
}
