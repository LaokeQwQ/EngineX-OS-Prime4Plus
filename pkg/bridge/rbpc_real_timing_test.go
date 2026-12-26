package bridge

import (
	"context"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// onDemandHookBudgetMS is the UI hook's on-demand wait (SC_RBS_ONDEMAND_TIMEOUT_DEFAULT_MS
// in tools/ui-mod/rekordbox_stage.h): r5's 1500 ms, restored in 5.4.0.4 r2 after the
// 75 ms wait of 5.4.0.4 lost the hot cues of cold sticks.
const onDemandHookBudgetMS = 1500

// Real-world encoder regression: the on-demand path must deliver the cue payload for
// every encoder inside the UI hook's wait. These are the repository's real LAME/Lavc
// MP3 fixtures plus FFmpeg-style AAC edit-list files, with ANLZ cues.
func TestRBPCRealWorldOnDemandHotCueTiming(t *testing.T) {
	mount, files := issue318Stick(t)
	if _, err := ConvertAtMount(context.Background(), mount, MountOptions{OnDemand: true}); err != nil {
		t.Fatal(err)
	}
	snap := snapshot(t, mount)
	builder := NewOnDemandBuilder()
	for i, rel := range files {
		tr := trackOf(t, snap, rel)
		got, err := builder.Build(context.Background(), OnDemandRequest{
			Mount: mount, UUID: snap.LibraryUUID, EnginePath: "../" + tr.Rel,
			EngineID: tr.EngineID, EngineKey: -1, EngineLen: 0,
		})
		if err != nil {
			t.Fatalf("track %d %s: Build: %v", i+1, rel, err)
		}
		perf, err := rbstate.DecodePerf(got.RBXA1)
		if err != nil {
			t.Fatalf("track %d %s: DecodePerf: %v", i+1, rel, err)
		}
		if len(perf.QuickCues) == 0 {
			t.Fatalf("track %d %s: no hot cue in RBXA1 (quickCues=%d)", i+1, rel, len(perf.QuickCues))
		}
		if raw, err := enginedb.QUncompress(perf.QuickCues, 64<<10); err != nil || len(raw) == 0 {
			t.Fatalf("track %d %s: invalid/empty quickCues: len=%d err=%v", i+1, rel, len(perf.QuickCues), err)
		}
		if got.Timing.TotalMS >= onDemandHookBudgetMS {
			t.Fatalf("track %d %s: build took %.1f ms, past the hook's %d ms wait", i+1, rel, got.Timing.TotalMS, onDemandHookBudgetMS)
		}
		t.Logf("%s total=%.1fms snapshot=%.1f anlz=%.1f audio=%.1f encode=%.1fms", rel,
			got.Timing.TotalMS, got.Timing.SnapshotMS, got.Timing.ANLZReadMS, got.Timing.AudioHeaderMS, got.Timing.EncodeMS)
	}
}
