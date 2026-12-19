package beatgrid

import (
	"fmt"

	"github.com/Cd1s/EngineX-OS/pkg/beatgrid/internal/bgxmodel"
)

const (
	bgxwMagic         = "BGXW"
	bgxwVersion       = 1
	bgxwDTypeFP32     = 0
	bgxwDTypeInt8Chan = 1
	diagSSMRMax       = 0.996
)

type bgxwConfig = bgxmodel.Config

type bgxwModel struct {
	family string
	size   int
	quant  string
	cfg    bgxmodel.Config
	inner  *bgxmodel.Model
}

func loadBGXWModel(blob []byte) (*Model, error) {
	inner, err := bgxmodel.LoadBytes(blob)
	if err != nil {
		return nil, fmt.Errorf("beatgrid: %w", err)
	}
	c := inner.Config
	blocks := c.NLayers
	if c.Family == "A" || c.Family == "B" {
		blocks = len(c.Dilations)
	}
	bm := &bgxwModel{
		family: c.Family,
		size:   c.Size,
		quant:  c.Quantize,
		cfg:    c,
		inner:  inner,
	}
	return &Model{
		Cfg: ModelConfig{
			C1:     c.C1,
			C2:     c.C2,
			Ch:     c.H,
			Blocks: blocks,
			Kernel: 3,
			Stride: 1,
			Pool2:  2,
		},
		nMels:   melBins,
		melPool: 4,
		bgxw:    bm,
	}, nil
}

func (b *bgxwModel) forward(mel []float32, T int, tick func() error) ([]float32, []float32, error) {
	if b == nil || b.inner == nil {
		return nil, nil, fmt.Errorf("beatgrid: nil bgxw model")
	}
	out, err := b.inner.ForwardWithTick(mel, T, tick)
	if err != nil {
		return nil, nil, fmt.Errorf("beatgrid: %w", err)
	}
	beat := make([]float32, out.T)
	down := make([]float32, out.T)
	for i := 0; i < out.T; i++ {
		beat[i] = fastSigmoid32(out.BeatLogit[i])
		down[i] = fastSigmoid32(out.DownLogit[i])
	}
	return beat, down, nil
}
