package webui

import (
	"errors"
	"path/filepath"
	"testing"
)

// When neither BeatGridX nor the DSP analyzer finds a grid, the single-track service answers an error, so the deck
// analyzes the track itself. It used to answer 200 with an invented 120 BPM grid, which Engine stored as the track's
// analysis (and the service refuses analyzed rows afterwards, so Engine never analyzed the track). Folder and
// playlist Analyze now leave such a track unanalyzed too (TestFolderAnalyzeLeavesABeatlessTrackForThePlayer);
// imports of downloads keep the neutral grid (TestBeatGridXNoGridFallbackSkipsTheWholeTrackDecodeBeyondItsLimit).
func TestSingleTrackServiceNeverSendsAnInventedGrid(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "silence.wav")
	writeSilentWAV(t, file, 12)
	lib := filepath.Join(h.root, "Engine Library")

	if _, err := h.jobs.AnalyzeTrackNative(file, nil); !errors.Is(err, errNoGrid) {
		t.Fatalf("AnalyzeTrackNative: %v, want errNoGrid", err)
	}
	if _, err := h.jobs.AnalyzeTrackNativeProgress(file, nil, func([]byte) error { return nil }); !errors.Is(err, errNoGrid) {
		t.Fatalf("AnalyzeTrackNativeProgress: %v, want errNoGrid", err)
	}
	// Beyond the DSP fallback's PCM limit too (the fallback is not tried there).
	old := dspFallbackMaxSamples
	dspFallbackMaxSamples = 44100 * 5
	_, err := h.jobs.AnalyzeTrackNative(file, nil)
	dspFallbackMaxSamples = old
	if !errors.Is(err, errNoGrid) {
		t.Fatalf("beyond the DSP limit: %v, want errNoGrid", err)
	}

	req := map[string]any{"library": lib, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000}
	if code, body := h.post(req); code != 422 {
		t.Fatalf("v1 load of a track with no grid: status %d (%.60q), want 422", code, body)
	}
	// The v1.1 stream ends without its final record: no EXPF, invented or not, reaches the deck.
	code, _, _, body := h.postStream(req)
	if code == 200 {
		if _, _, ok := streamFinalRecord(body); ok {
			t.Fatal("v1.1 load of a track with no grid: the stream carries a final EXPF record")
		}
	}
}

// streamFinalRecord returns the payload of the v1.1 stream's final record (kind 2), if it has one.
func streamFinalRecord(b []byte) (payload []byte, records int, ok bool) {
	for len(b) >= 5 {
		n := int(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24)
		if n < 1 || len(b) < 4+n {
			return nil, records, false
		}
		kind, p := b[4], b[5:4+n]
		records++
		if kind == 2 {
			return p, records, true
		}
		b = b[4+n:]
	}
	return nil, records, false
}
