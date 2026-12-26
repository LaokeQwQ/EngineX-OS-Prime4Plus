package usb4ch

import (
	"math"
)

// Exact verification tone frequencies (Hz) for the 4 DJM-450 stereo groups:
// CH1 (Left A), CH2 (Right A), CH3 (Left B / AUX), CH4 (Right B / MIC).
// Chosen as an unmistakable A-major triad + octave so every channel is distinct
// both by ear and by FFT/oscilloscope.
const (
	SampleRate = 48000

	FreqLeftA  = 440.00 // CH1 (slots 0-1): A4
	FreqRightA = 554.37 // CH2 (slots 2-3): C#5
	FreqLeftB  = 659.25 // CH3 (slots 4-5): E5
	FreqRightB = 880.00 // CH4 (slots 6-7): A5

	// -12 dBFS peak amplitude: clear metering on DJM-450, safe headroom even summed.
	ToneAmplitude = 0.25118864
)

var groupFreqs = [4]float64{FreqLeftA, FreqRightA, FreqLeftB, FreqRightB}

// ToneGen generates phase-continuous verification sine tones across 4 stereo groups.
type ToneGen struct {
	phase      [4]float64
	cycleFrame uint64
}

// Reset clears oscillator phases and cycle timer.
func (g *ToneGen) Reset() {
	g.phase = [4]float64{}
	g.cycleFrame = 0
}

// ValidTestTone reports whether mode is a recognized test tone mode.
func ValidTestTone(mode string) bool {
	switch mode {
	case "off", "all", "cycle", "ch1", "ch2", "ch3", "ch4":
		return true
	default:
		return false
	}
}

// ActiveCycleChannel returns the 1-based channel (1..4) active for the current cycle position.
func (g *ToneGen) ActiveCycleChannel() int {
	return int((g.cycleFrame/(SampleRate*2))%4) + 1
}

// Fill8 fills an 8-channel interleaved float32 buffer ([LeftA L/R, RightA L/R, LeftB L/R, RightB L/R])
// with the requested test tone mode. Returns the currently sounding channel label ("all", "ch1".."ch4", "off").
func (g *ToneGen) Fill8(mode string, dst []float32, frames int) string {
	for i := 0; i < frames*8; i++ {
		dst[i] = 0
	}
	if mode == "off" || frames <= 0 {
		return "off"
	}
	var mask [4]bool
	activeLabel := mode
	switch mode {
	case "all":
		mask = [4]bool{true, true, true, true}
	case "ch1":
		mask[0] = true
	case "ch2":
		mask[1] = true
	case "ch3":
		mask[2] = true
	case "ch4":
		mask[3] = true
	case "cycle":
		ch := int((g.cycleFrame / (SampleRate * 2)) % 4) // 2.0 s per stereo pair
		mask[ch] = true
		activeLabel = cycleLabels[ch]
		g.cycleFrame += uint64(frames)
	default:
		return "off"
	}
	const twoPi = 2.0 * math.Pi
	for pair := 0; pair < 4; pair++ {
		if !mask[pair] {
			continue
		}
		inc := twoPi * groupFreqs[pair] / SampleRate
		ph := g.phase[pair]
		baseCh := pair * 2
		for f := 0; f < frames; f++ {
			v := float32(math.Sin(ph) * ToneAmplitude)
			idx := f*8 + baseCh
			dst[idx] = v
			dst[idx+1] = v
			ph += inc
			if ph >= twoPi {
				ph -= twoPi
			}
		}
		g.phase[pair] = ph
	}
	return activeLabel
}

// FillRight4 fills a 4-channel interleaved float32 buffer ([RightA L/R, RightB L/R])
// with Right-deck test tones (554.37 Hz on Right A, 880.00 Hz on Right B).
func (g *ToneGen) FillRight4(mode string, dst []float32, frames int) string {
	for i := 0; i < frames*4; i++ {
		dst[i] = 0
	}
	if mode == "off" || frames <= 0 {
		return "off"
	}
	var mask [2]bool
	activeLabel := mode
	switch mode {
	case "all":
		mask = [2]bool{true, true}
	case "ch2", "ch1":
		mask[0] = true
		activeLabel = "ch2"
	case "ch4", "ch3":
		mask[1] = true
		activeLabel = "ch4"
	case "cycle":
		idx := int((g.cycleFrame / (SampleRate * 2)) % 2)
		mask[idx] = true
		if idx == 0 {
			activeLabel = "ch2"
		} else {
			activeLabel = "ch4"
		}
		g.cycleFrame += uint64(frames)
	default:
		return "off"
	}
	const twoPi = 2.0 * math.Pi
	freqs := [2]float64{FreqRightA, FreqRightB}
	for pair := 0; pair < 2; pair++ {
		if !mask[pair] {
			continue
		}
		inc := twoPi * freqs[pair] / SampleRate
		ph := g.phase[pair*2+1]
		baseCh := pair * 2
		for f := 0; f < frames; f++ {
			v := float32(math.Sin(ph) * ToneAmplitude)
			idx := f*4 + baseCh
			dst[idx] = v
			dst[idx+1] = v
			ph += inc
			if ph >= twoPi {
				ph -= twoPi
			}
		}
		g.phase[pair*2+1] = ph
	}
	return activeLabel
}

// FillLeft4 fills a 4-channel interleaved float32 buffer ([LeftA L/R, LeftB L/R])
// with Left-deck test tones (440.00 Hz on Left A, 659.25 Hz on Left B).
func (g *ToneGen) FillLeft4(mode string, dst []float32, frames int) string {
	for i := 0; i < frames*4; i++ {
		dst[i] = 0
	}
	if mode == "off" || frames <= 0 {
		return "off"
	}
	var mask [2]bool
	activeLabel := mode
	switch mode {
	case "all":
		mask = [2]bool{true, true}
	case "ch1", "ch2":
		mask[0] = true
		activeLabel = "ch1"
	case "ch3", "ch4":
		mask[1] = true
		activeLabel = "ch3"
	case "cycle":
		idx := int((g.cycleFrame / (SampleRate * 2)) % 2)
		mask[idx] = true
		if idx == 0 {
			activeLabel = "ch1"
		} else {
			activeLabel = "ch3"
		}
		g.cycleFrame += uint64(frames)
	default:
		return "off"
	}
	const twoPi = 2.0 * math.Pi
	freqs := [2]float64{FreqLeftA, FreqLeftB}
	for pair := 0; pair < 2; pair++ {
		if !mask[pair] {
			continue
		}
		inc := twoPi * freqs[pair] / SampleRate
		ph := g.phase[pair*2]
		baseCh := pair * 2
		for f := 0; f < frames; f++ {
			v := float32(math.Sin(ph) * ToneAmplitude)
			idx := f*4 + baseCh
			dst[idx] = v
			dst[idx+1] = v
			ph += inc
			if ph >= twoPi {
				ph -= twoPi
			}
		}
		g.phase[pair*2] = ph
	}
	return activeLabel
}

// Float32ToS24_3LE packs float32 samples in [-1, 1] into packed 24-bit signed little-endian PCM (3 bytes/sample).
func Float32ToS24_3LE(src []float32, dst []byte) {
	n := len(src)
	if len(dst) < n*3 {
		n = len(dst) / 3
	}
	for i := 0; i < n; i++ {
		x := float64(src[i])
		if math.IsNaN(x) || math.IsInf(x, 0) {
			x = 0
		} else if x > 1.0 {
			x = 1.0
		} else if x < -1.0 {
			x = -1.0
		}
		var v int32
		if x >= 0 {
			v = int32(x*8388607.0 + 0.5)
		} else {
			v = int32(x*8388607.0 - 0.5)
		}
		if v > 8388607 {
			v = 8388607
		} else if v < -8388608 {
			v = -8388608
		}
		off := i * 3
		dst[off] = byte(v)
		dst[off+1] = byte(v >> 8)
		dst[off+2] = byte(v >> 16)
	}
}

// S24_3LEToFloat32 unpacks packed 24-bit signed little-endian PCM (3 bytes/sample) to float32 in [-1, 1].
func S24_3LEToFloat32(src []byte, dst []float32) {
	n := len(src) / 3
	if len(dst) < n {
		n = len(dst)
	}
	const inv = 1.0 / 8388608.0
	for i := 0; i < n; i++ {
		off := i * 3
		u := int32(src[off]) | int32(src[off+1])<<8 | int32(src[off+2])<<16
		// Sign-extend 24-bit two's complement to int32.
		if u&0x800000 != 0 {
			u |= ^0xffffff
		}
		dst[i] = float32(float64(u) * inv)
	}
}

// S32LEToFloat32 converts 32-bit signed little-endian PCM to float32 in [-1, 1].
func S32LEToFloat32(src []byte, dst []float32) {
	n := len(src) / 4
	if len(dst) < n {
		n = len(dst)
	}
	const inv = 1.0 / 2147483648.0
	for i := 0; i < n; i++ {
		off := i * 4
		u := int32(uint32(src[off]) | uint32(src[off+1])<<8 | uint32(src[off+2])<<16 | uint32(src[off+3])<<24)
		dst[i] = float32(float64(u) * inv)
	}
}

// S16LEToFloat32 converts 16-bit signed little-endian PCM to float32 in [-1, 1].
func S16LEToFloat32(src []byte, dst []float32) {
	n := len(src) / 2
	if len(dst) < n {
		n = len(dst)
	}
	const inv = 1.0 / 32768.0
	for i := 0; i < n; i++ {
		off := i * 2
		u := int16(uint16(src[off]) | uint16(src[off+1])<<8)
		dst[i] = float32(float64(u) * inv)
	}
}

// Interleave8 combines Left 4ch ([LeftA L/R, LeftB L/R]) and Right 4ch ([RightA L/R, RightB L/R])
// into DJM-450 USB 4-track order: [LeftA L, LeftA R, RightA L, RightA R, LeftB L, LeftB R, RightB L, RightB R].
func Interleave8(left4, right4, out8 []float32, frames int) {
	hasLeft := len(left4) >= frames*4
	hasRight := len(right4) >= frames*4
	for f := 0; f < frames; f++ {
		o := f * 8
		s := f * 4
		if hasLeft {
			out8[o+0] = left4[s+0] // Left A L -> CH1 L
			out8[o+1] = left4[s+1] // Left A R -> CH1 R
			out8[o+4] = left4[s+2] // Left B L -> CH3 L (AUX)
			out8[o+5] = left4[s+3] // Left B R -> CH3 R (AUX)
		} else {
			out8[o+0], out8[o+1], out8[o+4], out8[o+5] = 0, 0, 0, 0
		}
		if hasRight {
			out8[o+2] = right4[s+0] // Right A L -> CH2 L
			out8[o+3] = right4[s+1] // Right A R -> CH2 R
			out8[o+6] = right4[s+2] // Right B L -> CH4 L (MIC)
			out8[o+7] = right4[s+3] // Right B R -> CH4 R (MIC)
		} else {
			out8[o+2], out8[o+3], out8[o+6], out8[o+7] = 0, 0, 0, 0
		}
	}
}

var cycleLabels = [4]string{"ch1", "ch2", "ch3", "ch4"}
