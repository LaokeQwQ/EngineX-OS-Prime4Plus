package bgxmodel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

// LoadBytes parses a .bgxw archive from an in-memory byte slice and rejects trailing garbage.
func LoadBytes(blob []byte) (*Model, error) {
	r := bytes.NewReader(blob)
	f, err := ReadBGXW(r)
	if err != nil {
		return nil, err
	}
	var extra [1]byte
	if n, err := r.Read(extra[:]); n != 0 || (err != nil && !errors.Is(err, io.EOF)) {
		return nil, errors.New("bgxw: trailing model data")
	}
	return FromBGXW(f)
}

// ForwardWithTick runs inference on a [T, 128] log-mel spectrogram while checking tick
// before the stem, core, and head so callers (e.g. resourceguard.Throttle) can yield or cancel.
func (m *Model) ForwardWithTick(logMel []float32, T int, tick func() error) (Output, error) {
	if tick != nil {
		if err := tick(); err != nil {
			return Output{}, err
		}
	}
	if T < 0 || T > 1<<23 || len(logMel) < T*128 {
		return Output{}, fmt.Errorf("model: invalid logMel len %d for T=%d", len(logMel), T)
	}
	if T == 0 {
		return Output{}, nil
	}
	hPad := m.hPad
	bufA := make([]float32, T*hPad)
	m.stem.forward(logMel, T, bufA, hPad)
	if tick != nil {
		if err := tick(); err != nil {
			return Output{}, err
		}
	}
	bufB := make([]float32, T*hPad)
	feat := m.forwardCore(bufA, bufB, T, nil)
	if tick != nil {
		if err := tick(); err != nil {
			return Output{}, err
		}
	}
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
