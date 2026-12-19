package analyzer

import (
	"bytes"
	"math"
	"reflect"
	"testing"
)

// When a long track reaches the waveform entry cap, the entries are halved 2:1. The bin in progress at that moment
// used to be stored as a whole entry of the new, twice as wide size, half full, and the next entry then took one and a
// half entries' worth of audio: on a steady signal two entries per halving stood out from the rest.
func TestStreamWaveformCoarseningKeepsEntriesEvenlyFilled(t *testing.T) {
	old := maxStreamWaveformEntries
	maxStreamWaveformEntries = 64
	t.Cleanup(func() { maxStreamWaveformEntries = old })

	const sr = 44100
	samples := make([]float32, sr*9/2) // 4.5 s: halved three times at 64 entries
	for i := range samples {
		samples[i] = 0.5 // steady: every full entry has the same low-band level once the filters settle
	}
	res, _, err := AnalyzeStream(newMemStream(&Audio{Samples: samples, SampleRate: sr, Channels: 1, BitsPerSample: 16, Format: "wav"}), StreamAnalyzeOptions{SkipKey: true})
	if err != nil {
		t.Fatal(err)
	}
	full := int(float64(len(samples)) / res.WaveformSamplesPerEntry) // the last entry may be the track's partial end
	if full < 16 || res.WaveformSamplesPerEntry != sr/float64(WaveformEntriesPerSecond)*8 {
		t.Fatalf("%d entries of %.1f samples: the test expects three halvings", len(res.Waveform), res.WaveformSamplesPerEntry)
	}
	for i := 2; i < full; i++ { // the first entries hold the filters' settling
		p := res.Waveform[i]
		if math.Abs(float64(p.LowOpacity)-float64(res.Waveform[2].LowOpacity)) > 2 || math.Abs(float64(p.LowValue)-float64(res.Waveform[2].LowValue)) > 2 {
			t.Fatalf("entry %d of %d: low level %d/%d, entry 2 has %d/%d", i, full, p.LowValue, p.LowOpacity, res.Waveform[2].LowValue, res.Waveform[2].LowOpacity)
		}
	}
}

// #11 (2): a stream that ends just after the entry cap is reached (512 entries of 420 samples at 44.1 kHz, then 100
// more) coarsens at the flush at EOF. That flush kept the last 100 samples as the start of the next wide entry and
// nothing stored them: the waveform was one entry short and a peak only in the tail vanished from BandPeaks.
func TestStreamWaveformKeepsTheTailAfterCoarseningAtEOF(t *testing.T) {
	old := maxStreamWaveformEntries
	maxStreamWaveformEntries = 512
	t.Cleanup(func() { maxStreamWaveformEntries = old })

	const sr = 44100
	spe := sr / WaveformEntriesPerSecond // 420
	samples := make([]float32, 512*spe+100)
	for i := len(samples) - 100; i < len(samples); i++ {
		samples[i] = 0.9 // a pulse only in the tail
		if i%2 == 1 {
			samples[i] = -0.9
		}
	}
	res, _, err := AnalyzeStream(newMemStream(&Audio{Samples: samples, SampleRate: sr, Channels: 1, BitsPerSample: 16, Format: "wav"}), StreamAnalyzeOptions{SkipKey: true})
	if err != nil {
		t.Fatal(err)
	}
	want := int(math.Ceil(float64(len(samples)) / res.WaveformSamplesPerEntry))
	if res.WaveformSamplesPerEntry != float64(2*spe) || len(res.Waveform) != want || want != 257 {
		t.Fatalf("%d entries of %.0f samples, want %d of %d: the tail after the coarsening is lost", len(res.Waveform), res.WaveformSamplesPerEntry, 257, 2*spe)
	}
	// The waveform's band peaks are the raw bins' peaks: with the tail stored, its pulse is the loudest entry. (The
	// Result's BandPeaks come from the overview model's windowed RMS, overview_model.go, which does not read these
	// bins and by design skips a window shorter than half its length.)
	last := res.Waveform[len(res.Waveform)-1]
	if last.HighValue != 255 {
		t.Fatalf("last entry %+v: the tail's pulse is not the waveform's peak", last)
	}
}

type waveformShortReads struct {
	MonoStream
}

func (s waveformShortReads) ReadMono(dst []float32) (int, error) {
	return s.MonoStream.ReadMono(dst[:min(len(dst), 1301)])
}

// Compare actual stream analysis results and progressive overview bytes, even
// when input reads, waveform entries and energy cells have different lengths.
func TestBiquadSIMDWaveformKernelNEON(t *testing.T) {
	if !hasBandPair64SIMD {
		t.Skip("float64 ASIMD unavailable; keeping scalar analysis on this architecture")
	}
	old := maxStreamWaveformEntries
	maxStreamWaveformEntries = 128
	t.Cleanup(func() { maxStreamWaveformEntries = old })
	for _, sr := range []int{44100, 48000, 96000, 192000} {
		signal := make([]float32, sr*4+773)
		for i := range signal {
			x := float64(i) / float64(sr)
			signal[i] = float32((.2+.15*math.Sin(10*x))*math.Sin(2*math.Pi*200*x) + .16*math.Sin(2*math.Pi*1700*x) + .1*math.Sin(2*math.Pi*6100*x))
		}
		signal[0], signal[len(signal)-1] = -1, 1
		a := &Audio{Samples: signal, SampleRate: sr, Channels: 1, BitsPerSample: 32, Format: "wav"}
		run := func(vector bool) (*Result, []byte) {
			var progress []byte
			opts := StreamAnalyzeOptions{SkipKey: true, OnOverview: func(block []byte) error {
				progress = append(progress, block...)
				return nil
			}}
			r, _, err := analyzeStream(waveformShortReads{newMemStream(a)}, opts, vector)
			if err != nil {
				t.Fatal(err)
			}
			return r, progress
		}
		old, oldProgress := run(false)
		got, gotProgress := run(true)
		if !reflect.DeepEqual(got.Waveform, old.Waveform) {
			for i := range old.Waveform {
				if i >= len(got.Waveform) || old.Waveform[i] != got.Waveform[i] {
					t.Fatalf("%d Hz RGB waveform differs at %d: scalar %+v, vector %+v", sr, i, old.Waveform[i], got.Waveform[i])
				}
			}
			t.Fatalf("%d Hz RGB waveform length differs", sr)
		}
		if !reflect.DeepEqual(got, old) || !bytes.Equal(gotProgress, oldProgress) {
			t.Fatalf("%d Hz: result metadata or progressive overview differs", sr)
		}
	}
}
