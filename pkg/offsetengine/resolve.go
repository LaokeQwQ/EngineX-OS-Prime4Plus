package offsetengine

import (
	"fmt"
	"strconv"
)

// Result is the offset between two timelines for one file.
type Result struct {
	Delta  int    // samples (at the file's rate): a source position t is at t - Delta in the target
	OK     bool   // false: at least one side's rule is Open or missing; Delta is meaningless
	Status Status // the weaker of the two rules' statuses
	Class  string
	Why    string
}

// Resolve computes Delta = trim(target) - trim(source) for f.
func Resolve(source, target Timeline, f Facts) Result {
	class := f.Class()
	rs, okS := source.ruleFor(class, f)
	rt, okT := target.ruleFor(class, f)
	res := Result{Class: class}
	switch {
	case !okS:
		res.Why = fmt.Sprintf("%s has no rule for %s", source.Name, class)
		return res
	case !okT:
		res.Why = fmt.Sprintf("%s has no rule for %s", target.Name, class)
		return res
	case rs.Status == Open:
		res.Status, res.Why = Open, fmt.Sprintf("%s: %s", source.Name, rs.Evidence)
		return res
	case rt.Status == Open:
		res.Status, res.Why = Open, fmt.Sprintf("%s: %s", target.Name, rt.Evidence)
		return res
	}
	res.OK = true
	res.Delta = trim(rt.Trim, f) - trim(rs.Trim, f)
	res.Status = Measured
	if rs.Status != Measured || rt.Status != Measured {
		res.Status = Inferred
	}
	res.Why = fmt.Sprintf("%s(%s) - %s(%s)", target.Name, rt.Status, source.Name, rs.Status)
	return res
}

// Decision is what an import applies for one file.
type Decision struct {
	Delta   int
	Applied string // "engine" (the engine's Delta), "legacy" (the caller's earlier rule)
	Result  Result
}

// RekordboxToEngine is the offset an import, a Link fill, a CDJ copy or a write-back applies to rekordbox positions
// of the file described by f. legacy is the value the caller used before this engine (compat.AudioInfo's
// RekordboxOffset). The engine only moves a file away from legacy when both timelines' rules are Measured: an Open
// or merely Inferred rule never changes what a deck already shows (no regressions while evidence is collected).
func RekordboxToEngine(f Facts, legacy int) Decision {
	r := Resolve(Rekordbox7, Engine53, f)
	d := Decision{Delta: legacy, Applied: "legacy", Result: r}
	if !r.OK {
		return d
	}
	if r.Delta == legacy || r.Status == Measured {
		d.Delta, d.Applied = r.Delta, "engine"
		return d
	}
	// An inferred source rule may still replace a legacy value that no source behaviour at all could produce once the
	// target is measured: then the legacy value is wrong whatever the source does.
	if rt, ok := Engine53.ruleFor(r.Class, f); ok && rt.Status == Measured && !possibleDelta(f, trim(rt.Trim, f), legacy) {
		d.Delta, d.Applied = r.Delta, "engine-legacy-impossible"
	}
	return d
}

// TraktorToEngine is the offset the Traktor import (#505) applies to the positions Traktor stored for the file
// described by f: a Traktor time t is at t - Delta on Engine's timeline. There is no earlier behaviour to keep, so an
// inferred Delta is used as it is; OK is false (nothing is imported) for an open class or a non-MP3 file.
func TraktorToEngine(f Facts) Result {
	if f.Format != "mp3" {
		return Result{Class: f.Class(), Why: "Traktor import reads MP3 files only"}
	}
	return Resolve(Traktor, Engine53, f)
}

// SeratoToEngine is the offset the Serato import (#591) applies to the positions Serato stored for the file described
// by f: a Serato time t is at t - Delta on Engine's timeline. As for Traktor, an inferred Delta is used as it is, and
// nothing is imported for an open class or a non-MP3 file.
func SeratoToEngine(f Facts) Result {
	if f.Format != "mp3" {
		return Result{Class: f.Class(), Why: "Serato import reads MP3 files only"}
	}
	r := Resolve(Serato, Engine53, f)
	// At 48 kHz two rules fit what Serato wrote, and they are 3 ms apart: the samples in front of the song (47 ms), or 50 ms
	// at every rate, which is what a cue set by hand in Serato says. The earlier place is taken: a cue that comes 3 ms early
	// is not heard, one that comes 3 ms late has lost the attack. At 44.1 kHz the samples are the earlier ones.
	if fixed := f.SampleRate / 20; r.OK && f.F > 0 && f.DelayField && r.Delta < fixed {
		r.Delta = fixed
	}
	return r
}

// possibleDelta reports whether some source behaviour in the atom lattice gives delta against a target trim.
func possibleDelta(f Facts, targetTrim, delta int) bool {
	var atoms []Atom
	switch f.Format {
	case "mp3":
		for a := Atom(0); a < 8; a++ { // every subset of F, D, P
			atoms = append(atoms, a)
		}
	case "aac":
		atoms = []Atom{0, AtomSMPB, AtomElst, AtomLastMP4}
	default:
		atoms = []Atom{0}
	}
	for _, a := range atoms {
		if targetTrim-trim(a, f) == delta {
			return true
		}
	}
	return false
}

// TrimOf is t's trim of f as a decimal string, or "" when t has no usable rule for f's class (open or missing).
func TrimOf(t Timeline, f Facts) string {
	r, ok := t.ruleFor(f.Class(), f)
	if !ok || r.Status == Open {
		return ""
	}
	return strconv.Itoa(trim(r.Trim, f))
}

// StatusOf is t's rule status for f's class ("" when t has no rule).
func StatusOf(t Timeline, f Facts) string {
	r, ok := t.ruleFor(f.Class(), f)
	if !ok {
		return ""
	}
	return string(r.Status)
}

// TrimAtoms is the trim of an atom set on f.
func TrimAtoms(a Atom, f Facts) int { return trim(a, f) }
