package analyzer

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// addMono is add, block by block: the same bins and the same bytes.
func TestShadowEnvelopeBlocksEqualSamples(t *testing.T) {
	x := make([]float32, 3*44100+17)
	for i := range x {
		s := float64(i) / 44100
		x[i] = float32(0.5*math.Sin(2*math.Pi*60*s) + 0.3*math.Sin(2*math.Pi*900*s)*math.Exp(-math.Mod(s, 0.5)*6) + 0.15*math.Sin(2*math.Pi*6000*s))
	}
	one, _ := newShadowEnvelopeBuilder(44100, [3]float64{1, 1, 1}, nil)
	for _, v := range x {
		if err := one.add(float64(v)); err != nil {
			t.Fatal(err)
		}
	}
	want, err := one.finish()
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{1, 7, 4096, len(x)} {
		many, _ := newShadowEnvelopeBuilder(44100, [3]float64{1, 1, 1}, nil)
		for at := 0; at < len(x); at += size {
			if err := many.addMono(x[at:min(len(x), at+size)]); err != nil {
				t.Fatal(err)
			}
		}
		got, err := many.finish()
		if err != nil || !bytes.Equal(got.Bands, want.Bands) || got.SamplesPerBin != want.SamplesPerBin {
			t.Fatalf("blocks of %d: %d bins, want %d (%v)", size, len(got.Bands)/3, len(want.Bands)/3, err)
		}
	}
}

type partTicker struct {
	bins []int
	last []byte
}

func (p *partTicker) Tick() error { return nil }
func (p *partTicker) Part(rate int, perBin float64, bands []byte) {
	p.bins = append(p.bins, len(bands)/3)
	p.last = bytes.Clone(bands)
}

// The envelope is handed over picture by picture while the file is still being read, from the start of the track.
func TestShadowEnvelopeComesInParts(t *testing.T) {
	seconds := 2*ShadowPartBins/WaveformEntriesPerSecond + 3
	path := filepath.Join(t.TempDir(), "parts.wav")
	pcm := make([]float32, seconds*22050)
	for i := range pcm {
		pcm[i] = float32(0.4 * math.Sin(2*math.Pi*220*float64(i)/22050))
	}
	if err := writeTestWAV16(path, 22050, 1, pcm); err != nil {
		t.Fatal(err)
	}
	p := &partTicker{}
	e, err := ShadowWaveformFile(path, [3]float64{1, 1, 1}, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.bins) != 2 || p.bins[0] != ShadowPartBins || p.bins[1] != 2*ShadowPartBins || !bytes.HasPrefix(e.Bands, p.last) {
		t.Fatalf("parts of %v bins of %d", p.bins, len(e.Bands)/3)
	}
}

// With enginex-avdec an M4A has a detail waveform too, an MP3's is on Engine's timeline, and both are quick.
func TestShadowWaveformWithTheDeckDecoder(t *testing.T) {
	if bin := FindAVDecBinary(); bin == "" || exec.Command(bin, "--check").Run() != nil {
		t.Skip("no enginex-avdec with the stock libav here (ENGINEX_AVDEC)")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to make the files with")
	}
	dir := t.TempDir()
	const rate, seconds = 44100, 40
	pcm := make([]float32, rate*seconds)
	clicks := []int{}
	for at := rate; at < len(pcm)-rate; at += rate * 2 {
		clicks = append(clicks, at)
		for i := range 2000 {
			pcm[at+i] = float32(0.7 * math.Exp(-float64(i)/400) * math.Sin(2*math.Pi*1000*float64(i)/rate))
		}
	}
	wav := filepath.Join(dir, "t.wav")
	if err := writeTestWAV16(wav, rate, 1, pcm); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, codec string }{{"t.mp3", "libmp3lame"}, {"t.m4a", "aac"}, {"t.flac", "flac"}} {
		path := filepath.Join(dir, c.name)
		if out, err := exec.Command(ffmpeg, "-v", "error", "-y", "-i", wav, "-c:a", c.codec, path).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", c.name, err, out)
		}
		start := time.Now()
		e, err := ShadowWaveformFile(path, [3]float64{1, 1, 1}, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		t.Logf("%s: %d bins in %v", c.name, len(e.Bands)/3, time.Since(start))
		ti, _ := ProbeTimeline(path)
		for _, at := range clicks {
			want := int(float64(at) / e.SamplesPerBin)
			best, bin := byte(0), -1
			for i := max(0, want-12); i < min(len(e.Bands)/3, want+12); i++ {
				if v := e.Bands[3*i+1]; v > best {
					best, bin = v, i
				}
			}
			// Engine plays a lossy file with the encoder's delay where its own decoder leaves it (FFmpegToEngineSamples).
			shift := 0
			if ti.Codec != "flac" {
				shift = int(math.Round(float64(ti.FFmpegToEngineSamples) / e.SamplesPerBin))
			}
			if d := bin - want - shift; d < -1 || d > 1 {
				t.Fatalf("%s: the click at %d is in bin %d, want %d%+d", c.name, at, bin, want, shift)
			}
		}
	}
	_ = os.Remove(wav)
}
