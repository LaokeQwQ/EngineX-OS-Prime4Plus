//go:build !arm && !arm64

package bgxmodel

func sgemmPackedFast(a []float32, m, lda int, wPacked []float32, nPad, kPad int, c []float32, ldc int) {
	sgemmPackedScalar(a, m, lda, wPacked, nPad, kPad, c, ldc)
}

func diagSSMPassFast(x, buf, params, state []float32, T, hPad int, backward bool) {
	diagSSMPassScalar(x, buf, params, state, T, hPad, backward)
}

func geluInplaceFast(x []float32, n int) {
	geluInplaceScalar(x, n)
}

func addBiasGeluRowsFast(data, bias []float32, rows, cols, stride int) {
	addBiasGeluRowsScalar(data, bias, rows, cols, stride)
}

func gluResidualRowFast(x, oA, oG, bA, bG []float32, h int) {
	gluResidualRowScalar(x, oA, oG, bA, bG, h)
}

func gluResidualTileFast(x, pwOut, bA, bG []float32, tb, h, xStride, pwStride int) {
	gluResidualTileScalar(x, pwOut, bA, bG, tb, h, xStride, pwStride)
}

func bnInRowsFast(src, dst, scale, bias []float32, rows, srcStride, dstStride int) {
	bnInRowsScalar(src, dst, scale, bias, rows, srcStride, dstStride)
}

func diagSSMFwdBwdGeluFast(x, buf, fwParams, bwParams, fwState, bwState []float32, T, h, hPad int) {
	for k := range fwState {
		fwState[k] = 0
	}
	diagSSMPassScalar(x, buf, fwParams, fwState, T, hPad, false)
	for k := range bwState {
		bwState[k] = 0
	}
	diagSSMPassScalar(x, buf, bwParams, bwState, T, hPad, true)
	geluInplaceScalar(buf, T*hPad)
	if h != hPad {
		for t := 0; t < T; t++ {
			row := buf[t*hPad : (t+1)*hPad]
			for ch := h; ch < hPad; ch++ {
				row[ch] = 0
			}
		}
	}
}

func hasDotProd() bool           { return false }
func hasHardwareDotProd() bool   { return false }
func setSDOTForTest(bool) func() { return func() {} }

func sgemmPackedI8Fast(a []float32, m, lda int, w *packedMatrix, c []float32, ldc int, _ *sgemmI8Scratch) {
	sgemmPackedScalar(a, m, lda, w.data, w.nPad, w.kPad, c, ldc)
}
