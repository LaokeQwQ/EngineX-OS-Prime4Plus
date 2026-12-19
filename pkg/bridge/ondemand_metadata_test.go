package bridge

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// When no duration comes from the audio header, use the mount snapshot rather
// than failing on an unknown Engine length or truncating the song at its last beat.
func TestOnDemandFallsBackFromMissingEngineMetadata(t *testing.T) {
	stick := t.TempDir()
	audio, dat := "Contents/demo.ogg", "PIONEER/USBANLZ/P001/00000001/ANLZ0000.DAT"
	testfixture.Write(t, stick, audio, []byte("OggS\x00\x02dummy-ogg-payload"))
	testfixture.Write(t, stick, dat, buildSyntheticDAT(128, 500, 1500))
	dir := filepath.Join(stick, "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	snap := rbstate.New("fallback")
	snap.Mode = rbstate.ModeOnDemand
	key := rbstate.FoldPath(audio)
	snap.Tracks[key] = &rbstate.Track{Key: key, EngineID: 7, Rel: audio, Row: "r7", AnalysisPath: "/" + dat, Duration: 180, SampleRate: 44100}
	if err := snap.SaveNext(dir); err != nil {
		t.Fatal(err)
	}
	if err := rbstate.Promote(dir); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		length int
		bpm    float64
		want   int
	}{
		{-1, -120, 180}, {0, math.NaN(), 180}, {-1, math.Inf(1), 180}, {120, 128, 120},
	} {
		res, err := NewOnDemandBuilder().Build(context.Background(), OnDemandRequest{Mount: stick, UUID: "fallback", EnginePath: "../" + audio, EngineID: 7, EngineLen: tc.length, EngineBPM: tc.bpm})
		if err != nil {
			t.Errorf("length=%d bpm=%v: %v", tc.length, tc.bpm, err)
			continue
		}
		p, err := rbstate.DecodePerf(res.RBXA1)
		if err != nil {
			t.Fatal(err)
		}
		td, err := enginedb.QUncompress(p.TrackData, 4096)
		if err != nil || len(td) < 16 {
			t.Fatalf("trackData: %d bytes, err %v", len(td), err)
		}
		if got := binary.BigEndian.Uint64(td[8:]); got != uint64(tc.want*44100) {
			t.Errorf("length=%d bpm=%v: got %d samples, want %d", tc.length, tc.bpm, got, tc.want*44100)
		}
	}
}
