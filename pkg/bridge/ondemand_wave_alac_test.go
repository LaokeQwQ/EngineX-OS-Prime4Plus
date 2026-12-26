package bridge

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// An ALAC track of a rekordbox stick had no large waveform: the header reader knew only AAC in an MP4, so the track had
// no rate to draw it at, and its row took the export's whole seconds for its length.
func TestOnDemandWaveOfAnALACTrack(t *testing.T) {
	ctx := context.Background()
	stick := t.TempDir()
	const samples = 8*44100 + 39690 // the export says 8 s; the file is 8.9 s
	rel := testfixture.ALACExport(t, stick, samples)
	if _, err := ConvertAtMount(ctx, stick, MountOptions{OnDemand: true}); err != nil {
		t.Fatal(err)
	}
	req := OnDemandRequest{Mount: stick, EnginePath: "../" + rel}
	b := NewOnDemandBuilder()
	w, err := b.Wave(ctx, req)
	if err != nil {
		t.Fatalf("no large waveform: %v", err)
	}
	if w.SampleRate != 44100 || w.Offset != 0 || len(w.Bands) == 0 {
		t.Fatalf("waveform at %d Hz, offset %d, %d bytes", w.SampleRate, w.Offset, len(w.Bands))
	}
	res, err := b.Build(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	perf, err := rbstate.DecodePerf(res.RBXA1)
	if err != nil {
		t.Fatal(err)
	}
	track, err := enginedb.QUncompress(perf.TrackData, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.BigEndian.Uint64(track[8:]); got != samples {
		t.Fatalf("the row has %d samples, the file %d", got, samples)
	}
}
