package webui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// injectDSPFallbackError makes the whole-track DSP fallback fail with err, for both decoder sets.
func injectDSPFallbackError(t *testing.T, err error) {
	t.Helper()
	oldLocalDSP := analyzeLocalFileDSP
	t.Cleanup(func() { analyzeLocalFileDSP = oldLocalDSP })
	analyzeLocalFileDSP = func(string, analyzer.Options) (*analyzer.Audio, *analyzer.Result, error) { return nil, nil, err }
}

// #11 (4): after a stream pass with no grid, any error of the DSP fallback (a read failure, a cancellation) used to
// become errNoGrid: folder Analyze counted the track as left for the player and reported no failure, and an import
// got the neutral 120 BPM grid. Only a genuine "no grid" may count as beatless; a failure is reported.
func TestBeatGridXNoGridFallbackFailureIsNotCountedAsBeatless(t *testing.T) {
	ioErr := &os.PathError{Op: "read", Path: "silence.wav", Err: syscall.EIO}
	for _, c := range []struct {
		name string
		err  error
	}{
		{"read failure", ioErr},
		{"cancellation", context.Canceled},
		{"deadline", context.DeadlineExceeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newAnalyzerHarness(t)
			file := filepath.Join(h.root, "Music", "silence.wav")
			writeSilentWAV(t, file, 12)
			injectDSPFallbackError(t, c.err)
			for _, a := range []struct {
				name    string
				analyze func(string, *resourceguard.Throttle, bool) (analyzer.StreamMeta, *analyzer.Result, error)
			}{
				{"folder Analyze (analyzeLocalFile)", h.jobs.analyzeLocalFile},
				{"single track (analyzeTrackFile)", h.jobs.analyzeTrackFile},
			} {
				_, res, err := a.analyze(file, nil, true)
				if res != nil || errors.Is(err, errNoGrid) || !errors.Is(err, c.err) {
					t.Fatalf("%s: result %v, error %v; want the DSP fallback's own error %v", a.name, res != nil, err, c.err)
				}
			}
			// An import does not ask the DSP analyzer, so its failure cannot reach it; the track has no grid.
			_, res, err := h.jobs.analyzeFile(file, nil, true)
			if err != nil || res == nil || res.BPM != 0 || len(res.Beatgrid) != 0 || res.TotalSamples != 44100*12 {
				t.Fatalf("import: %+v, error %v; want the measured file without a grid", res, err)
			}
		})
	}
}

func TestFolderAnalyzeReportsAFailedDSPFallback(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	writeSilentWAV(t, filepath.Join(h.root, "Crate", "quiet.wav"), 12)
	injectDSPFallbackError(t, &os.PathError{Op: "read", Path: "quiet.wav", Err: syscall.EIO})

	st := h.run(map[string]any{"path": filepath.Join(h.root, "Crate")})
	raw := h.rawStatus(st.ID)
	if st.State != "done-with-errors" || st.Total != 1 || st.Analyzed != 0 || len(st.Errors) != 1 || leftForPlayer(raw) != 0 {
		t.Fatalf("job: %+v left_for_player=%v; want the read failure reported, nothing left for the player", st, raw["left_for_player"])
	}
}

// The genuine answers still count as "no grid": the DSP analyzer's own no-onset error on the real silent file, and
// the documented skips (see TestBeatGridXNoGridFallbackSkipsTheWholeTrackDecodeBeyondItsLimit for the size skip).
func TestBeatGridXNoGridFallbackGenuineNoGridStillLeftForThePlayer(t *testing.T) {
	for _, err := range []error{analyzer.ErrNoOnsets, analyzer.ErrTooShort, analyzer.ErrUnsupportedAudio, nil} {
		if err != nil && !dspFoundNoGrid(err) {
			t.Fatalf("%v is not counted as no grid", err)
		}
	}
	h := newAnalyzerHarness(t)
	file := filepath.Join(h.root, "Music", "silence.wav")
	writeSilentWAV(t, file, 12)
	if _, _, err := analyzeLocalFileDSP(file, analyzer.Options{}); !errors.Is(err, analyzer.ErrNoOnsets) {
		t.Fatalf("the DSP analyzer on silence: %v, want ErrNoOnsets", err)
	}
	if _, res, err := h.jobs.analyzeLocalFile(file, nil, true); res != nil || !errors.Is(err, errNoGrid) {
		t.Fatalf("silent file: result %v, error %v; want errNoGrid", res != nil, err)
	}
}
