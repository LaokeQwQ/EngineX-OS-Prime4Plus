package analyzer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

func TestOverviewRejectsIncompleteMediaAtFrameBoundary(t *testing.T) {
	samples := testaudio.Song(1)
	wav := testaudio.WAV(samples)
	var buf bytes.Buffer
	enc, err := flac.NewEncoder(&buf, &meta.StreamInfo{
		BlockSizeMin: 4096, BlockSizeMax: 4096, SampleRate: testaudio.Rate,
		NChannels: 1, BitsPerSample: 16, NSamples: 8192,
	})
	if err != nil {
		t.Fatal(err)
	}
	for block := 0; block < 2; block++ {
		s := samples[block*4096 : (block+1)*4096]
		f := &frame.Frame{
			Header: frame.Header{HasFixedBlockSize: true, BlockSize: 4096,
				SampleRate: testaudio.Rate, BitsPerSample: 16, Channels: frame.ChannelsMono},
			Subframes: []*frame.Subframe{{
				SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: s, NSamples: 4096,
			}},
		}
		if err := enc.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
		if block == 0 {
			cut := bytes.Clone(buf.Bytes())
			t.Run("FLAC ends after a complete first frame", func(t *testing.T) {
				assertOverviewMedia(t, "short.flac", cut, false)
			})
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	t.Run("complete FLAC", func(t *testing.T) { assertOverviewMedia(t, "full.flac", buf.Bytes(), true) })
	t.Run("WAV ends after a complete sample", func(t *testing.T) {
		assertOverviewMedia(t, "short.wav", wav[:len(wav)-4096], false)
	})
	t.Run("complete WAV", func(t *testing.T) { assertOverviewMedia(t, "full.wav", wav, true) })
}

func assertOverviewMedia(t *testing.T, name string, bytes []byte, wantOK bool) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	overview, err := ComputeOverviewPeaks(context.Background(), path, nil)
	if wantOK && (err != nil || overview == nil) {
		t.Fatalf("complete media rejected: %v", err)
	}
	if !wantOK && (err == nil || overview != nil) {
		t.Fatalf("incomplete copy must not publish an overview: err=%v overview=%t", err, overview != nil)
	}
}
