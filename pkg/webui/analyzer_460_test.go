package webui

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

type streamRecord struct {
	kind    byte
	payload []byte
}

func parseEXPFStreamRecords(t *testing.T, body []byte) []streamRecord {
	t.Helper()
	var out []streamRecord
	off := 0
	for off < len(body) {
		if len(body)-off < 5 {
			t.Fatalf("truncated stream record at offset %d (len=%d)", off, len(body))
		}
		rlen := int(binary.LittleEndian.Uint32(body[off : off+4]))
		if rlen < 1 || off+4+rlen > len(body) {
			t.Fatalf("invalid stream record len=%d at offset %d (total=%d)", rlen, off, len(body))
		}
		kind := body[off+4]
		payload := append([]byte(nil), body[off+5:off+4+rlen]...)
		out = append(out, streamRecord{kind: kind, payload: payload})
		off += 4 + rlen
	}
	return out
}

// Issue #460: a v1.1 streaming request served from pendingBatchAnalysis must still
// publish a kind=1 overview record before kind=2 so the deck hook renders the real
// overview immediately instead of playing a post-completion animation.
func TestAnalyzer460PendingBatchCacheStreamsOverviewBeforeFinal(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	h.ui.cfg.StateDir = t.TempDir()
	h.jobs.aiBeatgrid = func() bool { return true }

	file := filepath.Join(h.root, "Music", "batch-cached.wav")
	writeBarredWAV(t, file, 12)
	libDir := filepath.Join(h.root, "Engine Library")
	if _, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey) VALUES('../Music/batch-cached.wav','batch-cached.wav','batch-cached',0,1,0,0)`); err != nil {
		t.Fatal(err)
	}

	// Prepare a batch record on disk the same way folder/playlist Analyze does.
	lib, err := analyzer.OpenLibrary(filepath.Join(libDir, "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	prep, err := lib.PrepareExisting(context.Background(), file, analyzer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	br, err := lib.BatchResult(prep)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ui.saveBatch(batchKey(file), batchRecord{
		Root:    lib.Root(),
		BGX:     true,
		Changed: stemsFileCTime(st),
		Audio:   br,
	}); err != nil {
		t.Fatal(err)
	}

	code, ctype, chunked, body := h.postStream(map[string]any{
		"library": libDir, "path": file, "source": "engine-load", "format": "wav",
	})
	if code != 200 || !chunked || ctype != "application/x-enginex-expf-stream" {
		t.Fatalf("status=%d chunked=%v ct=%q body=%q", code, chunked, ctype, body)
	}
	recs := parseEXPFStreamRecords(t, body)
	var ovBins uint64
	var finalIdx = -1
	for i, rec := range recs {
		if rec.kind == 1 {
			if finalIdx >= 0 {
				t.Fatalf("kind=1 record arrived after kind=2")
			}
			if len(rec.payload) >= 16 {
				ovBins += binary.BigEndian.Uint64(rec.payload[0:8])
			}
		} else if rec.kind == 2 {
			finalIdx = i
		}
	}
	if ovBins != analyzer.OverviewEntries {
		t.Fatalf("pendingBatchAnalysis v1.1 emitted %d overview bins in kind=1 before kind=2, want %d (records=%d)", ovBins, analyzer.OverviewEntries, len(recs))
	}
	if finalIdx < 1 {
		t.Fatalf("expected kind=1 before kind=2, finalIdx=%d", finalIdx)
	}
}

// Issue #460: if a track's grid is locked (isBeatGridLocked=1) while a first-load
// analysis is already in flight, the service must re-check the row guard before
// emitting the final kind=2 EXPF record and abort instead of overwriting the locked grid.
func TestAnalyzer460InFlightLockedGridPreserved(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	h.jobs.aiBeatgrid = func() bool { return true }

	file := filepath.Join(h.root, "Music", "lock-in-flight.wav")
	writeBarredWAV(t, file, 12)
	libDir := filepath.Join(h.root, "Engine Library")
	res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey) VALUES('../Music/lock-in-flight.wav','lock-in-flight.wav','lock-in-flight',0,1,0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	trackID, _ := res.LastInsertId()

	orig := analyzeTrackProgress
	t.Cleanup(func() { analyzeTrackProgress = orig })
	var lockedOnce atomic.Bool
	analyzeTrackProgress = func(j *Jobs, path string, th *resourceguard.Throttle, onOverview func([]byte) error) (*NativeTrackAnalysis, error) {
		return orig(j, path, th, func(block []byte) error {
			if err := onOverview(block); err != nil {
				return err
			}
			if lockedOnce.CompareAndSwap(false, true) {
				if _, err := h.db.Exec(`UPDATE Track SET isBeatGridLocked=1, bpm=123, bpmAnalyzed=123.5 WHERE id=?`, trackID); err != nil {
					return err
				}
			}
			return nil
		})
	}

	b, _ := os.ReadFile(file)
	_ = b
	code, ctype, chunked, body := h.postStream(map[string]any{
		"library": libDir, "path": file, "source": "engine-load", "format": "wav",
	})
	if code == 409 {
		return // rejected before stream started: locked grid preserved
	}
	if code != 200 || !chunked || ctype != "application/x-enginex-expf-stream" {
		return // error before final: locked grid preserved
	}
	// If stream started, it must abort before emitting kind=2 (no final EXPF record).
	off := 0
	for off+5 <= len(body) {
		rlen := int(binary.LittleEndian.Uint32(body[off : off+4]))
		if rlen < 1 || off+4+rlen > len(body) {
			break
		}
		if body[off+4] == 2 {
			t.Fatalf("service emitted final kind=2 EXPF record after Track.isBeatGridLocked became 1 in flight!")
		}
		off += 4 + rlen
	}
}

// Issue #460: repeat requests for the same unchanged unanalyzed file reuse the
// service's warm in-memory cache without re-decoding, stream kind=1 before kind=2,
// and still respect row-guard locks.
func TestAnalyzer460RepeatLoadReusesWarmCacheAndRespectsLock(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	h.jobs.aiBeatgrid = func() bool { return true }

	file := filepath.Join(h.root, "Music", "warm-cache.wav")
	writeBarredWAV(t, file, 12)
	libDir := filepath.Join(h.root, "Engine Library")
	res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey) VALUES('../Music/warm-cache.wav','warm-cache.wav','warm-cache',0,1,0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	trackID, _ := res.LastInsertId()

	orig := analyzeTrackProgress
	t.Cleanup(func() { analyzeTrackProgress = orig })
	var calls atomic.Int32
	analyzeTrackProgress = func(j *Jobs, path string, th *resourceguard.Throttle, onOverview func([]byte) error) (*NativeTrackAnalysis, error) {
		calls.Add(1)
		return orig(j, path, th, onOverview)
	}

	req := map[string]any{"library": libDir, "path": file, "source": "engine-load", "format": "wav"}
	code1, ctype1, chunked1, body1 := h.postStream(req)
	if code1 != 200 || !chunked1 || ctype1 != "application/x-enginex-expf-stream" {
		t.Fatalf("first load: status=%d chunked=%v ct=%q", code1, chunked1, ctype1)
	}
	recs1 := parseEXPFStreamRecords(t, body1)
	if len(recs1) < 2 || recs1[len(recs1)-1].kind != 2 {
		t.Fatalf("first load missing kind=1/kind=2 records: %d", len(recs1))
	}

	// Second request before m.db is marked analyzed must hit warm cache (no second decode)
	// and still stream kind=1 (1024 bins) before kind=2.
	code2, ctype2, chunked2, body2 := h.postStream(req)
	if code2 != 200 || !chunked2 || ctype2 != "application/x-enginex-expf-stream" {
		t.Fatalf("second load: status=%d chunked=%v ct=%q", code2, chunked2, ctype2)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("analyzeTrackProgress called %d times, want 1 (warm cache hit on second load)", got)
	}
	recs2 := parseEXPFStreamRecords(t, body2)
	var ovBins uint64
	for _, r := range recs2 {
		if r.kind == 1 && len(r.payload) >= 8 {
			ovBins += binary.BigEndian.Uint64(r.payload[0:8])
		}
	}
	if ovBins != analyzer.OverviewEntries || recs2[len(recs2)-1].kind != 2 {
		t.Fatalf("cached v1.1 stream ovBins=%d lastKind=%d", ovBins, recs2[len(recs2)-1].kind)
	}

	// Once locked, even a warm-cached file must be refused (409).
	if _, err := h.db.Exec(`UPDATE Track SET isBeatGridLocked=1 WHERE id=?`, trackID); err != nil {
		t.Fatal(err)
	}
	code3, _, _, _ := h.postStream(req)
	if code3 != 409 {
		t.Fatalf("locked cached track returned status %d, want 409", code3)
	}
}

// Issue #460: a genuine 120.00 BPM track streams progressive overview before completion
// and delivers the real 120.00 BPM in the final EXPF payload.
func TestAnalyzer460Real120BPMTrackStreamsAndReports120(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	h.jobs.aiBeatgrid = func() bool { return true }

	file := filepath.Join(h.root, "Music", "real-120.wav")
	writeBarredWAVBPM(t, file, 120.0, 16)
	libDir := filepath.Join(h.root, "Engine Library")
	if _, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey) VALUES('../Music/real-120.wav','real-120.wav','real-120',0,1,0,0)`); err != nil {
		t.Fatal(err)
	}

	code, ctype, chunked, body := h.postStream(map[string]any{
		"library": libDir, "path": file, "source": "engine-load", "format": "wav",
	})
	if code != 200 || !chunked || ctype != "application/x-enginex-expf-stream" {
		t.Fatalf("status=%d chunked=%v ct=%q body=%q", code, chunked, ctype, body)
	}
	recs := parseEXPFStreamRecords(t, body)
	var ovBins uint64
	var finalPayload []byte
	for _, r := range recs {
		if r.kind == 1 && len(r.payload) >= 8 {
			ovBins += binary.BigEndian.Uint64(r.payload[0:8])
		} else if r.kind == 2 {
			finalPayload = r.payload
		}
	}
	if ovBins != analyzer.OverviewEntries || len(finalPayload) < 16 {
		t.Fatalf("ovBins=%d finalLen=%d", ovBins, len(finalPayload))
	}
	bpm := math.Float64frombits(binary.LittleEndian.Uint64(finalPayload[8:16]))
	if math.Abs(bpm-120.0) > 0.1 {
		t.Fatalf("genuine 120 BPM track reported %.2f BPM, want 120.00", bpm)
	}
}
