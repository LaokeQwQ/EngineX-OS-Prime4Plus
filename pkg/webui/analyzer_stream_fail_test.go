package webui

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// A v1.1 stream that fails after its first record ends there. The handler used to answer the failure with
// analyzerFail, whose status line was already sent: only its JSON body went out, inside the stream, where the hook
// reads its first four bytes ('{"er') as the length of a 1.9 GB record.
func TestAnalyzerStreamFailureAfterFirstRecordEndsTheStream(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "cut.wav")
	writeBarredWAV(t, file, 24)
	lib := filepath.Join(h.root, "Engine Library")

	block := []byte("progressive overview block")
	for _, failure := range []error{context.DeadlineExceeded, context.Canceled, errTestAnalysis} {
		old := analyzeTrackProgress
		analyzeTrackProgress = func(_ *Jobs, _ string, _ *resourceguard.Throttle, on func([]byte) error) (*NativeTrackAnalysis, error) {
			if err := on(block); err != nil {
				return nil, err
			}
			return nil, failure
		}
		code, ctype, chunked, body := h.postStream(map[string]any{"library": lib, "path": file, "source": "engine-load", "timeout_ms": 19000})
		analyzeTrackProgress = old
		if code != 200 || !chunked || ctype != "application/x-enginex-expf-stream" {
			t.Fatalf("%v: status %d, content type %q, chunked %v", failure, code, ctype, chunked)
		}
		want := binary.LittleEndian.AppendUint32(nil, uint32(len(block)+1))
		want = append(append(want, 1), block...)
		if string(body) != string(want) {
			t.Fatalf("%v: the stream holds %d bytes after its one record: %q", failure, len(body)-len(want), body[min(len(body), len(want)):])
		}
	}
}

var errTestAnalysis = testAnalysisError("decoder stopped")

type testAnalysisError string

func (e testAnalysisError) Error() string { return string(e) }

// The length estimate behind the deadline must not undershoot the common low bitrates: a 128 kbit/s MP3 or AAC and
// a 320 kbit/s FLAC or ALAC, the rates estimateAnalyzerDuration documents. At the old 192 kbit/s guess a one-hour
// 128 kbit/s mix was taken for 40 minutes, so its deadline was 260 s instead of 380 s, and a slow analysis answered
// 408 (stock Engine starts over) where it fits. The 320 kbit/s lossless cases are the boundary itself (#11 P3): with
// only 400 kbit/s here, a lossless rate raised back to 400 kbit/s still passed.
func TestAnalyzerDurationEstimateCoversLowBitrates(t *testing.T) {
	const hour = 3600.0
	for _, c := range []struct {
		name string
		kbit float64
	}{{"mix.mp3", 128}, {"mix.m4a", 128}, {"mix.flac", 320}, {"mix.alac", 320}, {"mix.flac", 400}} {
		size := int64(c.kbit * 1000 / 8 * hour)
		if d := estimateAnalyzerDuration(filepath.Join(t.TempDir(), c.name), size); d < hour {
			t.Errorf("%s at %.0f kbit/s: one hour estimated as %.0f s", c.name, c.kbit, d)
		}
		if got, want := analyzerDeadline(estimateAnalyzerDuration(c.name, size), 0), analyzerDeadline(hour, 0); got < want {
			t.Errorf("%s at %.0f kbit/s: deadline %v, a one-hour track needs %v", c.name, c.kbit, got, want)
		}
	}
}
