package analyzer

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// writeLoudMasterWAV writes a 16-bit stereo club track mastered the way commercial DJ remixes are: driven 14 dB
// into a clipper just under full scale. Drop (kick, bass, hats, chords), breakdown (chords and hats only), drop.
func writeLoudMasterWAV(t *testing.T, path string, seconds int) {
	t.Helper()
	const sr = 44100
	n := sr * seconds
	var buf bytes.Buffer
	writeWAVHeader(&buf, sr, 2, 16, n)
	beat := 60.0 / 135
	drive := math.Pow(10, 14.0/20)
	for i := 0; i < n; i++ {
		ts := float64(i) / sr
		inBeat := math.Mod(ts, beat)
		inSixteenth := math.Mod(ts, beat/4)
		breakdown := ts >= float64(seconds)/3 && ts < 2*float64(seconds)/3
		var x float64
		if !breakdown {
			x += math.Sin(2*math.Pi*(45*inBeat+4.2*(1-math.Exp(-inBeat/0.04)))) * math.Exp(-inBeat/0.18) // kick
			x += 0.6 * math.Sin(2*math.Pi*55*ts) * (1 - math.Exp(-inBeat/0.12))                          // ducked bass
		}
		// Hats: a deterministic burst of high partials on every sixteenth.
		x += 0.25 * math.Exp(-inSixteenth/0.02) * (math.Sin(2*math.Pi*7300*ts) + math.Sin(2*math.Pi*9100*ts+1))
		for k, r := range []float64{1, 1.189, 1.498} { // chords well above the low band
			x += 0.15 * math.Sin(2*math.Pi*880*r*ts+float64(k))
		}
		y := math.Max(-0.977, math.Min(0.977, math.Tanh(1.5*x*drive)/math.Tanh(1.5)))
		v := int16(math.Round(y * 32767))
		_ = binary.Write(&buf, binary.LittleEndian, v)
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func bandRatios(raw []byte, band, from, to int) []float64 {
	trailer := float64(raw[OverviewRawSize-3+band])
	var r []float64
	for i := from; i < to; i++ {
		r = append(r, float64(raw[24+3*i+band])/trailer)
	}
	sort.Float64s(r)
	return r
}

// A streamed track mastered loud must keep its shape in the sidecar the deck draws. The Half and Tri-Band strips
// divide every bin by the band's trailer; the old fixed full scale clamped the filtered peaks of such a master
// (they pass 1.0) at 127 in nearly every bin, the trailer was 127 too, and the strip was one flat full-height band
// in every band (maintainer's photo, 2026-12-20: two streamed DJ remixes, both overviews flat).
func TestLoudMasterPeakOverviewKeepsItsShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loud.wav")
	writeLoudMasterWAV(t, path, 24)
	ov, err := ComputeOverviewPeaks(context.Background(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateOverviewRaw(ov.Raw[:]); err != nil {
		t.Fatal(err)
	}
	raw := ov.Raw[:]
	for band, name := range []string{"low", "mid", "high"} {
		if raw[OverviewRawSize-3+band] == 0 {
			t.Fatalf("%s band: zero trailer", name)
		}
		atTrailer := 0
		for i := 0; i < OverviewEntries; i++ {
			if raw[24+3*i+band] == raw[OverviewRawSize-3+band] {
				atTrailer++
			}
		}
		// One bin per band is the trailer by definition; a flat band has almost all of them there.
		if frac := float64(atTrailer) / OverviewEntries; frac > 0.25 {
			t.Errorf("%s band draws flat: %.0f%% of the bins equal the trailer %d", name, 100*frac, raw[OverviewRawSize-3+band])
		}
	}
	// The breakdown has no kick or bass: the low band must drop there, below the drops (edges skipped for ringing).
	drop := bandRatios(raw, 0, 40, 300)
	brk := bandRatios(raw, 0, 380, 640)
	if med := brk[len(brk)/2]; med > 0.5 {
		t.Errorf("low band in the breakdown draws at %.2f of the trailer, want at most 0.5", med)
	}
	if med := drop[len(drop)/2]; med < 0.6 {
		t.Errorf("low band in the drop draws at %.2f of the trailer, want at least 0.6", med)
	}
}
