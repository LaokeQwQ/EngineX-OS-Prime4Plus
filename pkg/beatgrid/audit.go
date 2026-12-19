package beatgrid

import (
	"fmt"
	"math"
	"sort"
)

// Grid audit: compare an existing beatgrid (Engine anchors) with the engine's own grid for the same
// audio, classify what is wrong and propose a repair. The audit never writes anything; the caller
// (pkg/enginedb) decides whether a row may be repaired at all (never locked grids, never DJ edits) and
// writes only the adjusted grid so Engine's own "reset grid" restores the original.

// Verdict classes, most severe first.
const (
	VerdictOK      = "ok"
	VerdictOctave  = "tempo-octave" // ×2, ×½, ×3/2, ×2/3, ×4/3, ×3/4
	VerdictTempo   = "tempo-wrong"  // unrelated tempo
	VerdictDrift   = "drift"        // tempo slightly off: the grid walks away from the beats
	VerdictOffbeat = "offbeat"      // grid on the off-beats (half a beat out)
	VerdictPhase   = "phase"        // grid consistently early/late by more than the tolerance
	VerdictBar     = "bar"          // beats right, bar 1 (downbeat) on the wrong beat
	VerdictFluid   = "needs-fluid"  // constant grid on a track whose tempo moves
	VerdictUnknown = "unknown"      // the engine is not confident enough to judge
)

// Audit is the result of AuditGrid.
type Audit struct {
	Verdict string
	// Detail is a short human-readable explanation (English).
	Detail string
	// TempoRatio = existing BPM / engine BPM; PhaseMS = median signed offset (existing − engine) of
	// beats in ms; DriftMS = change of that offset from the first to the last quarter; BarShift =
	// beats to add to the existing numbering to put beat 0 on the engine's downbeats (0..3).
	TempoRatio float64
	PhaseMS    float64
	DriftMS    float64
	BarShift   int
	// HoldMS is the fraction of engine beats the existing grid matches within ±20 ms.
	Hold float64
	// Confident is true when the engine's own grid is reliable enough to propose a repair.
	Confident bool
	// Proposed is the engine's grid when a repair is proposed (nil for ok/unknown).
	Proposed []Marker
}

// gridTimes expands anchors to beat times inside [0, dur] with their beat numbers.
func gridTimes(ms []Marker, dur float64) (t []float64, k []int64) {
	if len(ms) < 2 {
		return nil, nil
	}
	for i := 0; i+1 < len(ms); i++ {
		a, b := ms[i], ms[i+1]
		if b.Beat <= a.Beat || !(b.Time > a.Time) {
			return nil, nil
		}
		last := b.Beat
		if i+2 < len(ms) {
			last-- // the next segment starts at b
		}
		for n := a.Beat; n <= last; n++ {
			x := a.Time + (b.Time-a.Time)*float64(n-a.Beat)/float64(b.Beat-a.Beat)
			if x >= 0 && x <= dur {
				t = append(t, x)
				k = append(k, n)
			}
		}
	}
	return t, k
}

func gridBPM(ms []Marker) float64 {
	if len(ms) < 2 {
		return 0
	}
	a, b := ms[0], ms[len(ms)-1]
	if b.Time <= a.Time {
		return 0
	}
	return 60 * float64(b.Beat-a.Beat) / (b.Time - a.Time)
}

// AuditGrid classifies existing anchors against the engine's grid g for a track of dur seconds.
func AuditGrid(existing []Marker, g Grid, dur float64) Audit {
	var a Audit
	et, ek := gridTimes(existing, dur)
	if len(et) < 8 || g.Mode == "none" || len(g.Beats) < 8 {
		a.Verdict, a.Detail = VerdictUnknown, "not enough beats to compare"
		return a
	}
	a.Confident = (g.Mode == "constant" && g.Conf.Hold >= 0.9 && g.Conf.Prec >= 0.8) ||
		(g.Mode == "fluid" && g.Conf.ConstF >= 0.6)
	eb, ob := gridBPM(existing), g.BPM
	a.TempoRatio = eb / ob
	a.Hold = matchFrac(g.Beats, et, 0.020)
	propose := func(v, d string) Audit {
		a.Verdict, a.Detail = v, d
		if a.Confident {
			a.Proposed = append([]Marker(nil), g.Markers...)
		} else {
			a.Verdict, a.Detail = VerdictUnknown, d+" (engine not confident; no repair proposed)"
		}
		return a
	}
	// 1. tempo level
	if math.Abs(a.TempoRatio-1) > 0.02 {
		for _, r := range []float64{2, 0.5, 1.5, 2.0 / 3, 4.0 / 3, 0.75} {
			if math.Abs(a.TempoRatio/r-1) < 0.02 {
				return propose(VerdictOctave, fmt.Sprintf("grid at %.2f BPM, music at %.2f BPM (×%.3g)", eb, ob, r))
			}
		}
		return propose(VerdictTempo, fmt.Sprintf("grid at %.2f BPM, music at %.2f BPM", eb, ob))
	}
	// 2. per-beat signed offsets (existing − engine) for engine beats with an existing beat within ±P/2
	P := 60 / ob
	type pair struct{ t, off float64 }
	var pairs []pair
	for _, bt := range g.Beats {
		j := sort.SearchFloat64s(et, bt)
		best := math.Inf(1)
		for _, c := range []int{j - 1, j} {
			if c >= 0 && c < len(et) && math.Abs(et[c]-bt) < math.Abs(best) {
				best = et[c] - bt
			}
		}
		if math.Abs(best) <= P/2 {
			pairs = append(pairs, pair{bt, best})
		}
	}
	if len(pairs) < 8 {
		a.Verdict, a.Detail = VerdictUnknown, "grids do not overlap"
		return a
	}
	offs := make([]float64, len(pairs))
	for i, p := range pairs {
		offs[i] = p.off
	}
	a.PhaseMS = median(offs) * 1000
	q := len(pairs) / 4
	if q >= 4 {
		head, tail := make([]float64, q), make([]float64, q)
		for i := 0; i < q; i++ {
			head[i], tail[i] = pairs[i].off, pairs[len(pairs)-q+i].off
		}
		a.DriftMS = (median(tail) - median(head)) * 1000
	}
	// 3. tempo moves but the existing grid is constant
	if g.Mode == "fluid" && len(existing) == 2 && a.Hold < 0.8 {
		return propose(VerdictFluid, fmt.Sprintf("tempo varies; a constant grid holds only %.0f%% of beats within 20 ms", 100*a.Hold))
	}
	if math.Abs(a.DriftMS) > 20 {
		return propose(VerdictDrift, fmt.Sprintf("grid drifts %.0f ms over the track (BPM %.3f, music %.3f)", a.DriftMS, eb, ob))
	}
	if math.Abs(math.Abs(a.PhaseMS)/1000-P/2) < 0.15*P {
		return propose(VerdictOffbeat, fmt.Sprintf("grid sits on the off-beats (%.0f ms)", a.PhaseMS))
	}
	if math.Abs(a.PhaseMS) > 20 {
		return propose(VerdictPhase, fmt.Sprintf("grid is %.0f ms %s", math.Abs(a.PhaseMS), map[bool]string{true: "late", false: "early"}[a.PhaseMS > 0]))
	}
	// 4. bar phase: which existing beat number mod 4 sits on the engine's downbeats
	if len(g.Downbeats) >= 4 && g.Conf.BarPhase > 0.1 {
		var votes [4]int
		for _, d := range g.Downbeats {
			j := sort.SearchFloat64s(et, d)
			for _, c := range []int{j - 1, j} {
				if c >= 0 && c < len(et) && math.Abs(et[c]-d) <= 0.05 {
					votes[((ek[c]%4)+4)%4]++
					break
				}
			}
		}
		best, tot := 0, 0
		for p := 0; p < 4; p++ {
			tot += votes[p]
			if votes[p] > votes[best] {
				best = p
			}
		}
		if tot >= 4 && best != 0 && float64(votes[best]) >= 0.7*float64(tot) {
			a.BarShift = (4 - best) % 4
			return propose(VerdictBar, fmt.Sprintf("bar 1 is %d beat(s) off", best))
		}
	}
	a.Verdict, a.Detail = VerdictOK, fmt.Sprintf("matches within 20 ms on %.0f%% of beats", 100*a.Hold)
	return a
}
