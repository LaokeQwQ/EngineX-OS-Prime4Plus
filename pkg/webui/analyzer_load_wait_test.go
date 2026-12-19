package webui

import (
	"path/filepath"
	"testing"
	"time"
)

// holdAnalyzerSlot takes the service's one analysis slot, as another deck's load or an explicit Analyze would.
func (h *analyzerSocketHarness) holdAnalyzerSlot() (release func()) {
	h.t.Helper()
	h.ui.analyzerMu.Lock()
	svc := h.ui.analyzer
	h.ui.analyzerMu.Unlock()
	if svc == nil {
		h.t.Fatal("analyzer service not running")
	}
	svc.sem <- struct{}{}
	return func() { <-svc.sem }
}

// A deck load that finds the slot busy answers 503 after about a second, so the deck analyzes the track itself at
// once. It used to wait for the slot up to its whole deadline (19 s here; 20 s plus a tenth of the track's length by
// default), and only then fall back: a load slower than the deck alone by that whole wait.
func TestDeckLoadDoesNotWaitOutItsDeadlineForABusySlot(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "second-deck.wav")
	writeBarredWAV(t, file, 12)
	lib := filepath.Join(h.root, "Engine Library")

	release := h.holdAnalyzerSlot()
	start := time.Now()
	code, body := h.post(map[string]any{"library": lib, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000})
	waited := time.Since(start)
	release()
	if code != 503 {
		t.Fatalf("status %d (%.60q), want 503 for a busy slot", code, body)
	}
	if waited < analyzerLoadSlotWait/2 || waited > analyzerLoadSlotWait+2*time.Second {
		t.Fatalf("the load waited %v for the busy slot, want about %v", waited, analyzerLoadSlotWait)
	}

	// A slot freed within that second is taken, and the load is analyzed.
	release = h.holdAnalyzerSlot()
	time.AfterFunc(analyzerLoadSlotWait/4, release)
	if code, body := h.post(map[string]any{"library": lib, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000}); code != 200 {
		t.Fatalf("slot freed after %v: status %d (%.60q)", analyzerLoadSlotWait/4, code, body)
	}
}

// An explicit Analyze from the console still waits for the slot: nothing falls back for it, and it is not a load.
func TestExplicitAnalyzeStillWaitsForTheSlot(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "explicit.wav")
	writeBarredWAV(t, file, 12)
	lib := filepath.Join(h.root, "Engine Library")

	release := h.holdAnalyzerSlot()
	time.AfterFunc(analyzerLoadSlotWait+time.Second, release)
	if code, body := h.post(map[string]any{"library": lib, "path": file, "source": "explicit-analyze", "format": "wav", "timeout_ms": 19000}); code != 200 {
		t.Fatalf("status %d (%.60q), want 200 once the slot is free", code, body)
	}
}
