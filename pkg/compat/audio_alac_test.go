package compat_test

import (
	"bytes"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
)

// An ALAC track of a rekordbox stick had no large waveform: the header reader knew only AAC in MP4 and said nothing.
func TestALACHeader(t *testing.T) {
	for _, tc := range []struct {
		rate, samples uint32
		depth         byte
	}{{44100, 921690, 16}, {48000, 960000, 24}, {96000, 2006400, 24}, {192000, 3840001, 24}} {
		data := testfixture.ALAC(tc.rate, tc.samples, tc.depth)
		got, err := compat.AudioHeaderReader(bytes.NewReader(data), int64(len(data)), "track.m4a")
		if err != nil {
			t.Fatal(err)
		}
		if got.Format != "alac" || got.SampleRate != int(tc.rate) || got.Samples != uint64(tc.samples) || got.Channels != 2 ||
			got.BitDepth != int(tc.depth) || got.Duration != float64(tc.samples)/float64(tc.rate) || got.StartOffsetSamples != 0 || got.RekordboxOffset() != 0 {
			t.Errorf("%d Hz: %+v", tc.rate, got)
		}
	}
}
