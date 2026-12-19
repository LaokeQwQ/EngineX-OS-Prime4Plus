package offsetengine

import (
	"math"
	"math/rand"
	"testing"
)

// music makes a deterministic drum-like signal: noise bursts with random gaps and levels.
func music(seed int64, n, sr int) []float64 {
	r := rand.New(rand.NewSource(seed))
	x := make([]float64, n)
	for p := sr / 10; p < n; {
		l := sr/50 + r.Intn(sr/8)
		amp := 0.1 + 0.8*r.Float64()
		for i := 0; i < l && p+i < n; i++ {
			x[p+i] = amp * (r.Float64()*2 - 1) * math.Exp(-float64(i)/float64(l/3+1))
		}
		p += l + r.Intn(sr/4)
	}
	return x
}

// pwv simulates an unknown program's 5-bit detail waveform of src (peak, square-root scaled).
func pwv(src []float64, sr int, rate float64) []float64 {
	w := float64(sr) / rate
	var h []float64
	for k := 0; float64(k+1)*w < float64(len(src)); k++ {
		s, e := int(math.Round(float64(k)*w)), int(math.Round(float64(k+1)*w))
		m := 0.0
		for _, v := range src[s:e] {
			m = math.Max(m, math.Abs(v))
		}
		h = append(h, math.Round(math.Sqrt(m)*31))
	}
	return h
}

func delayed(x []float64, d int) []float64 {
	y := make([]float64, len(x))
	copy(y[d:], x[:len(x)-d])
	return y
}

func TestMatchWaveformRecoversSubFrameShifts(t *testing.T) {
	const sr = 44100
	x := music(1, 20*sr, sr)
	for _, rate := range []float64{150, 200} {
		for _, d := range []int{0, 529, 1105, 1152, 2257} {
			m, ok := MatchWaveform(pwv(delayed(x, d), sr, rate), x, sr, rate, 120)
			if !ok || math.Abs(m.Shift-float64(d)) > 44 || !m.Informative() {
				t.Fatalf("rate %v delay %d: match %+v ok=%v (want within 1 ms, informative)", rate, d, m, ok)
			}
		}
	}
}

// A library whose source drops the tag frame only for Lavc files and nothing for LAME files (rekordbox's #318
// behaviour) is identified per class from waveform evidence alone, with no prior.
func TestSolveLibraryIdentifiesPerClassBehaviour(t *testing.T) {
	const sr = 44100
	lame := Facts{Format: "mp3", SampleRate: sr, Tag: "Info", F: 1152, Encoder: "LAME3.100", Family: "LAME", D: 576, DelayField: true}
	lavc := Facts{Format: "mp3", SampleRate: sr, Tag: "Info", F: 1152, Encoder: "Lavc61.19", Family: "Lavc", D: 576, DelayField: true}
	var obs []Observation
	for i := 0; i < 12; i++ {
		x := music(int64(10+i), 15*sr, sr)
		for _, c := range []struct {
			f    Facts
			trim int
		}{{lame, 0}, {lavc, 1152}} {
			// raw decode = x; the source drops c.trim samples, so its timeline is x advanced by trim:
			// source(t) = x(t + trim); the stored waveform is of the source.
			src := append(x[c.trim:], make([]float64, c.trim)...)
			m, _ := MatchWaveform(pwv(src, sr, 150), x, sr, 150, 120)
			obs = append(obs, Observation{Key: c.f.Family, Facts: c.f, Match: m})
		}
	}
	post := SolveLibrary(obs, 0)
	want := map[string]string{"mp3:Info:LAME": "0", "mp3:Info:Lavc": "F"}
	for _, cp := range post {
		if cp.Best.String() != want[cp.Class] || cp.PBest < 0.9999 || len(cp.Deviating) != 0 {
			t.Fatalf("%s: best %s p=%.6f deviating %v (want %s)", cp.Class, cp.Best, cp.PBest, cp.Deviating, want[cp.Class])
		}
	}
	if len(post) != 2 {
		t.Fatalf("classes %+v", post)
	}
}
