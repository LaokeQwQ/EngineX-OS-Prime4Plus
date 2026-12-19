package enginedb

import (
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestEncodePerformanceSkipsZeroLengthLoops(t *testing.T) {
	tr := rekordbox.Track{SampleRate: 44100, Duration: 10, SampleCount: 441000}
	p, err := EncodePerformance(tr, &rekordbox.Analysis{
		Cues: []rekordbox.Cue{
			{HotCue: 1, TimeMS: 1000, Name: "ValidCue"},
			{HotCue: 2, Loop: true, Active: true, TimeMS: 2000, EndMS: 2000, Name: "ZeroLoop"},
			{HotCue: 3, Loop: true, Active: true, TimeMS: 3000, EndMS: 5000, Name: "GoodLoop"},
		},
	})
	if err != nil {
		t.Fatalf("EncodePerformance: %v", err)
	}
	if p.ActiveLoops&(1<<1) != 0 {
		t.Fatalf("zero-length loop slot 2 should not set ActiveLoops bit: %#x", p.ActiveLoops)
	}
	if p.ActiveLoops&(1<<2) == 0 {
		t.Fatalf("valid loop slot 3 should set ActiveLoops bit: %#x", p.ActiveLoops)
	}
	deck, err := ParseDeckCuesAndLoops(p.TrackData, p.QuickCues, p.Loops, int64(p.ActiveLoops))
	if err != nil {
		t.Fatalf("ParseDeckCuesAndLoops rejected encoded zero-length loop: %v", err)
	}
	if deck.Loops[1] != nil {
		t.Fatalf("expected skipped zero-length loop in slot 1, got %+v", deck.Loops[1])
	}
	if deck.Loops[2] == nil || !deck.Loops[2].Active {
		t.Fatalf("expected valid active loop in slot 2, got %+v", deck.Loops[2])
	}

	// A bad loop span must not drop the independent hot cue.
	if deck.HotCues[1] == nil || deck.HotCues[1].Name != "ZeroLoop" {
		t.Fatal("lost cue when dropping invalid loop")
	}
}
