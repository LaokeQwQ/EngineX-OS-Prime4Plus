package analyzer

import (
	"bytes"
	"math"
	"testing"
)

func TestBiquadSIMDMonoOverviewMatchesLegacyBins(t *testing.T) {
	t.Logf("architecture-specific kernel: %t", hasMonoPeakSIMD)
	for _, rate := range []int{44100, 48000, 96000, 192000} {
		// Long enough to force repeated adaptive bucket merges; non-bin-
		// aligned chunks exercise persistence of filter state.
		pcm := make([]float32, 70013)
		for i := range pcm {
			x := float64(i) / float64(rate)
			pcm[i] = float32(.4*math.Sin(2*math.Pi*150*x) +
				.25*math.Sin(2*math.Pi*900*x) + .2*math.Sin(2*math.Pi*5823*x))
		}
		pcm[0], pcm[32767], pcm[len(pcm)-1] = 1, -1, .8
		for _, total := range []int64{0, int64(len(pcm)), int64(len(pcm) - 900)} {
			old, err := newPeakFilterBank(rate, 1, 32, total)
			if err != nil {
				t.Fatal(err)
			}
			block, err := newPeakFilterBank(rate, 1, 32, total)
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range pcm {
				old.pushFloatSample(x, 0, false)
			}
			for at := 0; at < len(pcm); at += 997 {
				block.feedFloat32Mono(pcm[at:min(at+997, len(pcm))])
			}
			want, err := old.finish("pcm")
			if err != nil {
				t.Fatal(err)
			}
			got, err := block.finish("pcm")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(want.Raw[:], got.Raw[:]) {
				for i := range want.Raw {
					if want.Raw[i] != got.Raw[i] {
						t.Fatalf("rate=%d total=%d byte=%d want=%d got=%d", rate, total, i, want.Raw[i], got.Raw[i])
					}
				}
			}
		}
	}
}

func TestBiquadSIMDStereoOverviewMatchesLegacyBins(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000, 192000} {
		left, right := make([]float32, 82017), make([]float32, 82017)
		for i := range left {
			x := float64(i) / float64(rate)
			left[i] = float32(.45 * math.Sin(2*math.Pi*161*x))
			right[i] = float32(.35*math.Sin(2*math.Pi*917*x) + .28*math.Sin(2*math.Pi*6319*x))
		}
		left[3], right[257], right[len(right)-1] = .95, -.85, 1
		for _, total := range []int64{0, int64(len(left)), int64(len(left) - 15)} {
			old, err := newPeakFilterBank(rate, 2, 32, total)
			if err != nil {
				t.Fatal(err)
			}
			block, err := newPeakFilterBank(rate, 2, 32, total)
			if err != nil {
				t.Fatal(err)
			}
			for i, x := range left {
				old.pushFloatSample(x, right[i], true)
			}
			for i := 0; i < len(left); i += 733 {
				j := min(i+733, len(left))
				block.feedFloat32Stereo(left[i:j], right[i:j])
			}
			w, err := old.finish("pcm")
			if err != nil {
				t.Fatal(err)
			}
			g, err := block.finish("pcm")
			if err != nil {
				t.Fatal(err)
			}
			for i, v := range w.Raw {
				if g.Raw[i] != v {
					t.Fatalf("NEON=%v rate=%d total=%d byte=%d expected %d got %d", hasMonoPeakSIMD, rate, total, i, v, g.Raw[i])
				}
			}
		}
	}
}

func TestOverviewCellsMultiChunkBitExact(t *testing.T) {
	if !hasBandPair64SIMD && !hasOverview3BandVFP64 {
		t.Skip("no overview multi-cell kernel on this architecture")
	}
	for _, rate := range []int{44100, 48000, 96000} {
		pcm := make([]float32, rate+321)
		for i := range pcm {
			x := float64(i) / float64(rate)
			pcm[i] = float32(.42*math.Sin(2*math.Pi*110*x) +
				.31*math.Sin(2*math.Pi*880*x) + .24*math.Sin(2*math.Pi*6100*x))
		}
		pcm[0], pcm[63], pcm[64], pcm[65], pcm[len(pcm)-1] = 0.95, -0.8, 0.7, -0.9, 0.6

		scalar := newOverviewAcc(float64(rate))
		scalar.vector = false
		scalar.vfp64 = false
		scalar.process(pcm)
		wantBins, wantPeaks, wantOK := scalar.finish()

		for _, chunkSize := range []int{1, 7, 63, 64, 65, 997, 4096} {
			got := newOverviewAcc(float64(rate))
			for at := 0; at < len(pcm); at += chunkSize {
				got.process(pcm[at:min(at+chunkSize, len(pcm))])
			}
			gotBins, gotPeaks, gotOK := got.finish()
			if gotOK != wantOK || gotBins != wantBins || gotPeaks != wantPeaks {
				t.Fatalf("rate=%d chunk=%d mismatch: ok=%v/%v peaks=%v/%v", rate, chunkSize, gotOK, wantOK, gotPeaks, wantPeaks)
			}
			if len(got.cells) != len(scalar.cells) {
				t.Fatalf("rate=%d chunk=%d cells len=%d want %d", rate, chunkSize, len(got.cells), len(scalar.cells))
			}
			for i := range scalar.cells {
				if got.cells[i] != scalar.cells[i] {
					t.Fatalf("rate=%d chunk=%d cell[%d]=%+v want %+v", rate, chunkSize, i, got.cells[i], scalar.cells[i])
				}
			}
		}

		// Explicitly exercise cellLen == 1 (inner loop skipped on ARM64).
		for _, cellLen := range []int{1, 2, 17} {
			s := newOverviewAcc(float64(rate))
			s.vector = false
			s.vfp64 = false
			s.cellLen = cellLen
			s.fullCellExp = [2]float64{}
			s.process(pcm[:257])
			wb, wp, wok := s.finish()

			g := newOverviewAcc(float64(rate))
			g.cellLen = cellLen
			g.fullCellExp = [2]float64{}
			g.process(pcm[:257])
			gb, gp, gok := g.finish()
			if gok != wok || gb != wb || gp != wp || len(g.cells) != len(s.cells) {
				t.Fatalf("rate=%d cellLen=%d mismatch", rate, cellLen)
			}
			for i := range s.cells {
				if g.cells[i] != s.cells[i] {
					t.Fatalf("rate=%d cellLen=%d cell[%d]=%+v want %+v", rate, cellLen, i, g.cells[i], s.cells[i])
				}
			}
		}
	}
}

func decimBiquadScalarRef(src []float32, f1, f2 *biquadFast, fac int, decim *int) []float32 {
	out := make([]float32, 0, len(src)/max(1, fac)+1)
	d := *decim
	for _, v := range src {
		x := float64(v)
		y1 := f1.b0*x + f1.z1
		f1.z1 = f1.b1*x - f1.a1*y1 + f1.z2
		f1.z2 = f1.b2*x - f1.a2*y1
		y2 := f2.b0*y1 + f2.z1
		f2.z1 = f2.b1*y1 - f2.a1*y2 + f2.z2
		f2.z2 = f2.b2*y1 - f2.a2*y2
		if d == 0 {
			out = append(out, float32(y2))
			d = fac
		}
		d--
	}
	*decim = d
	return out
}

func TestDecimBiquadSIMDBitExact(t *testing.T) {
	if !hasDecimBiquadSIMD {
		t.Skip("no decimBiquadSIMD on this architecture")
	}
	src := make([]float32, 4099)
	for i := range src {
		src[i] = float32(0.7*math.Sin(0.11*float64(i)) + 0.3*math.Cos(0.37*float64(i)))
	}
	for _, fac := range []int{2, 4, 8} {
		f1Init := makeLowpassFast(float64(22050*fac), 11025*0.8, 0.70710678)
		f2Init := makeLowpassFast(float64(22050*fac), 11025*0.8, 0.70710678)
		for _, startDecim := range []int{0, 1, fac - 1} {
			for _, chunkSize := range []int{1, 2, 3, 7, 64, 509, len(src)} {
				sf1, sf2 := f1Init, f2Init
				sDecim := startDecim
				df1, df2 := f1Init, f2Init
				dDecim := startDecim
				var want, got []float32
				for at := 0; at < len(src); at += chunkSize {
					seg := src[at:min(at+chunkSize, len(src))]
					want = append(want, decimBiquadScalarRef(seg, &sf1, &sf2, fac, &sDecim)...)
					need := 0
					if len(seg) > dDecim {
						need = (len(seg)-1-dDecim)/fac + 1
					}
					var dstPtr *float32
					var tmp []float32
					if need > 0 {
						tmp = make([]float32, need)
						dstPtr = &tmp[0]
					}
					nOut := decimBiquadSIMD(&seg[0], dstPtr, &df1, &df2, len(seg), fac, &dDecim)
					if nOut != need {
						t.Fatalf("fac=%d startDecim=%d chunk=%d: nOut=%d want need=%d", fac, startDecim, chunkSize, nOut, need)
					}
					got = append(got, tmp[:nOut]...)
				}
				if sDecim != dDecim || sf1 != df1 || sf2 != df2 {
					t.Fatalf("fac=%d startDecim=%d chunk=%d state mismatch: decim %d/%d f1=%+v/%+v f2=%+v/%+v",
						fac, startDecim, chunkSize, dDecim, sDecim, df1, sf1, df2, sf2)
				}
				if len(got) != len(want) {
					t.Fatalf("fac=%d startDecim=%d chunk=%d len=%d want %d", fac, startDecim, chunkSize, len(got), len(want))
				}
				for i := range want {
					if math.Float32bits(got[i]) != math.Float32bits(want[i]) {
						t.Fatalf("fac=%d startDecim=%d chunk=%d sample[%d] bits %#x want %#x (%g vs %g)",
							fac, startDecim, chunkSize, i, math.Float32bits(got[i]), math.Float32bits(want[i]), got[i], want[i])
					}
				}
			}
		}
	}
}

func TestSTFTFrameRangeMatchesFrame(t *testing.T) {
	sig := make([]float32, 16384)
	for i := range sig {
		sig[i] = float32(0.5*math.Sin(2*math.Pi*440*float64(i)/22050) +
			0.3*math.Cos(2*math.Pi*1234*float64(i)/22050))
	}
	for _, n := range []int{2, 64, 8192} {
		stFull := newSTFT(n, n/2)
		stRange := newSTFT(n, n/2)
		lo := max(0, n/16)
		hi := min(n/2, n/4+1)
		if lo > hi {
			lo, hi = 0, n/2
		}
		for frameIdx := 0; frameIdx < 2; frameIdx++ {
			want := append([]float64(nil), stFull.frame(sig, frameIdx)...)
			got := stRange.frameRange(sig, frameIdx, lo, hi)
			for b := lo; b <= hi; b++ {
				if math.Float64bits(got[b]) != math.Float64bits(want[b]) {
					t.Fatalf("n=%d frame=%d bin=%d bits %#x want %#x", n, frameIdx, b, math.Float64bits(got[b]), math.Float64bits(want[b]))
				}
			}
		}
	}
}
