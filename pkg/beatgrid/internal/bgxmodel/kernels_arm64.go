//go:build arm64

package bgxmodel

var useSDOTKernel = detectARM64DotProd()

func hasDotProd() bool { return useSDOTKernel }

func setSDOTForTest(on bool) func() {
	prev := useSDOTKernel
	useSDOTKernel = on
	return func() { useSDOTKernel = prev }
}

//go:noescape
func sgemmMicro8x8NEON64(a, w, c *float32, kPad, ldaBytes, ldcBytes int)

//go:noescape
func sgemmMicro4x8NEON64(a, w, c *float32, kPad, ldaBytes, ldcBytes int)

//go:noescape
func sgemmMicro1x8NEON64(a, w, c *float32, kPad int)

//go:noescape
func quantizeRowsF32ToI8NEON64(a *float32, qRows *int8, rowScales, coeffs *float32, m, ldaBytes, kPad int)

//go:noescape
func packRowsI8To8x4NEON64(qRows, aPacked *int8, m8, k4, qRowStrideBytes int)

//go:noescape
func gemmI8Micro8x8SDOT64(aPacked, wPacked *int8, c *float32, k4, ldcBytes int, aScales, wScales *float32)

//go:noescape
func gemmI8Micro1x8SDOT64(qRow, wPacked *int8, c *float32, k4 int, aScale, wScales *float32)

//go:noescape
func diagSSMFwdTiledNEON64(x, buf, params, state *float32, T, hVec4, hPadBytes int)

//go:noescape
func diagSSMBwdTiledNEON64(xEnd, bufEnd, params, state *float32, T, hVec4, hPadBytes int)

//go:noescape
func diagSSMBwdGeluTiledNEON64(xEnd, bufEnd, params, state, coeffs *float32, T, hVec4, hPadBytes int)

//go:noescape
func geluInplaceNEON64(x, coeffs *float32, n4 int)

//go:noescape
func addBiasGeluRowsNEON64(data, bias, coeffs *float32, rows, cols4, deltaRowBytes int)

//go:noescape
func gluResidualNEON64(x, oA, oG, bA, bG, coeffs *float32, n4 int)

//go:noescape
func gluResidualTileNEON64(x, oA, oG, bA, bG, coeffs *float32, tb, h4, xDeltaBytes, pwDeltaBytes int)

//go:noescape
func bnInRowsNEON64(src, dst, scale, bias *float32, rows, srcDeltaBytes, dstDeltaBytes int)

// Keep the ARMv7 coefficients in sync (offset 10*4 = 127.0 reused by quantizer).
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
	if m <= 0 || nPad == 0 || kPad == 0 {
		return
	}
	nPanels := nPad / 8
	ldaBytes := lda * 4
	ldcBytes := ldc * 4
	for p := 0; p < nPanels; p++ {
		nOff := p * 8
		wPtr := &wPacked[p*kPad*8]
		row := 0
		for ; row+7 < m; row += 8 {
			sgemmMicro8x8NEON64(&a[row*lda], wPtr, &c[row*ldc+nOff], kPad, ldaBytes, ldcBytes)
		}
		for ; row+3 < m; row += 4 {
			sgemmMicro4x8NEON64(&a[row*lda], wPtr, &c[row*ldc+nOff], kPad, ldaBytes, ldcBytes)
		}
		for ; row < m; row++ {
			sgemmMicro1x8NEON64(&a[row*lda], wPtr, &c[row*ldc+nOff], kPad)
		}
	}
}

func sgemmPackedI8Fast(a []float32, m, lda int, w *packedMatrix, c []float32, ldc int, sc *sgemmI8Scratch) {
	if m <= 0 || w.nPad == 0 || w.kPad == 0 {
		return
	}
	if sc == nil {
		sc = &sgemmI8Scratch{}
	}
	kPad := w.kPad
	k4 := kPad / 4
	sc.ensure(m, kPad)

	ldaBytes := lda * 4
	ldcBytes := ldc * 4
	quantizeRowsF32ToI8NEON64(&a[0], &sc.qRows[0], &sc.rowScales[0], &actNEONCoeffs[0], m, ldaBytes, kPad)

	m8 := m / 8
	if m8 > 0 {
		packRowsI8To8x4NEON64(&sc.qRows[0], &sc.aPacked[0], m8, k4, kPad)
	}

	nPanels := w.nPad / 8
	aBlockStride := k4 * 32
	wPanelStride := k4 * 32
	for p := 0; p < nPanels; p++ {
		nOff := p * 8
		wPtr := &w.i8Data[p*wPanelStride]
		wScPtr := &w.wScales[nOff]
		row := 0
		for b := 0; b < m8; b++ {
			gemmI8Micro8x8SDOT64(&sc.aPacked[b*aBlockStride], wPtr, &c[row*ldc+nOff], k4, ldcBytes, &sc.rowScales[row], wScPtr)
			row += 8
		}
		for ; row < m; row++ {
			gemmI8Micro1x8SDOT64(&sc.qRows[row*kPad], wPtr, &c[row*ldc+nOff], k4, &sc.rowScales[row], wScPtr)
		}
	}
}

func diagSSMPassFast(x, buf, params, state []float32, T, hPad int, backward bool) {
	if T <= 0 || hPad <= 0 {
		return
	}
	if hPad%4 != 0 {
		diagSSMPassScalar(x, buf, params, state, T, hPad, backward)
		return
	}
	hVec4 := hPad / 4
	hPadBytes := hPad * 4
	if !backward {
		diagSSMFwdTiledNEON64(&x[0], &buf[0], &params[0], &state[0], T, hVec4, hPadBytes)
	} else {
		off := (T - 1) * hPad
		diagSSMBwdTiledNEON64(&x[off], &buf[off], &params[0], &state[0], T, hVec4, hPadBytes)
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
	if hPad%4 != 0 {
		diagSSMPassScalar(x, buf, fwParams, fwState, T, hPad, false)
		diagSSMPassScalar(x, buf, bwParams, bwState, T, hPad, true)
		geluInplaceScalar(buf, T*hPad)
	} else {
		hVec4 := hPad / 4
		hPadBytes := hPad * 4
		diagSSMFwdTiledNEON64(&x[0], &buf[0], &fwParams[0], &fwState[0], T, hVec4, hPadBytes)
		// Split backward pass into 64-frame L1-hot tiles + dual-pipe GELU2 (9ms faster than fused single-pipe on Neoverse-N1).
		const bwdTile = 64
		for t1 := T; t1 > 0; t1 -= bwdTile {
			t0 := max(0, t1-bwdTile)
			tb := t1 - t0
			off := (t1 - 1) * hPad
			diagSSMBwdTiledNEON64(&x[off], &buf[off], &bwParams[0], &bwState[0], tb, hVec4, hPadBytes)
			geluInplaceNEON64(&buf[t0*hPad], &actNEONCoeffs[0], tb*hVec4)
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
	if n <= 0 {
		return
	}
	end := n &^ 3
	if end > 0 {
		_ = x[n-1]
		geluInplaceNEON64(&x[0], &actNEONCoeffs[0], end/4)
	}
	if end < n {
		geluInplaceScalar(x[end:], n-end)
	}
}

func addBiasGeluRowsFast(data, bias []float32, rows, cols, stride int) {
	if rows <= 0 || cols <= 0 {
		return
	}
	if cols%4 != 0 || stride < cols || cols > len(data) || rows-1 > (len(data)-cols)/stride {
		addBiasGeluRowsScalar(data, bias, rows, cols, stride)
		return
	}
	_ = bias[cols-1]
	addBiasGeluRowsNEON64(&data[0], &bias[0], &actNEONCoeffs[0], rows, cols/4, (stride-cols)*4)
}

func gluResidualRowFast(x, oA, oG, bA, bG []float32, h int) {
	if h <= 0 {
		return
	}
	n := h &^ 3
	if n > 0 {
		_ = x[h-1]
		_ = oA[h-1]
		_ = oG[h-1]
		_ = bA[h-1]
		_ = bG[h-1]
		gluResidualNEON64(&x[0], &oA[0], &oG[0], &bA[0], &bG[0], &actNEONCoeffs[0], n/4)
	}
	if n < h {
		gluResidualRowScalar(x[n:], oA[n:], oG[n:], bA[n:], bG[n:], h-n)
	}
}

func gluResidualTileFast(x, pwOut, bA, bG []float32, tb, h, xStride, pwStride int) {
	if tb <= 0 || h <= 0 {
		return
	}
	n := h &^ 3
	if n > 0 {
		h4 := n / 4
		gluResidualTileNEON64(
			&x[0], &pwOut[0], &pwOut[h], &bA[0], &bG[0], &actNEONCoeffs[0],
			tb, h4, (xStride-n)*4, (pwStride-n)*4,
		)
	}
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
	_ = scale[127]
	_ = bias[127]
	bnInRowsNEON64(&src[0], &dst[0], &scale[0], &bias[0], rows, (srcStride-128)*4, (dstStride-128)*4)
}
