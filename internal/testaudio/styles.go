package testaudio

import (
	"bytes"
	"encoding/binary"
	"math"
)

// Deterministic synthesized tracks for comparing the analyzer's overview and key with stock Engine's.
// They are not music, but they have the spectral shapes that matter to a three-band overview (a kick
// under the low band, noise under the high band, chords under the middle) and chord progressions in a
// known key. Everything is generated from a fixed seed, so a track is the same on every host up to the
// last bit of float rounding.

// StyleRate is the sample rate of the generated tracks.
const StyleRate = 44100

// Styles lists the style tracks in a fixed order.
var Styles = []string{"techno", "house", "dnb", "hiphop", "ambient", "acoustic", "bright", "bassy", "loud", "quiet", "wide"}

type noise uint64

// next returns the next value in [-1, 1).
func (n *noise) next() float64 {
	x := uint64(*n)
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	*n = noise(x)
	return float64(int64(x>>11))/float64(1<<52) - 1
}

type mix struct{ l, r []float64 }

func newMix(seconds float64) *mix {
	n := int(seconds * StyleRate)
	return &mix{l: make([]float64, n), r: make([]float64, n)}
}

// add puts v at sample i with a pan in [-1, 1].
func (m *mix) add(i int, v, pan float64) {
	if i < 0 || i >= len(m.l) {
		return
	}
	m.l[i] += v * (1 - math.Max(0, pan))
	m.r[i] += v * (1 + math.Min(0, pan))
}

func (m *mix) out(gain float64) (l, r []float32) {
	l, r = make([]float32, len(m.l)), make([]float32, len(m.l))
	for i := range m.l {
		l[i], r[i] = float32(clip(m.l[i]*gain)), float32(clip(m.r[i]*gain))
	}
	return
}

func clip(v float64) float64 { return math.Max(-1, math.Min(1, v)) }

func hz(midi float64) float64 { return 440 * math.Pow(2, (midi-69)/12) }

// kick: a sine sweeping from f0 to f1 with an exponential decay, length dur seconds.
func (m *mix) kick(at float64, amp, f0, f1, dur float64) {
	s := int(at * StyleRate)
	n := int(dur * StyleRate)
	ph := 0.0
	for k := 0; k < n; k++ {
		t := float64(k) / StyleRate
		f := f1 + (f0-f1)*math.Exp(-t*28)
		ph += 2 * math.Pi * f / StyleRate
		m.add(s+k, amp*math.Sin(ph)*math.Exp(-t*(5/dur)), 0)
	}
}

// burst: noise through a one-pole high-pass (hp 0..1, near 1 keeps only the highs), with an optional tone.
func (m *mix) burst(at float64, amp, dur, hp float64, tone float64, rng *noise, pan float64) {
	s := int(at * StyleRate)
	n := int(dur * StyleRate)
	prevIn, prevOut := 0.0, 0.0
	for k := 0; k < n; k++ {
		t := float64(k) / StyleRate
		x := rng.next()
		y := hp * (prevOut + x - prevIn)
		prevIn, prevOut = x, y
		v := y
		if tone > 0 {
			v += 0.6 * math.Sin(2*math.Pi*tone*t)
		}
		m.add(s+k, amp*v*math.Exp(-t*(6/dur)), pan)
	}
}

// voice: a sum of harmonics with an attack, a decay and a detune in cents. Each harmonic is a rotating phasor,
// which costs a few multiplications per sample instead of a sine.
func (m *mix) voice(at, dur, freq, amp float64, harmonics int, tilt float64, attack, release float64, cents float64, pan float64) {
	s := int(at * StyleRate)
	n := int((dur + release) * StyleRate)
	f := freq * math.Pow(2, cents/1200)
	type ph struct{ c, s, cd, sd, w float64 }
	var hs []ph
	for h := 1; h <= harmonics; h++ {
		if f*float64(h) > 0.45*StyleRate {
			break
		}
		a := 2 * math.Pi * f * float64(h) / StyleRate
		hs = append(hs, ph{c: 1, s: 0, cd: math.Cos(a), sd: math.Sin(a), w: math.Pow(float64(h), -tilt)})
	}
	for k := 0; k < n; k++ {
		t := float64(k) / StyleRate
		env := 1.0
		if t < attack {
			env = t / attack
		}
		if t > dur {
			env *= math.Max(0, 1-(t-dur)/release)
		}
		v := 0.0
		for i := range hs {
			h := &hs[i]
			v += h.s * h.w
			h.c, h.s = h.c*h.cd-h.s*h.sd, h.s*h.cd+h.c*h.sd
		}
		m.add(s+k, amp*env*v, pan)
	}
}

// pluck: Karplus-Strong string.
func (m *mix) pluck(at, freq, amp, dur float64, rng *noise, pan float64) {
	s := int(at * StyleRate)
	n := int(dur * StyleRate)
	period := int(StyleRate / freq)
	if period < 2 {
		return
	}
	buf := make([]float64, period)
	for i := range buf {
		buf[i] = rng.next()
	}
	for k := 0; k < n; k++ {
		i := k % period
		j := (k + 1) % period
		v := buf[i]
		buf[i] = 0.4985 * (buf[i] + buf[j])
		m.add(s+k, amp*v, pan)
	}
}

// Style returns seconds of a stereo style track (see Styles).
func Style(name string, seconds float64) (l, r []float32) {
	rng := noise(0x9E3779B97F4A7C15)
	m := newMix(seconds)
	gain := 0.8
	switch name {
	case "techno": // 128 BPM, four on the floor, off-beat open hats, a sub line
		beat := 60.0 / 128
		for b := 0; float64(b)*beat < seconds; b++ {
			t := float64(b) * beat
			m.kick(t, 0.9, 140, 48, 0.32)
			if b%2 == 1 {
				m.burst(t-beat/2+beat, 0.18, 0.22, 0.97, 0, &rng, 0.3)
			}
			if b%4 == 2 {
				m.burst(t, 0.5, 0.16, 0.5, 190, &rng, -0.1)
			}
			m.voice(t, beat*0.8, hz(33+float64([]int{0, 0, 3, 5}[b/4%4])), 0.4, 3, 1.4, 0.005, 0.05, 0, 0)
		}
	case "house": // 124 BPM, kick, shaker, piano-like chords
		beat := 60.0 / 124
		for b := 0; float64(b)*beat < seconds; b++ {
			t := float64(b) * beat
			m.kick(t, 0.8, 120, 52, 0.28)
			m.burst(t+beat/2, 0.12, 0.08, 0.95, 0, &rng, 0.4)
			if b%4 == 0 {
				for _, n := range []float64{57, 60, 64, 67} {
					m.voice(t, beat*1.6, hz(n+float64([]int{0, 5, 7, 3}[b/4%4])), 0.14, 6, 1.2, 0.004, 0.6, 0, 0.2)
				}
			}
		}
	case "dnb": // 174 BPM, breakbeat snares, a detuned bass, rolling hats
		beat := 60.0 / 174
		for b := 0; float64(b)*beat < seconds; b++ {
			t := float64(b) * beat
			if b%4 == 0 || b%4 == 2 && b%8 != 6 {
				m.kick(t, 0.8, 130, 50, 0.2)
			}
			if b%4 == 1 || b%4 == 3 {
				m.burst(t, 0.7, 0.14, 0.7, 210, &rng, 0)
			}
			for q := 0; q < 2; q++ {
				m.burst(t+float64(q)*beat/2, 0.1, 0.05, 0.98, 0, &rng, 0.2)
			}
			f := hz(36 + float64([]int{0, 0, 5, 3}[b/8%4]))
			m.voice(t, beat*0.9, f, 0.3, 8, 0.9, 0.01, 0.05, -9, -0.2)
			m.voice(t, beat*0.9, f, 0.3, 8, 0.9, 0.01, 0.05, 9, 0.2)
		}
	case "hiphop": // 90 BPM, a long 808, snare, hat rolls and a formant-like lead
		beat := 60.0 / 90
		for b := 0; float64(b)*beat < seconds; b++ {
			t := float64(b) * beat
			if b%4 == 0 || b%8 == 3 {
				m.voice(t, beat*1.8, hz(31+float64([]int{0, 5, 3, 7}[b/8%4])), 0.9, 2, 2.5, 0.002, 0.2, 0, 0)
			}
			if b%4 == 2 {
				m.burst(t, 0.6, 0.18, 0.6, 180, &rng, 0)
			}
			for q := 0; q < 4; q++ {
				m.burst(t+float64(q)*beat/4, 0.08, 0.04, 0.985, 0, &rng, -0.3)
			}
			if b%2 == 0 {
				m.voice(t, beat*1.5, hz(62+float64([]int{0, 3, 5, 7}[b/2%4])), 0.12, 10, 0.9, 0.03, 0.3, 4, 0.1)
			}
		}
	case "ambient": // slow detuned pads, no percussion
		gain = 0.9
		chords := [][]float64{{57, 60, 64}, {55, 59, 62}, {53, 57, 60}, {52, 55, 59}}
		for c := 0; float64(c)*6 < seconds; c++ {
			for i, n := range chords[c%4] {
				m.voice(float64(c)*6, 6.5, hz(n), 0.12, 8, 1.3, 2.2, 2.5, float64(i-1)*7, float64(i-1)*0.5)
				m.voice(float64(c)*6, 6.5, hz(n), 0.1, 8, 1.3, 2.2, 2.5, float64(1-i)*5, float64(1-i)*0.5)
			}
		}
	case "acoustic": // plucked arpeggios and sparse hand percussion
		notes := []float64{45, 52, 57, 60, 64, 60, 57, 52}
		for q := 0; float64(q)*0.25 < seconds; q++ {
			t := float64(q) * 0.25
			root := float64([]int{0, 5, 7, 3}[q/16%4])
			m.pluck(t, hz(notes[q%8]+root), 0.5, 0.9, &rng, float64(q%4-2)*0.25)
			if q%8 == 6 {
				m.burst(t, 0.2, 0.09, 0.9, 0, &rng, 0.4)
			}
		}
	case "bright": // cymbal and hat texture: the high band carries the energy
		beat := 60.0 / 132
		for b := 0; float64(b)*beat < seconds; b++ {
			t := float64(b) * beat
			m.burst(t, 0.5, 0.35, 0.995, 0, &rng, -0.4)
			m.burst(t+beat/2, 0.35, 0.12, 0.99, 0, &rng, 0.4)
			if b%4 == 0 {
				m.kick(t, 0.25, 100, 60, 0.15)
			}
		}
	case "bassy": // sub and kick only
		beat := 60.0 / 100
		for b := 0; float64(b)*beat < seconds; b++ {
			t := float64(b) * beat
			m.kick(t, 0.9, 110, 40, 0.4)
			m.voice(t+beat/2, beat*0.8, hz(28+float64([]int{0, 0, 5, 3}[b/8%4])), 0.7, 2, 3, 0.01, 0.1, 0, 0)
		}
	case "wide": // hard-panned parts: hats only right, pad only left, kick and sub in the middle
		beat := 60.0 / 120
		for b := 0; float64(b)*beat < seconds; b++ {
			t := float64(b) * beat
			m.kick(t, 0.7, 130, 50, 0.3)
			m.burst(t+beat/2, 0.4, 0.1, 0.97, 0, &rng, 1)
			if b%4 == 0 {
				for _, n := range []float64{57, 60, 64} {
					m.voice(t, beat*3.5, hz(n), 0.25, 6, 1.1, 0.05, 0.3, 0, -1)
				}
			}
		}
	case "loud": // the techno mix driven into the limiter
		l, r = Style("techno", seconds)
		for i := range l {
			l[i] = float32(math.Tanh(float64(l[i]) * 4))
			r[i] = float32(math.Tanh(float64(r[i]) * 4))
		}
		return
	case "quiet": // the house mix 30 dB down
		l, r = Style("house", seconds)
		for i := range l {
			l[i] *= 0.03
			r[i] *= 0.03
		}
		return
	default:
		return nil, nil
	}
	return m.out(gain)
}

var (
	majorScale = []int{0, 2, 4, 5, 7, 9, 11}
	minorScale = []int{0, 2, 3, 5, 7, 8, 10}
)

// Key returns seconds of a stereo track in a known key: tonic 0..11 is C..B, minor picks the natural minor scale
// (with the raised third on its V chord). Five variants, from clean to hard:
//
//	0  a sustained organ over a bass and a soft kick, I vi IV V I IV V I (i VI iv V i iv V i)
//	1  plucked arpeggios over a pad with hats, I IV V I vi IV V I
//	2  variant 0 tuned 35 cents sharp or flat (by tonic) with a noisy snare and hat bed on top
//	3  ii V I turnarounds (no plain I-IV-V), a plucked melody with a chromatic passing note in every bar, a loud
//	   drum bed and a tuning 45 cents sharp
//	4  a pentatonic riff over a sub bass held on the tonic, no chords at all
func Key(tonic int, minor bool, variant int, seconds float64) (l, r []float32) {
	rng := noise(0xD1B54A32D192ED03 + uint64(tonic*8+variant))
	scale := majorScale
	if minor {
		scale = minorScale
	}
	m := newMix(seconds)
	triad := func(deg int) []float64 { // scale degree -> triad as MIDI notes above the tonic octave
		root := 48 + tonic
		a := root + scale[deg%7] + 12*(deg/7)
		b := root + scale[(deg+2)%7] + 12*((deg+2)/7)
		c := root + scale[(deg+4)%7] + 12*((deg+4)/7)
		return []float64{float64(a), float64(b), float64(c)}
	}
	// Eight chords: the tonic often and a V-I cadence. The minor V has the raised third (harmonic minor).
	prog := []int{0, 5, 3, 4, 0, 3, 4, 0}
	switch variant {
	case 1:
		prog = []int{0, 3, 4, 0, 5, 3, 4, 0}
	case 3:
		prog = []int{1, 4, 0, 5, 1, 4, 0, 0}
	}
	cents := 0.0
	switch variant {
	case 2:
		cents = 35
		if tonic%2 == 1 {
			cents = -35
		}
	case 3:
		cents = 45
	}
	pent := []int{0, 2, 4, 7, 9}
	if minor {
		pent = []int{0, 3, 5, 7, 10}
	}
	bar := 1.5
	for c := 0; float64(c)*bar < seconds; c++ {
		t := float64(c) * bar
		deg := prog[c%len(prog)]
		ch := triad(deg)
		if minor && deg == 4 { // harmonic minor V: raise the third
			ch[1]++
		}
		switch variant {
		case 0, 2:
			for i, n := range ch {
				m.voice(t, bar, hz(n), 0.16, 6, 1.0, 0.02, 0.15, cents+float64(i-1)*3, float64(i-1)*0.3)
			}
			m.voice(t, bar, hz(ch[0]-24), 0.3, 3, 1.2, 0.01, 0.1, cents, 0)
			for b := 0; b < 4; b++ {
				m.kick(t+float64(b)*bar/4, 0.35, 120, 55, 0.25)
				if variant == 2 {
					m.burst(t+float64(b)*bar/4, 0.2, 0.1, 0.6, 200, &rng, 0)
					m.burst(t+float64(b)*bar/4+bar/8, 0.1, 0.05, 0.98, 0, &rng, 0.3)
				}
			}
		case 3:
			for i, n := range ch {
				m.voice(t, bar, hz(n), 0.1, 5, 1.1, 0.02, 0.15, cents+float64(i-1)*3, float64(i-1)*0.3)
			}
			m.voice(t, bar, hz(ch[0]-24), 0.22, 3, 1.2, 0.01, 0.1, cents, 0)
			for q := 0; q < 6; q++ { // a melody on the scale, one passing note a semitone off it
				d := int(math.Abs(rng.next())*7) % 7
				n := 60 + tonic + scale[d]
				if q == 3 {
					n++
				}
				m.voice(t+float64(q)*bar/6, bar/6, hz(float64(n)), 0.2, 7, 1.3, 0.005, 0.05, cents, float64(q%3-1)*0.3)
			}
			for b := 0; b < 4; b++ {
				m.kick(t+float64(b)*bar/4, 0.7, 130, 50, 0.22)
				if b%2 == 1 {
					m.burst(t+float64(b)*bar/4, 0.6, 0.14, 0.55, 190, &rng, 0)
				}
				m.burst(t+float64(b)*bar/4+bar/8, 0.25, 0.05, 0.97, 0, &rng, 0.3)
			}
		case 4:
			m.voice(t, bar, hz(float64(36+tonic)), 0.45, 3, 1.5, 0.01, 0.05, 0, 0)
			for q := 0; q < 8; q++ {
				n := 60 + tonic + pent[int(math.Abs(rng.next())*5)%5] + 12*(q%2)
				m.voice(t+float64(q)*bar/8, bar/8*0.9, hz(float64(n)), 0.2, 6, 1.2, 0.004, 0.03, 0, float64(q%4-2)*0.25)
			}
			for b := 0; b < 4; b++ {
				m.kick(t+float64(b)*bar/4, 0.3, 120, 55, 0.2)
			}
		default:
			for q := 0; q < 8; q++ {
				n := ch[[]int{0, 1, 2, 1, 0, 2, 1, 2}[q]] + 12
				m.pluck(t+float64(q)*bar/8, hz(n), 0.45, 0.8, &rng, float64(q%4-2)*0.25)
				m.burst(t+float64(q)*bar/8+bar/16, 0.07, 0.04, 0.985, 0, &rng, 0.3)
			}
			for i, n := range ch {
				m.voice(t, bar, hz(n-12), 0.1, 8, 1.3, 0.3, 0.4, float64(i-1)*6, float64(1-i)*0.4)
			}
		}
	}
	return m.out(0.7)
}

// WAVStereo encodes l and r as a 16-bit stereo PCM WAV at StyleRate.
func WAVStereo(l, r []float32) []byte {
	var b bytes.Buffer
	n := len(l)
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+4*n))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint32(StyleRate))
	binary.Write(&b, binary.LittleEndian, uint32(StyleRate*4))
	binary.Write(&b, binary.LittleEndian, uint16(4))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(4*n))
	for i := 0; i < n; i++ {
		binary.Write(&b, binary.LittleEndian, int16(math.Round(clip(float64(l[i]))*32767)))
		binary.Write(&b, binary.LittleEndian, int16(math.Round(clip(float64(r[i]))*32767)))
	}
	return b.Bytes()
}
