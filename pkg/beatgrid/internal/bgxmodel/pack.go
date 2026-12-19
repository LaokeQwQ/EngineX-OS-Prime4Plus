package bgxmodel

// pad4 rounds n up to the next multiple of 4.
func pad4(n int) int { return (n + 3) &^ 3 }

// pad8 rounds n up to the next multiple of 8.
func pad8(n int) int { return (n + 7) &^ 7 }

// packedMatrix stores weights [outC, inC] repacked for contiguous unit-stride SIMD loads:
// FP32 [nPad/8, kPad, 8] plus optional INT8 [nPad/8, kPad/4, 8, 4] for ARMv8.2 SDOT.
type packedMatrix struct {
	outC    int
	inC     int
	nPad    int
	kPad    int
	data    []float32 // [nPad/8 * kPad * 8]
	bias    []float32 // [nPad]
	hasI8   bool
	i8Data  []int8    // [nPad/8 * (kPad/4) * 8 * 4]
	wScales []float32 // [nPad]
}

// sgemmI8Scratch holds reusable dynamic quantization buffers for A8W8 SDOT GEMM.
type sgemmI8Scratch struct {
	qRows     []int8
	aPacked   []int8
	rowScales []float32
}

func (s *sgemmI8Scratch) ensure(m, kPad int) {
	if s == nil {
		return
	}
	if need := m * kPad; cap(s.qRows) < need {
		s.qRows = make([]int8, need)
	} else {
		s.qRows = s.qRows[:need]
	}
	mPad8 := (m + 7) &^ 7
	if need := mPad8 * kPad; cap(s.aPacked) < need {
		s.aPacked = make([]int8, need)
	} else {
		s.aPacked = s.aPacked[:need]
	}
	if cap(s.rowScales) < m {
		s.rowScales = make([]float32, m)
	} else {
		s.rowScales = s.rowScales[:m]
	}
}

// packRowMajorF32 packs a row-major [outC, inC] float32 matrix and optional bias [outC].
func packRowMajorF32(w []float32, bias []float32, outC, inC int) packedMatrix {
	nPad := pad8(outC)
	kPad := pad4(inC)
	data := make([]float32, nPad*kPad)
	nPanels := nPad / 8
	for p := 0; p < nPanels; p++ {
		dstPanel := data[p*kPad*8:]
		for k := 0; k < inC; k++ {
			row := dstPanel[k*8 : k*8+8]
			for r := 0; r < 8; r++ {
				oc := p*8 + r
				if oc < outC {
					row[r] = w[oc*inC+k]
				}
			}
		}
	}
	bPad := make([]float32, nPad)
	if len(bias) > 0 {
		copy(bPad, bias[:outC])
	}
	return packedMatrix{
		outC: outC,
		inC:  inC,
		nPad: nPad,
		kPad: kPad,
		data: data,
		bias: bPad,
	}
}

// packRowMajorI8 packs both FP32 fallback weights and ARM64 SDOT-layout INT8 weights
// ([nPad/8][kPad/4][8][4] int8 + [nPad] per-output-channel scales).
func packRowMajorI8(wI8 []int8, scales, bias []float32, outC, inC int) packedMatrix {
	f32 := make([]float32, outC*inC)
	for oc := 0; oc < outC; oc++ {
		sc := scales[oc]
		src := wI8[oc*inC : (oc+1)*inC]
		dst := f32[oc*inC : (oc+1)*inC]
		for k := 0; k < inC; k++ {
			dst[k] = float32(src[k]) * sc
		}
	}
	pm := packRowMajorF32(f32, bias, outC, inC)
	nPad := pm.nPad
	kPad := pm.kPad
	k4 := kPad / 4
	nPanels := nPad / 8
	i8Data := make([]int8, nPanels*k4*32)
	for p := 0; p < nPanels; p++ {
		dstPanel := i8Data[p*k4*32:]
		for kb := 0; kb < k4; kb++ {
			blk := dstPanel[kb*32 : kb*32+32]
			for r := 0; r < 8; r++ {
				oc := p*8 + r
				if oc >= outC {
					continue
				}
				srcRow := wI8[oc*inC:]
				for kk := 0; kk < 4; kk++ {
					k := kb*4 + kk
					if k < inC {
						blk[r*4+kk] = srcRow[k]
					}
				}
			}
		}
	}
	wSc := make([]float32, nPad)
	copy(wSc, scales[:outC])
	pm.hasI8 = true
	pm.i8Data = i8Data
	pm.wScales = wSc
	return pm
}

// packLinearWeight packs a linearWeight [outC, inC], preserving INT8 SDOT panels when quantized.
func packLinearWeight(lw linearWeight) packedMatrix {
	if !lw.isInt8 {
		return packRowMajorF32(lw.f32, lw.bias, lw.outC, lw.inC)
	}
	return packRowMajorI8(lw.i8, lw.scales, lw.bias, lw.outC, lw.inC)
}

// sgemmPacked computes C[0:m, 0:w.nPad] = A[0:m, 0:w.kPad] * W^T using 8x8/4x8 register-blocked
// SIMD microkernels (or ARMv8.2 SDOT dynamic A8W8 when available and w is quantized).
func sgemmPacked(a []float32, m, lda int, w *packedMatrix, c []float32, ldc int) {
	sgemmPackedWithScratch(a, m, lda, w, c, ldc, nil)
}

func sgemmPackedWithScratch(a []float32, m, lda int, w *packedMatrix, c []float32, ldc int, sc *sgemmI8Scratch) {
	if m <= 0 || w.nPad == 0 || w.kPad == 0 {
		return
	}
	if w.hasI8 && hasDotProd() {
		sgemmPackedI8Fast(a, m, lda, w, c, ldc, sc)
		return
	}
	sgemmPackedFast(a, m, lda, w.data, w.nPad, w.kPad, c, ldc)
}
