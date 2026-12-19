package beatgrid

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func readF32(t *testing.T, p string) []float32 {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

// TestModelParityWithPyTorch compares Go inference with PyTorch outputs written by ebg/export.py --golden.
func TestModelParityWithPyTorch(t *testing.T) {
	dir := os.Getenv("BGE_GOLDEN")
	model := os.Getenv("BGE_MODEL")
	if dir == "" || model == "" {
		t.Skip("BGE_GOLDEN/BGE_MODEL not set")
	}
	blob, err := os.ReadFile(model)
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadModel(blob)
	if err != nil {
		t.Fatal(err)
	}
	in := readF32(t, filepath.Join(dir, "in_777x128.f32"))
	want := readF32(t, filepath.Join(dir, "out_2x777.f32"))
	beat, down, err := m.Forward(in, 777, nil)
	if err != nil {
		t.Fatal(err)
	}
	var maxd float64
	for i := 0; i < 777; i++ {
		maxd = math.Max(maxd, math.Abs(float64(beat[i]-want[i])))
		maxd = math.Max(maxd, math.Abs(float64(down[i]-want[777+i])))
	}
	t.Logf("max abs diff %.2e", maxd)
	if maxd > 1e-4 {
		t.Fatalf("parity: max abs diff %.3e", maxd)
	}
}
