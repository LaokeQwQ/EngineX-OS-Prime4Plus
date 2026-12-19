package enginedb

import (
	"math"
	"os"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func benchmarkDynamicAnalysis(n int, hard bool) ([]float64, []rekordbox.Beat) {
	times := make([]float64, n)
	beats := make([]rekordbox.Beat, n)
	pos := 0.0
	for i := range beats {
		bpm := 132.0 + 4.0*float64(i)/float64(max(1, n-1))
		if i > 0 {
			prev := 132.0 + 4.0*float64(i-1)/float64(max(1, n-1))
			pos += 30000 * (1/bpm + 1/prev)
		}
		jitter := float64((i*37)%17-8) * 1.3
		if hard {
			// Every candidate stretch stays under the 30 ms cap, forcing the
			// DP to evaluate the full 1..64 length window and all residuals.
			jitter = 5 * math.Sin(float64(i)*0.37)
		}
		times[i] = pos + jitter
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: bpm}
	}
	return times, beats
}

func BenchmarkDynamicFitReporter559(b *testing.B) {
	dir := os.Getenv("RBGRID_SAMPLE_DIR")
	if dir == "" {
		b.Skip("RBGRID_SAMPLE_DIR is not set")
	}
	rawDAT, err := os.ReadFile(dir + "/ANLZ0000.DAT")
	if err != nil {
		b.Fatal(err)
	}
	rawEXT, err := os.ReadFile(dir + "/ANLZ0000.EXT")
	if err != nil {
		b.Fatal(err)
	}
	a, err := rekordbox.ParseAnalysis(rawDAT)
	if err != nil {
		b.Fatal(err)
	}
	e, err := rekordbox.ParseAnalysis(rawEXT)
	if err != nil {
		b.Fatal(err)
	}
	a.Merge(e)
	times := make([]float64, len(a.Beats))
	for i, beat := range a.Beats {
		times[i] = sourceBeatMS(beat)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = dynamicBeatRuns(times, a.Beats, 44100, 0)
	}
}

func BenchmarkDynamicFitSynthetic2000(b *testing.B) {
	times, beats := benchmarkDynamicAnalysis(2000, false)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = dynamicBeatRuns(times, beats, 44100, 0)
	}
}

func BenchmarkDynamicFitHard2000(b *testing.B) {
	times, beats := benchmarkDynamicAnalysis(2000, true)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = dynamicBeatRuns(times, beats, 44100, 0)
	}
}

func BenchmarkPQTZCollapse2000(b *testing.B) {
	beats := make([]rekordbox.Beat, 2000)
	for i := range beats {
		ms := math.Round(float64(i) * 60000 / 127.0)
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: 127, TimeMS: uint32(ms)}
	}
	positions := beatPositionsWithOffset(beats, 44100, 0)
	tol := 600e-6 * 44100
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		candidate := pqt2StraightRuns(positions, tol)
		if len(candidate) == 1 {
			_ = pqt2InterpError(positions, candidate)
		}
	}
}
