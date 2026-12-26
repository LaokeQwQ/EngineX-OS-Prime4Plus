package bgxmodel

import (
	"fmt"
	"math"
)

const diagSSMRMax = 0.996

// packUniDiagSSM packs BN + complex diagonal SSM parameters into L1-friendly [hVec4][8][4] float32:
// [bnS(4), bnB(4), ar(4), ai(4), gam(4), cr(4), ci(4), skip(4)] per 4-channel vector.
// Padding channels [h .. hPad) are zero-initialized so they contribute zero state and zero output.
func packUniDiagSSM(bnS, bnB, logitR, theta, cR, cI, skipD []float32, h, hPad int) []float32 {
	hVec4 := hPad / 4
	packed := make([]float32, hVec4*32)
	for ch := 0; ch < h; ch++ {
		v := ch / 4
		lane := ch % 4
		base := v * 32

		r := diagSSMRMax * Sigmoid64(float64(logitR[ch]))
		th := float64(theta[ch])
		ar := r * math.Cos(th)
		ai := r * math.Sin(th)
		oneMinusR2 := 1.0 - r*r
		if oneMinusR2 < 1e-12 {
			oneMinusR2 = 1e-12
		}
		gam := math.Sqrt(oneMinusR2)

		packed[base+0+lane] = bnS[ch]
		packed[base+4+lane] = bnB[ch]
		packed[base+8+lane] = float32(ar)
		packed[base+12+lane] = float32(ai)
		packed[base+16+lane] = float32(gam)
		packed[base+20+lane] = cR[ch]
		packed[base+24+lane] = cI[ch]
		packed[base+28+lane] = skipD[ch]
	}
	return packed
}

type diagSSMBlock struct {
	h        int
	hPad     int
	fwPacked []float32    // [hVec4 * 32]
	bwPacked []float32    // [hVec4 * 32]
	pw       packedMatrix // [2*h, h], kPad == hPad
}

// diagSSMCore implements Family D (Bidirectional 2-state real-representation complex diagonal SSM stack).
type diagSSMCore struct {
	h      int
	hPad   int
	blocks []diagSSMBlock
}

func loadDiagSSM(f *BGXWFile) (*diagSSMCore, error) {
	h := f.Config.H
	hPad := pad4(h)
	nLayers := f.Config.NLayers
	if nLayers <= 0 || nLayers > maxModelBlocks {
		return nil, fmt.Errorf("model: Family D invalid n_layers %d", nLayers)
	}
	initActLUTs()
	blocks := make([]diagSSMBlock, nLayers)
	for i := 0; i < nLayers; i++ {
		req := func(suffix string) (*Tensor, error) {
			name := fmt.Sprintf("core.blocks.%d.%s", i, suffix)
			t, ok := f.Tensors[name]
			if !ok || t == nil {
				return nil, missingTensorErr(name)
			}
			return t, nil
		}
		reqFP32 := func(suffix string, want int) (*Tensor, error) {
			t, err := req(suffix)
			if err != nil {
				return nil, err
			}
			name := fmt.Sprintf("core.blocks.%d.%s", i, suffix)
			if err := validateFP32Tensor(name, t, want); err != nil {
				return nil, err
			}
			return t, nil
		}
		bnS, err := reqFP32("bn.scale", h)
		if err != nil {
			return nil, err
		}
		bnB, err := reqFP32("bn.bias", h)
		if err != nil {
			return nil, err
		}
		loadDir := func(dir string) ([]float32, error) {
			lr, err := reqFP32(dir+".logit_r", h)
			if err != nil {
				return nil, err
			}
			th, err := reqFP32(dir+".theta", h)
			if err != nil {
				return nil, err
			}
			cr, err := reqFP32(dir+".c_r", h)
			if err != nil {
				return nil, err
			}
			ci, err := reqFP32(dir+".c_i", h)
			if err != nil {
				return nil, err
			}
			sd, err := reqFP32(dir+".skip_d", h)
			if err != nil {
				return nil, err
			}
			return packUniDiagSSM(bnS.F32, bnB.F32, lr.F32, th.F32, cr.F32, ci.F32, sd.F32, h, hPad), nil
		}
		fwPacked, err := loadDir("fw")
		if err != nil {
			return nil, err
		}
		bwPacked, err := loadDir("bw")
		if err != nil {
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
		pwLW, err := makeLinearWeightChecked(fmt.Sprintf("core.blocks.%d.pw", i), pwW, pwB, 2*h, h)
		if err != nil {
			return nil, err
		}
		blocks[i] = diagSSMBlock{
			h:        h,
			hPad:     hPad,
			fwPacked: fwPacked,
			bwPacked: bwPacked,
			pw:       packLinearWeight(pwLW),
		}
	}
	return &diagSSMCore{h: h, hPad: hPad, blocks: blocks}, nil
}

// diagSSMScratch holds small reusable per-worker scratch buffers (<= 70 KB total).
type diagSSMScratch struct {
	state   []float32 // [hPad * 2]
	bwState []float32 // [hPad * 2]
	pwOut   []float32 // [64 * pwNPad]
	gemmSc  sgemmI8Scratch
}

func (c *diagSSMCore) newScratch() *diagSSMScratch {
	pwNPad := pad8(2 * c.h)
	return &diagSSMScratch{
		state:   make([]float32, c.hPad*2),
		bwState: make([]float32, c.hPad*2),
		pwOut:   make([]float32, 64*pwNPad),
	}
}

// forward updates x in-place using scratch buffer buf (both [T, hPad]) and reusable sc.
func (c *diagSSMCore) forward(x, buf []float32, T int, sc *diagSSMScratch) []float32 {
	if T == 0 {
		return x
	}
	if sc == nil {
		sc = c.newScratch()
	}
	h := c.h
	hPad := c.hPad
	state := sc.state
	bwState := sc.bwState
	pwOut := sc.pwOut
	const pwTile = 64

	for i := range c.blocks {
		blk := &c.blocks[i]

		// 1-3. Forward + backward-add complex diagonal SSM + fused GELU in-place over buf
		diagSSMFwdBwdGeluFast(x, buf, blk.fwPacked, blk.bwPacked, state, bwState, T, h, hPad)

		// 4. Pointwise Conv1d(h -> 2*h) via SDOT / 8x8 packed GEMM + batched GLU + residual into x
		pw := &blk.pw
		pwNPad := pw.nPad
		pwBias := pw.bias
		bA := pwBias[:h]
		bG := pwBias[h : 2*h]
		for t0 := 0; t0 < T; t0 += pwTile {
			t1 := t0 + pwTile
			if t1 > T {
				t1 = T
			}
			tb := t1 - t0
			sgemmPackedWithScratch(buf[t0*hPad:], tb, hPad, pw, pwOut, pwNPad, &sc.gemmSc)
			gluResidualTileFast(x[t0*hPad:], pwOut, bA, bG, tb, h, hPad, pwNPad)
		}
	}
	return x
}
