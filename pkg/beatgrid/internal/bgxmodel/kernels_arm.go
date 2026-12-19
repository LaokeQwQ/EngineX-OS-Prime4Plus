//go:build arm

package bgxmodel

import (
	"encoding/binary"
	"os"
)

var hasNEON = detectARMv7NEON()

func hasDotProd() bool           { return false }
func hasHardwareDotProd() bool   { return false }
func setSDOTForTest(bool) func() { return func() {} }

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
func sgemmMicro4x8NEON(a, w, c *float32, kPad, ldaBytes, ldcBytes int)

//go:noescape
func sgemmMicro1x8NEON(a, w, c *float32, kPad int)

//go:noescape
func diagSSMTileNEON(x, buf, params, state *float32, tb, hVec4, deltaRowBytes, addToBuf int)

//go:noescape
func geluInplaceNEON(x, coeffs *float32, n4 int)

//go:noescape
func addBiasGeluRowsNEON(data, bias, coeffs *float32, rows, cols4, deltaRowBytes int)

//go:noescape
func gluResidualNEON(x, oA, oG, bA, bG, coeffs *float32, n4 int)

//go:noescape
func gluResidualTileNEON(x, oA, oG, bA, bG, coeffs *float32, tb, h4, xDeltaBytes, pwDeltaBytes int)

//go:noescape
func bnInRowsNEON(src, dst, scale, bias *float32, rows, srcDeltaBytes, dstDeltaBytes int)

// 16 float32 constants packed for q4..q7 (d8..d15):
var actNEONCoeffs = [16]float32{
	1.0000020265579224,
	0.6931144595146179,
	0.240193173289299,
	0.055955175310373306,
	0.009760084562003613,
	1.4426950408889634,
	1.0,
	-86.0,
	86.0,
	127.5,
	127.0,
	1.5957691216,
	0.0713548163,
	0, 0, 0,
}

func sgemmPackedFast(a []float32, m, lda int, wPacked []float32, nPad, kPad int, c []float32, ldc int) {
	if !hasNEON || m <= 0 || nPad == 0 || kPad == 0 {
		sgemmPackedScalar(a, m, lda, wPacked, nPad, kPad, c, ldc)
		return
	}
	nPanels := nPad / 8
	ldaBytes := lda * 4
	ldcBytes := ldc * 4
	for p := 0; p < nPanels; p++ {
		nOff := p * 8
		wPtr := &wPacked[p*kPad*8]
		row := 0
		for ; row+3 < m; row += 4 {
			sgemmMicro4x8NEON(&a[row*lda], wPtr, &c[row*ldc+nOff], kPad, ldaBytes, ldcBytes)
		}
		for ; row < m; row++ {
			sgemmMicro1x8NEON(&a[row*lda], wPtr, &c[row*ldc+nOff], kPad)
		}
	}
}

func sgemmPackedI8Fast(a []float32, m, lda int, w *packedMatrix, c []float32, ldc int, _ *sgemmI8Scratch) {
	sgemmPackedFast(a, m, lda, w.data, w.nPad, w.kPad, c, ldc)
}

const arm32SSMTile = 64

func diagSSMPassFast(x, buf, params, state []float32, T, hPad int, backward bool) {
	if T <= 0 || hPad <= 0 {
		return
	}
	if !hasNEON || hPad%4 != 0 {
		diagSSMPassScalar(x, buf, params, state, T, hPad, backward)
		return
	}
	hVec4 := hPad / 4
	hPadBytes := hPad * 4
	if !backward {
		for t0 := 0; t0 < T; t0 += arm32SSMTile {
			tb := T - t0
			if tb > arm32SSMTile {
				tb = arm32SSMTile
			}
			off := t0 * hPad
			diagSSMTileNEON(&x[off], &buf[off], &params[0], &state[0], tb, hVec4, hPadBytes, 0)
		}
	} else {
		for t1 := T; t1 > 0; t1 -= arm32SSMTile {
			tb := arm32SSMTile
			if tb > t1 {
				tb = t1
			}
			off := (t1 - 1) * hPad
			diagSSMTileNEON(&x[off], &buf[off], &params[0], &state[0], tb, hVec4, -hPadBytes, 1)
		}
	}
}

func diagSSMFwdBwdGeluFast(x, buf, fwParams, bwParams, fwState, bwState []float32, T, h, hPad int) {
	if T <= 0 || hPad <= 0 {
		return
	}
	for k := range fwState {
		fwState[k] = 0
	}
	for k := range bwState {
		bwState[k] = 0
	}
	if !hasNEON || hPad%4 != 0 {
		diagSSMPassScalar(x, buf, fwParams, fwState, T, hPad, false)
		diagSSMPassScalar(x, buf, bwParams, bwState, T, hPad, true)
		geluInplaceScalar(buf, T*hPad)
	} else {
		hVec4 := hPad / 4
		hPadBytes := hPad * 4
		for t0 := 0; t0 < T; t0 += arm32SSMTile {
			tb := T - t0
			if tb > arm32SSMTile {
				tb = arm32SSMTile
			}
			off := t0 * hPad
			diagSSMTileNEON(&x[off], &buf[off], &fwParams[0], &fwState[0], tb, hVec4, hPadBytes, 0)
		}
		// Backward pass runs L1-hot tile GELU immediately after each 64-frame tile finishes.
		for t1 := T; t1 > 0; t1 -= arm32SSMTile {
			tb := arm32SSMTile
			if tb > t1 {
				tb = t1
			}
			offEnd := (t1 - 1) * hPad
			diagSSMTileNEON(&x[offEnd], &buf[offEnd], &bwParams[0], &bwState[0], tb, hVec4, -hPadBytes, 1)
			offStart := (t1 - tb) * hPad
			geluInplaceNEON(&buf[offStart], &actNEONCoeffs[0], tb*hVec4)
		}
	}
	if h != hPad {
		for t := 0; t < T; t++ {
			row := buf[t*hPad : (t+1)*hPad]
			for ch := h; ch < hPad; ch++ {
				row[ch] = 0
			}
		}
	}
}

func geluInplaceFast(x []float32, n int) {
	if hasNEON && n >= 4 {
		n4 := n &^ 3
		geluInplaceNEON(&x[0], &actNEONCoeffs[0], n4>>2)
		if n4 < n {
			geluInplaceScalar(x[n4:], n-n4)
		}
		return
	}
	geluInplaceScalar(x, n)
}

func addBiasGeluRowsFast(data, bias []float32, rows, cols, stride int) {
	if rows <= 0 || cols <= 0 {
		return
	}
	if hasNEON && cols >= 4 && cols%4 == 0 {
		cols4 := cols >> 2
		deltaBytes := (stride - cols) * 4
		addBiasGeluRowsNEON(&data[0], &bias[0], &actNEONCoeffs[0], rows, cols4, deltaBytes)
		return
	}
	addBiasGeluRowsScalar(data, bias, rows, cols, stride)
}

func gluResidualRowFast(x, oA, oG, bA, bG []float32, h int) {
	if h <= 0 {
		return
	}
	if hasNEON && h >= 4 {
		h4 := h &^ 3
		gluResidualNEON(&x[0], &oA[0], &oG[0], &bA[0], &bG[0], &actNEONCoeffs[0], h4>>2)
		if h4 < h {
			gluResidualRowScalar(x[h4:], oA[h4:], oG[h4:], bA[h4:], bG[h4:], h-h4)
		}
		return
	}
	gluResidualRowScalar(x, oA, oG, bA, bG, h)
}

func gluResidualTileFast(x, pwOut, bA, bG []float32, tb, h, xStride, pwStride int) {
	if tb <= 0 || h <= 0 {
		return
	}
	if !hasNEON || h < 4 {
		gluResidualTileScalar(x, pwOut, bA, bG, tb, h, xStride, pwStride)
		return
	}
	n := h &^ 3
	h4 := n >> 2
	gluResidualTileNEON(&x[0], &pwOut[0], &pwOut[h], &bA[0], &bG[0], &actNEONCoeffs[0], tb, h4, (xStride-n)*4, (pwStride-n)*4)
	if n < h {
		for lt := 0; lt < tb; lt++ {
			oRow := pwOut[lt*pwStride : lt*pwStride+2*h]
			xRow := x[lt*xStride : lt*xStride+h]
			gluResidualRowScalar(xRow[n:], oRow[n:h], oRow[h+n:2*h], bA[n:], bG[n:], h-n)
		}
	}
}

func bnInRowsFast(src, dst, scale, bias []float32, rows, srcStride, dstStride int) {
	if rows <= 0 {
		return
	}
	if !hasNEON {
		bnInRowsScalar(src, dst, scale, bias, rows, srcStride, dstStride)
		return
	}
	_ = scale[127]
	_ = bias[127]
	bnInRowsNEON(&src[0], &dst[0], &scale[0], &bias[0], rows, (srcStride-128)*4, (dstStride-128)*4)
}
