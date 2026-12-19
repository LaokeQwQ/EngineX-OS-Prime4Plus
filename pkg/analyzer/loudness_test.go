package analyzer

import (
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func sine(freq, dbfs float64, seconds float64, sr int) []float32 {
	amp := math.Pow(10, dbfs/20)
	x := make([]float32, int(seconds*float64(sr)))
	for i := range x {
		x[i] = float32(amp * math.Sin(2*math.Pi*freq*float64(i)/float64(sr)))
	}
	return x
}

// BS.1770-4 table 1 (48 kHz): the coefficients the analogue prototype must reproduce.
func TestKWeightingMatchesStandardAt48k(t *testing.T) {
	shelf, hp := kWeighting(48000)
	want := []struct {
		name      string
		got, want float64
	}{
		{"shelf b0", shelf.b0, 1.53512485958697}, {"shelf b1", shelf.b1, -2.69169618940638}, {"shelf b2", shelf.b2, 1.19839281085285},
		{"shelf a1", shelf.a1, -1.69065929318241}, {"shelf a2", shelf.a2, 0.73248077421585},
		{"hp a1", hp.a1, -1.99004745483398}, {"hp a2", hp.a2, 0.99007225036621},
	}
	for _, c := range want {
		if math.Abs(c.got-c.want) > 1e-6 {
			t.Errorf("%s = %.12f, want %.12f", c.name, c.got, c.want)
		}
	}
}

// BS.1770-4 section 2: a 0 dBFS 997 Hz sine on one channel reads -3.01 LUFS. EBU Tech 3341 test 1: stereo
// 1 kHz at -23 dBFS reads -23.0 LUFS (tolerance 0.1 LU). Dual mono is the same power as a stereo pair.
func TestLoudnessReferenceSines(t *testing.T) {
	for _, sr := range []int{44100, 48000, 96000} {
		m := NewLoudnessMeter(sr, false)
		m.Write(sine(997, 0, 20, sr))
		l, ok := m.Result()
		if !ok || math.Abs(l.LUFS-(-3.01)) > 0.05 {
			t.Errorf("%d Hz: single-channel 0 dBFS = %.3f LUFS (ok=%v), want -3.01", sr, l.LUFS, ok)
		}
		if math.Abs(l.PeakDBFS()) > 0.01 {
			t.Errorf("peak = %.3f dBFS, want 0", l.PeakDBFS())
		}
		for _, level := range []float64{-23, -20, -40} {
			l, ok := MeasureLoudness(sine(1000, level, 20, sr), sr)
			if !ok || math.Abs(l.LUFS-level) > 0.1 {
				t.Errorf("%d Hz: dual mono 1 kHz at %.0f dBFS = %.3f LUFS, want %.1f", sr, level, l.LUFS, level)
			}
		}
	}
}

func TestLoudnessGates(t *testing.T) {
	const sr = 48000
	// Below the absolute gate (-70 LUFS) nothing is measured.
	if _, ok := MeasureLoudness(sine(1000, -75, 10, sr), sr); ok {
		t.Error("a -75 dBFS tone passed the absolute gate")
	}
	// Under 400 ms there is no block.
	if _, ok := MeasureLoudness(sine(1000, -20, 0.3, sr), sr); ok {
		t.Error("300 ms produced a reading")
	}
	// 10 s at -20 then 10 s at -50: ungated -23.0, the relative gate (-33) drops the quiet half, so the result
	// is the loud part's -20 within the few blocks that straddle the change.
	x := append(sine(1000, -20, 10, sr), sine(1000, -50, 10, sr)...)
	l, ok := MeasureLoudness(x, sr)
	if !ok || math.Abs(l.LUFS-(-20)) > 0.3 {
		t.Errorf("gated = %.3f LUFS (ok=%v), want -20 within 0.3 (an ungated mean gives -23)", l.LUFS, ok)
	}
	// Two -20 dBFS levels 8 LU apart stay inside the relative gate: the mean is of both.
	x = append(sine(1000, -20, 10, sr), sine(1000, -28, 10, sr)...)
	l, _ = MeasureLoudness(x, sr)
	want := -20 + 10*math.Log10((1+math.Pow(10, -0.8))/2)
	if math.Abs(l.LUFS-want) > 0.3 {
		t.Errorf("two levels = %.3f LUFS, want %.3f", l.LUFS, want)
	}
}

// The streaming and whole-buffer paths agree, and the analyzer fills the fields.
func TestAnalyzeReportsLoudness(t *testing.T) {
	l, r := testaudio.Style("house", 20)
	m := make([]float32, len(l))
	for i := range m {
		m[i] = (l[i] + r[i]) / 2
	}
	res, err := Analyze(&Audio{SampleRate: testaudio.StyleRate, Channels: 1, Samples: m}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ref, ok := MeasureLoudness(m, testaudio.StyleRate)
	if !res.LoudnessOK || !ok || res.LUFS != ref.LUFS || res.SamplePeak != ref.Peak || res.SamplePeak <= 0 {
		t.Fatalf("result %+v vs %+v", res, ref)
	}
	// Chunked writes give the same reading as one.
	cm := NewLoudnessMeter(testaudio.StyleRate, true)
	for i := 0; i < len(m); i += 4097 {
		cm.Write(m[i:min(len(m), i+4097)])
	}
	if c, _ := cm.Result(); c.LUFS != ref.LUFS || c.Peak != ref.Peak {
		t.Errorf("chunked %.6f/%.6f vs whole %.6f/%.6f", c.LUFS, c.Peak, ref.LUFS, ref.Peak)
	}
}

func TestTruePeakPolyphaseAndInterSampleOvers(t *testing.T) {
	// 1) All fractional polyphase FIR arms must have exact unity DC gain.
	for i, c := range truePeakPhases {
		var sum float64
		for _, v := range c {
			sum += v
		}
		if math.Abs(sum-1.0) > 1e-12 {
			t.Errorf("phase %d DC gain = %.15f, want 1.0", i+1, sum)
		}
	}

	// 2) Worst-case inter-sample peak at fs/4 (+45 deg): [+A, +A, -A, -A] with A = 1/sqrt(2).
	// Discrete sample peak is -3.01 dBFS, whereas 4x True Peak reconstructs the continuous wave peak (~0.00 dBTP).
	const sr = 48000
	const dur = 0.5
	n := int(sr * dur)
	fade := 2400
	x := make([]float32, n)
	for i := range x {
		env := 1.0
		if i < fade {
			env = 0.5 * (1 - math.Cos(math.Pi*float64(i)/float64(fade)))
		} else if i >= n-fade {
			env = 0.5 * (1 - math.Cos(math.Pi*float64(n-1-i)/float64(fade)))
		}
		x[i] = float32(env * math.Sin(2*math.Pi*float64(sr/4)*float64(i)/float64(sr)+math.Pi/4))
	}
	res, ok := MeasureLoudness(x, sr)
	if !ok {
		t.Fatal("expected valid loudness reading")
	}
	sampleDB := 20 * math.Log10(res.SamplePeak)
	tpDB := res.PeakDBFS()
	if math.Abs(sampleDB-(-3.01)) > 0.05 {
		t.Errorf("sample peak = %.3f dBFS, want ~-3.01", sampleDB)
	}
	if tpDB < -0.1 || tpDB > 0.1 {
		t.Errorf("4x true peak = %.3f dBTP, want ~0.00 (sample peak was %.3f)", tpDB, sampleDB)
	}

	// 3) Stereo channel isolation: true peak in right channel alone must be captured too.
	sr2 := 44100
	ms := NewStereoLoudnessMeter(sr2)
	zero := make([]float32, len(x))
	ms.WriteStereo(zero, x)
	rs, ok := ms.Result()
	if !ok || rs.PeakDBFS() < -0.1 || rs.PeakDBFS() > 0.1 {
		t.Errorf("stereo R inter-sample true peak = %.3f dBTP (ok=%v)", rs.PeakDBFS(), ok)
	}

	// 4) 96 kHz (2x) and 192 kHz (1x) oversampling factors.
	for _, tc := range []struct {
		rate   int
		wantOS int
	}{{44100, 4}, {48000, 4}, {88200, 4}, {96000, 2}, {176400, 2}, {192000, 1}} {
		m := NewLoudnessMeter(tc.rate, true)
		if m.oversample != tc.wantOS {
			t.Errorf("rate %d: oversample = %d, want %d", tc.rate, m.oversample, tc.wantOS)
		}
		l := sine(1000, 0, 1, tc.rate)
		m.Write(l)
		r, ok := m.Result()
		if !ok || math.Abs(r.PeakDBFS()) > 0.03 {
			t.Errorf("rate %d: 1 kHz true peak = %.3f dBTP (ok=%v)", tc.rate, r.PeakDBFS(), ok)
		}
	}
}
