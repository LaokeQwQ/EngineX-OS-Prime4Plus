package analyzer

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// A partial copy can end on a whole PCM read (or on a complete FLAC frame).
// BeatGridX must not publish the shortened grid as a completed analysis.
func TestNativeStreamExtent(t *testing.T) {
	const kept = 8 * 16384
	song := testaudio.Song(12)
	wav := testaudio.WAV(song)
	end := 44 + 2*kept
	wavSize := func(size uint32) []byte {
		b := testaudio.WAV(song[:kept])
		binary.LittleEndian.PutUint32(b[40:], size)
		return b
	}
	var full, prefix bytes.Buffer
	for b, samples := range map[*bytes.Buffer][]int32{&full: song, &prefix: song[:kept]} {
		if err := testaudio.FLAC(b, samples); err != nil {
			t.Fatal(err)
		}
	}
	// Only the STREAMINFO in the first 42 bytes differs before the cut.
	cut := full.Bytes()[:prefix.Len()]
	if !bytes.Equal(cut[42:], prefix.Bytes()[42:]) {
		t.Fatal("bad FLAC boundary fixture")
	}
	unknown := bytes.Clone(prefix.Bytes())
	unknown[21] &= 0xf0
	clear(unknown[22:26]) // STREAMINFO total samples = 0 (unknown)
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		data []byte
		want int64 // zero means reject the partial file
	}{
		{"cut.wav", wav[:end], 0},
		{"plus-one.wav", wav[:end+1], 0},
		{"minus-one.wav", wav[:end-1], 0},
		{"partial-frame.wav", wavSize(2*kept + 1), 0},
		{"whole.wav", wavSize(2 * kept), kept},
		{"unsized.wav", wavSize(0), kept},
		{"pipe.wav", wavSize(0xffffffff), kept},
		{"pipe-partial.wav", wavSize(0xffffffff)[:end-1], 0},
		{"cut.flac", cut, 0},
		{"whole.flac", prefix.Bytes(), kept},
		{"unknown.flac", unknown, kept},
	} {
		path := writeFile(t, dir, tc.name, tc.data)
		// Exercise the WAV fast path and the pure-Go FLAC fallback, not a host helper.
		s, err := openNativeStream(path, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		res, meta, err := AnalyzeStream(s, StreamAnalyzeOptions{SkipWaveform: true, SkipKey: true})
		if cerr := s.Close(); cerr != nil {
			t.Fatal(cerr)
		}
		if tc.want == 0 {
			if err == nil && res != nil {
				t.Errorf("%s: accepted %d frames as complete (declared hint %d)", tc.name, res.TotalSamples, meta.TotalFramesHint)
			} else if err == nil || res != nil || !strings.Contains(err.Error(), "truncated") {
				t.Errorf("%s: result=%v err=%v; want no result and a truncation error", tc.name, res != nil, err)
			}
		} else if err != nil || res == nil || res.TotalSamples != tc.want {
			t.Errorf("%s: want %d frames, got result=%v err=%v", tc.name, tc.want, res != nil, err)
		}
	}
}
