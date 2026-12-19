package webui

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// writeSilentWAV writes a 16-bit mono 44.1 kHz WAV of digital silence: no beat for BeatGridX to find.
func writeSilentWAV(t *testing.T, path string, seconds int) {
	t.Helper()
	n := 44100 * seconds
	b := make([]byte, 44+2*n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 44100)
	binary.LittleEndian.PutUint32(b[28:], 88200)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*n))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// When BeatGridX finds no grid, the whole-track DSP analyzer is tried only for a track it can hold: one the stream
// pass measured as longer than the DSP's PCM limit used to be decoded a second time, into memory, up to that limit
// (about 128 MB on a long mix) only to fail anyway. Without a grid from either, imports of downloads (analyzeFile)
// keep the neutral grid with the stream pass's waveform; folder and playlist Analyze (analyzeLocalFile) get
// errNoGrid and write nothing, so the player analyzes the track itself (#6, the maintainer's decision for 5.4.0.3).
func TestBeatGridXNoGridFallbackSkipsTheWholeTrackDecodeBeyondItsLimit(t *testing.T) {
	h := newAnalyzerHarness(t)
	file := filepath.Join(h.root, "Music", "silence.wav")
	writeSilentWAV(t, file, 24)

	var calls atomic.Int32
	oldDSP, oldLocalDSP, oldMax := analyzeFileDSP, analyzeLocalFileDSP, dspFallbackMaxSamples
	t.Cleanup(func() { analyzeFileDSP, analyzeLocalFileDSP, dspFallbackMaxSamples = oldDSP, oldLocalDSP, oldMax })
	analyzeFileDSP = func(path string, opts analyzer.Options) (*analyzer.Audio, *analyzer.Result, error) {
		calls.Add(1)
		return oldDSP(path, opts)
	}
	analyzeLocalFileDSP = func(path string, opts analyzer.Options) (*analyzer.Audio, *analyzer.Result, error) {
		calls.Add(1)
		return oldLocalDSP(path, opts)
	}

	for _, c := range []struct {
		name    string
		analyze func(string, *resourceguard.Throttle, bool) (analyzer.StreamMeta, *analyzer.Result, error)
		neutral bool
	}{
		{"import (analyzeFile)", h.jobs.analyzeFile, true},
		{"folder Analyze (analyzeLocalFile)", h.jobs.analyzeLocalFile, false},
	} {
		dspFallbackMaxSamples = oldMax
		calls.Store(0)
		// Within the limit the fallback still asks the DSP analyzer, as before.
		_, res, err := c.analyze(file, nil, true)
		if calls.Load() != 1 {
			t.Fatalf("%s, a track within the PCM limit: the DSP fallback ran %d times, want 1", c.name, calls.Load())
		}
		checkNoGridResult(t, c.name+" within the limit", res, err, c.neutral)

		// Beyond it, it is not decoded again.
		calls.Store(0)
		dspFallbackMaxSamples = 44100 * 10
		_, res, err = c.analyze(file, nil, true)
		if calls.Load() != 0 {
			t.Fatalf("%s: a track beyond the PCM limit was decoded whole %d time(s) by the DSP fallback", c.name, calls.Load())
		}
		checkNoGridResult(t, c.name+" beyond the limit", res, err, c.neutral)
	}
}

// checkNoGridResult checks the answer for a track with no grid: the neutral grid with the stream pass's waveform
// (imports), or errNoGrid and no result (folder and playlist Analyze).
func checkNoGridResult(t *testing.T, name string, res *analyzer.Result, err error, neutral bool) {
	t.Helper()
	if !neutral {
		if !errors.Is(err, errNoGrid) || res != nil {
			t.Fatalf("%s: result %v, error %v; want errNoGrid and no result", name, res != nil, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.BPM != 120 || len(res.Beatgrid) != 2 || res.TotalSamples != 44100*24 || len(res.Overview) != analyzer.OverviewEntries {
		t.Fatalf("%s, neutral result: bpm %.2f, %d markers, %d samples, %d overview bins", name, res.BPM, len(res.Beatgrid), res.TotalSamples, len(res.Overview))
	}
}
