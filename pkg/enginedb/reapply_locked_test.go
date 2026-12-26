package enginedb

import (
	"bytes"
	"context"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A DJ can lock a fully imported grid without changing the three blobs
// WrittenDigest covers. A later stage must not win just because they match.
func TestApplyPerformanceReexportAfterLockOnly(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	track := rekordbox.Track{ID: 1, Path: "/Contents/one.mp3", SampleRate: 44100, Duration: 30, BPM: 120}
	ids, _, _, err := BuildLibrary(ctx, dir, "", []TrackRow{{Rel: "Contents/one.mp3", Track: track}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := OpenLibrary(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	encode := func(bpm float64, cue uint32) Performance {
		t.Helper()
		a := &rekordbox.Analysis{
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: cue}},
			Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{100, 80, 60}}},
		}
		for i := 0; i < 16; i++ {
			a.Beats = append(a.Beats, rekordbox.Beat{Number: uint16(i%4 + 1), BPM: bpm, TimeMS: uint32(175 + float64(i)*60000/bpm)})
		}
		export := track
		export.BPM = bpm
		p, err := EncodePerformance(export, a)
		if err != nil || !p.Complete {
			t.Fatalf("fixture: complete=%v err=%v", p.Complete, err)
		}
		p.Digest = WrittenDigest(p.Beats, p.QuickCues, p.Loops)
		return p
	}
	old, next := encode(120, 500), encode(128, 1250)
	if bytes.Equal(old.Beats, next.Beats) || bytes.Equal(old.QuickCues, next.QuickCues) {
		t.Fatal("invalid restage")
	}
	var prev PerfPrev
	apply := func(phase string, p Performance, bpm int, size int64, locked bool, wantGrid []byte, wantBPM int) {
		t.Helper()
		b, err := lib.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Rollback()
		export := track
		export.BPM = float64(bpm)
		d, outcome, err := b.ApplyPerformance(ctx, ids[0], p, rbstate.Facts{Duration: 30, SampleRate: 44100, FileBytes: size}, prev, export)
		if err != nil {
			t.Fatal(err)
		}
		if err = b.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		var gotBPM int
		var gotLocked bool
		var gotSize int64
		var analyzed float64
		var beats, cues, loops []byte
		if err := lib.db.QueryRow(`SELECT t.bpm,t.bpmAnalyzed,COALESCE(t.isBeatGridLocked,0),t.fileBytes,p.beatData,p.quickCues,p.loops
			FROM Track t JOIN PerformanceData p ON t.id=p.trackId WHERE t.id=?`, ids[0]).Scan(&gotBPM, &analyzed, &gotLocked, &gotSize, &beats, &cues, &loops); err != nil {
			t.Fatal(err)
		}
		if gotLocked != locked || gotBPM != wantBPM || analyzed != float64(wantBPM) || gotSize != size || !bytes.Equal(beats, wantGrid) || !bytes.Equal(cues, p.QuickCues) {
			t.Errorf("%s: locked=%t bpm=%d analyzed=%v bytes=%d gridMatches=%v refreshedCues=%v", phase, gotLocked, gotBPM, analyzed, gotSize, bytes.Equal(beats, wantGrid), bytes.Equal(cues, p.QuickCues))
		}
		if outcome != PerfWritten && outcome != PerfSame || !bytes.Equal(d, WrittenDigest(beats, cues, loops)) {
			t.Errorf("%s: lock alone must not transfer the row to the deck or record a false digest: outcome=%v digest=%x", phase, outcome, d)
		}
		prev = PerfPrev{State: rbstate.PerfApplied, Written: d}
	}
	apply("initial import", old, 120, 1000, false, old.Beats, 120)
	if _, err := lib.db.Exec("UPDATE Track SET isBeatGridLocked=1 WHERE id=?", ids[0]); err != nil {
		t.Fatal(err)
	}
	apply("same blobs", old, 126, 2000, true, old.Beats, 120)
	apply("changed export", next, 128, 3000, true, old.Beats, 120)
	if _, err := lib.db.Exec("UPDATE Track SET isBeatGridLocked=0 WHERE id=?", ids[0]); err != nil {
		t.Fatal(err)
	}
	apply("unlocked reapply", next, 128, 4000, false, next.Beats, 128)
}
