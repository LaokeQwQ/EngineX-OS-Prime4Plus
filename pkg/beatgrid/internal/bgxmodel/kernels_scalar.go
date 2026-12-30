package bgxmodel

func sgemmPackedScalar(a []float32, m, lda int, wPacked []float32, nPad, kPad int, c []float32, ldc int) {
	nPanels := nPad / 8
	for p := 0; p < nPanels; p++ {
		nOff := p * 8
		wBase := wPacked[p*kPad*8 : (p+1)*kPad*8]
		row := 0
		for ; row+3 < m; row += 4 {
			a0 := a[(row+0)*lda : (row+0)*lda+kPad]
			a1 := a[(row+1)*lda : (row+1)*lda+kPad]
			a2 := a[(row+2)*lda : (row+2)*lda+kPad]
			a3 := a[(row+3)*lda : (row+3)*lda+kPad]
			var c0, c1, c2, c3 [8]float32
			for k := 0; k < kPad; k++ {
				w := wBase[k*8 : k*8+8]
				v0, v1, v2, v3 := a0[k], a1[k], a2[k], a3[k]
				for j := 0; j < 8; j++ {
					wj := w[j]
					c0[j] += v0 * wj
					c1[j] += v1 * wj
					c2[j] += v2 * wj
					c3[j] += v3 * wj
				}
			}
			copy(c[(row+0)*ldc+nOff:], c0[:])
			copy(c[(row+1)*ldc+nOff:], c1[:])
			copy(c[(row+2)*ldc+nOff:], c2[:])
			copy(c[(row+3)*ldc+nOff:], c3[:])
		}
		for ; row < m; row++ {
			a0 := a[row*lda : row*lda+kPad]
			var c0 [8]float32
			for k := 0; k < kPad; k++ {
				w := wBase[k*8 : k*8+8]
				v0 := a0[k]
				for j := 0; j < 8; j++ {
					c0[j] += v0 * w[j]
				}
			}
			copy(c[row*ldc+nOff:], c0[:])
		}
	}
}

// diagSSMPassScalar executes a forward (backward == false) or backward-add (backward == true)
// complex diagonal SSM recurrence over [T, hPad] using packed [hVec4][8][4] float32 parameters.
func diagSSMPassScalar(x, buf, params, state []float32, T, hPad int, backward bool) {
	hVec4 := hPad / 4
	tStart, tEnd, tStep := 0, T, 1
	if backward {
		tStart, tEnd, tStep = T-1, -1, -1
	}
	for t := tStart; t != tEnd; t += tStep {
		xRow := x[t*hPad : (t+1)*hPad]
		bRow := buf[t*hPad : (t+1)*hPad]
		for v := 0; v < hVec4; v++ {
			ch0 := v * 4
			p := params[v*32 : (v+1)*32]
			st := state[v*8 : (v+1)*8]
			for lane := 0; lane < 4; lane++ {
				ch := ch0 + lane
				u := xRow[ch]*p[0+lane] + p[4+lane]
				ar, ai := p[8+lane], p[12+lane]
				gam, cr := p[16+lane], p[20+lane]
				ci, skip := p[24+lane], p[28+lane]
				sr, si := st[lane], st[4+lane]
				nsr := ar*sr - ai*si + gam*u
				nsi := ai*sr + ar*si
				st[lane] = nsr
				st[4+lane] = nsi
				y := cr*nsr - ci*nsi + skip*u
				if backward {
					bRow[ch] += y
				} else {
					bRow[ch] = y
				}
			}
		}
	}
}

func geluInplaceScalar(x []float32, n int) {
	initActLUTs()
	for i := 0; i < n; i++ {
		x[i] = fastGelu32(x[i])
	}
}

func addBiasGeluRowsScalar(data, bias []float32, rows, cols, stride int) {
	initActLUTs()
	for r := 0; r < rows; r++ {
		row := data[r*stride : r*stride+cols]
		for c := 0; c < cols; c++ {
			row[c] = fastGelu32(row[c] + bias[c])
		}
	}
}

func gluResidualTileScalar(x, pwOut, bA, bG []float32, tb, h, xStride, pwStride int) {
	for lt := 0; lt < tb; lt++ {
		oRow := pwOut[lt*pwStride : lt*pwStride+2*h]
		xRow := x[lt*xStride : lt*xStride+h]
		gluResidualRowScalar(xRow, oRow[:h], oRow[h:2*h], bA, bG, h)
	}
}

func bnInRowsScalar(src, dst, scale, bias []float32, rows, srcStride, dstStride int) {
	for r := 0; r < rows; r++ {
		sRow := src[r*srcStride : r*srcStride+128]
		dRow := dst[r*dstStride : r*dstStride+128]
		for m := 0; m < 128; m++ {
			dRow[m] = sRow[m]*scale[m] + bias[m]
		}
	}
}

func sgemmPackedI8Scalar(a []float32, m, lda int, w *packedMatrix, c []float32, ldc int) {
	sgemmPackedScalar(a, m, lda, w.data, w.nPad, w.kPad, c, ldc)
}

func gluResidualRowScalar(x, oA, oG, bA, bG []float32, h int) {
	initActLUTs()
	_ = x[h-1]
	_ = oA[h-1]
	_ = oG[h-1]
	_ = bA[h-1]
	_ = bG[h-1]
	for ch := 0; ch < h; ch++ {
		a := oA[ch] + bA[ch]
		g := oG[ch] + bG[ch]
		x[ch] += a * fastSigmoid32(g)
	}
}
