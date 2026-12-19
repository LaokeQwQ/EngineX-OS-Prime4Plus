package enginedb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Independent writer for the mixed-endian sparse Engine marker envelope.
func countdownBlob(t *testing.T, rate, samples float64, def, adj []countdownMarker) []byte {
	t.Helper()
	var b bytes.Buffer
	put(&b, big, rate)
	put(&b, big, samples)
	b.WriteByte(1)
	for _, g := range [][]countdownMarker{def, adj} {
		put(&b, big, uint64(len(g)))
		for i, m := range g {
			put(&b, little, m.sample)
			put(&b, little, int64(m.beat))
			span := uint32(0)
			if i+1 < len(g) {
				span = uint32(g[i+1].beat - m.beat)
			}
			put(&b, little, span)
			put(&b, little, uint32(0))
		}
	}
	b.WriteByte(0)
	q, err := QCompress(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return q
}
func countdownDeck(sr, target float64) DeckCues {
	d := DeckCues{SampleRate: sr, SampleCount: sr * 120, MainCue: -1}
	d.HotCues[0] = &DeckHotCue{Slot: 0, Samples: target, Name: "A"}
	return d
}

func TestCueCountdownConstant(t *testing.T) {
	for _, sr := range []float64{8000, 11025, 22050, 44100, 48000, 88200, 96000} {
		t.Run(fmt.Sprintf("%.0fHz", sr), func(t *testing.T) {
			step := 60 * sr / 128
			d := countdownDeck(sr, 16*step)
			grid := []countdownMarker{{2 * step, 2}, {8 * step, 8}}
			c := NewCueCountdown(d, countdownBlob(t, sr, d.SampleCount, grid, nil), 80, AllCueTargets)
			for _, x := range []struct {
				s, beats  float64
				bars, rem int
			}{
				{0, 16, 4, 0}, {8 * step, 8, 2, 0}, {8*step - .25, 8 + .25/step, 2, 0}, {8*step + .25, 8 - .25/step, 2, 0},
				{8*step - .75, 8 + .75/step, 2, 1}, {9.5 * step, 6.5, 1, 3}, {16*step - .75, .75 / step, 0, 1},
			} {
				v := c.AtSample(x.s)
				if !v.HasNext || v.BeatSource != "grid" || math.Abs(v.RemainingBeats-x.beats) > 1e-10 || v.Bars != x.bars || v.BeatsInBar != x.rem || v.PhraseBars != 8 || math.Abs(v.RemainingMS-(16*step-x.s)*1000/sr) > 1e-8 {
					t.Fatalf("sample %.4f: %+v", x.s, v)
				}
			}
			if c.AtSample(16*step-.5).HasNext || c.AtSample(16*step).HasNext || c.AtSample(17*step).HasNext {
				t.Fatal("cue not strictly ahead")
			}
			if v := c.AtMS(60e3 / 128 * 6); v.RemainingBeats != 10 || v.TargetMS != 7500 {
				t.Fatal(v)
			}
		})
	}
}

func TestCueCountdownFluid(t *testing.T) {
	// Adjusted grid segments are 100, 128 and 140 BPM. At 1.2s, exactly
	// two + four + seven beats remain; one global or current BPM will fail.
	const sr = 48000
	d := countdownDeck(sr, sr*7.275)
	adj := []countdownMarker{{0, 0}, {sr * 2.4, 4}, {sr * 4.275, 8}, {sr * 7.275, 15}}
	def := []countdownMarker{{-sr, -2}, {sr * 7, 14}}
	c := NewCueCountdown(d, countdownBlob(t, sr, d.SampleCount, def, adj), 90, AllCueTargets)
	for _, x := range []struct{ sec, want float64 }{{1.2, 13}, {2.4, 11}, {4.275, 7}, {6.525, 1.75}, {0, 15}} {
		v := c.AtMS(x.sec * 1000)
		if v.BeatSource != "grid" || math.Abs(v.RemainingBeats-x.want) > 1e-10 {
			t.Fatal(x, v)
		}
	}
	// Every edge marker is outside the playhead/target interval. Do not
	// expand and clip it away, and never normalize the signed beat index.
	g := []countdownMarker{{-sr, -2}, {d.SampleCount + sr, 242}}
	c = NewCueCountdown(d, countdownBlob(t, sr, d.SampleCount, g, nil), 0, AllCueTargets)
	if v := c.AtMS(1000); v.BeatSource != "grid" || math.Abs(v.RemainingBeats-12.55) > 1e-10 {
		t.Fatal(v)
	}
}

func TestCueCountdownEngineRoundTrip(t *testing.T) {
	a := &rekordbox.Analysis{Beats: []rekordbox.Beat{{TimeMS: 0, BPM: 120, Number: 1}, {TimeMS: 500, BPM: 120, Number: 2}, {TimeMS: 1000, BPM: 120, Number: 3}}, Cues: []rekordbox.Cue{
		{HotCue: 8, TimeMS: 500, Name: "H", Color: [4]byte{255, 10, 11, 12}},
		{HotCue: 2, TimeMS: 2000, Name: "B"}, {HotCue: 3, TimeMS: 2000, Name: "C"},
		{TimeMS: 300, Name: "selected main"},
		{TimeMS: 500, EndMS: 1500, Loop: true, Name: "independent loop"},
	}}
	p, err := EncodePerformance(rekordbox.Track{Duration: 12, SampleRate: 48000}, a)
	if err != nil {
		t.Fatal(err)
	}
	d, err := ParseDeckCuesAndLoops(p.TrackData, p.QuickCues, p.Loops, 0)
	if err != nil {
		t.Fatal(err)
	}
	all := NewCueCountdown(d, p.Beats, 80, AllCueTargets)
	for _, x := range []struct {
		ms     float64
		kind   string
		slot   int
		label  string
		target float64
	}{{0, "main", -1, "", 300}, {300, "hot", 7, "H", 500}, {500, "hot", 1, "B", 2000}} {
		v := all.AtMS(x.ms)
		if !v.HasNext || v.CueType != x.kind || v.CueIndex != x.slot || v.Label != x.label || v.TargetMS != x.target || v.BeatSource != "grid" {
			t.Fatal(v)
		}
	}
	if v := NewCueCountdown(d, p.Beats, 0, HotCueTargets).AtMS(0); v.Color != "#0a0b0c" || v.CueIndex != 7 || v.RemainingBeats != 1 {
		t.Fatal(v)
	}
	loop := NewCueCountdown(d, p.Beats, 0, SavedLoopTargets)
	if v := loop.AtMS(0); v.CueType != "loop" || v.CueIndex != 0 || v.Label != "independent loop" || loop.AtMS(500).HasNext {
		t.Fatal(v)
	}
	// A built snapshot never observes a mutate-after-construction edit.
	d.HotCues[7].Name = "edited"
	d.HotCues[7].Samples = 10
	if all.AtMS(300).Label != "H" || all.AtMS(300).TargetMS != 500 {
		t.Fatal("aliased source")
	}
	if n := testing.AllocsPerRun(256, func() {
		if !all.AtMS(300).HasNext {
			panic("lost target")
		}
	}); n != 0 {
		t.Fatal("allocations per query:", n)
	}
}
func TestCueCountdownInvalidAndFallback(t *testing.T) {
	const sr = 48000
	d := countdownDeck(sr, sr*2)
	for _, x := range []struct {
		slot int
		v    float64
	}{{1, -1}, {2, math.NaN()}, {3, math.Inf(1)}, {4, d.SampleCount + 1}} {
		d.HotCues[x.slot] = &DeckHotCue{Slot: x.slot, Samples: x.v}
	}
	d.HotCues[5] = &DeckHotCue{Slot: 42, Samples: 100}
	d.Loops[0] = &DeckLoop{Slot: 0, StartSamples: 12, EndSamples: 12}
	d.MainCue = math.NaN()
	good := []countdownMarker{{0, 0}, {sr, 2}}
	for _, blob := range [][]byte{nil, {0, 0, 0, 0}, countdownBlob(t, sr, d.SampleCount, nil, nil), countdownBlob(t, 44100, d.SampleCount, good, nil),
		countdownBlob(t, sr, sr*2, good, nil), countdownBlob(t, sr, d.SampleCount, good, []countdownMarker{{0, 0}, {0, 1}}),
		countdownBlob(t, sr, d.SampleCount, good, []countdownMarker{{0, 0}, {1, 2}}),
		countdownBlob(t, sr, d.SampleCount, good, []countdownMarker{{0, 1}, {sr, 1}}),
		countdownBlob(t, sr, d.SampleCount, good, []countdownMarker{{0, 1}, {math.NaN(), 2}}),
	} {
		c := NewCueCountdown(d, blob, 120, AllCueTargets)
		if v := c.AtMS(0); v.CueType != "hot" || v.CueIndex != 0 || v.RemainingBeats != 4 || v.BeatSource != "bpm" || c.AtMS(2000).HasNext {
			t.Fatal(v)
		}
	}
	for _, bpm := range []float64{0, -1, math.NaN(), math.Inf(1), 900} {
		c := NewCueCountdown(d, nil, bpm, AllCueTargets)
		v := c.AtMS(0)
		if !v.HasNext || v.RemainingMS != 2000 || v.BeatSource != "none" || v.PhraseBars != 0 {
			t.Fatal(v)
		}
		if _, err := json.Marshal(v); err != nil {
			t.Fatal(err)
		}
		for _, s := range []float64{-1, math.NaN(), math.Inf(1), math.MaxFloat64} {
			if c.AtMS(s).HasNext || c.AtSample(s).HasNext {
				t.Fatal(s)
			}
		}
	}
	for _, rate := range []float64{0, -1, math.Inf(1), math.NaN(), 1, 400000} {
		other := d
		other.SampleRate = rate
		if NewCueCountdown(other, nil, 120, AllCueTargets).AtMS(0).HasNext {
			t.Fatal(rate)
		}
	}
	d.QuickCuesUnknown = true
	d.LoopsUnknown = true
	if NewCueCountdown(d, nil, 120, AllCueTargets).AtMS(0).HasNext || (*CueCountdown)(nil).AtMS(0).HasNext {
		t.Fatal("unknown source")
	}
}
