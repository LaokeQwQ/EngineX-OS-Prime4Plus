package enginedb

import (
	"encoding/binary"
	"math"
)

// GuessedPeaks reports whether raw trackData carries band peaks that TrackDataPeaks or BandPeaks (rekordbox import) guessed: each the
// default of its band, or a whole number of steps of a waveform's byte, 1 at most. A row Engine wrote back holds them rounded to 32 bits,
// so they are compared as that. Peaks measured from audio are any value of 32 bits and are never all three of these.
func GuessedPeaks(track []byte) bool {
	if len(track) < 44 {
		return false
	}
	for c, step := range peakPerOverviewByte {
		v := float32(math.Float64frombits(binary.BigEndian.Uint64(track[20+8*c:])))
		n := math.Round(float64(v) / step)
		if v != float32(defaultPeaks[c]) && v != 1 && !(n >= 1 && n <= 255 && v == float32(n*step)) {
			return false
		}
	}
	return true
}
