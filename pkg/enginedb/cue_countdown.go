package enginedb

import (
	"math"
	"sort"
)

// CueTargets selects what the consumer wants to show. The zero value selects
// all targets. A main cue is the selected memory cue in quickCues, not every
// memory cue from the source library; default/reset cue is never a target.
type CueTargets uint8

const (
	AllCueTargets CueTargets = iota
	HotCueTargets
	SavedLoopTargets
)

// NextCueCountdown represents track time, not elapsed wall time at deck pitch.
// CueIndex is zero-based, -1 for main. Color uses the same hex form as DisplayCue.
// RemainingBeats is fractional. The display counts up to the next whole beat
// (half a sample of tolerance); Bars and BeatsInBar are a 4/4 duration, so
// exactly eight beats is 2.0. PhraseBars is the display grouping (8), not a
// phrase detected in the music. Ignore beat fields when BeatSource is "none".
type NextCueCountdown struct {
	HasNext        bool    `json:"hasNext"`
	CueType        string  `json:"cueType"`
	CueIndex       int     `json:"cueIndex"`
	Label          string  `json:"label"`
	Color          string  `json:"color"`
	TargetSample   float64 `json:"targetSample"`
	TargetMS       float64 `json:"targetMs"`
	RemainingMS    float64 `json:"remainingMs"`
	RemainingBeats float64 `json:"remainingBeats"`
	Bars           int     `json:"bars"`
	BeatsInBar     int     `json:"beatsInBar"`
	PhraseBars     int     `json:"phraseBars"`
	BeatSource     string  `json:"beatSource"` // "grid", "bpm", "none"; empty if !HasNext
}

type countdownMarker struct{ sample, beat float64 }
type countdownTarget struct {
	sample             float64
	slot               int
	kind, label, color string
}

// CueCountdown is an immutable, per-track snapshot. Build it on load/edit from
// ParseDeckCuesAndLoops and PerformanceData.beatData, outside the clock path.
// No access to the library or any synchronization is needed on reads.
type CueCountdown struct {
	rate, samples, bpm float64
	grid               []countdownMarker
	targets            []countdownTarget
}

func NewCueCountdown(d DeckCues, beatData []byte, bpm float64, which CueTargets) *CueCountdown {
	c := &CueCountdown{}
	if which > SavedLoopTargets || !displayFinite(d.SampleRate) || d.SampleRate < 8000 || d.SampleRate > 384000 ||
		!displayFinite(d.SampleCount) || d.SampleCount <= 0 || d.SampleCount > d.SampleRate*86400 {
		return c
	}
	c.rate, c.samples = d.SampleRate, d.SampleCount
	if displayFinite(bpm) && bpm > 0 && bpm <= 655.35 {
		c.bpm = bpm
	}
	valid := func(s float64) bool { return displayFinite(s) && s >= 0 && s <= c.samples }
	// Stable time sort: a tied pad beats a saved loop, which beats the main cue;
	// lowest slot wins within a kind. Never merge unrelated same-position slots.
	if which != SavedLoopTargets && !d.QuickCuesUnknown {
		for i, v := range d.HotCues {
			if v != nil && v.Slot == i && valid(v.Samples) {
				c.targets = append(c.targets, countdownTarget{v.Samples, i, "hot", v.Name, displayColor(v.Color[:])})
			}
		}
	}
	if which != HotCueTargets && !d.LoopsUnknown {
		for i, v := range d.Loops {
			if v != nil && v.Slot == i && valid(v.StartSamples) && valid(v.EndSamples) && v.StartSamples < v.EndSamples {
				c.targets = append(c.targets, countdownTarget{v.StartSamples, i, "loop", v.Name, displayColor(v.Color[:])})
			}
		}
	}
	if which == AllCueTargets && !d.QuickCuesUnknown && valid(d.MainCue) {
		c.targets = append(c.targets, countdownTarget{sample: d.MainCue, slot: -1, kind: "main"})
	}
	if len(c.targets) > 0 {
		sort.SliceStable(c.targets, func(i, j int) bool { return c.targets[i].sample < c.targets[j].sample })
		c.grid = countdownGrid(beatData, c.rate, c.samples)
	}
	return c
}

// Keep sparse original markers (including those outside [0, samples]) instead
// of expanding/clipping them to visible beats, which loses edge slopes.
func countdownGrid(blob []byte, rate, samples float64) []countdownMarker {
	if len(blob) == 0 {
		return nil
	}
	raw, err := QUncompress(blob, 8<<20)
	if err != nil || len(raw) < 33 || raw[16] != 1 || displayFloat(raw, big) != rate {
		return nil
	}
	n := displayFloat(raw[8:], big)
	// Same decoder trim / whole-second duration allowances as parseDisplayBeats.
	if !displayFinite(n) || n < 0 || (math.Abs(n-samples) > 1 && n != math.Floor(samples/rate)*rate && !(n > samples && n-samples <= displayDecoderTrim)) {
		return nil
	}
	def, adj, ok := beatGrids(raw)
	if !ok {
		return nil
	}
	if big.Uint64(def) > 65536 || big.Uint64(adj) > 65536 {
		return nil
	}
	g := adj
	if big.Uint64(g) < 2 {
		g = def
	}
	if big.Uint64(g) < 2 {
		return nil
	}
	out := make([]countdownMarker, 0, big.Uint64(g))
	for b := g[8:]; len(b) > 0; b = b[24:] {
		p := displayFloat(b, little)
		i := int64(little.Uint64(b[8:]))
		if !displayFinite(p) || math.Abs(p) > 1e12 || i < -1000000 || i > 1000000 {
			return nil
		}
		m := countdownMarker{p, float64(i)}
		if len(out) > 0 {
			prev := out[len(out)-1]
			ds, db := p-prev.sample, m.beat-prev.beat
			if ds <= 0 || db <= 0 || ds/db < 60*rate/655.35 {
				return nil
			}
		}
		out = append(out, m)
	}
	return out
}

func (c *CueCountdown) beatAt(s float64) float64 {
	if len(c.grid) < 2 {
		return s / c.rate * (c.bpm / 60)
	}
	i := sort.Search(len(c.grid), func(i int) bool { return c.grid[i].sample > s })
	i = max(1, min(i, len(c.grid)-1))
	a, b := c.grid[i-1], c.grid[i]
	return a.beat + (s-a.sample)*((b.beat-a.beat)/(b.sample-a.sample))
}

// AtSample returns the nearest target strictly more than half a decoded sample
// ahead. Seeks (including backwards) use the same stateless binary search.
func (c *CueCountdown) AtSample(s float64) NextCueCountdown {
	if c == nil || !displayFinite(s) || s < 0 || s > c.samples {
		return NextCueCountdown{}
	}
	i := sort.Search(len(c.targets), func(i int) bool { return c.targets[i].sample > s+0.5 })
	if i == len(c.targets) {
		return NextCueCountdown{}
	}
	t := c.targets[i]
	out := NextCueCountdown{HasNext: true, CueType: t.kind, CueIndex: t.slot, Label: t.label, Color: t.color, TargetSample: t.sample, TargetMS: t.sample * 1000 / c.rate, RemainingMS: (t.sample - s) * 1000 / c.rate, BeatSource: "none"}
	switch {
	case len(c.grid) >= 2:
		out.BeatSource = "grid"
	case c.bpm > 0:
		out.BeatSource = "bpm"
	default:
		return out
	}
	target := c.beatAt(t.sample)
	out.RemainingBeats = max(0, target-c.beatAt(s))
	count := int(math.Ceil(max(0, target-c.beatAt(s+0.5))))
	out.Bars, out.BeatsInBar, out.PhraseBars = count/4, count%4, 8
	return out
}

// AtMS accepts absolute decoded track milliseconds (not deck wall-clock time).
func (c *CueCountdown) AtMS(ms float64) NextCueCountdown {
	if c == nil {
		return NextCueCountdown{}
	}
	return c.AtSample(ms * c.rate / 1000)
}
