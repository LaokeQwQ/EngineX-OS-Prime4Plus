package webui

import (
	"bytes"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// The analyzer setting is read once per request. A load admitted because BeatGridX is selected is answered by
// BeatGridX even when the setting changes to Engine while the request runs: the service used to read the setting a
// second time to pick the analyzer and answered such a load with Engine's analysis.
func TestAnalyzerServiceReadsTheSettingOncePerRequest(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "flip.wav")
	writeBarredWAV(t, file, 24)
	lib := filepath.Join(h.root, "Engine Library")
	if _, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES('../Music/flip.wav','flip.wav','flip',0,1)`); err != nil {
		t.Fatal(err)
	}
	req := map[string]any{"library": lib, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000}
	bgx, err := h.jobs.analyzeTrackNative(file, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := h.jobs.analyzeTrackNative(file, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if bgx.BPM == engine.BPM && bytes.Equal(bgx.BeatData, engine.BeatData) {
		t.Fatal("test input: BeatGridX and Engine give the same analysis, so the test cannot tell them apart")
	}
	// BeatGridX is selected for the first read of the setting only; every later read says Engine.
	var reads atomic.Int32
	flip := func() bool { return reads.Add(1) == 1 }

	// v1.1 client: the stream is BeatGridX's.
	h.jobs.aiBeatgrid = flip
	code, ctype, chunked, body := h.postStream(req)
	if code != 200 || !chunked || ctype != "application/x-enginex-expf-stream" {
		t.Fatalf("v1.1 load admitted as BeatGridX: status %d, content type %q, chunked %v, setting read %d times; want BeatGridX's stream", code, ctype, chunked, reads.Load())
	}
	if bpm, parts := parseStreamFinal(t, body); bpm != bgx.BPM || !bytes.Equal(parts[1], bgx.BeatData) {
		t.Fatalf("v1.1 load: BPM %.3f, want BeatGridX's %.3f (Engine's is %.3f)", bpm, bgx.BPM, engine.BPM)
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("v1.1 load read the analyzer setting %d times, want once", n)
	}

	// v1 client: the single EXPF body is BeatGridX's.
	reads.Store(0)
	code, plain := h.post(req)
	if code != 200 {
		t.Fatalf("v1 load admitted as BeatGridX: %d %s", code, plain)
	}
	if bpm, parts := parseEXPF(t, plain); bpm != bgx.BPM || !bytes.Equal(parts[1], bgx.BeatData) {
		t.Fatalf("v1 load: BPM %.3f, want BeatGridX's %.3f (Engine's is %.3f)", bpm, bgx.BPM, engine.BPM)
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("v1 load read the analyzer setting %d times, want once", n)
	}
}
