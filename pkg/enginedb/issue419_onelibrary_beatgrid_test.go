package enginedb

import (
	"bytes"
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestIssue419SingleBeatAnchorEncoding(t *testing.T) {
	wave := []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bytes.Repeat([]byte{10, 20, 30}, 100)}}

	t.Run("beat_bpm_synthesizes_usable_2_marker_grid_preserving_phase", func(t *testing.T) {
		p, err := EncodePerformance(
			rekordbox.Track{Duration: 180, SampleRate: 44100},
			&rekordbox.Analysis{
				Beats:     []rekordbox.Beat{{Number: 1, BPM: 128, TimeMS: 250}},
				Waveforms: wave,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if !p.Complete || len(p.Beats) == 0 {
			t.Fatalf("expected Complete=true and non-empty Beats, got Complete=%v len(Beats)=%d", p.Complete, len(p.Beats))
		}
		if bpm := BeatDataFirstBPM(p.Beats); math.Abs(bpm-128) > 1e-4 {
			t.Fatalf("BeatDataFirstBPM = %v, want 128", bpm)
		}
		disp, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops)
		if err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
		if len(disp.Beats) < 2 {
			t.Fatalf("expected >= 2 expanded beats for Quantize, got %d", len(disp.Beats))
		}
		// Anchor at 250 ms at 128 BPM (468.75 ms/beat): no earlier beat >= 0, so first positive beat is 250 ms with Number=0 (beat 1).
		if math.Abs(disp.Beats[0].MS-250) > 0.05 || disp.Beats[0].Number != 0 {
			t.Fatalf("first positive beat = %+v, want MS~250 Number=0", disp.Beats[0])
		}
	})

	t.Run("fallback_track_bpm_and_zero_or_non1_number_phase", func(t *testing.T) {
		p, err := EncodePerformance(
			rekordbox.Track{Duration: 60, SampleRate: 48000, BPM: 120},
			&rekordbox.Analysis{
				Beats:     []rekordbox.Beat{{Number: 3, BPM: 0, TimeMS: 750}},
				Waveforms: wave,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if !p.Complete || len(p.Beats) == 0 {
			t.Fatalf("expected Complete=true with fallback Track.BPM, got Complete=%v len=%d", p.Complete, len(p.Beats))
		}
		if bpm := BeatDataFirstBPM(p.Beats); math.Abs(bpm-120) > 1e-4 {
			t.Fatalf("BeatDataFirstBPM = %v, want 120", bpm)
		}
		disp, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops)
		if err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
		if len(disp.Beats) < 2 {
			t.Fatalf("expected >= 2 expanded beats, got %d", len(disp.Beats))
		}
		// 120 BPM => 500 ms/beat; anchor beat 3 (0-based 2) at 750 ms => beat 2 (0-based 1) is at 250 ms.
		if math.Abs(disp.Beats[0].MS-250) > 0.05 || ((disp.Beats[0].Number%4)+4)%4 != 1 {
			t.Fatalf("first positive beat = %+v, want MS~250 Number%%4==1", disp.Beats[0])
		}
		if math.Abs(disp.Beats[1].MS-750) > 0.05 || ((disp.Beats[1].Number%4)+4)%4 != 2 {
			t.Fatalf("anchor beat = %+v, want MS~750 Number%%4==2", disp.Beats[1])
		}

		// Number == 0 must normalize to beat 1 (beatIdx = 0), not -1.
		p0, err := EncodePerformance(
			rekordbox.Track{Duration: 30, SampleRate: 44100, BPM: 120},
			&rekordbox.Analysis{
				Beats:     []rekordbox.Beat{{Number: 0, BPM: 120, TimeMS: 0}},
				Waveforms: wave,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		disp0, err := ParseDisplayPerformance(p0.TrackData, p0.Overview, p0.Beats, p0.QuickCues, p0.Loops)
		if err != nil {
			t.Fatal(err)
		}
		if len(disp0.Beats) < 2 || disp0.Beats[0].Number != 0 || math.Abs(disp0.Beats[0].MS) > 0.05 {
			t.Fatalf("Number=0 grid = %+v, want beat[0] MS~0 Number=0", disp0.Beats[:min(2, len(disp0.Beats))])
		}
	})

	t.Run("no_usable_bpm_leaves_beats_nil_and_complete_false", func(t *testing.T) {
		p, err := EncodePerformance(
			rekordbox.Track{Duration: 120, SampleRate: 44100, BPM: 0},
			&rekordbox.Analysis{
				Beats:     []rekordbox.Beat{{Number: 1, BPM: 0, TimeMS: 250}},
				Waveforms: wave,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Beats) != 0 || p.Complete {
			t.Fatalf("single beat without usable BPM must not emit degenerate beatData or mark Complete=true (got len(Beats)=%d Complete=%v)", len(p.Beats), p.Complete)
		}
	})
}
