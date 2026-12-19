package webui

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func TestProgressiveBeatGridXNoGridDoesNotDecodeAgain(t *testing.T) {
	file := filepath.Join(t.TempDir(), "silence.wav")
	writeSilentWAV(t, file, 6)
	j := &Jobs{}
	oldDSP := analyzeLocalFileDSP
	t.Cleanup(func() { analyzeLocalFileDSP = oldDSP })
	secondDecode := errors.New("second decoder invoked")
	calls := 0
	analyzeLocalFileDSP = func(string, analyzer.Options) (*analyzer.Audio, *analyzer.Result, error) {
		calls++
		return nil, nil, secondDecode
	}
	out, err := j.AnalyzeTrackNativeProgress(file, nil, func([]byte) error { return nil })
	if out != nil || !errors.Is(err, errNoGrid) || calls != 0 {
		t.Errorf("progressive result=%v err=%v DSP calls=%d; want no grid and no second decode", out, err, calls)
	}

	// A failed write in the progressive callback is still a request error.
	writeErr := errors.New("overview writer disconnected")
	calls = 0
	out, err = j.AnalyzeTrackNativeProgress(file, nil, func([]byte) error { return writeErr })
	if out != nil || !errors.Is(err, writeErr) || calls != 0 {
		t.Errorf("writer failure result=%v err=%v DSP calls=%d; want write error with no second decode", out, err, calls)
	}

	// Non-progressive calls retain their DSP fallback and report its true error.
	calls = 0
	out, err = j.analyzeTrackNative(file, nil, true)
	if out != nil || !errors.Is(err, secondDecode) || calls != 1 {
		t.Errorf("non-progressive result=%v err=%v DSP calls=%d; want DSP error and one fallback", out, err, calls)
	}

	// An expired request must not become a synthetic no-grid result.
	calls = 0
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = j.AnalyzeTrackNativeProgress(file, resourceguard.NewThrottle(ctx, 0, 0), nil)
	if out != nil || !errors.Is(err, context.Canceled) || calls != 0 {
		t.Errorf("canceled result=%v err=%v DSP calls=%d; want cancellation and no second decode", out, err, calls)
	}
}
