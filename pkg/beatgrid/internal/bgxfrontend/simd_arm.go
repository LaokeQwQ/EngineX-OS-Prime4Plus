//go:build arm

package bgxfrontend

import (
	"encoding/binary"
	"os"
)

var hasNEON = detectARMv7NEON()

// detectARMv7NEON reads Linux /proc/self/auxv AT_HWCAP (type 16) and checks HWCAP_NEON (bit 12).
func detectARMv7NEON() bool {
	data, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return false
	}
	for i := 0; i+8 <= len(data); i += 8 {
		tag := binary.LittleEndian.Uint32(data[i : i+4])
		val := binary.LittleEndian.Uint32(data[i+4 : i+8])
		if tag == 0 {
			break
		}
		if tag == 16 { // AT_HWCAP
			return (val & (1 << 12)) != 0 // HWCAP_NEON
		}
	}
	return false
}

//go:noescape
func dotF32NEON(a, b *float32, n int) float32

//go:noescape
func resampleDecim2SymNEON(src, fHalf *float32, fCenter float32, dst *float32, nOut, half int)

//go:noescape
func magScaleF32NEON(re, im, dst *float32, scale float32, n int)

//go:noescape
func onsetFluxNEON(re, im, prevLog, coeffs *float32, n, initOnly int) float32

//go:noescape
func fft32Radix4StageNEON(re, im, stageW *float32, nGroups, q int)

//go:noescape
func sumSqBlockNEON(a *float32, n int) float32

//go:noescape
func log1pVecF32NEON(x, coeffs *float32, n int)

//go:noescape
func unpackRealNEON(zRe, zIm, rCos, rSin, outRe, outIm *float32, half, nSIMD int)

//go:noescape
func deinterleaveF32NEON(src, even, odd *float32, nPairs int)

//go:noescape
func resampleDecim2SymSplitNEON(even, odd, fEven, fOdd *float32, fCenter float32, dst *float32, nOut, half int)

//go:noescape
func resamplePolyBatchNEON(buf, filtFlat, dst *float32, nOut, taps, up, qStep, rStep, p0 int)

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
	if hasNEON && n >= 4 {
		return dotF32NEON(&a[0], &b[0], n)
	}
	return dotF32Scalar(a, b)
}

func resampleDecim2SymFast(src, fHalf []float32, fCenter float32, dst []float32, nOut, half int) {
	if hasNEON && nOut >= 4 && half > 0 {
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
				deinterleaveF32NEON(&src[srcOff], &evenBuf[0], &oddBuf[0], nPairs)
				evenBuf[nPairs] = src[srcOff+2*nPairs]
				resampleDecim2SymSplitNEON(&evenBuf[0], oddPtr, &feBuf[0], foPtr, fCenter, &dst[done], c, half)
			}
			if n4 < nOut {
				resampleDecim2SymScalar(src[n4*2:], fHalf, fCenter, dst[n4:], nOut-n4, half)
			}
			return
		}
		n4 := nOut &^ 3
		resampleDecim2SymNEON(&src[0], &fHalf[0], fCenter, &dst[0], n4, half)
		if n4 < nOut {
			resampleDecim2SymScalar(src[n4*2:], fHalf, fCenter, dst[n4:], nOut-n4, half)
		}
		return
	}
	resampleDecim2SymScalar(src, fHalf, fCenter, dst, nOut, half)
}

func magScaleF32Fast(re, im, dst []float32, scale float32, n int) {
	if hasNEON && n >= 4 {
		n4 := n &^ 3
		magScaleF32NEON(&re[0], &im[0], &dst[0], scale, n4)
		if n4 < n {
			magScaleF32Scalar(re[n4:], im[n4:], dst[n4:], scale, n-n4)
		}
		return
	}
	magScaleF32Scalar(re, im, dst, scale, n)
}

func onsetFluxFast(re, im, prevLog []float32, n int, initOnly bool) float32 {
	if hasNEON && n >= 4 {
		n4 := n &^ 3
		flag := 0
		if initOnly {
			flag = 1
		}
		acc := onsetFluxNEON(&re[0], &im[0], &prevLog[0], &log1pNEONCoeffs[0], n4, flag)
		if n4 < n {
			acc += onsetFluxScalar(re[n4:], im[n4:], prevLog[n4:], n-n4, initOnly)
		}
		return acc
	}
	return onsetFluxScalar(re, im, prevLog, n, initOnly)
}

func fft32Radix4StageFast(re, im, stageW []float32, n, q int) bool {
	if !hasNEON || q < 4 || q%4 != 0 || len(stageW) == 0 {
		return false
	}
	nGroups := n / (q << 2)
	if nGroups <= 0 {
		return false
	}
	fft32Radix4StageNEON(&re[0], &im[0], &stageW[0], nGroups, q)
	return true
}

func sumSqF32Fast(xs []float32) float64 {
	if !hasNEON || len(xs) < 4 {
		return sumSqF32Scalar(xs)
	}
	const chunk = 1024
	var sum float64
	n := len(xs)
	for i := 0; i < n; i += chunk {
		m := n - i
		if m > chunk {
			m = chunk
		}
		if m >= 4 {
			sum += float64(sumSqBlockNEON(&xs[i], m))
		} else {
			sum += sumSqF32Scalar(xs[i:])
		}
	}
	return sum
}

func log1pVecF32Fast(x []float32, n int) {
	if !hasNEON || n < 4 {
		log1pVecF32Scalar(x, n)
		return
	}
	_ = x[n-1]
	n4 := n &^ 3
	log1pVecF32NEON(&x[0], &log1pNEONCoeffs[0], n4)
	if n4 < n {
		log1pVecF32Scalar(x[n4:], n-n4)
	}
}

func unpackRealFast(zRe, zIm, rCos, rSin, outRe, outIm []float32, half int) int {
	quarter := half >> 1
	if !hasNEON || quarter < 7 {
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
	unpackRealNEON(&zRe[0], &zIm[0], &rCos[0], &rSin[0], &outRe[0], &outIm[0], half, nSIMD)
	return nSIMD
}

func deinterleaveF32Fast(src, even, odd []float32, nPairs int) {
	if !hasNEON || nPairs < 4 {
		deinterleaveF32Scalar(src, even, odd, nPairs)
		return
	}
	_ = src[2*nPairs-1]
	_ = even[nPairs-1]
	_ = odd[nPairs-1]
	deinterleaveF32NEON(&src[0], &even[0], &odd[0], nPairs)
}

func resampleDecim2SymSplitFast(even, odd, fEven, fOdd []float32, fCenter float32, dst []float32, nOut, half int) {
	if hasNEON && nOut >= 4 && half > 0 {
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
		resampleDecim2SymSplitNEON(&even[0], oddPtr, &fEven[0], foPtr, fCenter, &dst[0], n4, half)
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
	if !hasNEON || nOut <= 0 || taps <= 0 {
		resamplePolyBatchScalar(buf, filtFlat, dst, nOut, taps, up, qStep, rStep, p0)
		return
	}
	_ = dst[nOut-1]
	_ = filtFlat[up*taps-1]
	resamplePolyBatchNEON(&buf[0], &filtFlat[0], &dst[0], nOut, taps, up, qStep, rStep, p0)
}
