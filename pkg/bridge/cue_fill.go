package bridge

// Songs rekordbox has no beat grid for (it was told not to analyse them, the analysis failed, or the DJ deleted the grid).
//
// Their hot cues and loops are in the .DAT and .EXT like any other song's, but export.pdb has none, and a load fills a
// row only with a grid: from a stick that has only export.pdb such a song came without them. The load now gives the row
// the cues and loops alone, at the places a whole fill puts them; Engine works out the grid and keeps them.
//
// What went into the row is noted on the stick before it is given out. Write-back needs that note: Engine analyses the
// row itself, so nothing else in it says whether the deck ever had rekordbox's cues (cueFillMerge).

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"syscall"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// CuesOnly is the load's answer for a song rekordbox has cues or loops for and no grid. It is ErrOnDemandDegraded to
// everyone who needs an analysis; only the load of the row takes Result, after NoteCuesFilled.
type CuesOnly struct {
	Result   *OnDemandResult
	EngineID int64
	err      error
}

func (e *CuesOnly) Error() string { return e.err.Error() }
func (e *CuesOnly) Unwrap() error { return e.err }

// cuesOnly is the answer for tr from perf, which has cues and loops and no grid.
func cuesOnly(tr *rbstate.Track, perf enginedb.Performance, rgb []byte, err error) *CuesOnly {
	return &CuesOnly{EngineID: tr.EngineID, err: err, Result: &OnDemandResult{
		RBXA1:       rbstate.EncodePerf(rbstate.Perf{QuickCues: perf.QuickCues, Loops: perf.Loops}), // not Complete: no analysis in it
		RGB:         rgb,
		Key:         tr.Key,
		Written:     enginedb.WrittenDigest(nil, perf.QuickCues, perf.Loops),
		RowHash:     tr.Row,
		ActiveLoops: perf.ActiveLoops,
		Rules:       rbstate.Rules,
	}}
}

// cuesFilledName is the note beside m.db, one JSON object a line.
const (
	cuesFilledName       = ".rb-cues-filled"
	cuesFilledTempName   = ".rb-cues-filled.new"
	cuesFilledCompactMin = 256 << 10
	cuesFilledReadLimit  = 16 << 20
)

type cueState struct {
	UUID    string `json:"u"`
	ID      int64  `json:"id"`
	Cues    []byte `json:"q"`
	Loops   []byte `json:"l"`
	Active  int64  `json:"a,omitempty"`
	Pending bool   `json:"p,omitempty"`
}

func sameCueState(a, b cueState) bool {
	return bytes.Equal(a.Cues, b.Cues) && bytes.Equal(a.Loops, b.Loops) && a.Active == b.Active
}

func lockCueDir(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func readCuesFilled(dir string) (b []byte, size int64, ok bool) {
	path := filepath.Join(dir, cuesFilledName)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, true
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > cuesFilledReadLimit {
		return nil, 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, false
	}
	defer f.Close()
	b, err = io.ReadAll(io.LimitReader(f, cuesFilledReadLimit+1))
	if err != nil || int64(len(b)) > cuesFilledReadLimit {
		return nil, 0, false
	}
	return b, st.Size(), true
}

func parseCueStates(b []byte, uuid string) (map[int64][]cueState, bool) {
	var out map[int64][]cueState
	clean := true
	for line := range bytes.Lines(b) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var s cueState
		if json.Unmarshal(line, &s) != nil || s.UUID != uuid || s.ID <= 0 {
			clean = false
			continue
		}
		if out == nil {
			out = map[int64][]cueState{}
		}
		if s.Pending {
			out[s.ID] = append(out[s.ID], s)
		} else {
			out[s.ID] = []cueState{s}
		}
	}
	return out, clean
}

// NoteCuesFilled records the state whose cues were put into the row at mount.
func NoteCuesFilled(mount, uuid string, c *CuesOnly) error {
	p, err := rbstate.DecodePerf(c.Result.RBXA1)
	if err != nil {
		return err
	}
	return loadCueState(filepath.Join(mount, "Engine Library", "Database2"), cueState{UUID: uuid, ID: c.EngineID, Cues: p.QuickCues, Loops: p.Loops, Active: int64(c.Result.ActiveLoops)})
}

func appendCueLine(dir string, s cueState) error {
	line, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, cuesFilledName), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	_, werr := io.WriteString(f, "\n"+string(line)+"\n")
	return errors.Join(werr, f.Sync(), f.Close())
}

func rewriteCueStates(dir string, lock *os.File, states map[int64][]cueState) error {
	ids := make([]int64, 0, len(states))
	for id := range states {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	tmpPath := filepath.Join(dir, cuesFilledTempName)
	tmp, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	remove := true
	defer func() {
		_ = tmp.Close()
		if remove {
			_ = os.Remove(tmpPath)
		}
	}()
	for _, id := range ids {
		for _, state := range states[id] {
			line, merr := json.Marshal(state)
			if merr != nil {
				return merr
			}
			if _, werr := io.WriteString(tmp, string(line)+"\n"); werr != nil {
				return werr
			}
		}
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmpPath, filepath.Join(dir, cuesFilledName)); err != nil {
		return err
	}
	if err = lock.Sync(); err != nil {
		return err
	}
	remove = false
	return nil
}

func loadCueState(dir string, s cueState) error {
	if !validStageUUID(s.UUID) || s.ID <= 0 {
		return os.ErrInvalid
	}
	lock, err := lockCueDir(dir)
	if err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
	b, _, ok := readCuesFilled(dir)
	if !ok {
		return nil
	}
	states, _ := parseCueStates(b, s.UUID)
	if len(states[s.ID]) == 1 && !states[s.ID][0].Pending && sameCueState(states[s.ID][0], s) {
		return nil
	}
	s.Pending = false
	return appendCueLine(dir, s)
}

func noteCueState(dir string, s cueState) error {
	if !validStageUUID(s.UUID) || s.ID <= 0 {
		return os.ErrInvalid
	}
	lock, err := lockCueDir(dir)
	if err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
	b, _, ok := readCuesFilled(dir)
	if !ok {
		return nil
	}
	states, _ := parseCueStates(b, s.UUID)
	for _, old := range states[s.ID] {
		if sameCueState(old, s) {
			return nil
		}
	}
	s.Pending = true
	return appendCueLine(dir, s)
}

func commitCueState(dir string, s cueState) error {
	if !validStageUUID(s.UUID) || s.ID <= 0 {
		return os.ErrInvalid
	}
	lock, err := lockCueDir(dir)
	if err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
	b, size, ok := readCuesFilled(dir)
	s.Pending = false
	if !ok {
		return rewriteCueStates(dir, lock, map[int64][]cueState{s.ID: {s}})
	}
	states, _ := parseCueStates(b, s.UUID)
	if states == nil {
		states = map[int64][]cueState{}
	}
	already := len(states[s.ID]) == 1 && !states[s.ID][0].Pending && sameCueState(states[s.ID][0], s)
	next := make(map[int64][]cueState, len(states))
	for id, list := range states {
		next[id] = append([]cueState(nil), list...)
	}
	next[s.ID] = []cueState{s}
	compactBytes := 0
	for _, list := range next {
		for _, state := range list {
			line, merr := json.Marshal(state)
			if merr == nil {
				compactBytes += len(line) + 1
			}
		}
	}
	if size > cuesFilledCompactMin && int64(compactBytes)*2 <= size {
		return rewriteCueStates(dir, lock, next)
	}
	if already {
		return nil
	}
	return appendCueLine(dir, s)
}

func healUnhealthyCueNote(dir string) {
	path := filepath.Join(dir, cuesFilledName)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= cuesFilledReadLimit {
		return
	}
	lock, err := lockCueDir(dir)
	if err != nil {
		return
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
	if _, _, ok := readCuesFilled(dir); !ok {
		_ = rewriteCueStates(dir, lock, nil)
	}
}

func cueStatesOn(dir, uuid string) map[int64][]cueState {
	b, _, ok := readCuesFilled(dir)
	if !ok || len(b) == 0 {
		return nil
	}
	out, _ := parseCueStates(b, uuid)
	return out
}

// Write-back of a row that was given its cues without a grid.
//
// Three lists: what the row and the files last agreed on (the note), what the row has now, and what rekordbox's files
// have now. The row's changes go into the files only while the files hold nothing else (on every pad and loop, and the
// CUE point, they stand as noted, or already as the row has it: an older version of EngineX wrote it there), and only
// when the row still has at least one of the noted cues (a row Engine stored without them has none: its empty pads are
// no deletions). Otherwise, where there are two readings, nothing of rekordbox's is moved or taken away: the deck's own
// new cues are added beside it.

// cueNear reports two positions as one cue: a millisecond, which is what rekordbox keeps.
func cueNear(a, b, sampleRate float64) bool { return math.Abs(a-b) <= sampleRate/1000+1 }

func sameHot(a, b *enginedb.DeckHotCue, sr float64) bool {
	return a == nil && b == nil || a != nil && b != nil && cueNear(a.Samples, b.Samples, sr)
}

func sameDeckLoop(a, b *enginedb.DeckLoop, sr float64) bool {
	return a == nil && b == nil || a != nil && b != nil && cueNear(a.StartSamples, b.StartSamples, sr) && cueNear(a.EndSamples, b.EndSamples, sr)
}

func sameMainCue(a, b enginedb.DeckCues) bool {
	return a.MainCueAdjusted == b.MainCueAdjusted && (!a.MainCueAdjusted || cueNear(a.MainCue, b.MainCue, a.SampleRate))
}

// nothingElse reports that the files hold nothing that is neither the note's nor the row's: every pad, loop and the set
// CUE point stands in them as in base, or as in deck.
func nothingElse(base, files, deck enginedb.DeckCues) bool {
	sr := files.SampleRate
	for i := range files.HotCues {
		if !sameHot(files.HotCues[i], base.HotCues[i], sr) && !sameHot(files.HotCues[i], deck.HotCues[i], sr) ||
			!sameDeckLoop(files.Loops[i], base.Loops[i], sr) && !sameDeckLoop(files.Loops[i], deck.Loops[i], sr) {
			return false
		}
	}
	return sameMainCue(files, base) || sameMainCue(files, deck)
}

func nothingElsePresent(base, files, deck enginedb.DeckCues) bool {
	sr := files.SampleRate
	for i := range files.HotCues {
		if files.HotCues[i] != nil && !sameHot(files.HotCues[i], base.HotCues[i], sr) && !sameHot(files.HotCues[i], deck.HotCues[i], sr) {
			return false
		}
		if files.Loops[i] != nil && !sameDeckLoop(files.Loops[i], base.Loops[i], sr) && !sameDeckLoop(files.Loops[i], deck.Loops[i], sr) {
			return false
		}
	}
	return !files.MainCueAdjusted || sameMainCue(files, base) || sameMainCue(files, deck)
}

// hadCues reports that deck holds at least one cue or loop of base as it was put there, to the sample and by its name.
func hadCues(base, deck enginedb.DeckCues) bool {
	for i := range base.HotCues {
		if b, d := base.HotCues[i], deck.HotCues[i]; b != nil && d != nil && math.Abs(b.Samples-d.Samples) <= 1 && b.Name == d.Name {
			return true
		}
		if b, d := base.Loops[i], deck.Loops[i]; b != nil && d != nil && math.Abs(b.StartSamples-d.StartSamples) <= 1 && math.Abs(b.EndSamples-d.EndSamples) <= 1 && b.Name == d.Name {
			return true
		}
	}
	return base.MainCueAdjusted && deck.MainCueAdjusted && math.Abs(base.MainCue-deck.MainCue) <= 1
}

// cueFill is the note of a candidate row and what write-back worked out of it.
type cueFill struct {
	dir, uuid string
	states    []cueState
}

// merge picks how the deck's cues of row go into the files, whose cues are theirs: the way every filled row goes
// (whole) with a deck that leaves an untouched CUE point alone, or only what the deck has beyond every noted state.
// agreed reports the first.
func (f *cueFill) merge(row dbCandidate, deck *enginedb.DeckCues, theirs []rekordbox.Cue, offset float64, variants ...[]rekordbox.Cue) (agreed bool, err error) {
	parse := func(cues, loops []byte, active int64) (enginedb.DeckCues, error) {
		return enginedb.ParseDeckCuesAndLoops(row.trackData, cues, loops, active)
	}
	perf, err := enginedb.EncodeCues(rekordbox.Track{SampleRate: int(deck.SampleRate), SampleCount: uint64(deck.SampleCount), StartOffsetSamples: int(offset)}, theirs)
	if err != nil {
		return false, err
	}
	now, err := parse(perf.QuickCues, perf.Loops, int64(perf.ActiveLoops))
	if err != nil {
		return false, err
	}
	var variantNow []enginedb.DeckCues
	for _, cues := range variants {
		if len(cues) == 0 {
			continue
		}
		vp, verr := enginedb.EncodeCues(rekordbox.Track{SampleRate: int(deck.SampleRate), SampleCount: uint64(deck.SampleCount), StartOffsetSamples: int(offset)}, cues)
		if verr != nil {
			return false, verr
		}
		v, verr := parse(vp.QuickCues, vp.Loops, int64(vp.ActiveLoops))
		if verr != nil {
			return false, verr
		}
		variantNow = append(variantNow, v)
	}
	var bases []enginedb.DeckCues
	for _, s := range f.states {
		b, err := parse(s.Cues, s.Loops, s.Active)
		if err != nil {
			return false, err
		}
		bases = append(bases, b)
	}
	for i := len(bases) - 1; i >= 0; i-- {
		base := bases[i]
		variantsAgree := true
		for _, files := range variantNow {
			if !nothingElsePresent(base, files, *deck) {
				variantsAgree = false
				break
			}
		}
		if nothingElse(base, now, *deck) && hadCues(base, *deck) && variantsAgree {
			if base.MainCueAdjusted && deck.MainCueAdjusted && cueNear(base.MainCue, deck.MainCue, deck.SampleRate) {
				deck.MainCueAdjusted = false // not the DJ's: no memory cue is made of it, and rekordbox's stay as they are
			}
			return true, nil
		}
	}
	for _, base := range bases {
		for i := range deck.HotCues {
			if base.HotCues[i] != nil && sameHot(base.HotCues[i], deck.HotCues[i], deck.SampleRate) {
				deck.HotCues[i] = nil
			}
			if base.Loops[i] != nil && sameDeckLoop(base.Loops[i], deck.Loops[i], deck.SampleRate) {
				deck.Loops[i] = nil
			}
		}
	}
	return false, nil
}
