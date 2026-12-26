package analyzer

import (
	"encoding/binary"
	"io"
	"math"
	"testing"
)

type impreciseHintStream struct {
	samples []float32
	pos     int
	meta    StreamMeta
}

func (s *impreciseHintStream) Meta() StreamMeta { return s.meta }
func (s *impreciseHintStream) SampleRate() int  { return s.meta.SampleRate }
func (s *impreciseHintStream) Close() error     { return nil }
func (s *impreciseHintStream) ReadMono(dst []float32) (int, error) {
	if s.pos >= len(s.samples) {
		return 0, io.EOF
	}
	n := copy(dst, s.samples[s.pos:])
	s.pos += n
	if s.pos >= len(s.samples) {
		return n, io.EOF
	}
	return n, nil
}

// Issue #460: an imprecise container length hint (e.g. MP3 with 1-2 padding frames
// so TotalFramesHint slightly exceeds decoded PCM) must still publish partial overview
// blocks during decode and flush all 1024/1024 bins by completion so the deck hook
// takes the fast streamed path instead of sitting out a 1.5 s margin.
func TestProgressiveOverviewPublishesBeforeCompletionAndFlushesImpreciseHintTail(t *testing.T) {
	const sr = 44100
	const secs = 12
	n := sr * secs
	pcm := make([]float32, n)
	for i := range pcm {
		tt := float64(i) / sr
		pcm[i] = float32(0.45*math.Sin(2*math.Pi*110*tt) + 0.25*math.Sin(2*math.Pi*1000*tt))
	}
	// Simulate 1 MP3 padding frame (1152 samples) longer in header hint than decoded samples.
	hint := int64(n + 1152)
	s := &impreciseHintStream{
		samples: pcm,
		meta: StreamMeta{
			SampleRate:      sr,
			Channels:        2,
			BitsPerSample:   16,
			Format:          "mp3",
			Decoder:         "avdec",
			TotalFramesHint: hint,
		},
	}

	var blocks int
	var totalBins uint64
	var binsBeforeEOF uint64
	res, _, err := AnalyzeStream(s, StreamAnalyzeOptions{
		SkipKey:      true,
		SkipWaveform: true,
		OnOverview: func(block []byte) error {
			if len(block) < 27 {
				t.Fatalf("short overview block: %d bytes", len(block))
			}
			delta := binary.BigEndian.Uint64(block[0:8])
			total := binary.BigEndian.Uint64(block[8:16])
			if total != OverviewEntries {
				t.Fatalf("block total=%d, want %d", total, OverviewEntries)
			}
			if int(delta)*3+27 != len(block) {
				t.Fatalf("block len=%d does not match delta=%d", len(block), delta)
			}
			blocks++
			totalBins += delta
			if s.pos < len(s.samples) {
				binsBeforeEOF = totalBins
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("AnalyzeStream: %v", err)
	}
	if blocks < 8 {
		t.Fatalf("expected progressive multi-block delivery, got %d blocks", blocks)
	}
	if binsBeforeEOF == 0 {
		t.Fatalf("expected partial overview bins published before EOF, got 0")
	}
	if totalBins != OverviewEntries {
		t.Fatalf("published %d/%d overview bins (hint=%d decoded=%d)", totalBins, OverviewEntries, hint, n)
	}
	if len(res.Overview) != OverviewEntries {
		t.Fatalf("final overview len=%d, want %d", len(res.Overview), OverviewEntries)
	}
}
