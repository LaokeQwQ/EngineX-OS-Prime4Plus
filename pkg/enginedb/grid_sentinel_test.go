package enginedb

import (
	"bytes"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"math"
	"testing"
)

func TestParseDisplayBeatsToleratesTrailingNaNSentinel(t *testing.T) {
	// Engine 5.3.0 can append a trailing NaN sentinel marker after a numBeats==0 terminator.
	sr := 44100.0
	samples := 441000.0
	var b bytes.Buffer
	put(&b, big, sr)
	put(&b, big, samples)
	b.WriteByte(1)
	for g := 0; g < 2; g++ {
		put(&b, big, uint64(3))
		// Marker 0: beat 0, numBeats = 4
		put(&b, little, 0.0)
		put(&b, little, int64(0))
		put(&b, little, uint32(4))
		put(&b, little, uint32(0))
		// Marker 1: beat 4, numBeats = 0 (terminator)
		put(&b, little, 88200.0)
		put(&b, little, int64(4))
		put(&b, little, uint32(0))
		put(&b, little, uint32(0))
		// Marker 2: Engine 5.3.0 trailing NaN sentinel
		put(&b, little, math.NaN())
		put(&b, little, int64(5))
		put(&b, little, uint32(0))
		put(&b, little, uint32(0))
	}
	b.WriteByte(0)
	beatBlob, err := QCompress(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	basePerf, err := EncodePerformance(
		rekordbox.Track{SampleRate: int(sr), Duration: 10, SampleCount: uint64(samples)},
		&rekordbox.Analysis{Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bytes.Repeat([]byte{40, 30, 20}, 64)}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	disp, err := ParseDisplayPerformance(basePerf.TrackData, basePerf.Overview, beatBlob, basePerf.QuickCues, basePerf.Loops)
	if err != nil {
		t.Fatalf("ParseDisplayPerformance rejected Engine 5.3.0 trailing NaN sentinel: %v", err)
	}
	if len(disp.Beats) != 5 {
		t.Fatalf("expected 5 expanded beats (0..4), got %d", len(disp.Beats))
	}
	trackSec, beatSec := AnalyzedDurationSeconds(basePerf.TrackData, beatBlob)
	if trackSec != 10.0 || math.Abs(beatSec-2.0) > 0.01 {
		t.Fatalf("AnalyzedDurationSeconds = (%v, %v), want (10.0, 2.0)", trackSec, beatSec)
	}

	// The same value without a preceding end marker is not a sentinel.
	little.PutUint32(b.Bytes()[25+24+16:], 1)
	bad, err := QCompress(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseDisplayBeats(bad, sr, samples); err == nil {
		t.Fatal("accepted NaN before end of grid")
	}
}
