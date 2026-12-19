package beatgrid

import (
	"math"
	"math/rand"
	"testing"
)

// synthKicks renders four-on-the-floor kicks (pitch-swept sine + click) at exact times, off-beat hats and
// a quiet pad; beats[i] is the first sample of each kick.
func synthKicks(sr int, bpm, first, dur float64, seed int64) ([]float32, []float64) {
	r := rand.New(rand.NewSource(seed))
	n := int(dur * float64(sr))
	x := make([]float32, n)
	for i := range x { // pad
		t := float64(i) / float64(sr)
		x[i] = float32(0.05 * math.Sin(2*math.Pi*220*t) * (0.5 + 0.5*math.Sin(2*math.Pi*0.1*t)))
	}
	P := 60 / bpm
	var beats []float64
	for b := first; b < dur-0.5; b += P {
		beats = append(beats, b)
		s0 := int(math.Ceil(b * float64(sr)))
		ph := 0.0
		for k := 0; k < int(0.25*float64(sr)) && s0+k < n; k++ {
			t := float64(k) / float64(sr)
			f := 50 + 120*math.Exp(-t/0.03)
			ph += 2 * math.Pi * f / float64(sr)
			v := 0.8 * math.Exp(-t/0.12) * math.Sin(ph)
			if k < sr/1000 {
				v += 0.3 * (r.Float64()*2 - 1)
			}
			x[s0+k] += float32(v)
		}
		h0 := int(math.Ceil((b + P/2) * float64(sr)))
		for k := 0; k < int(0.04*float64(sr)) && h0+k < n; k++ {
			x[h0+k] += float32(0.15 * math.Exp(-float64(k)/float64(sr)/0.01) * (r.Float64()*2 - 1))
		}
	}
	return x, beats
}

// TestOnsetLagCalibration measures where the folded onset envelope peaks relative to true kick starts;
// onsetLag must match it within 1 ms so fine alignment lands on the attack.
func TestOnsetLagCalibration(t *testing.T) {
	for _, sr := range []int{44100, 48000} {
		for _, bpm := range []float64{124, 128.5, 140, 174} {
			x, beats := synthKicks(sr, bpm, 0.3137, 60, 1)
			env := onsetEnvelope(x, sr)
			off, sharp := alignOffset(env, beats)
			t.Logf("sr %d bpm %.1f: envelope peak %+.1f ms after the attack, sharpness %.1f", sr, bpm, off*1000, sharp)
			if math.Abs(off-onsetLag) > 0.0015 || sharp < 2 {
				t.Errorf("sr %d bpm %.1f: offset %.4f (onsetLag %.4f), sharpness %.2f", sr, bpm, off, onsetLag, sharp)
			}
		}
	}
}

// Fine alignment pulls a grid that is 12 ms early back onto the attacks.
func TestAlignmentCorrectsShiftedGrid(t *testing.T) {
	x, beats := synthKicks(44100, 128, 0.25, 60, 2)
	env := onsetEnvelope(x, 44100)
	early := make([]float64, len(beats))
	for i, b := range beats {
		early[i] = b - 0.012
	}
	off, _ := alignOffset(env, early)
	if got := off - onsetLag; math.Abs(got-0.012) > 0.0015 {
		t.Fatalf("correction %.4f s, want 0.012", got)
	}
}

// A grid at half tempo over four-on-the-floor kicks is doubled; a real 70 BPM pulse with only hats on the
// half beats (half-time) is not.
func TestHalfTempoCheck(t *testing.T) {
	x, beats := synthKicks(44100, 128, 0.25, 60, 3)
	env, _ := bandEnvelopes(x, 44100)
	var half []float64
	for i := 0; i < len(beats); i += 2 {
		half = append(half, beats[i])
	}
	if r := halfBeatStrength(env, half); r < octaveMidRatio {
		t.Fatalf("half-tempo grid over 128 BPM kicks: mid/on %.2f", r)
	}
	y, slow := synthKicks(44100, 70, 0.25, 60, 4)
	low, _ := bandEnvelopes(y, 44100)
	if r := halfBeatStrength(low, slow); r >= octaveMidRatio { // off-beat hats only: stays at 70
		t.Fatalf("70 BPM pulse: mid/on %.2f", r)
	}
}

func TestDoubleTempoKeepsGridAligned(t *testing.T) {
	P := 60.0 / 64
	g := Grid{Mode: "constant", BPM: 64, Markers: []Marker{{0.5 - 4*P, -4}, {0.5 + 60*P, 60}}}
	down := make([]float32, 3000)
	for i := 0; i < 3000; i++ { // downbeats every 4 fast beats from 0.5 s
		if tt := float64(i) / FPS; math.Mod(tt-0.5+1e-9, 4*P/2) < 0.02 && tt >= 0.5 {
			down[i] = 1
		}
	}
	d := doubleTempo(g, down, 60)
	if d.BPM != 128 || len(d.Markers) != 2 {
		t.Fatalf("%+v", d)
	}
	if math.Abs(d.Downbeats[0]-0.5) > 0.001 {
		t.Fatalf("first downbeat %.3f", d.Downbeats[0])
	}
}
