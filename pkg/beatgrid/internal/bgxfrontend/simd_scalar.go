package bgxfrontend

import "math"

func dotF32Scalar(a, b []float32) float32 {
	n := len(a)
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+3 < n; i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	s := (s0 + s1) + (s2 + s3)
	for ; i < n; i++ {
		s += a[i] * b[i]
	}
	return s
}

func resampleDecim2SymScalar(src, fHalf []float32, fCenter float32, dst []float32, nOut, half int) {
	taps := 2*half + 1
	last := taps - 1
	if half > 0 {
		_ = fHalf[half-1]
	}
	j := 0
	for ; j+1 < nOut; j += 2 {
		s0 := src[j*2 : j*2+taps]
		s1 := src[j*2+2 : j*2+2+taps]
		_ = s0[last]
		_ = s1[last]
		a0, a1, a2, a3 := fCenter*s0[half], float32(0), float32(0), float32(0)
		b0, b1, b2, b3 := fCenter*s1[half], float32(0), float32(0), float32(0)
		k := 0
		r := last
		for ; k+3 < half; k, r = k+4, r-4 {
			f0, f1, f2, f3 := fHalf[k], fHalf[k+1], fHalf[k+2], fHalf[k+3]
			a0 += f0 * (s0[k] + s0[r])
			a1 += f1 * (s0[k+1] + s0[r-1])
			a2 += f2 * (s0[k+2] + s0[r-2])
			a3 += f3 * (s0[k+3] + s0[r-3])
			b0 += f0 * (s1[k] + s1[r])
			b1 += f1 * (s1[k+1] + s1[r-1])
			b2 += f2 * (s1[k+2] + s1[r-2])
			b3 += f3 * (s1[k+3] + s1[r-3])
		}
		for ; k < half; k, r = k+1, r-1 {
			fk := fHalf[k]
			a0 += fk * (s0[k] + s0[r])
			b0 += fk * (s1[k] + s1[r])
		}
		dst[j] = (a0 + a1) + (a2 + a3)
		dst[j+1] = (b0 + b1) + (b2 + b3)
	}
	for ; j < nOut; j++ {
		s0 := src[j*2 : j*2+taps]
		_ = s0[last]
		acc := fCenter * s0[half]
		for k := 0; k < half; k++ {
			acc += fHalf[k] * (s0[k] + s0[last-k])
		}
		dst[j] = acc
	}
}

func magScaleF32Scalar(re, im, dst []float32, scale float32, n int) {
	if n <= 0 {
		return
	}
	_ = re[n-1]
	_ = im[n-1]
	_ = dst[n-1]
	for k := 0; k < n; k++ {
		rk, ik := re[k], im[k]
		dst[k] = float32(math.Sqrt(float64(rk*rk+ik*ik))) * scale
	}
}

func onsetFluxScalar(re, im, prevLog []float32, n int, initOnly bool) float32 {
	if n <= 0 {
		return 0
	}
	_ = re[n-1]
	_ = im[n-1]
	_ = prevLog[n-1]
	if initOnly {
		for k := 0; k < n; k++ {
			rk, ik := re[k], im[k]
			mag := float32(math.Sqrt(float64(rk*rk + ik*ik)))
			prevLog[k] = fastLog1pf32(100.0 * mag)
		}
		return 0
	}
	var flux float32
	for k := 0; k < n; k++ {
		rk, ik := re[k], im[k]
		mag := float32(math.Sqrt(float64(rk*rk + ik*ik)))
		lv := fastLog1pf32(100.0 * mag)
		diff := lv - prevLog[k]
		if diff > 0 {
			flux += diff
		}
		prevLog[k] = lv
	}
	return flux
}

// SumSqF32 returns the sum of squares sum_i float64(xs[i])*float64(xs[i]).
func SumSqF32(xs []float32) float64 {
	return sumSqF32Fast(xs)
}

func sumSqF32Scalar(xs []float32) float64 {
	var s0, s1, s2, s3 float64
	i := 0
	n := len(xs)
	for ; i+3 < n; i += 4 {
		v0, v1, v2, v3 := float64(xs[i]), float64(xs[i+1]), float64(xs[i+2]), float64(xs[i+3])
		s0 += v0 * v0
		s1 += v1 * v1
		s2 += v2 * v2
		s3 += v3 * v3
	}
	sum := (s0 + s1) + (s2 + s3)
	for ; i < n; i++ {
		v := float64(xs[i])
		sum += v * v
	}
	return sum
}

func log1pVecF32Scalar(x []float32, n int) {
	if n <= 0 {
		return
	}
	_ = x[n-1]
	for k := 0; k < n; k++ {
		x[k] = fastLog1pf32(x[k])
	}
}

func unpackRealScalar(zRe, zIm, rCos, rSin, outRe, outIm []float32, half, limit int) {
	if limit <= 0 {
		return
	}
	_ = outRe[half]
	_ = outIm[half]
	for k := 1; k <= limit; k++ {
		mk := half - k
		zrK, ziK := zRe[k], zIm[k]
		zrM, ziM := zRe[mk], zIm[mk]

		er := float32(0.5) * (zrK + zrM)
		ei := float32(0.5) * (ziK - ziM)
		or := float32(0.5) * (ziK + ziM)
		oi := float32(-0.5) * (zrK - zrM)

		wr := rCos[k]
		wi := -rSin[k]
		tr := wr*or - wi*oi
		ti := wr*oi + wi*or

		outRe[k] = er + tr
		outIm[k] = ei + ti
		outRe[mk] = er - tr
		outIm[mk] = -ei + ti
	}
}

func deinterleaveF32Scalar(src, even, odd []float32, nPairs int) {
	if nPairs <= 0 {
		return
	}
	_ = src[2*nPairs-1]
	_ = even[nPairs-1]
	_ = odd[nPairs-1]
	for i := 0; i < nPairs; i++ {
		even[i] = src[2*i]
		odd[i] = src[2*i+1]
	}
}

func resampleDecim2SymSplitScalar(even, odd, fEven, fOdd []float32, fCenter float32, dst []float32, nOut, half int) {
	if nOut <= 0 || half <= 0 {
		return
	}
	_ = dst[nOut-1]
	cOff := half >> 1
	cSrc := even
	if half&1 != 0 {
		cSrc = odd
	}
	nEven := (half + 1) >> 1
	nOdd := half >> 1
	for j := 0; j < nOut; j++ {
		acc := fCenter * cSrc[j+cOff]
		for m := 0; m < nEven; m++ {
			acc += fEven[m] * (even[j+m] + even[j+half-m])
		}
		for m := 0; m < nOdd; m++ {
			acc += fOdd[m] * (odd[j+m] + odd[j+half-1-m])
		}
		dst[j] = acc
	}
}

func resamplePolyBatchScalar(buf, filtFlat, dst []float32, nOut, taps, up, qStep, rStep, p0 int) {
	if nOut <= 0 {
		return
	}
	_ = dst[nOut-1]
	off := 0
	p := p0
	for k := 0; k < nOut; k++ {
		row := filtFlat[p*taps : (p+1)*taps]
		dst[k] = dotF32Fast(row, buf[off:off+taps])
		off += qStep
		p += rStep
		if p >= up {
			p -= up
			off++
		}
	}
}
