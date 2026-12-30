package prolink

import (
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb/enginedbtest"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// The analysis a CDJ is given is made from the library's fields: what cannot be read is left out, never panics and never grows
// without bound.
func TestDamagedFieldsForAPlayer(t *testing.T) {
	good, err := enginedb.EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 4}, &rekordbox.Analysis{
		Beats:     []rekordbox.Beat{{TimeMS: 0, BPM: 120, Number: 1}, {TimeMS: 500, BPM: 120, Number: 2}, {TimeMS: 1000, BPM: 120, Number: 3}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{20, 40, 60, 80, 100, 120}}},
		Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 500, Name: "drop"}, {TimeMS: 1000}, {HotCue: 2, TimeMS: 1500, EndMS: 2500, Loop: true, Name: "loop"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range enginedbtest.All(good) {
		t.Run(f.Column+"/"+f.Name, func(t *testing.T) {
			r, start := f.Row, time.Now()
			a := EngineAnalysis(r.Beats, r.QuickCues, r.Loops, r.Overview, "missing.wav", 4)
			engineAudioMetadata(r.Beats)
			if len(a.Beats) > 1<<17 || len(a.Cues) > 32 {
				t.Errorf("%d beats and %d cues from one damaged row", len(a.Beats), len(a.Cues))
			}
			if took := time.Since(start); took > time.Second {
				t.Errorf("took %v", took)
			}
		})
	}
}
