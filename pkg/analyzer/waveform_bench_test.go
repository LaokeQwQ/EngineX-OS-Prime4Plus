package analyzer

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func benchmarkAnalyzeStreamRate(b *testing.B, sr int) {
	pcm := make([]float32, sr*5)
	for i := range pcm {
		pcm[i] = float32(math.Sin(float64(i) * .04))
	}
	b.SetBytes(int64(len(pcm) * 4))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := newMemStream(&Audio{SampleRate: sr, Channels: 1, BitsPerSample: 32, Samples: pcm})
		if _, _, err := AnalyzeStream(s, StreamAnalyzeOptions{SkipKey: true}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAnalyzeStream44k(b *testing.B) { benchmarkAnalyzeStreamRate(b, 44100) }
func BenchmarkAnalyzeStream96k(b *testing.B) { benchmarkAnalyzeStreamRate(b, 96000) }

func BenchmarkOverviewModel44k(b *testing.B) {
	pcm := make([]float32, 44100*5)
	for i := range pcm {
		pcm[i] = float32(math.Sin(float64(i) * .04))
	}
	b.SetBytes(int64(len(pcm) * 4))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		acc := newOverviewAcc(44100)
		acc.process(pcm)
		_, _, _ = acc.finish()
	}
}

func BenchmarkOverviewPeaks44k(b *testing.B) {
	path := filepath.Join(b.TempDir(), "song.wav")
	song := testaudio.Song(8)
	// The same native WAV fixture is used for baseline and candidate.
	if err := os.WriteFile(path, bytes.Clone(testaudio.WAV(song)), 0600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := ComputeOverviewPeaks(context.Background(), path, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOverviewPeaksStereo44k(b *testing.B) {
	left, right := make([]float32, 44100*8), make([]float32, 44100*8)
	for i := range left {
		left[i] = float32(.5 * math.Sin(float64(i)*.023))
		right[i] = float32(.55 * math.Sin(float64(i)*.387))
	}
	path := filepath.Join(b.TempDir(), "stereo.wav")
	if err := os.WriteFile(path, testaudio.WAVStereo(left, right), 0600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(left) * 4))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := ComputeOverviewPeaks(context.Background(), path, nil); err != nil {
			b.Fatal(err)
		}
	}
}
