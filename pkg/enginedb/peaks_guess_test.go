package enginedb_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// trackRow is raw trackData with these peaks.
func trackRow(peaks [3]float64) []byte {
	b := make([]byte, 68)
	for c, v := range peaks {
		binary.BigEndian.PutUint64(b[20+8*c:], math.Float64bits(v))
	}
	return b
}

// What EngineX writes into a row for peaks nobody measured is known again: a copy of the song on a linked player must not calculate with it.
func TestGuessedPeaks(t *testing.T) {
	overview := make([]byte, 24+3*4)
	copy(overview[24:], []byte{100, 80, 60, 7, 8, 9, 127, 125, 40, 0, 0, 0})
	for what, row := range map[string][]byte{
		"a rekordbox 7 import (PWV7)":            trackRow(enginedb.BandPeaks("PWV7", [3]byte{125, 110, 100})),
		"a quiet PWV7":                           trackRow(enginedb.BandPeaks("PWV7", [3]byte{38, 0, 1})),
		"a full PWV7":                            trackRow(enginedb.BandPeaks("PWV7", [3]byte{255, 255, 255})),
		"an older rekordbox import (PWV5)":       trackRow(enginedb.BandPeaks("PWV5", [3]byte{31, 31, 31})),
		"an import without a waveform":           trackRow(enginedb.BandPeaks("", [3]byte{})),
		"a row without peaks, from the overview": enginedb.TrackDataPeaks(make([]byte, 44), overview),
		"a row without peaks or overview":        enginedb.TrackDataPeaks(make([]byte, 44), nil),
	} {
		if !enginedb.GuessedPeaks(row) {
			t.Errorf("%s: not known as a guess: %x", what, row[20:44])
		}
		// Engine keeps its peaks as floats of 32 bits and writes them back as such.
		back := make([]byte, 68)
		copy(back, row)
		for c := range 3 {
			v := math.Float64frombits(binary.BigEndian.Uint64(row[20+8*c:]))
			binary.BigEndian.PutUint64(back[20+8*c:], math.Float64bits(float64(float32(v))))
		}
		if !enginedb.GuessedPeaks(back) {
			t.Errorf("%s, as Engine writes it back: not known as a guess: %x", what, back[20:44])
		}
	}
	for what, row := range map[string][]byte{
		"measured":             trackRow([3]float64{float64(float32(0.42614254)), float64(float32(0.25991391)), float64(float32(0.3190011))}),
		"measured, a full low": trackRow([3]float64{1, float64(float32(0.123)), float64(float32(0.032))}),
		"none":                 trackRow([3]float64{}),
		"5.0.4's row":          make([]byte, 44),
		"too short for peaks":  make([]byte, 20),
	} {
		if enginedb.GuessedPeaks(row) {
			t.Errorf("%s: taken for a guess", what)
		}
	}
}
