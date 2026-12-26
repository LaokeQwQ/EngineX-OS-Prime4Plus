package analyzer

import "math"

// ShiftOverview moves the decoded overview to Engine coordinates, leaving
// the grid, duration and samples per entry unchanged. Call it once with the
// same verified sample shift used for the grid, not on already-trimmed audio.
// Fractional shifts interpolate the existing bins, so a narrow peak may
// be split and attenuated; this cannot recover its original PCM position.
func ShiftOverview(res *Result, shiftSamples int64) {
	if res == nil || shiftSamples == 0 || len(res.Overview) == 0 {
		return
	}
	spe := res.OverviewSamplesPerEntry
	if spe <= 0 || math.IsNaN(spe) || math.IsInf(spe, 0) {
		return
	}

	src := res.Overview
	res.Overview = make([]WavePoint, len(src))
	bins := math.Abs(float64(shiftSamples) / spe)
	if bins >= float64(len(src)) {
		return // Entirely outside the track; check before converting to int.
	}
	dir := 1
	if shiftSamples < 0 {
		dir = -1
	}
	whole, frac := math.Modf(bins)
	at := func(i int) WavePoint {
		if i < 0 || i >= len(src) {
			return WavePoint{}
		}
		return src[i]
	}
	blend := func(a, b uint8) uint8 {
		return uint8(math.Round(float64(a) + frac*(float64(b)-float64(a))))
	}
	// Read from i - shiftSamples/spe. At fixed scale a destination bin
	// overlaps at most two decoded bins, with weights 1-frac and frac.
	for i := range res.Overview {
		j := i - dir*int(whole)
		a, b := at(j), at(j-dir)
		res.Overview[i] = WavePoint{
			LowValue: blend(a.LowValue, b.LowValue), LowOpacity: blend(a.LowOpacity, b.LowOpacity),
			MidValue: blend(a.MidValue, b.MidValue), MidOpacity: blend(a.MidOpacity, b.MidOpacity),
			HighValue: blend(a.HighValue, b.HighValue), HighOpacity: blend(a.HighOpacity, b.HighOpacity),
		}
	}
}
