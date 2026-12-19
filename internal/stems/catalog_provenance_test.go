package stems

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadRenderReceiptsBindsHookRenderedDesktopExportedTrack(t *testing.T) {
	state := t.TempDir()
	libRoot := filepath.Join(t.TempDir(), "USB", "Engine Library")
	stemsDir := filepath.Join(libRoot, "Stems")
	if err := os.MkdirAll(stemsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const desktopUUID = "99999999-aaaa-bbbb-cccc-000000000000"
	const localUUID = "11111111-aaaa-bbbb-cccc-222222222222"

	now := time.Now().UTC().Unix()
	renderedName := "88 " + desktopUUID + ".stems"
	unrelatedDeskName := "89 " + desktopUUID + ".stems"
	for _, n := range []string{renderedName, unrelatedDeskName} {
		p := filepath.Join(stemsDir, n)
		if err := os.WriteFile(p, []byte("stem-"+n), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := time.Unix(now-10, 0)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	// Untaggged receipt written by stems-processor + hook-written placement event.
	if err := AppendRenderReceipt(state, RenderReceipt{
		Engine:      EngineHTDemucs,
		Backend:     EngineHTDemucs,
		Model:       EngineHTDemucs,
		Target:      "server",
		StartedAt:   now - 20,
		CompletedAt: now - 11,
	}); err != nil {
		t.Fatal(err)
	}
	logLine := fmt.Sprintf("%d\t%d\t%d\t%s\n",
		now-10, len("stem-"+renderedName), now-10, filepath.Join(libRoot, "88 "+desktopUUID))
	if err := os.WriteFile(filepath.Join(state, RenderedLogName), []byte(logLine), 0o644); err != nil {
		t.Fatal(err)
	}

	receipts := LoadRenderReceipts(state)
	if len(receipts) != 1 || receipts[0].Identifier == "" {
		t.Fatalf("LoadRenderReceipts did not bind identifier: %+v", receipts)
	}

	// Simulate ScanLibrary provenance check with FallbackTrackMeta (foreign == true when
	// LibraryUUID != originUUID). Because we test ScanLibrary end-to-end without sqlite
	// dependency here, verify matchReceipt + foreign guard directly and via AppendRenderReceipt persistence.
	if rec, ok := matchReceipt(receipts, libRoot, renderedName, int64(len("stem-"+renderedName)), now-10); !ok || rec.Engine != EngineHTDemucs || rec.Identifier == "" {
		t.Fatalf("rendered Desktop-exported stem match = (%+v, %v), want htdemucs with identifier", rec, ok)
	}
	// Sibling unrelated Desktop export at the exact same timestamp must NOT match.
	if rec, ok := matchReceipt(receipts, libRoot, unrelatedDeskName, int64(len("stem-"+unrelatedDeskName)), now-10); ok {
		t.Fatalf("unrelated Desktop stem matched receipt unexpectedly: %+v", rec)
	}

	// Verify open(size=0)+rename(size>0) coalescing and serial 3-render 1-to-1 binding.
	state2 := t.TempDir()
	base := now - 200
	for i := 0; i < 3; i++ {
		eng := EngineHTDemucs
		if i == 2 {
			eng = EngineHPSS
		}
		if err := AppendRenderReceipt(state2, RenderReceipt{
			Engine:      eng,
			StartedAt:   base + int64(i*20),
			CompletedAt: base + int64(i*20+10),
		}); err != nil {
			t.Fatal(err)
		}
	}
	log2 := fmt.Sprintf("%d\t0\t0\t%s\n%d\t101\t%d\t%s\n%d\t202\t%d\t%s\n%d\t303\t%d\t%s\n",
		base+10, filepath.Join(libRoot, "1 "+desktopUUID),
		base+11, base+11+3600, filepath.Join(libRoot, "1 "+desktopUUID),
		base+31, base+31, filepath.Join(libRoot, "2 "+desktopUUID),
		base+51, base+51, filepath.Join(libRoot, "3 "+localUUID),
	)
	if err := os.WriteFile(filepath.Join(state2, RenderedLogName), []byte(log2), 0o644); err != nil {
		t.Fatal(err)
	}
	// A subsequent AppendRenderReceipt persists bound identifiers into stems-render-history.json.
	if err := AppendRenderReceipt(state2, RenderReceipt{
		Engine:      EngineOfficial,
		StartedAt:   base + 70,
		CompletedAt: base + 80,
	}); err != nil {
		t.Fatal(err)
	}
	persisted := loadRawRenderReceipts(state2)
	if len(persisted) != 4 {
		t.Fatalf("persisted receipts = %d, want 4", len(persisted))
	}
	for idx, wantID := range []string{
		filepath.Join(libRoot, "1 "+desktopUUID),
		filepath.Join(libRoot, "2 "+desktopUUID),
		filepath.Join(libRoot, "3 "+localUUID),
	} {
		if persisted[idx].Identifier != wantID {
			t.Fatalf("receipt %d identifier = %q, want %q", idx, persisted[idx].Identifier, wantID)
		}
	}
	// Even when FAT mtime differs from UTC CompletedAt by 1h, size+mtime stamp still matches in Pass 1.
	if rec, ok := matchReceipt(persisted, libRoot, "1 "+desktopUUID+".stems", 101, base+11+3600); !ok || rec.Engine != EngineHTDemucs {
		t.Fatalf("file stamp fallback in Pass 1 failed: (%+v, %v)", rec, ok)
	}
	if rec, ok := matchReceipt(persisted, libRoot, "1 "+desktopUUID+".stems", 101, base+11+3600+30); ok {
		t.Fatalf("stale mtime should not match in Pass 1: %+v", rec)
	}

	// Ensure unused ctx import stays clean if ScanLibrary smoke is run on empty dir.
	if got, err := ScanLibrary(context.Background(), ScanOptions{LibraryRoot: libRoot, Receipts: receipts}); err != nil || len(got) != 2 {
		t.Fatalf("ScanLibrary = (%d, %v), want 2", len(got), err)
	}
}

func TestAppendRenderReceiptTrimsRenderedLog(t *testing.T) {
	state := t.TempDir()
	now := time.Now().UTC().Unix()
	var buf []byte
	for i := 1; i <= maxRenderedLogEntries+20; i++ {
		buf = append(buf, fmt.Sprintf("%d\t%d\t%d\t/media/USB/Engine Library/%d 99999999-aaaa-bbbb-cccc-000000000000\n", now-1000+int64(i), 500+i, now-1000+int64(i), i)...)
	}
	if err := os.WriteFile(filepath.Join(state, RenderedLogName), buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendRenderReceipt(state, RenderReceipt{Engine: EngineHTDemucs, StartedAt: now - 5, CompletedAt: now}); err != nil {
		t.Fatal(err)
	}
	events := LoadRenderedEvents(state)
	if len(events) != maxRenderedLogEntries {
		t.Fatalf("trimmed events = %d, want %d", len(events), maxRenderedLogEntries)
	}
	wantLast := "/media/USB/Engine Library/148 99999999-aaaa-bbbb-cccc-000000000000"
	if events[len(events)-1].Identifier != wantLast {
		t.Fatalf("last kept event = %q, want %q", events[len(events)-1].Identifier, wantLast)
	}
}
