package bgxfrontend

import (
	"math"
	"runtime"
	"testing"
)

func TestFFTRoundTrip(t *testing.T) {
	n := 1024
	plan := NewFFTPlan(n)
	re := make([]float64, n)
	im := make([]float64, n)
	orig := make([]float64, n)
	for i := 0; i < n; i++ {
		v := math.Sin(2.0*math.Pi*7.0*float64(i)/float64(n)) + 0.3*math.Cos(2.0*math.Pi*31.0*float64(i)/float64(n))
		re[i] = v
		orig[i] = v
	}
	plan.Forward(re, im)
	plan.Inverse(re, im)
	for i := 0; i < n; i++ {
		if d := math.Abs(re[i] - orig[i]); d > 1e-12 {
			t.Fatalf("re[%d] err %g > 1e-12", i, d)
		}
		if d := math.Abs(im[i]); d > 1e-12 {
			t.Fatalf("im[%d] err %g > 1e-12", i, d)
		}
	}

	// Verify RealFFTPlan matches full complex FFT to < 1e-12 across all 513 bins
	rplan := NewRealFFTPlan(n)
	rRe := make([]float64, n/2+1)
	rIm := make([]float64, n/2+1)
	rplan.Forward(orig, rRe, rIm)

	cRe := append([]float64(nil), orig...)
	cIm := make([]float64, n)
	plan.Forward(cRe, cIm)
	for k := 0; k <= n/2; k++ {
		if d := math.Abs(rRe[k] - cRe[k]); d > 1e-12 {
			t.Fatalf("RealFFT re[%d] err %g > 1e-12", k, d)
		}
		if d := math.Abs(rIm[k] - cIm[k]); d > 1e-12 {
			t.Fatalf("RealFFT im[%d] err %g > 1e-12", k, d)
		}
	}
}

func TestLogMelStreamEqualsBatch(t *testing.T) {
	sr := DefaultSampleRate
	n := sr*3 + 123 // ~3.005s
	x := make([]float32, n)
	for i := 0; i < n; i++ {
		tt := float64(i) / float64(sr)
		x[i] = float32(0.5*math.Sin(2*math.Pi*220*tt) + 0.3*math.Sin(2*math.Pi*1760*tt))
	}

	ext := NewLogMelExtractor()
	batch, nBatch := ext.Extract(x)

	stream := NewLogMelStream()
	for pos := 0; pos < len(x); pos += 1009 {
		end := pos + 1009
		if end > len(x) {
			end = len(x)
		}
		stream.Process(x[pos:end])
	}
	stOut, nStream := stream.Finish()

	if nBatch != nStream {
		t.Fatalf("frame count mismatch: batch=%d stream=%d", nBatch, nStream)
	}
	var maxDiff float64
	for i := range batch {
		d := math.Abs(float64(batch[i] - stOut[i]))
		if d > maxDiff {
			maxDiff = d
		}
	}
	if maxDiff > 0 {
		t.Fatalf("stream vs batch max diff = %g, want exact 0", maxDiff)
	}
}

func TestOnsetStreamEqualsBatch(t *testing.T) {
	sr := OnsetSampleRate
	n := sr*2 + 77
	x := make([]float32, n)
	for i := 0; i < n; i++ {
		if i%4410 < 100 {
			x[i] = float32(math.Sin(2 * math.Pi * 880 * float64(i) / float64(sr)))
		}
	}
	ext := NewOnsetExtractor()
	batch, fps1 := ext.Extract(x)

	st := NewOnsetStream()
	for pos := 0; pos < len(x); pos += 733 {
		end := pos + 733
		if end > len(x) {
			end = len(x)
		}
		st.Process(x[pos:end])
	}
	stOut, fps2 := st.Finish()
	if fps1 != fps2 || len(batch) != len(stOut) {
		t.Fatalf("mismatch fps (%v vs %v) or len (%d vs %d)", fps1, fps2, len(batch), len(stOut))
	}
	for i := range batch {
		if batch[i] != stOut[i] {
			t.Fatalf("onset[%d] mismatch: %v vs %v", i, batch[i], stOut[i])
		}
	}
}

func TestResampleSineAccuracy(t *testing.T) {
	for _, srcSR := range []int{22050, 44100, 48000} {
		dur := 2.0
		n := int(dur * float64(srcSR))
		x := make([]float32, n)
		freq := 440.0
		for i := 0; i < n; i++ {
			x[i] = float32(math.Sin(2.0 * math.Pi * freq * float64(i) / float64(srcSR)))
		}
		y := ResampleMono(x, srcSR, DefaultSampleRate)
		wantLen := int(math.Ceil(float64(n) * float64(DefaultSampleRate) / float64(srcSR)))
		if len(y) != wantLen {
			t.Fatalf("srcSR=%d: len=%d, want %d", srcSR, len(y), wantLen)
		}
		// Check interior samples away from edge transients
		var maxErr float64
		for i := 200; i < len(y)-200; i++ {
			want := math.Sin(2.0 * math.Pi * freq * float64(i) / float64(DefaultSampleRate))
			if d := math.Abs(float64(y[i]) - want); d > maxErr {
				maxErr = d
			}
		}
		if maxErr > 1e-3 {
			t.Fatalf("srcSR=%d: interior sine max err = %g > 1e-3", srcSR, maxErr)
		}
	}
}

func TestRealFFT32AndSIMDKernelParity(t *testing.T) {
	// 1. RealFFT32Plan vs float64 RealFFTPlan
	n := 1024
	p64 := NewRealFFTPlan(n)
	p32 := NewRealFFT32Plan(n)
	x64 := make([]float64, n)
	x32 := make([]float32, n)
	for i := 0; i < n; i++ {
		v := math.Sin(2*math.Pi*13*float64(i)/float64(n)) + 0.4*math.Cos(2*math.Pi*97*float64(i)/float64(n)) - 0.2*math.Sin(2*math.Pi*211*float64(i)/float64(n))
		x64[i] = v
		x32[i] = float32(v)
	}
	re64, im64 := make([]float64, n/2+1), make([]float64, n/2+1)
	re32, im32 := make([]float32, n/2+1), make([]float32, n/2+1)
	p64.Forward(x64, re64, im64)
	p32.Forward(x32, re32, im32)
	var maxFFT float64
	for k := 0; k <= n/2; k++ {
		if d := math.Abs(float64(re32[k]) - re64[k]); d > maxFFT {
			maxFFT = d
		}
		if d := math.Abs(float64(im32[k]) - im64[k]); d > maxFFT {
			maxFFT = d
		}
	}
	if maxFFT > 5e-4 {
		t.Fatalf("RealFFT32 vs float64 max diff = %g > 5e-4", maxFFT)
	}

	// 2. dotF32Fast vs scalar across odd & aligned lengths
	for _, m := range []int{1, 3, 4, 7, 15, 16, 17, 33, 69, 128} {
		a := make([]float32, m)
		b := make([]float32, m)
		for i := 0; i < m; i++ {
			a[i] = float32(math.Sin(float64(i+1) * 0.31))
			b[i] = float32(math.Cos(float64(i+1) * 0.17))
		}
		got := dotF32Fast(a, b)
		want := dotF32Scalar(a, b)
		if d := math.Abs(float64(got - want)); d > 1e-4 {
			t.Fatalf("dotF32Fast len=%d: got=%v want=%v diff=%g", m, got, want, d)
		}
	}

	// 3. resampleDecim2SymFast vs scalar
	half := 34
	taps := 2*half + 1
	nOut := 131
	src := make([]float32, 2*nOut+taps)
	for i := range src {
		src[i] = float32(math.Sin(float64(i) * 0.13))
	}
	fHalf := make([]float32, half)
	for i := range fHalf {
		fHalf[i] = float32(0.01 * math.Cos(float64(i)*0.2))
	}
	fCenter := float32(0.5)
	dstFast := make([]float32, nOut)
	dstRef := make([]float32, nOut)
	resampleDecim2SymFast(src, fHalf, fCenter, dstFast, nOut, half)
	resampleDecim2SymScalar(src, fHalf, fCenter, dstRef, nOut, half)
	for i := range dstFast {
		if d := math.Abs(float64(dstFast[i] - dstRef[i])); d > 1e-5 {
			t.Fatalf("resampleDecim2SymFast[%d]: got=%v want=%v diff=%g", i, dstFast[i], dstRef[i], d)
		}
	}

	// 4. magScaleF32Fast vs scalar
	magFast := make([]float32, n/2+1)
	magRef := make([]float32, n/2+1)
	magScaleF32Fast(re32, im32, magFast, 0.25, n/2+1)
	magScaleF32Scalar(re32, im32, magRef, 0.25, n/2+1)
	for i := range magFast {
		if d := math.Abs(float64(magFast[i] - magRef[i])); d > 1e-5 {
			t.Fatalf("magScaleF32Fast[%d]: got=%v want=%v diff=%g", i, magFast[i], magRef[i], d)
		}
	}

	// 5. onsetFluxFast vs exact float64 math.Log1p(100*sqrt(r^2+i^2))
	nBins := 509
	prevFast := make([]float32, nBins)
	prev64 := make([]float64, nBins)
	onsetFluxFast(re32[2:2+nBins], im32[2:2+nBins], prevFast, nBins, true)
	for k := 0; k < nBins; k++ {
		rk, ik := float64(re32[2+k]), float64(im32[2+k])
		prev64[k] = math.Log1p(100.0 * math.Sqrt(rk*rk+ik*ik))
	}
	re2 := make([]float32, nBins)
	im2 := make([]float32, nBins)
	for k := 0; k < nBins; k++ {
		re2[k] = re32[2+k]*1.35 + 0.05
		im2[k] = im32[2+k]*0.8 - 0.03
	}
	fluxFast := onsetFluxFast(re2, im2, prevFast, nBins, false)
	var flux64 float64
	for k := 0; k < nBins; k++ {
		rk, ik := float64(re2[k]), float64(im2[k])
		lv := math.Log1p(100.0 * math.Sqrt(rk*rk+ik*ik))
		if d := lv - prev64[k]; d > 0 {
			flux64 += d
		}
	}
	if d := math.Abs(float64(fluxFast) - flux64); d > 5e-3 {
		t.Fatalf("onsetFluxFast=%v vs float64=%v (diff=%g)", fluxFast, flux64, d)
	}

	// 6. Scalar tails after each possible SIMD remainder, with offset slices,
	// inactive lanes and rising/falling bins between the two onset frames.
	for _, m := range []int{0, 1, 3, 4, 5, 6, 7, 8, 31, 513} {
		r, i := make([]float32, m+1)[1:], make([]float32, m+1)[1:]
		a, b := make([]float32, m+2), make([]float32, m+2)
		a[0], a[m+1] = -1, -2
		check := func(label string) {
			t.Helper()
			if a[0] != -1 || a[m+1] != -2 {
				t.Fatalf("%s n=%d: wrote outside destination", label, m)
			}
			for k := 1; k <= m; k++ {
				if !(math.Abs(float64(a[k]-b[k])) <= 2e-6) {
					t.Fatalf("%s n=%d bin=%d: got=%g want=%g", label, m, k-1, a[k], b[k])
				}
			}
		}
		for k := range r {
			r[k], i[k] = float32(k%11)*0.8, float32(k%3)*-0.7
		}
		magScaleF32Fast(r, i, a[1:m+1], 0.75, m)
		magScaleF32Scalar(r, i, b[1:m+1], 0.75, m)
		check("magScale")
		if got := onsetFluxFast(r, i, a[1:m+1], m, true); got != 0 {
			t.Fatalf("init n=%d: nonzero flux %g", m, got)
		}
		onsetFluxScalar(r, i, b[1:m+1], m, true)
		check("init")
		for k := range r {
			r[k], i[k] = float32(k%5)*1.2, float32(k%7)*1e-7
		}
		got := onsetFluxFast(r, i, a[1:m+1], m, false)
		want := onsetFluxScalar(r, i, b[1:m+1], m, false)
		check("update")
		if !(math.Abs(float64(got-want)) <= 2e-5*(1+float64(want))) {
			t.Fatalf("flux n=%d: got=%g want=%g", m, got, want)
		}
	}
}

// A pure scalar fallback can pass numerical parity. Require the ARM64 stage
// to actually accept the packed twiddles produced by the plan, then compare
// the public path to a plan forced through the scalar stage implementation.
func TestARM64Radix4Dispatch(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("ARM64 ASIMD dispatch")
	}
	for _, n := range []int{32, 128, 1024, 2048} {
		p, ref := NewRealFFT32Plan(n), NewRealFFT32Plan(n)
		for i, st := range p.stages {
			if st.q < 4 {
				continue
			}
			if !fft32Radix4StageFast(p.zRe, p.zIm, st.packed, p.half, st.q) {
				t.Fatalf("n=%d q=%d: eligible ARM64 radix-4 stage fell back to scalar", n, st.q)
			}
			ref.stages[i].packed = nil
		}
		x, win := make([]float32, n), make([]float32, n)
		for k := range x {
			x[k] = float32(math.Sin(float64(k*k) * 0.037))
			win[k] = float32(k) / float32(n)
		}
		re, im := make([]float32, p.half+1), make([]float32, p.half+1)
		wantR, wantI := make([]float32, p.half+1), make([]float32, p.half+1)
		p.ForwardWindowed(x, win, re, im)
		ref.ForwardWindowed(x, win, wantR, wantI)
		for k := range re {
			if !(math.Hypot(float64(re[k]-wantR[k]), float64(im[k]-wantI[k])) <= 5e-5) {
				t.Fatalf("n=%d bin=%d: got=(%g,%g) scalar=(%g,%g)", n, k, re[k], im[k], wantR[k], wantI[k])
			}
		}
	}
}

func TestSumSqF32(t *testing.T) {
	for _, n := range []int{0, 1, 3, 4, 7, 15, 16, 17, 1023, 1024, 1025, 2501} {
		buf := make([]float32, n+2)
		xs := buf[1 : n+1]
		for i := range xs {
			xs[i] = float32(math.Sin(float64(i+1)*0.19) * 0.9)
		}
		got := SumSqF32(xs)
		want := sumSqF32Scalar(xs)
		tol := 1e-5 * (1.0 + want)
		if math.Abs(got-want) > tol {
			t.Fatalf("SumSqF32 n=%d: got=%v want=%v diff=%g", n, got, want, math.Abs(got-want))
		}
	}
}

func TestLog1pVecF32(t *testing.T) {
	samples := []float32{-2.0, -0.0, 0.0, 1e-6, 5e-4, 9.99e-4, 1.001e-3, 0.05, 0.5, 1.0, 3.7, 100.0, 5000.0}
	for _, n := range []int{0, 1, 3, 4, 5, 8, 17, 128, 131} {
		raw := make([]float32, n+2)
		raw[0], raw[n+1] = -99, -77
		for k := 0; k < n; k++ {
			raw[k+1] = samples[k%len(samples)]
		}
		got := make([]float32, len(raw))
		want := make([]float32, len(raw))
		copy(got, raw)
		copy(want, raw)
		log1pVecF32Fast(got[1:n+1], n)
		log1pVecF32Scalar(want[1:n+1], n)
		if got[0] != -99 || got[n+1] != -77 {
			t.Fatalf("log1pVecF32Fast n=%d wrote outside bounds", n)
		}
		for k := 1; k <= n; k++ {
			if math.Abs(float64(got[k]-want[k])) > 1e-6 {
				t.Fatalf("log1pVecF32 n=%d idx=%d x=%g: got=%g want=%g", n, k-1, raw[k], got[k], want[k])
			}
		}
	}
}

func TestUnpackRealSIMDParity(t *testing.T) {
	for _, n := range []int{8, 16, 32, 64, 256, 1024, 2048} {
		p32 := NewRealFFT32Plan(n)
		p64 := NewRealFFTPlan(n)
		x32 := make([]float32, n)
		x64 := make([]float64, n)
		for i := range x32 {
			v := math.Sin(float64(i)*0.27+0.3) + 0.5*math.Cos(float64(i)*1.13)
			x32[i] = float32(v)
			x64[i] = v
		}
		re32, im32 := make([]float32, p32.half+1), make([]float32, p32.half+1)
		re64, im64 := make([]float64, p32.half+1), make([]float64, p32.half+1)
		p32.Forward(x32, re32, im32)
		p64.Forward(x64, re64, im64)
		for k := 0; k <= p32.half; k++ {
			if d := math.Hypot(float64(re32[k])-re64[k], float64(im32[k])-im64[k]); d > 6e-4 {
				t.Fatalf("unpackReal n=%d bin=%d: got=(%g,%g) want=(%g,%g) diff=%g", n, k, re32[k], im32[k], re64[k], im64[k], d)
			}
		}
	}
}

func TestSplitDecim2AndPolyBatchResampler(t *testing.T) {
	for _, nPairs := range []int{0, 1, 3, 4, 7, 8, 15, 33} {
		src := make([]float32, 2*nPairs+2)[1:]
		even := make([]float32, nPairs+2)
		odd := make([]float32, nPairs+2)
		evenW := make([]float32, nPairs+2)
		oddW := make([]float32, nPairs+2)
		even[0], even[nPairs+1] = -3, -4
		odd[0], odd[nPairs+1] = -5, -6
		for i := 0; i < 2*nPairs; i++ {
			src[i] = float32(i)*0.5 - 1.25
		}
		deinterleaveF32Fast(src[:2*nPairs], even[1:nPairs+1], odd[1:nPairs+1], nPairs)
		deinterleaveF32Scalar(src[:2*nPairs], evenW[1:nPairs+1], oddW[1:nPairs+1], nPairs)
		if even[0] != -3 || even[nPairs+1] != -4 || odd[0] != -5 || odd[nPairs+1] != -6 {
			t.Fatalf("deinterleaveF32Fast nPairs=%d wrote outside bounds", nPairs)
		}
		for i := 1; i <= nPairs; i++ {
			if even[i] != evenW[i] || odd[i] != oddW[i] {
				t.Fatalf("deinterleave nPairs=%d i=%d: got=(%g,%g) want=(%g,%g)", nPairs, i-1, even[i], odd[i], evenW[i], oddW[i])
			}
		}
	}

	for _, half := range []int{1, 2, 7, 8, 16, 17, 34} {
		for _, nOut := range []int{0, 1, 4, 7, 8, 12, 13, 131} {
			nPairs := nOut + half
			src := make([]float32, 2*nPairs+4)
			for i := range src {
				src[i] = float32(math.Sin(float64(i) * 0.21))
			}
			even := make([]float32, nOut+half)
			odd := make([]float32, nOut+half)
			for i := 0; i < nOut+half-1; i++ {
				even[i] = src[2*i]
				odd[i] = src[2*i+1]
			}
			if nOut+half-1 >= 0 {
				even[nOut+half-1] = src[2*(nOut+half-1)]
			}
			nEven := (half + 1) >> 1
			nOdd := half >> 1
			fe := make([]float32, nEven)
			fo := make([]float32, nOdd)
			for m := range fe {
				fe[m] = float32(0.02 * math.Cos(float64(m)*0.3))
			}
			for m := range fo {
				fo[m] = float32(-0.015 * math.Sin(float64(m)*0.4))
			}
			dst := make([]float32, nOut+2)
			want := make([]float32, nOut+2)
			dst[0], dst[nOut+1] = -9, -10
			resampleDecim2SymSplitFast(even, odd, fe, fo, 0.45, dst[1:nOut+1], nOut, half)
			resampleDecim2SymSplitScalar(even, odd, fe, fo, 0.45, want[1:nOut+1], nOut, half)
			if dst[0] != -9 || dst[nOut+1] != -10 {
				t.Fatalf("splitDecim2 half=%d nOut=%d wrote out of bounds", half, nOut)
			}
			for j := 1; j <= nOut; j++ {
				if math.Abs(float64(dst[j]-want[j])) > 1e-5 {
					t.Fatalf("splitDecim2 half=%d nOut=%d j=%d: got=%g want=%g", half, nOut, j-1, dst[j], want[j])
				}
			}
		}
	}

	// Direct polyphase batch ASM vs scalar parity (downsample & upsample)
	for _, tc := range []struct {
		taps, up, qStep, rStep, p0, nOut int
	}{
		{75, 147, 2, 26, 11, 200}, // 48000->22050
		{33, 160, 0, 147, 7, 200}, // 44100->48000 upsample
		{65, 1, 4, 0, 0, 120},     // 88200->22050
	} {
		filtFlat := make([]float32, tc.up*tc.taps)
		for i := range filtFlat {
			filtFlat[i] = float32(math.Sin(float64(i)*0.17) * 0.03)
		}
		buf := make([]float32, tc.nOut*(tc.qStep+1)+tc.taps+16)
		for i := range buf {
			buf[i] = float32(math.Cos(float64(i) * 0.23))
		}
		got := make([]float32, tc.nOut+2)
		want := make([]float32, tc.nOut+2)
		got[0], got[tc.nOut+1] = -8, -9
		resamplePolyBatchFast(buf, filtFlat, got[1:tc.nOut+1], tc.nOut, tc.taps, tc.up, tc.qStep, tc.rStep, tc.p0)
		resamplePolyBatchScalar(buf, filtFlat, want[1:tc.nOut+1], tc.nOut, tc.taps, tc.up, tc.qStep, tc.rStep, tc.p0)
		if got[0] != -8 || got[tc.nOut+1] != -9 {
			t.Fatalf("resamplePolyBatchFast %+v wrote out of bounds", tc)
		}
		for i := 1; i <= tc.nOut; i++ {
			if math.Abs(float64(got[i]-want[i])) > 1e-5 {
				t.Fatalf("resamplePolyBatch %+v i=%d: got=%g want=%g", tc, i-1, got[i], want[i])
			}
		}
	}

	// Polyphase batch test across downsampling & upsampling
	for _, cfg := range []struct {
		srcRate, dstRate int
	}{
		{44100, 22050},
		{48000, 22050},
		{96000, 22050},
		{88200, 22050},
		{48000, 44100},
		{44100, 48000},
	} {
		nIn := cfg.srcRate / 2
		in := make([]float32, nIn)
		for i := range in {
			in[i] = float32(0.6*math.Sin(2*math.Pi*440*float64(i)/float64(cfg.srcRate)) + 0.3*math.Cos(2*math.Pi*1200*float64(i)/float64(cfg.srcRate)))
		}
		batchOut := ResampleMono(in, cfg.srcRate, cfg.dstRate)
		rs := NewStreamResampler(cfg.srcRate, cfg.dstRate)
		var streamOut []float32
		chunks := []int{1, 7, 13, 255, 4099, len(in)}
		pos := 0
		ci := 0
		for pos < len(in) {
			sz := chunks[ci%len(chunks)]
			ci++
			if pos+sz > len(in) {
				sz = len(in) - pos
			}
			streamOut = rs.Process(in[pos:pos+sz], streamOut)
			pos += sz
		}
		streamOut = rs.Flush(streamOut)
		if len(batchOut) != len(streamOut) {
			t.Fatalf("%d->%d len mismatch batch=%d stream=%d", cfg.srcRate, cfg.dstRate, len(batchOut), len(streamOut))
		}
		for i := range batchOut {
			if math.Abs(float64(batchOut[i]-streamOut[i])) > 1e-5 {
				t.Fatalf("%d->%d sample %d: batch=%g stream=%g", cfg.srcRate, cfg.dstRate, i, batchOut[i], streamOut[i])
			}
		}
	}
}
