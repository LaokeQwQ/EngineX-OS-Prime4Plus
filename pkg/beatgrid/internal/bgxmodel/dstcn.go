package bgxmodel

import "fmt"

type dsTCNBlock struct {
	dilation int
	h        int
	hPad     int
	dwW      []float32    // eagerly dequantized [h*3]
	dwBias   []float32    // [h]
	pw       packedMatrix // [h, h]
}

// dsTCNCore implements Family B (Depthwise-Separable Dilated Residual TCN).
type dsTCNCore struct {
	h      int
	hPad   int
	blocks []dsTCNBlock
}

func loadDSTCN(f *BGXWFile) (*dsTCNCore, error) {
	h := f.Config.H
	hPad := pad4(h)
	if len(f.Config.Dilations) == 0 || len(f.Config.Dilations) > maxModelBlocks {
		return nil, fmt.Errorf("model: Family B invalid dilations count %d", len(f.Config.Dilations))
	}
	initActLUTs()
	blocks := make([]dsTCNBlock, len(f.Config.Dilations))
	for i, d := range f.Config.Dilations {
		if d <= 0 || d > maxModelDilation {
			return nil, fmt.Errorf("model: Family B block %d invalid dilation %d", i, d)
		}
		req := func(suffix string) (*Tensor, error) {
			name := fmt.Sprintf("core.blocks.%d.%s", i, suffix)
			t, ok := f.Tensors[name]
			if !ok || t == nil {
				return nil, missingTensorErr(name)
			}
			return t, nil
		}
		dwW, err := req("dw.weight")
		if err != nil {
			return nil, err
		}
		if err := validateWeightTensor(fmt.Sprintf("core.blocks.%d.dw.weight", i), dwW, h, 3); err != nil {
			return nil, err
		}
		dwB, err := req("dw.bias")
		if err != nil {
			return nil, err
		}
		if err := validateFP32Tensor(fmt.Sprintf("core.blocks.%d.dw.bias", i), dwB, h); err != nil {
			return nil, err
		}
		pwW, err := req("pw.weight")
		if err != nil {
			return nil, err
		}
		pwB, err := req("pw.bias")
		if err != nil {
			return nil, err
		}
		pwLW, err := makeLinearWeightChecked(fmt.Sprintf("core.blocks.%d.pw", i), pwW, pwB, h, h)
		if err != nil {
			return nil, err
		}
		dwF32 := make([]float32, h*3)
		if dwW.DType == DTypeFP32 {
			copy(dwF32, dwW.F32)
		} else {
			for ch := 0; ch < h; ch++ {
				sc := dwW.Scales[ch]
				dwF32[ch*3] = float32(dwW.I8[ch*3]) * sc
				dwF32[ch*3+1] = float32(dwW.I8[ch*3+1]) * sc
				dwF32[ch*3+2] = float32(dwW.I8[ch*3+2]) * sc
			}
		}
		blocks[i] = dsTCNBlock{
			dilation: d,
			h:        h,
			hPad:     hPad,
			dwW:      dwF32,
			dwBias:   dwB.F32,
			pw:       packLinearWeight(pwLW),
		}
	}
	return &dsTCNCore{h: h, hPad: hPad, blocks: blocks}, nil
}

func (c *dsTCNCore) forward(a, b []float32, T int) []float32 {
	if T == 0 {
		return a
	}
	h := c.h
	hPad := c.hPad
	nPad := pad8(h)
	const tile = 64
	pwOut := make([]float32, tile*nPad)

	for i := range c.blocks {
		blk := &c.blocks[i]
		d := blk.dilation
		dw := blk.dwW
		db := blk.dwBias
		// 1. Depthwise dilated conv + GELU into b[t, 0..hPad)
		for t := 0; t < T; t++ {
			x1 := a[t*hPad : t*hPad+h]
			var x0, x2 []float32
			if t >= d {
				x0 = a[(t-d)*hPad : (t-d)*hPad+h]
			}
			if t+d < T {
				x2 = a[(t+d)*hPad : (t+d)*hPad+h]
			}
			mid := b[t*hPad : (t+1)*hPad]
			if x0 != nil && x2 != nil {
				for ch := 0; ch < h; ch++ {
					wOff := ch * 3
					mid[ch] = fastGelu32(db[ch] + dw[wOff]*x0[ch] + dw[wOff+1]*x1[ch] + dw[wOff+2]*x2[ch])
				}
			} else {
				for ch := 0; ch < h; ch++ {
					wOff := ch * 3
					acc := db[ch] + dw[wOff+1]*x1[ch]
					if x0 != nil {
						acc += dw[wOff] * x0[ch]
					}
					if x2 != nil {
						acc += dw[wOff+2] * x2[ch]
					}
					mid[ch] = fastGelu32(acc)
				}
			}
			for ch := h; ch < hPad; ch++ {
				mid[ch] = 0
			}
		}
		// 2. Pointwise 1x1 conv + GELU + residual into a
		pwBias := blk.pw.bias
		for t0 := 0; t0 < T; t0 += tile {
			t1 := t0 + tile
			if t1 > T {
				t1 = T
			}
			tb := t1 - t0
			sgemmPacked(b[t0*hPad:], tb, hPad, &blk.pw, pwOut, nPad)
			for lt := 0; lt < tb; lt++ {
				aRow := a[(t0+lt)*hPad : (t0+lt)*hPad+h]
				oRow := pwOut[lt*nPad : lt*nPad+h]
				for oc := 0; oc < h; oc++ {
					aRow[oc] += fastGelu32(oRow[oc] + pwBias[oc])
				}
			}
		}
	}
	return a
}
