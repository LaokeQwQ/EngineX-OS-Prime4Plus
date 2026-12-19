package beatgrid

import (
	"math/rand"
	"os"
	"testing"
)

// BenchmarkForward5min times one 5-minute track (15000 frames) with the model in BGE_MODEL.
func BenchmarkForward5min(b *testing.B) {
	p := os.Getenv("BGE_MODEL")
	if p == "" {
		b.Skip("BGE_MODEL not set")
	}
	blob, err := os.ReadFile(p)
	if err != nil {
		b.Fatal(err)
	}
	m, err := LoadModel(blob)
	if err != nil {
		b.Fatal(err)
	}
	const T = 15000
	mel := make([]float32, T*melBins)
	r := rand.New(rand.NewSource(1))
	for i := range mel {
		mel[i] = r.Float32() * 4
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := m.Forward(mel, T, nil); err != nil {
			b.Fatal(err)
		}
	}
}
