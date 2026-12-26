package analyzer

import (
	"encoding/binary"
	"errors"
)

// Track Gain on Load, the analysis side: how loud a track is, from the best source at hand. The gain itself
// (target, peak ceiling per board, clamp) is worked out by the Engine hook, which knows the board and reads the
// level of the setting: tools/ui-mod/trackgain.h, tested in tools/ui-mod/test_trackgain.c. This package and
// pkg/webui/track_gain.go only report what is known about the track.

// Loudness sources, in order of trust.
const (
	LoudnessBS1770   = "bs1770"   // measured by this package: integrated LUFS and sample peak
	LoudnessOverview = "overview" // estimated from the overviewWaveFormData blob: no peak
)

// TrackLoudness is what is known about one track's level.
type TrackLoudness struct {
	LUFS      float64 `json:"lufs"`
	PeakDB    float64 `json:"peakDb"` // sample peak in dBFS, meaningful only when PeakKnown
	PeakKnown bool    `json:"peakKnown"`
	Source    string  `json:"source"`
}

// Overview estimate. The 1024 bins of overviewWaveFormData are, per band, a level of the band's signal (see
// overview_model.go): low and mid the RMS, high the mean absolute value, each times a fixed scale. The
// estimate turns the band levels back into power, weights the bands by how much BS.1770's K filter lets
// through, and gates the bins like the standard gates blocks. It is NOT a BS.1770 measurement: the bands are
// not K-weighted, the bins are 0.2 to 0.4 s instead of 400 ms blocks with overlap, and Engine's bytes are only
// modelled. Error against the real thing on the test material: see TestOverviewLoudnessEstimate (about 1 to 2
// dB). It has no peak: the hook caps the gain of such a track at +6 dB (or the board ceiling if lower).
//
// Weights: coordinate-descent fit of the dB error against the BS.1770 reading of the 11 style tracks of
// internal/testaudio (40 s each, mono mix), RMS error 0.86 dB, worst 1.6 dB. Three parameters on 11 synthetic
// tracks: real music and Engine's own bytes can be off by more, hence the 2 dB test bound and the +6 dB cap.
// Read as physics: the low band loses power to the RLB high-pass (0.48), the mid band passes as it is (1.05),
// the high band is a mean-absolute level (RMS is 1.1 to 1.25 times it) and the K shelf lifts it (2.9 in power).
var overviewPowerWeight = [3]float64{overviewWeightLow, overviewWeightMid, overviewWeightHigh}

const (
	overviewWeightLow  = 0.48
	overviewWeightMid  = 1.05
	overviewWeightHigh = 2.9
)

var errOverviewBlob = errors.New("analyzer: not an overviewWaveFormData blob")

// ParseOverview returns the bins (low, mid, high bytes) of a raw (already decompressed) overviewWaveFormData.
func ParseOverview(raw []byte) ([][3]uint8, error) {
	if len(raw) < 27 || (len(raw)-24)%3 != 0 {
		return nil, errOverviewBlob
	}
	n := binary.BigEndian.Uint64(raw[8:16])
	if n == 0 || n > OverviewEntries*4 || uint64(len(raw)-27) != n*3 {
		return nil, errOverviewBlob
	}
	bins := make([][3]uint8, n)
	for i := range bins {
		copy(bins[i][:], raw[24+3*i:])
	}
	return bins, nil
}

func overviewBinPower(b [3]uint8, w [3]float64) float64 {
	var p float64
	for c := 0; c < 3; c++ {
		l := float64(b[c]) / overviewBandScale[c]
		p += w[c] * l * l
	}
	return p
}

// OverviewLUFSBias is added to the model's estimate (EstimateOverviewLUFS) when it is published as a track's level.
// The model is fitted on synthetic tracks; on real music it reads low. Measured on 152 tracks of the maintainer's
// libraries (error = BS.1770 reading minus the model's estimate): mean +1.38 dB, median +1.41, sd 0.55. The error
// does not depend on format, duration, level or peak, and a linear correction on the estimate does not do better
// than this constant. Only the estimate has it: a BS.1770 measurement is never corrected.
const OverviewLUFSBias = 1.4

// OverviewTrackLUFS is the loudness published for a track known by its overview alone: the model's estimate plus
// OverviewLUFSBias (the value the load logs as "lufs=" with source=overview).
func OverviewTrackLUFS(bins [][3]uint8) (float64, bool) {
	lufs, ok := EstimateOverviewLUFS(bins)
	if !ok {
		return 0, false
	}
	return correctOverviewLUFS(lufs), true
}

func correctOverviewLUFS(raw float64) float64 { return raw + OverviewLUFSBias }

// EstimateOverviewLUFS estimates the integrated loudness of a track from its overview bins.
func EstimateOverviewLUFS(bins [][3]uint8) (float64, bool) {
	return estimateOverviewLUFS(bins, overviewPowerWeight)
}

func estimateOverviewLUFS(bins [][3]uint8, w [3]float64) (float64, bool) {
	if len(bins) == 0 {
		return 0, false
	}
	z := make([]float64, len(bins))
	for i, b := range bins {
		z[i] = 2 * overviewBinPower(b, w) // dual mono, like the BS.1770 meter
	}
	gate := func(floor float64) (mean float64, n int) {
		for _, v := range z {
			if v > 0 && lufsOf(v) > floor {
				mean += v
				n++
			}
		}
		if n > 0 {
			mean /= float64(n)
		}
		return
	}
	abs, n := gate(loudnessAbsGate)
	if n == 0 {
		return 0, false
	}
	rel, n := gate(lufsOf(abs) + loudnessRelGate)
	if n == 0 {
		return 0, false
	}
	return lufsOf(rel), true
}
