//go:build arm64

package bgxfrontend

//go:noescape
func dotF32NEON64(a, b *float32, n int) float32

//go:noescape
func resampleDecim2SymNEON64(src, fHalf *float32, fCenter float32, dst *float32, nOut, half int)

//go:noescape
func magScaleF32NEON64(re, im, dst *float32, scale float32, n int)

//go:noescape
func onsetFluxNEON64(re, im, prevLog, coeffs *float32, n, initOnly int) float32

//go:noescape
func fft32Radix4StageNEON64(re, im, stageW *float32, nGroups, q int)

//go:noescape
func sumSqBlockNEON64(a *float32, n int) float32

//go:noescape
func log1pVecF32NEON64(x, coeffs *float32, n int)

//go:noescape
func unpackRealNEON64(zRe, zIm, rCos, rSin, outRe, outIm *float32, half, nSIMD int)

//go:noescape
func deinterleaveF32NEON64(src, even, odd *float32, nPairs int)

//go:noescape
func resampleDecim2SymSplitNEON64(even, odd, fEven, fOdd *float32, fCenter float32, dst *float32, nOut, half int)

//go:noescape
func resamplePolyBatchNEON64(buf, filtFlat, dst *float32, nOut, taps, up, qStep, rStep, p0 int)

// [c8, c7, c6, c5, c4, c3, c2, ln2] matching fastLog1pf32
var log1pNEONCoeffs = [8]float32{
	-0.10094170272350311,
	0.1645689159631729,
	-0.17350903153419495,
	0.19870620965957642,
	-0.24957844614982605,
	0.3333594501018524,
	-0.5000066757202148,
	0.6931471805599453,
}

func dotF32Fast(a, b []float32) float32 {
	n := len(a)
	if n == 0 {
		return 0
	}
	if n >= 4 {
		return dotF32NEON64(&a[0], &b[0], n)
	}
	return dotF32Scalar(a, b)
}

func resampleDecim2SymFast(src, fHalf []float32, fCenter float32, dst []float32, nOut, half int) {
	if nOut >= 4 && half > 0 {
		if half <= 64 {
			const chunkOut = 256
			var evenBuf, oddBuf [chunkOut + 64]float32
			var feBuf, foBuf [32]float32
			nEven := (half + 1) >> 1
			nOdd := half >> 1
			for m := 0; m < nEven; m++ {
				feBuf[m] = fHalf[2*m]
			}
			for m := 0; m < nOdd; m++ {
				foBuf[m] = fHalf[2*m+1]
			}
			n4 := nOut &^ 3
			var oddPtr, foPtr *float32
			oddPtr = &oddBuf[0]
			if nOdd > 0 {
				foPtr = &foBuf[0]
			}
			for done := 0; done < n4; done += chunkOut {
				c := n4 - done
				if c > chunkOut {
					c = chunkOut
				}
				nPairs := c + half - 1
				srcOff := done * 2
				deinterleaveF32NEON64(&src[srcOff], &evenBuf[0], &oddBuf[0], nPairs)
				evenBuf[nPairs] = src[srcOff+2*nPairs]
				resampleDecim2SymSplitNEON64(&evenBuf[0], oddPtr, &feBuf[0], foPtr, fCenter, &dst[done], c, half)
			}
			if n4 < nOut {
				resampleDecim2SymScalar(src[n4*2:], fHalf, fCenter, dst[n4:], nOut-n4, half)
			}
			return
		}
		n4 := nOut &^ 3
		resampleDecim2SymNEON64(&src[0], &fHalf[0], fCenter, &dst[0], n4, half)
		if n4 < nOut {
			resampleDecim2SymScalar(src[n4*2:], fHalf, fCenter, dst[n4:], nOut-n4, half)
		}
		return
	}
	resampleDecim2SymScalar(src, fHalf, fCenter, dst, nOut, half)
}

func magScaleF32Fast(re, im, dst []float32, scale float32, n int) {
	if n < 4 {
		magScaleF32Scalar(re, im, dst, scale, n)
		return
	}
	_ = re[n-1]
	_ = im[n-1]
	_ = dst[n-1]
	n4 := n &^ 3
	magScaleF32NEON64(&re[0], &im[0], &dst[0], scale, n4)
	if n4 < n {
		magScaleF32Scalar(re[n4:], im[n4:], dst[n4:], scale, n-n4)
	}
}

func onsetFluxFast(re, im, prevLog []float32, n int, initOnly bool) float32 {
	if n < 4 {
		return onsetFluxScalar(re, im, prevLog, n, initOnly)
	}
	_ = re[n-1]
	_ = im[n-1]
	_ = prevLog[n-1]
	n4 := n &^ 3
	flag := 0
	if initOnly {
		flag = 1
	}
	flux := onsetFluxNEON64(&re[0], &im[0], &prevLog[0], &log1pNEONCoeffs[0], n4, flag)
	if n4 < n {
		flux += onsetFluxScalar(re[n4:], im[n4:], prevLog[n4:], n-n4, initOnly)
	}
	return flux
}

func fft32Radix4StageFast(re, im, stageW []float32, n, q int) bool {
	// Each group spans 4*q complex bins and reuses 6*q packed floats.
	if q < 4 || q%4 != 0 || q > n/4 || n%(4*q) != 0 ||
		n > len(re) || n > len(im) || q > len(stageW)/6 {
		return false
	}
	fft32Radix4StageNEON64(&re[0], &im[0], &stageW[0], n/(4*q), q)
	return true
}

func sumSqF32Fast(xs []float32) float64 {
	n := len(xs)
	if n < 4 {
		return sumSqF32Scalar(xs)
	}
	const chunk = 1024
	var sum float64
	for i := 0; i < n; i += chunk {
		m := n - i
		if m > chunk {
			m = chunk
		}
		if m >= 4 {
			sum += float64(sumSqBlockNEON64(&xs[i], m))
		} else {
			sum += sumSqF32Scalar(xs[i:])
		}
	}
	return sum
}

func log1pVecF32Fast(x []float32, n int) {
	if n < 4 {
		log1pVecF32Scalar(x, n)
		return
	}
	_ = x[n-1]
	n4 := n &^ 3
	log1pVecF32NEON64(&x[0], &log1pNEONCoeffs[0], n4)
	if n4 < n {
		log1pVecF32Scalar(x[n4:], n-n4)
	}
}

func unpackRealFast(zRe, zIm, rCos, rSin, outRe, outIm []float32, half int) int {
	quarter := half >> 1
	if quarter < 7 {
		return 0
	}
	nSIMD := (quarter - 3) &^ 3
	if nSIMD < 4 {
		return 0
	}
	_ = zRe[half-1]
	_ = zIm[half-1]
	_ = rCos[nSIMD]
	_ = rSin[nSIMD]
	_ = outRe[half]
	_ = outIm[half]
	unpackRealNEON64(&zRe[0], &zIm[0], &rCos[0], &rSin[0], &outRe[0], &outIm[0], half, nSIMD)
	return nSIMD
}

func deinterleaveF32Fast(src, even, odd []float32, nPairs int) {
	if nPairs < 4 {
		deinterleaveF32Scalar(src, even, odd, nPairs)
		return
	}
	_ = src[2*nPairs-1]
	_ = even[nPairs-1]
	_ = odd[nPairs-1]
	deinterleaveF32NEON64(&src[0], &even[0], &odd[0], nPairs)
}

func resampleDecim2SymSplitFast(even, odd, fEven, fOdd []float32, fCenter float32, dst []float32, nOut, half int) {
	if nOut >= 4 && half > 0 {
		n4 := nOut &^ 3
		nEven := (half + 1) >> 1
		nOdd := half >> 1
		_ = even[n4+half-1]
		_ = fEven[nEven-1]
		_ = dst[n4-1]
		var oddPtr, foPtr *float32
		if nOdd > 0 {
			_ = odd[n4+half-2]
			_ = fOdd[nOdd-1]
			oddPtr = &odd[0]
			foPtr = &fOdd[0]
		} else if len(odd) > 0 {
			_ = odd[n4+half-2]
			oddPtr = &odd[0]
		}
		resampleDecim2SymSplitNEON64(&even[0], oddPtr, &fEven[0], foPtr, fCenter, &dst[0], n4, half)
		if n4 < nOut {
			var oddTail []float32
			if len(odd) > n4 {
				oddTail = odd[n4:]
			}
			resampleDecim2SymSplitScalar(even[n4:], oddTail, fEven, fOdd, fCenter, dst[n4:], nOut-n4, half)
		}
		return
	}
	resampleDecim2SymSplitScalar(even, odd, fEven, fOdd, fCenter, dst, nOut, half)
}

func resamplePolyBatchFast(buf, filtFlat, dst []float32, nOut, taps, up, qStep, rStep, p0 int) {
	if nOut <= 0 || taps <= 0 {
		return
	}
	_ = dst[nOut-1]
	_ = filtFlat[up*taps-1]
	resamplePolyBatchNEON64(&buf[0], &filtFlat[0], &dst[0], nOut, taps, up, qStep, rStep, p0)
}
