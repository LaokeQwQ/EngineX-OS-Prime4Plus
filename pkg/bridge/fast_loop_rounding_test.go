package bridge

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestFastLoopsRoundingKeepsCueAndDropsZeroSpan(t *testing.T) {
	var rawLoops bytes.Buffer
	rawLoops.WriteByte(8)
	rawLoops.Write(make([]byte, 7))
	// Slot 0: 5 samples long at 44100 Hz (~0.11 ms) — rounds to identical startMS and endMS.
	rawLoops.WriteByte(byte(len("Tiny")))
	rawLoops.WriteString("Tiny")
	_ = binary.Write(&rawLoops, binary.LittleEndian, float64(44100))
	_ = binary.Write(&rawLoops, binary.LittleEndian, float64(44105))
	rawLoops.Write([]byte{1, 1, 255, 255, 127, 0})
	for slot := 1; slot < 8; slot++ {
		rawLoops.WriteByte(0)
		_ = binary.Write(&rawLoops, binary.LittleEndian, float64(-1))
		_ = binary.Write(&rawLoops, binary.LittleEndian, float64(-1))
		rawLoops.Write(make([]byte, 6))
	}
	for _, tc := range []struct {
		hotMS        uint32
		endSamples   float64
		memory, loop bool
	}{
		{1000, 44105, false, false}, // same slot
		{1200, 44105, false, false}, // independent loop
		{1004, 44145, true, true},   // pairing would put the loop end before its start
		{1000, 44145, false, true},  // valid 1 ms loop
	} {
		binary.LittleEndian.PutUint64(rawLoops.Bytes()[8+1+len("Tiny")+8:], math.Float64bits(tc.endSamples))
		base := enginedb.FastBaseForTrack(rekordbox.Track{
			SampleRate: 44100, Duration: 60,
			Cues: []rekordbox.Cue{{HotCue: 1, TimeMS: tc.hotMS, Name: "HC1", Extended: true}},
		})
		an := &rekordbox.Analysis{}
		mergeFastCues(an, &rbstate.Track{FastKnown: true, FastCues: base.Cues, FastLoops: rawLoops.Bytes(), FastActive: 1}, 44100, 44100*60, 60)
		hot, loop, mem := false, false, false
		for _, c := range an.Cues {
			if c.HotCue == 1 && c.TimeMS == tc.hotMS {
				hot = true
			}
			if c.Loop {
				if c.EndMS <= c.TimeMS {
					t.Errorf("nonpositive loop from %v: %+v", tc, c)
				}
				loop = true
				mem = c.HotCue == 0
			}
		}
		if !hot || loop != tc.loop || mem != tc.memory {
			t.Errorf("input %+v, got %+v", tc, an.Cues)
		}
	}
}
