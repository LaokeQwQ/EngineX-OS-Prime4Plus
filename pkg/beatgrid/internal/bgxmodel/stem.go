package bgxmodel

const stemChunkFrames = 64

// stemLayer implements the Beat-This-style strided 2D convolutional stem using eagerly
// packed FP32 weights and im2col + 4x8 NEON/SIMD GEMM over small 64-frame chunks
// (keeping working memory under ~600 KB for any track length).
type stemLayer struct {
	c1 int
	c2 int
	h  int

	bnInScale []float32 // [128]
	bnInBias  []float32 // [128]

	conv1 packedMatrix // [c1, 12]
	conv2 packedMatrix // [c2, 12*c1] ordered (dt, df, ic) for zero-transpose im2col
	proj  packedMatrix // [h, c2*4]
}

// stemScratch holds reusable chunk buffers for zero-allocation chunked stem execution.
type stemScratch struct {
	bnBuf   []float32 // [(chunk+4)*128]
	c1Im    []float32 // [(chunk+2)*32*12]
	c1Raw   []float32 // [(chunk+2)*32*conv1.nPad] (only when conv1.nPad != c1)
	c1Buf   []float32 // [(chunk+2)*32*c1]
	c2Im    []float32 // [chunk*8*conv2.kPad]
	c2Out   []float32 // [chunk*8*conv2.nPad]
	pooled  []float32 // [chunk*proj.kPad]
	projOut []float32 // [chunk*proj.nPad]
	gemmSc  sgemmI8Scratch
}

func (s *stemLayer) newScratch() *stemScratch {
	sc := &stemScratch{
		bnBuf:   make([]float32, (stemChunkFrames+4)*128),
		c1Im:    make([]float32, (stemChunkFrames+2)*32*12),
		c1Buf:   make([]float32, (stemChunkFrames+2)*32*s.c1),
		c2Im:    make([]float32, stemChunkFrames*8*s.conv2.kPad),
		c2Out:   make([]float32, stemChunkFrames*8*s.conv2.nPad),
		pooled:  make([]float32, stemChunkFrames*s.proj.kPad),
		projOut: make([]float32, stemChunkFrames*s.proj.nPad),
	}
	if s.conv1.nPad != s.c1 {
		sc.c1Raw = make([]float32, (stemChunkFrames+2)*32*s.conv1.nPad)
	}
	return sc
}

func loadStem(f *BGXWFile) (*stemLayer, error) {
	req := func(name string) (*Tensor, error) {
		t, ok := f.Tensors[name]
		if !ok || t == nil {
			return nil, missingTensorErr(name)
		}
		return t, nil
	}
	c1, c2, h := f.Config.C1, f.Config.C2, f.Config.H

	bnS, err := req("stem.bn_in.scale")
	if err != nil {
		return nil, err
	}
	if err := validateFP32Tensor("stem.bn_in.scale", bnS, 128); err != nil {
		return nil, err
	}
	bnB, err := req("stem.bn_in.bias")
	if err != nil {
		return nil, err
	}
	if err := validateFP32Tensor("stem.bn_in.bias", bnB, 128); err != nil {
		return nil, err
	}
	c1W, err := req("stem.conv1.weight")
	if err != nil {
		return nil, err
	}
	if err := validateWeightTensor("stem.conv1.weight", c1W, c1, 1, 3, 4); err != nil {
		return nil, err
	}
	c1B, err := req("stem.conv1.bias")
	if err != nil {
		return nil, err
	}
	if err := validateFP32Tensor("stem.conv1.bias", c1B, c1); err != nil {
		return nil, err
	}
	c2W, err := req("stem.conv2.weight")
	if err != nil {
		return nil, err
	}
	if err := validateWeightTensor("stem.conv2.weight", c2W, c2, c1, 3, 4); err != nil {
		return nil, err
	}
	c2B, err := req("stem.conv2.bias")
	if err != nil {
		return nil, err
	}
	if err := validateFP32Tensor("stem.conv2.bias", c2B, c2); err != nil {
		return nil, err
	}
	pW, err := req("stem.proj.weight")
	if err != nil {
		return nil, err
	}
	pB, err := req("stem.proj.bias")
	if err != nil {
		return nil, err
	}
	projLW, err := makeLinearWeightChecked("stem.proj", pW, pB, h, c2*4)
	if err != nil {
		return nil, err
	}

	// Dequantize conv1 [c1, 12]
	c1F32 := make([]float32, c1*12)
	if c1W.DType == DTypeFP32 {
		copy(c1F32, c1W.F32)
	} else {
		for oc := 0; oc < c1; oc++ {
			sc := c1W.Scales[oc]
			for k := 0; k < 12; k++ {
				c1F32[oc*12+k] = float32(c1W.I8[oc*12+k]) * sc
			}
		}
	}

	// Reorder conv2 from (oc, ic, dt, df) -> (oc, dt, df, ic) for zero-transpose im2col
	in2 := 12 * c1
	var conv2Mat packedMatrix
	if c2W.DType == DTypeFP32 {
		c2F32 := make([]float32, c2*in2)
		for oc := 0; oc < c2; oc++ {
			for ic := 0; ic < c1; ic++ {
				for dt := 0; dt < 3; dt++ {
					for df := 0; df < 4; df++ {
						srcIdx := ((oc*c1+ic)*3+dt)*4 + df
						dstK := (dt*4+df)*c1 + ic
						c2F32[oc*in2+dstK] = c2W.F32[srcIdx]
					}
				}
			}
		}
		conv2Mat = packRowMajorF32(c2F32, c2B.F32, c2, in2)
	} else {
		c2I8 := make([]int8, c2*in2)
		for oc := 0; oc < c2; oc++ {
			for ic := 0; ic < c1; ic++ {
				for dt := 0; dt < 3; dt++ {
					for df := 0; df < 4; df++ {
						srcIdx := ((oc*c1+ic)*3+dt)*4 + df
						dstK := (dt*4+df)*c1 + ic
						c2I8[oc*in2+dstK] = c2W.I8[srcIdx]
					}
				}
			}
		}
		conv2Mat = packRowMajorI8(c2I8, c2W.Scales, c2B.F32, c2, in2)
	}

	initActLUTs()
	return &stemLayer{
		c1:        c1,
		c2:        c2,
		h:         h,
		bnInScale: bnS.F32,
		bnInBias:  bnB.F32,
		conv1:     packRowMajorF32(c1F32, c1B.F32, c1, 12),
		conv2:     conv2Mat,
		proj:      packLinearWeight(projLW),
	}, nil
}

// forward computes Stem(x) for x of shape [T, 128] into dst of shape [T, dstStride] (dstStride >= h).
func (s *stemLayer) forward(x []float32, T int, dst []float32, dstStride int) {
	if T == 0 {
		return
	}
	sc := s.newScratch()
	for t0 := 0; t0 < T; t0 += stemChunkFrames {
		t1 := t0 + stemChunkFrames
		if t1 > T {
			t1 = T
		}
		s.forwardChunk(x, 0, T, t0, t1, dst[t0*dstStride:], dstStride, sc)
	}
}

// forwardChunk evaluates exact Stem outputs for global frame range [t0, t1) where x holds
// global frames [xBase .. xBase + len(x)/128) and totalT is the total track length (for exact
// zero-padding at t==0 and t==totalT-1). Writes (t1 - t0) rows into dst with row stride dstStride.
func (s *stemLayer) forwardChunk(x []float32, xBase, totalT, t0, t1 int, dst []float32, dstStride int, sc *stemScratch) {
	tb := t1 - t0
	if tb <= 0 {
		return
	}
	c1 := s.c1
	c2 := s.c2
	h := s.h

	c1Start := t0 - 1
	if c1Start < 0 {
		c1Start = 0
	}
	c1End := t1 + 1
	if c1End > totalT {
		c1End = totalT
	}
	bnStart := c1Start - 1
	if bnStart < 0 {
		bnStart = 0
	}
	bnEnd := c1End + 1
	if bnEnd > totalT {
		bnEnd = totalT
	}

	// Step 1: bn_in on [bnStart .. bnEnd)
	bnRows := bnEnd - bnStart
	if bnRows > 0 {
		bnInRowsFast(x[(bnStart-xBase)*128:], sc.bnBuf, s.bnInScale, s.bnInBias, bnRows, 128, 128)
	}
	bnBuf := sc.bnBuf

	// Step 2: conv1 im2col [c1Count * 32, 12] + GEMM + bias + GELU -> c1Buf [c1Count, 32, c1]
	c1Count := c1End - c1Start
	c1Im := sc.c1Im[:c1Count*32*12]
	for t := c1Start; t < c1End; t++ {
		lt := t - c1Start
		var rPrev, rCur, rNext []float32
		if t > 0 {
			pOff := (t - 1 - bnStart) * 128
			rPrev = bnBuf[pOff : pOff+128]
		}
		cOff := (t - bnStart) * 128
		rCur = bnBuf[cOff : cOff+128]
		if t+1 < totalT {
			nOff := (t + 1 - bnStart) * 128
			rNext = bnBuf[nOff : nOff+128]
		}
		for f := 0; f < 32; f++ {
			off := f * 4
			row := c1Im[(lt*32+f)*12 : (lt*32+f+1)*12]
			if rPrev != nil {
				row[0], row[1], row[2], row[3] = rPrev[off], rPrev[off+1], rPrev[off+2], rPrev[off+3]
			} else {
				row[0], row[1], row[2], row[3] = 0, 0, 0, 0
			}
			row[4], row[5], row[6], row[7] = rCur[off], rCur[off+1], rCur[off+2], rCur[off+3]
			if rNext != nil {
				row[8], row[9], row[10], row[11] = rNext[off], rNext[off+1], rNext[off+2], rNext[off+3]
			} else {
				row[8], row[9], row[10], row[11] = 0, 0, 0, 0
			}
		}
	}
	c1Rows := c1Count * 32
	c1Bias := s.conv1.bias
	c1NPad := s.conv1.nPad
	c1Buf := sc.c1Buf
	if c1NPad == c1 {
		sgemmPacked(c1Im, c1Rows, 12, &s.conv1, c1Buf, c1)
		addBiasGeluRowsFast(c1Buf, c1Bias, c1Rows, c1, c1)
	} else {
		c1Raw := sc.c1Raw
		sgemmPacked(c1Im, c1Rows, 12, &s.conv1, c1Raw, c1NPad)
		for r := 0; r < c1Rows; r++ {
			src := c1Raw[r*c1NPad : r*c1NPad+c1]
			dstR := c1Buf[r*c1 : (r+1)*c1]
			for oc := 0; oc < c1; oc++ {
				dstR[oc] = fastGelu32(src[oc] + c1Bias[oc])
			}
		}
	}

	// Step 3: conv2 zero-transpose im2col [tb * 8, kPad2] + GEMM + bias + GELU + max_pool2d(1, 2)
	c1FrameStride := 32 * c1
	seg4 := 4 * c1
	kPad2 := s.conv2.kPad
	c2Im := sc.c2Im[:tb*8*kPad2]
	zeroSeg := func(sl []float32) {
		for i := range sl {
			sl[i] = 0
		}
	}
	for t := t0; t < t1; t++ {
		lt := t - t0
		hasPrev := t > 0
		hasNext := t+1 < totalT
		curBase := (t - c1Start) * c1FrameStride
		prevBase := curBase - c1FrameStride
		nextBase := curBase + c1FrameStride
		for fp := 0; fp < 8; fp++ {
			fOff := fp * seg4
			row := c2Im[(lt*8+fp)*kPad2 : (lt*8+fp+1)*kPad2]
			if hasPrev {
				copy(row[0:seg4], c1Buf[prevBase+fOff:prevBase+fOff+seg4])
			} else {
				zeroSeg(row[0:seg4])
			}
			copy(row[seg4:2*seg4], c1Buf[curBase+fOff:curBase+fOff+seg4])
			if hasNext {
				copy(row[2*seg4:3*seg4], c1Buf[nextBase+fOff:nextBase+fOff+seg4])
			} else {
				zeroSeg(row[2*seg4 : 3*seg4])
			}
			if 3*seg4 < kPad2 {
				zeroSeg(row[3*seg4 : kPad2])
			}
		}
	}
	c2NPad := s.conv2.nPad
	c2Out := sc.c2Out
	sgemmPackedWithScratch(c2Im, tb*8, kPad2, &s.conv2, c2Out, c2NPad, &sc.gemmSc)

	// Vectorized bias + GELU across all tb*8 rows, then pure max_pool2d(1, 2) into pooled [tb, proj.kPad]
	c2Bias := s.conv2.bias
	addBiasGeluRowsFast(c2Out, c2Bias, tb*8, c2, c2NPad)
	kPadP := s.proj.kPad
	inC := c2 * 4
	pooled := sc.pooled
	for lt := 0; lt < tb; lt++ {
		pRow := pooled[lt*kPadP : (lt+1)*kPadP]
		for p := 0; p < 4; p++ {
			rA := c2Out[(lt*8+2*p)*c2NPad : (lt*8+2*p)*c2NPad+c2]
			rB := c2Out[(lt*8+2*p+1)*c2NPad : (lt*8+2*p+1)*c2NPad+c2]
			for oc := 0; oc < c2; oc++ {
				va := rA[oc]
				if vb := rB[oc]; vb > va {
					va = vb
				}
				pRow[oc*4+p] = va
			}
		}
		for k := inC; k < kPadP; k++ {
			pRow[k] = 0
		}
	}

	// Step 4: proj [tb, kPadP] x [h, c2*4]^T + bias + GELU -> dst [tb, dstStride]
	pNPad := s.proj.nPad
	pOut := sc.projOut
	pBias := s.proj.bias
	sgemmPackedWithScratch(pooled, tb, kPadP, &s.proj, pOut, pNPad, &sc.gemmSc)
	addBiasGeluRowsFast(pOut, pBias, tb, pad4(h), pNPad)
	for lt := 0; lt < tb; lt++ {
		src := pOut[lt*pNPad : lt*pNPad+h]
		dRow := dst[lt*dstStride : (lt+1)*dstStride]
		copy(dRow[:h], src)
		for o := h; o < dstStride; o++ {
			dRow[o] = 0
		}
	}
}
