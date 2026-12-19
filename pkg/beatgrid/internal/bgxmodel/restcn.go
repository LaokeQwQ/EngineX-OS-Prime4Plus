package bgxmodel

import "fmt"

type resTCNBlock struct {
	dilation int
	h        int
	hPad     int
	w0       packedMatrix // [h, h]
	w1       packedMatrix // [h, h]
	w2       packedMatrix // [h, h]
	bias     []float32    // [h]
}

// resTCNCore implements Family A (Residual dilated 1D TCN) using eager FP32 packed NEON GEMM.
type resTCNCore struct {
	h      int
	hPad   int
	blocks []resTCNBlock
}

func loadResTCN(f *BGXWFile) (*resTCNCore, error) {
	h := f.Config.H
	hPad := pad4(h)
	if len(f.Config.Dilations) == 0 || len(f.Config.Dilations) > maxModelBlocks {
		return nil, fmt.Errorf("model: Family A invalid dilations count %d", len(f.Config.Dilations))
	}
	initActLUTs()
	blocks := make([]resTCNBlock, len(f.Config.Dilations))
	for i, d := range f.Config.Dilations {
		if d <= 0 || d > maxModelDilation {
			return nil, fmt.Errorf("model: Family A block %d invalid dilation %d", i, d)
		}
		wName := fmt.Sprintf("core.blocks.%d.weight", i)
		bName := fmt.Sprintf("core.blocks.%d.bias", i)
		wT, ok := f.Tensors[wName]
		if !ok || wT == nil {
			return nil, missingTensorErr(wName)
		}
		bT, ok := f.Tensors[bName]
		if !ok || bT == nil {
			return nil, missingTensorErr(bName)
		}
		if err := validateWeightTensor(wName, wT, h, h, 3); err != nil {
			return nil, err
		}
		if err := validateFP32Tensor(bName, bT, h); err != nil {
			return nil, err
		}
		w0 := make([]float32, h*h)
		w1 := make([]float32, h*h)
		w2 := make([]float32, h*h)
		if wT.DType == DTypeFP32 {
			for oc := 0; oc < h; oc++ {
				for ic := 0; ic < h; ic++ {
					src := (oc*h + ic) * 3
					dst := oc*h + ic
					w0[dst] = wT.F32[src]
					w1[dst] = wT.F32[src+1]
					w2[dst] = wT.F32[src+2]
				}
			}
		} else {
			for oc := 0; oc < h; oc++ {
				sc := wT.Scales[oc]
				for ic := 0; ic < h; ic++ {
					src := (oc*h + ic) * 3
					dst := oc*h + ic
					w0[dst] = float32(wT.I8[src]) * sc
					w1[dst] = float32(wT.I8[src+1]) * sc
					w2[dst] = float32(wT.I8[src+2]) * sc
				}
			}
		}
		blocks[i] = resTCNBlock{
			dilation: d,
			h:        h,
			hPad:     hPad,
			w0:       packRowMajorF32(w0, nil, h, h),
			w1:       packRowMajorF32(w1, nil, h, h),
			w2:       packRowMajorF32(w2, nil, h, h),
			bias:     bT.F32,
		}
	}
	return &resTCNCore{h: h, hPad: hPad, blocks: blocks}, nil
}

// forward runs all residual dilated conv blocks using ping-pong buffers a and b (stride hPad).
func (c *resTCNCore) forward(a, b []float32, T int) []float32 {
	if T == 0 {
		return a
	}
	h := c.h
	hPad := c.hPad
	nPad := pad8(h)
	const tile = 64
	out0 := make([]float32, tile*nPad)
	out1 := make([]float32, tile*nPad)
	out2 := make([]float32, tile*nPad)

	cur, nxt := a, b
	for i := range c.blocks {
		blk := &c.blocks[i]
		d := blk.dilation
		bias := blk.bias
		for t0 := 0; t0 < T; t0 += tile {
			t1 := t0 + tile
			if t1 > T {
				t1 = T
			}
			tb := t1 - t0
			// Center tap always valid for all [t0 .. t1)
			sgemmPacked(cur[t0*hPad:], tb, hPad, &blk.w1, out1, nPad)

			// Left tap (t - d >= 0): valid sub-range [lStart .. t1)
			lStart := t0
			if lStart < d {
				lStart = d
			}
			if lStart < t1 {
				sgemmPacked(cur[(lStart-d)*hPad:], t1-lStart, hPad, &blk.w0, out0[(lStart-t0)*nPad:], nPad)
			}

			// Right tap (t + d < T): valid sub-range [t0 .. rEnd)
			rEnd := t1
			if rEnd > T-d {
				rEnd = T - d
			}
			if rEnd > t0 {
				sgemmPacked(cur[(t0+d)*hPad:], rEnd-t0, hPad, &blk.w2, out2, nPad)
			}

			for lt := 0; lt < tb; lt++ {
				t := t0 + lt
				hasL := t >= d
				hasR := t+d < T
				cRow := cur[t*hPad : t*hPad+h]
				nRow := nxt[t*hPad : (t+1)*hPad]
				r1 := out1[lt*nPad : lt*nPad+h]
				var r0, r2 []float32
				if hasL {
					r0 = out0[lt*nPad : lt*nPad+h]
				}
				if hasR {
					r2 = out2[lt*nPad : lt*nPad+h]
				}
				for oc := 0; oc < h; oc++ {
					acc := bias[oc] + r1[oc]
					if hasL {
						acc += r0[oc]
					}
					if hasR {
						acc += r2[oc]
					}
					nRow[oc] = cRow[oc] + fastGelu32(acc)
				}
				for oc := h; oc < hPad; oc++ {
					nRow[oc] = 0
				}
			}
		}
		cur, nxt = nxt, cur
	}
	return cur
}
