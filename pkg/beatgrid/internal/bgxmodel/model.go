package bgxmodel

import (
	"fmt"
	"io"
	"runtime"
)

// Output holds the 4 framewise channels emitted by TinyBeatNet at 50 fps.
type Output struct {
	T          int
	BeatLogit  []float32
	DownLogit  []float32
	BeatOffset []float32
	DownOffset []float32
}

// Model is a loaded BeatGridX TinyBeatNet (Family A, B, or D; FP32 or INT8).
type Model struct {
	Config Config
	hPad   int
	stem   *stemLayer
	coreA  *resTCNCore
	coreB  *dsTCNCore
	coreD  *diagSSMCore
	headW0 []float32 // eagerly dequantized [h]
	headW1 []float32
	headW2 []float32
	headW3 []float32
	headB  [4]float32
}

func missingTensorErr(name string) error {
	return fmt.Errorf("model: missing required tensor %q", name)
}

// Load loads a .bgxw model file from disk.
func Load(path string) (*Model, error) {
	f, err := ReadBGXWFile(path)
	if err != nil {
		return nil, err
	}
	return FromBGXW(f)
}

// LoadReader loads a .bgxw model from an io.Reader.
func LoadReader(r io.Reader) (*Model, error) {
	f, err := ReadBGXW(r)
	if err != nil {
		return nil, err
	}
	return FromBGXW(f)
}

const (
	maxModelChannels = 4096
	maxModelBlocks   = 128
	maxModelDilation = 1 << 16
)

// FromBGXW builds a runnable Model from a parsed BGXWFile after validating all config
// dimensions, tensor ranks/shapes, dtypes, and backing slice lengths.
func FromBGXW(f *BGXWFile) (*Model, error) {
	if f == nil || f.Tensors == nil {
		return nil, fmt.Errorf("model: nil BGXWFile or tensor map")
	}
	cfg := f.Config
	if cfg.C1 <= 0 || cfg.C1 > maxModelChannels || cfg.C2 <= 0 || cfg.C2 > maxModelChannels || cfg.H <= 0 || cfg.H > maxModelChannels {
		return nil, fmt.Errorf("model: invalid config dims c1=%d c2=%d h=%d", cfg.C1, cfg.C2, cfg.H)
	}
	stem, err := loadStem(f)
	if err != nil {
		return nil, err
	}
	headW, ok := f.Tensors["head.weight"]
	if !ok || headW == nil {
		return nil, missingTensorErr("head.weight")
	}
	headB, ok := f.Tensors["head.bias"]
	if !ok || headB == nil {
		return nil, missingTensorErr("head.bias")
	}
	headLW, err := makeLinearWeightChecked("head", headW, headB, 4, cfg.H)
	if err != nil {
		return nil, err
	}
	h := cfg.H
	deqHeadRow := func(r int) []float32 {
		row := make([]float32, h)
		if !headLW.isInt8 {
			copy(row, headLW.f32[r*h:(r+1)*h])
		} else {
			sc := headLW.scales[r]
			src := headLW.i8[r*h : (r+1)*h]
			for k := 0; k < h; k++ {
				row[k] = float32(src[k]) * sc
			}
		}
		return row
	}
	m := &Model{
		Config: cfg,
		hPad:   pad4(h),
		stem:   stem,
		headW0: deqHeadRow(0),
		headW1: deqHeadRow(1),
		headW2: deqHeadRow(2),
		headW3: deqHeadRow(3),
		headB:  [4]float32{headLW.bias[0], headLW.bias[1], headLW.bias[2], headLW.bias[3]},
	}
	switch cfg.Family {
	case "A":
		core, err := loadResTCN(f)
		if err != nil {
			return nil, err
		}
		m.coreA = core
	case "B":
		core, err := loadDSTCN(f)
		if err != nil {
			return nil, err
		}
		m.coreB = core
	case "D":
		core, err := loadDiagSSM(f)
		if err != nil {
			return nil, err
		}
		m.coreD = core
	default:
		return nil, fmt.Errorf("model: unknown family %q", cfg.Family)
	}
	return m, nil
}

// Forward runs inference on a row-major [T, 128] log-mel spectrogram.
// Reuses two ping-pong [T, hPad] buffers for low peak RSS.
func (m *Model) Forward(logMel []float32, T int) (Output, error) {
	return m.forwardInternal(logMel, nil, T)
}

// ForwardConsume runs inference and releases *logMelPtr immediately after the stem finishes
// (before allocating the second ping-pong buffer), cutting peak RSS on long tracks.
func (m *Model) ForwardConsume(logMelPtr *[]float32, T int) (Output, error) {
	if logMelPtr == nil {
		return Output{}, fmt.Errorf("model: nil logMel pointer")
	}
	return m.forwardInternal(*logMelPtr, logMelPtr, T)
}

func (m *Model) forwardCore(bufA, bufB []float32, T int, dSc *diagSSMScratch) []float32 {
	switch m.Config.Family {
	case "A":
		return m.coreA.forward(bufA, bufB, T)
	case "B":
		return m.coreB.forward(bufA, bufB, T)
	case "D":
		return m.coreD.forward(bufA, bufB, T, dSc)
	}
	return bufA
}

func (m *Model) projectHeadRange(feat []float32, start, count int, out *Output, dstOff int) {
	h := m.Config.H
	hPad := m.hPad
	w0, w1, w2, w3 := m.headW0, m.headW1, m.headW2, m.headW3
	b0, b1, b2, b3 := m.headB[0], m.headB[1], m.headB[2], m.headB[3]
	for i := 0; i < count; i++ {
		t := start + i
		row := feat[t*hPad : t*hPad+h]
		out.BeatLogit[dstOff+i] = b0 + dotF32(w0, row)
		out.DownLogit[dstOff+i] = b1 + dotF32(w1, row)
		out.BeatOffset[dstOff+i] = b2 + dotF32(w2, row)
		out.DownOffset[dstOff+i] = b3 + dotF32(w3, row)
	}
}

func (m *Model) forwardInternal(logMel []float32, releasePtr *[]float32, T int) (Output, error) {
	if T < 0 || len(logMel) < T*128 {
		return Output{}, fmt.Errorf("model: invalid logMel len %d for T=%d", len(logMel), T)
	}
	if T == 0 {
		return Output{}, nil
	}
	hPad := m.hPad
	bufA := make([]float32, T*hPad)
	m.stem.forward(logMel, T, bufA, hPad)
	logMel = nil
	if releasePtr != nil {
		*releasePtr = nil
		if T*hPad >= 500000 {
			runtime.GC()
		}
	}

	bufB := make([]float32, T*hPad)
	feat := m.forwardCore(bufA, bufB, T, nil)

	out := Output{
		T:          T,
		BeatLogit:  make([]float32, T),
		DownLogit:  make([]float32, T),
		BeatOffset: make([]float32, T),
		DownOffset: make([]float32, T),
	}
	m.projectHeadRange(feat, 0, T, &out, 0)
	return out, nil
}
