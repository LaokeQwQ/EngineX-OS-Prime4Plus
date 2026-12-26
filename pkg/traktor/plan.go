package traktor

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// SlotMode says how Traktor's hot cue buttons map to Engine's pads A-H.
type SlotMode string

const (
	// SlotsAfterGrid is the default. When Traktor's button 1 holds only the grid marker (Traktor
	// puts its AutoGrid marker there), buttons 2-8 move to pads A-G, so the first real cue is on
	// A; the gaps between them stay. Otherwise it is SlotsButtons.
	SlotsAfterGrid SlotMode = "after-grid"
	// SlotsButtons keeps Traktor's numbers: button n is pad n (button 1 = A ... button 8 = H). A
	// grid marker on a button leaves that pad empty.
	SlotsButtons SlotMode = "buttons"
)

// ParseSlotMode accepts the two names; anything else is the default.
func ParseSlotMode(s string) SlotMode {
	if SlotMode(s) == SlotsButtons {
		return SlotsButtons
	}
	return SlotsAfterGrid
}

// PadCue is a hot cue or a saved loop. Times are milliseconds on Traktor's timeline.
type PadCue struct {
	Pad      int // 0..7 = A..H; -1 for a loop without a button
	Name     string
	StartMS  float64
	LengthMS float64 // > 0 for a loop
	Loop     bool
}

// Grid is a constant-tempo beat grid: one anchor (a downbeat) and the track's BPM.
type Grid struct {
	AnchorMS float64
	BPM      float64
	Markers  int // grid markers in the tag (all on the anchor's grid)
}

// Skip is a Traktor entry the importer leaves out, and why (a short, stable reason key).
type Skip struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

// Plan is what a tag asks Engine to hold, before timing correction and before it meets the
// library row.
type Plan struct {
	Pads        [8]*PadCue
	MemoryLoops []PadCue // loops without a button: they fill free loop slots
	MainMS      *float64 // Traktor's Load marker, Engine's main cue
	Grid        *Grid
	Key         string // "C", "Db", ... "Cm", ... ("" none)
	Shifted     bool   // SlotsAfterGrid moved buttons 2-8 to pads A-G
	Skipped     []Skip
}

// Reason keys used in Skip.Why and in the import report.
const (
	WhyGridMarker   = "grid-marker"      // never a pad
	WhyNoButton     = "no-hot-cue"       // a cue without a hot cue button: Engine keeps no memory cue list
	WhyBadPosition  = "bad-position"     // not a finite time inside a day
	WhyBadSlot      = "unsupported-slot" // a hot cue number outside 0..7
	WhyUnknownType  = "unknown-type"
	WhyPadTaken     = "pad-taken"     // a second marker on the same button
	WhyNoBPM        = "no-bpm"        // grid markers but no BPM in the tag
	WhyTempoChanges = "tempo-changes" // grid markers that do not share one tempo: not imported
)

const dayMS = 24 * 3600 * 1000

var keyNames = [24]string{"C", "Db", "D", "Eb", "E", "F", "Gb", "G", "Ab", "A", "Bb", "B",
	"Cm", "C#m", "Dm", "Ebm", "Em", "Fm", "F#m", "Gm", "G#m", "Am", "Bbm", "Bm"}

// KeyName maps Traktor's MKEY value to a key name: 0..11 are C..B major, 12..23 C..B minor.
func KeyName(mkey int) string {
	if mkey < 0 || mkey >= len(keyNames) {
		return ""
	}
	return keyNames[mkey]
}

// openKey maps Traktor's Open Key text ("10m", "1d") to a key name.
func openKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 2 {
		return ""
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n < 1 || n > 12 {
		return ""
	}
	// Open Key 1d is C major, 1m A minor; each step is a fifth up.
	switch s[len(s)-1] {
	case 'd':
		return keyNames[(7*(n-1))%12]
	case 'm':
		return keyNames[12+(9+7*(n-1))%12]
	}
	return ""
}

func validTime(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v < dayMS }

func cueName(s string) string {
	s = strings.TrimSpace(s)
	if s == "n.n." { // Traktor's placeholder for an unnamed marker
		return ""
	}
	return s
}

// MakePlan turns parsed metadata into pads, loops, a grid and a key.
func MakePlan(m *Metadata, mode SlotMode) Plan {
	var p Plan
	if m == nil {
		return p
	}
	if m.MusicalKey >= 0 {
		p.Key = KeyName(m.MusicalKey)
	} else if m.KeyText != "" {
		p.Key = openKey(m.KeyText)
	}
	what := func(c Cue) string {
		if c.HotCue >= 0 {
			return fmt.Sprintf("%s at %.3f ms (button %d)", c.Type, c.StartMS, c.HotCue+1)
		}
		return fmt.Sprintf("%s at %.3f ms", c.Type, c.StartMS)
	}
	shift := false
	if mode != SlotsButtons {
		gridOnFirst, cueOnFirst := false, false
		for _, c := range m.Cues {
			if c.HotCue == 0 {
				if c.Type == TypeGrid {
					gridOnFirst = true
				} else {
					cueOnFirst = true
				}
			}
		}
		shift = gridOnFirst && !cueOnFirst
	}
	p.Shifted = shift
	var markers []float64
	for _, c := range m.Cues {
		if !validTime(c.StartMS) || math.IsNaN(c.LengthMS) || math.IsInf(c.LengthMS, 0) || c.LengthMS < 0 || c.StartMS+c.LengthMS >= dayMS {
			p.Skipped = append(p.Skipped, Skip{what(c), WhyBadPosition})
			continue
		}
		if c.HotCue < -1 || c.HotCue > 7 {
			p.Skipped = append(p.Skipped, Skip{what(c), WhyBadSlot})
			continue
		}
		switch c.Type {
		case TypeGrid:
			markers = append(markers, c.StartMS)
			if c.HotCue >= 0 {
				p.Skipped = append(p.Skipped, Skip{what(c), WhyGridMarker})
			}
			continue
		case TypeCue, TypeIn, TypeOut, TypeLoad, TypeLoop:
		default:
			p.Skipped = append(p.Skipped, Skip{what(c), WhyUnknownType})
			continue
		}
		loop := c.Type == TypeLoop && c.LengthMS > 0
		if c.HotCue < 0 {
			switch {
			case loop:
				p.MemoryLoops = append(p.MemoryLoops, PadCue{Pad: -1, Name: cueName(c.Name), StartMS: c.StartMS, LengthMS: c.LengthMS, Loop: true})
			case c.Type == TypeLoad && (p.MainMS == nil || c.StartMS < *p.MainMS):
				v := c.StartMS
				p.MainMS = &v
			default:
				p.Skipped = append(p.Skipped, Skip{what(c), WhyNoButton})
			}
			continue
		}
		pad := int(c.HotCue)
		if shift {
			pad-- // button 1 holds the grid marker only; shift never sees a cue on it
		}
		if p.Pads[pad] != nil {
			p.Skipped = append(p.Skipped, Skip{what(c), WhyPadTaken})
			continue
		}
		pc := PadCue{Pad: pad, Name: cueName(c.Name), StartMS: c.StartMS, Loop: loop}
		if loop {
			pc.LengthMS = c.LengthMS
		}
		p.Pads[pad] = &pc
	}
	slices.SortStableFunc(p.MemoryLoops, func(a, b PadCue) int { return cmp.Compare(a.StartMS, b.StartMS) })
	if len(markers) > 0 {
		switch {
		case !m.HasBPM || m.BPM < 20 || m.BPM > 400:
			p.Skipped = append(p.Skipped, Skip{"beat grid", WhyNoBPM})
		default:
			slices.Sort(markers)
			beat := 60000 / m.BPM
			ok := true
			for _, x := range markers[1:] {
				n := (x - markers[0]) / beat
				if math.Abs(n-math.Round(n))*beat > 1 { // more than 1 ms off the first marker's grid
					ok = false
					break
				}
			}
			if ok {
				p.Grid = &Grid{AnchorMS: markers[0], BPM: m.BPM, Markers: len(markers)}
			} else {
				p.Skipped = append(p.Skipped, Skip{fmt.Sprintf("beat grid (%d markers)", len(markers)), WhyTempoChanges})
			}
		}
	}
	return p
}
