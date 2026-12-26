package bridge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// #318: the refresh a rules bump owes an on-demand stick (and #381-2: updated rekordbox cues on re-export).
//
// A full-mode stick is refreshed by its background job: the bump marks its tracks PerfNone, the
// job stages them again and applyStaged writes the new data over every row the deck did not
// change. An on-demand stick has no such job. Its rows are filled at load, by the deck's UI hook
// (tools/ui-mod/rekordbox_stage.h), and the hook fills only a row that is still the insert's
// (SC_RBS_UNTOUCHED): a row filled under older rules keeps their grid, cues and loops for good.
//
// So the window gives such a row its import stub back, and the hook fills it with this build's
// rules (or the re-exported ANLZ/export cues) at the next load. A row is the bridge's to reset
// only while it still holds exactly what the bridge wrote:
//   - the hook's fill, by the row's last line in filled.jsonl (its digests wr / wrnm and the
//     active loops it wrote), when that line names other rules or the export changed;
//   - a window's write, by Track.Written, when Track.Built is of other rules or the export changed.
//
// Anything else in the row is the deck's (a hot cue, a loop, a moved grid, the main cue) and the
// row is kept and marked PerfDeck, as applyStaged does with a row the deck changed. The
// Rules 7 -> 8 offset migration also checks journaled deck edits. A kept row
// whose positions cannot be certified retains the old Built.Rules marker:
// write-back must not apply the new offset to it.

// filledRules is the hook's last fill of a row: filled.jsonl's last valid line of the key.
type filledRules struct {
	ID   int64  `json:"id"`
	WR   []byte `json:"wr"`
	WRNM []byte `json:"wrnm"`
	AL   *int64 `json:"al"`
	V    int    `json:"v"`
	W    string `json:"w"`
}

// readFilledRules reads filled.jsonl of the library uuid. A line that does not parse or names no
// row and no digest is skipped; a later line of a key replaces an earlier one.
func readFilledRules(uuid string) map[string]filledRules {
	if !validStageUUID(uuid) {
		return nil
	}
	root, err := rbstate.StageRoot()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(root, uuid, "filled.jsonl"))
	if err != nil {
		return nil
	}
	out := map[string]filledRules{}
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		var f struct {
			filledRules
			K string `json:"k"`
		}
		if json.Unmarshal(line, &f) != nil || f.ID == 0 || f.K == "" || (len(f.WR) == 0 && len(f.WRNM) == 0) {
			continue
		}
		out[f.K] = f.filledRules
	}
	return out
}

// rulesCandidate is a row the bridge filled under other rules or stale export cues and has not looked at since.
type rulesCandidate struct {
	t       *rbstate.Track
	fill    *filledRules // the hook's fill of the row, nil without one
	written []byte       // what a window wrote into the row, nil when none
	export  bool         // export cues/ANLZ changed since this row was populated
}

// rulesResetCandidates lists the rows of snap to look at, by Track.id.
func rulesResetCandidates(snap *rbstate.Snapshot, fills map[string]filledRules) []rulesCandidate {
	if snap == nil {
		return nil
	}
	var out []rulesCandidate
	for key, t := range snap.Tracks {
		if t == nil || t.Native || t.EngineID == 0 || t.Perf == rbstate.PerfMissing {
			continue
		}
		staleRules := t.Built.Rules != rbstate.Rules
		if !staleRules && !t.ExportRefresh {
			continue
		}
		c := rulesCandidate{t: t, export: t.ExportRefresh}
		if f, ok := fills[key]; ok && f.ID == t.EngineID {
			// The current hook can settle Written without setting Built.
			// A forced remount is not evidence of an older coordinate.
			if f.V == rbstate.Rules && !t.ExportRefresh {
				continue
			}
			c.fill = &f
		}
		if len(t.Written) > 0 {
			c.written = t.Written
		}
		// A marker left on an ambiguous row is not unfinished mount work.
		// open() clears Built on a real rules bump.
		if t.Perf == rbstate.PerfDeck {
			hasDigest := len(c.written) == 16 || c.fill != nil && (len(c.fill.WR) == 16 || len(c.fill.WRNM) == 16)
			if !hasDigest || t.Built.Rules != 0 || !c.oldCoordinates() {
				continue
			}
		}
		if c.fill != nil || c.written != nil || t.ExportRefresh {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b rulesCandidate) int { return cmp.Compare(a.t.EngineID, b.t.EngineID) })
	return out
}

// staleRulesWork is how many rows of an on-demand snapshot wait for the refresh.
func staleRulesWork(snap *rbstate.Snapshot) int {
	if snap == nil || snap.LibraryUUID == "" {
		return 0
	}
	return len(rulesResetCandidates(snap, readFilledRules(snap.LibraryUUID)))
}

// bridgeWroteRow reports that row holds exactly what the bridge wrote into it, by the digests
// write-back takes a row as the bridge's by (needsCueRead).
func bridgeWroteRow(c rulesCandidate, row enginedb.ImportRow) bool {
	wd := enginedb.WrittenDigest(row.Beats, row.QuickCues, row.Loops)
	raw := enginedb.RawWrittenDigest(row.Beats, row.QuickCues, row.Loops)
	same := func(want []byte) bool { return len(want) > 0 && (bytes.Equal(wd, want) || bytes.Equal(raw, want)) }
	if f := c.fill; f != nil {
		active := row.ActiveLoops == 0
		if f.AL != nil {
			active = row.ActiveLoops == *f.AL
		}
		digestMatch := same(f.WR) || (len(f.WRNM) > 0 && bytes.Equal(writtenDigestIgnoringMainCueTail(row.Beats, row.QuickCues, row.Loops), f.WRNM))
		if digestMatch {
			if active {
				return true
			}
			// Preserve an activeOnLoadLoops deck toggle even if writeback idle-settle copied f.WR into Written.
			if len(c.written) == 0 || bytes.Equal(c.written, f.WR) {
				return false
			}
		}
	}
	return same(c.written) || enginedb.UnadjustedLegacyMatches(row.Beats, row.QuickCues, row.Loops, nil, c.written)
}

func anlzRelCandidates(analysisPath string, prev []rbstate.FileSig) [3][]string {
	var out [3][]string
	exts := [3]string{".DAT", ".EXT", ".2EX"}
	add := func(slot int, rel string) {
		rel = strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "/")
		if rel != "" && !slices.Contains(out[slot], rel) {
			out[slot] = append(out[slot], rel)
		}
	}
	for _, f := range prev {
		ext := strings.ToUpper(path.Ext(f.Rel))
		for i, want := range exts {
			if ext == want {
				add(i, f.Rel)
			}
		}
	}
	if analysisPath != "" {
		if clean, err := compat.CleanRelative(analysisPath); err == nil {
			base := strings.TrimSuffix(clean, path.Ext(clean))
			for i, ext := range exts {
				add(i, base+ext)
				if strings.HasPrefix(strings.ToLower(base), "pioneer/") {
					add(i, ".PIONEER/"+base[len("pioneer/"):]+ext)
				}
			}
		}
	}
	return out
}

// statANLZForRefresh stats ANLZ sibling files without opening them (#253).
func statANLZForRefresh(ctx context.Context, mount string, res **compat.Resolver, analysisPath string, prev []rbstate.FileSig) ([]rbstate.FileSig, error) {
	cands := anlzRelCandidates(analysisPath, prev)
	exts := [3]string{".DAT", ".EXT", ".2EX"}
	var base string
	if analysisPath != "" {
		if clean, err := compat.CleanRelative(analysisPath); err == nil {
			base = strings.TrimSuffix(clean, path.Ext(clean))
		}
	}
	var sigs []rbstate.FileSig
	for i, list := range cands {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		found := false
		for _, rel := range list {
			st, err := os.Lstat(filepath.Join(mount, filepath.FromSlash(rel)))
			if err == nil {
				if !st.Mode().IsRegular() {
					return nil, fmt.Errorf("not a regular file: %s", rel)
				}
				sigs = append(sigs, rbstate.FileSig{Rel: rel, Size: st.Size(), MTimeNS: st.ModTime().UnixNano()})
				found = true
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		if !found && base != "" {
			if *res == nil {
				r, err := compat.NewResolver(mount)
				if err != nil {
					return nil, err
				}
				*res = r
			}
			resolved, err := (*res).ResolveContext(ctx, base+exts[i])
			if err != nil {
				if errors.Is(err, os.ErrNotExist) && ctx.Err() == nil {
					continue
				}
				return nil, err
			}
			st, err := os.Lstat((*res).FullPath(resolved))
			if err != nil {
				return nil, err
			}
			if !st.Mode().IsRegular() {
				return nil, fmt.Errorf("not a regular file: %s", resolved)
			}
			sigs = append(sigs, rbstate.FileSig{Rel: resolved, Size: st.Size(), MTimeNS: st.ModTime().UnixNano()})
		}
	}
	if len(sigs) == 0 {
		return nil, fmt.Errorf("no analysis files for %s", analysisPath)
	}
	return sigs, nil
}

func anlzSigsMatch(cur, prev []rbstate.FileSig) bool {
	if len(cur) != len(prev) {
		return false
	}
	norm := func(in []rbstate.FileSig) []rbstate.FileSig {
		out := make([]rbstate.FileSig, len(in))
		for i, f := range in {
			f.Rel = rbstate.FoldPath(f.Rel)
			out[i] = f
		}
		slices.SortFunc(out, func(a, b rbstate.FileSig) int {
			return cmp.Or(strings.Compare(a.Rel, b.Rel), cmp.Compare(a.Size, b.Size), cmp.Compare(a.MTimeNS, b.MTimeNS))
		})
		return out
	}
	a, b := norm(cur), norm(prev)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func trackNeedsExportRefresh(ctx context.Context, mount string, res **compat.Resolver, vt *ViewTrack, t *rbstate.Track, fills map[string]filledRules) bool {
	if t == nil || t.Native || t.EngineID == 0 || t.Perf == rbstate.PerfDeck || t.Perf == rbstate.PerfMissing {
		return false
	}
	if t.ExportRefresh {
		return true
	}
	f, inFills := fills[vt.Key]
	hasFill := inFills && f.ID == t.EngineID
	if t.Perf == rbstate.PerfApplied || len(t.Written) > 0 || hasFill {
		if t.Row != vt.Hash || t.AnalysisPath != vt.Track.AnalysisPath || (hasFill && f.W != "" && f.W != vt.Hash) {
			return true
		}
		if len(t.Built.ANLZ) > 0 {
			cur, err := statANLZForRefresh(ctx, mount, res, vt.Track.AnalysisPath, t.Built.ANLZ)
			return err != nil || !anlzSigsMatch(cur, t.Built.ANLZ)
		}
		return true
	}
	// Never filled: the row has the insert's cues alone, and a load takes what the analysis files lack from the note of them.
	// Cues rekordbox has changed or deleted since would come back, and go into its files with the DJ's next one. t.Row does
	// not say it: earlier versions brought it up to date and left the cues.
	if !t.FastKnown {
		return false
	}
	base := enginedb.FastBaseForTrack(vt.Track)
	return !bytes.Equal(base.Cues, t.FastCues) || !bytes.Equal(base.Loops, t.FastLoops) || base.Active != t.FastActive
}

func (w *window) markExportRefresh() {
	if w.lib == nil || w.snap == nil || w.view == nil {
		return
	}
	fills := readFilledRules(w.lib.UUID())
	var res *compat.Resolver
	for i := range w.view.Tracks {
		if w.ctx.Err() != nil {
			return
		}
		vt := &w.view.Tracks[i]
		t := w.snap.Tracks[vt.Key]
		if trackNeedsExportRefresh(w.ctx, w.mount, &res, vt, t, fills) && !t.ExportRefresh {
			t.ExportRefresh = true
			w.dirty = true
		}
	}
}

func hasExportRefreshWork(ctx context.Context, mount string, view *View, snap *rbstate.Snapshot) bool {
	if snap == nil || view == nil || snap.LibraryUUID == "" || snap.Stamp == "" || snap.Stamp == view.Stamp {
		return false
	}
	fills := readFilledRules(snap.LibraryUUID)
	var res *compat.Resolver
	for i := range view.Tracks {
		if ctx.Err() != nil {
			return false
		}
		vt := &view.Tracks[i]
		if trackNeedsExportRefresh(ctx, mount, &res, vt, snap.Tracks[vt.Key], fills) {
			return true
		}
	}
	return false
}

// dropStaleStage forgets the staged tracks of other rules. The hook does not fill a track from a
// line of other rules, and does not ask stream-sync for it either while that line is there; an
// on-demand stick has no applyStaged that drops them.
func dropStaleStage(uuid string) {
	dropStaleStageKeys(context.Background(), "", nil, uuid, nil, false)
}

func dropStaleStageKeys(ctx context.Context, mount string, view *View, uuid string, dropKeys map[string]bool, exportChanged bool) {
	root, err := rbstate.StageRoot()
	if err != nil || !validStageUUID(uuid) {
		return
	}
	if _, err = os.Stat(filepath.Join(root, uuid, "index.jsonl")); err != nil {
		return
	}
	stage, err := rbstate.OpenStage(uuid)
	if err != nil {
		return
	}
	defer stage.Close()
	entries, verified, err := stage.Entries()
	if err != nil {
		return
	}
	var res *compat.Resolver
	var stale []string
	for key, e := range entries {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		drop := e.Sig.Rules != rbstate.Rules || dropKeys[key]
		if !drop && view != nil {
			vt, ok := view.Track(key)
			if !ok || e.Sig.Row != vt.Hash {
				drop = true
			} else if exportChanged && len(e.Sig.ANLZ) > 0 {
				cur, serr := statANLZForRefresh(ctx, mount, &res, vt.Track.AnalysisPath, e.Sig.ANLZ)
				if ctx != nil && ctx.Err() != nil {
					return
				}
				if serr != nil || !anlzSigsMatch(cur, e.Sig.ANLZ) {
					drop = true
				}
			}
		}
		if drop {
			stale = append(stale, key)
		}
	}
	if len(stale) == 0 {
		return
	}
	if err = stage.Drop(stale...); err == nil && len(stale) == len(entries) {
		err = stage.Reset(verified)
	} else if err == nil {
		err = stage.Sync()
	}
	if err != nil {
		log.Printf("rb-bridge: staged tracks of other rules not dropped: %v", err)
		return
	}
	log.Printf("rb-bridge: %d staged tracks of other rules dropped", len(stale))
}

// A rules bump clears Built and the export stamp in window.open. Do not
// require ExportRefresh: it describes a different event (a re-export).
// Rules 7 is the last coordinate migration. Rules 9 changes grid conversion,
// so Rules 8 rows must not be mistaken for the old offset coordinate system.
const previousOffsetRules = 7

type migrateOutcome uint8

const (
	migrateDone migrateOutcome = iota
	migrateDeferred
	migrateRetry
)

func isTransientRuleError(err error) bool {
	return errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, syscall.EIO) ||
		errors.Is(err, syscall.EBUSY) ||
		errors.Is(err, syscall.EAGAIN) ||
		errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, syscall.ENODEV) ||
		errors.Is(err, syscall.ENXIO) ||
		errors.Is(err, syscall.ESTALE)
}

func (c rulesCandidate) oldCoordinates() bool {
	if c.t.Built.Rules == rbstate.Rules {
		return false
	}
	if c.fill != nil {
		// Even an unusable digest identifies a previous fill. The
		// proof below must fail closed, not bless it as current.
		return c.fill.V == previousOffsetRules
	}
	// A same-version export refresh can also have only Written and
	// Built.Rules == 0. It must not be treated as a rules upgrade.
	return !c.export && len(c.written) != 0
}

// renderRulePair reconstructs the two sets of positions without reading
// cover art or waveform bodies. Read as the hook did: confined, bounded
// .DAT/.EXT/.2EX in order, with the same OneLibrary-only cue fallback.
// Transient I/O / partial-mount failures return migrateRetry so a later clean
// mount retries instead of permanently deferring write-back.
//
// exact renders the grid as 5.4.0.4 and 5.4.0.5 did, every beat at its whole millisecond: a row they filled is known by
// that alone.
func (w *window) renderRulePair(t *rbstate.Track, vt *ViewTrack, exact bool) (old, next enginedb.Performance, outcome migrateOutcome) {
	if w.partial || w.ctx.Err() != nil {
		return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
	}
	if vt == nil || vt.Key != t.Key || vt.Rel != t.Rel {
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	root, key, err := openPinnedRoot("", w.mount, false)
	if err != nil {
		return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
	}
	defer root.Close()
	r, err := compat.NewResolver(w.mount)
	if err != nil {
		return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
	}
	audio, err := openRootRegular(w.ctx, root, r, t.Rel)
	if err != nil {
		if w.ctx.Err() != nil || isTransientRuleError(err) {
			return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
		}
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	info, err := compat.AudioHeaderFile(audio, t.Rel)
	audio.Close()
	if err != nil {
		if w.ctx.Err() != nil || isTransientRuleError(err) {
			return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
		}
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	if info.SampleRate <= 0 {
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	rt := vt.Track
	if !(info.Format == "aac" && info.SampleRate <= 24000 && rt.SampleRate > info.SampleRate) {
		rt.SampleRate, rt.SampleCount, rt.Duration = info.SampleRate, info.Samples, info.Duration
	}
	a := &rekordbox.Analysis{}
	// Merge prefers .EXT. Never let that preference hide conflicting old
	// positions in .DAT, .2EX or OneLibrary, which will be written separately.
	var seen [8]rekordbox.Cue
	checkPads := func(cues []rekordbox.Cue) bool {
		for _, c := range cues {
			if c.HotCue == 0 {
				continue
			}
			if c.HotCue > 8 {
				return false
			}
			v := seen[c.HotCue-1]
			if v.HotCue != 0 && (v.TimeMS != c.TimeMS || v.Loop != c.Loop || v.Loop && v.EndMS != c.EndMS) {
				return false
			}
			seen[c.HotCue-1] = c
		}
		return true
	}
	base, valid := anlzBase(rt.AnalysisPath)
	if !valid || !checkPads(rt.Cues) {
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	for _, ext := range anlzExts {
		f, err := openRootRegular(w.ctx, root, r, base+ext)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			if w.ctx.Err() != nil || isTransientRuleError(err) {
				return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
			}
			return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			if w.ctx.Err() != nil || isTransientRuleError(err) {
				return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
			}
			return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
		}
		if st.Size() > onDemandMaxANLZBytes {
			f.Close()
			return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
		}
		part, _, err := rekordbox.ReadAnalysisFilePaced(f, func(string) bool { return true }, 64<<10, func(int, time.Duration) error { return w.ctx.Err() })
		f.Close()
		if err != nil {
			if w.ctx.Err() != nil || isTransientRuleError(err) {
				return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
			}
			return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
		}
		if !checkPads(part.Cues) {
			return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
		}
		a.Merge(part)
	}
	if verifyMountPinned(key) != nil {
		return enginedb.Performance{}, enginedb.Performance{}, migrateRetry
	}
	if len(a.Beats) == 0 {
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	if len(t.FastCues) != 0 || len(t.FastLoops) != 0 {
		mergeFastCues(a, t, rt.SampleRate, rt.SampleCount, rt.Duration)
	}
	if exact && len(a.BeatSubUS) == 0 {
		a.BeatSubUS = make([]uint16, len(a.Beats))
	}
	// The legacy trim is only a hypothesis. migrateKept must verify the
	// old render against the recorded digest AND the grid in SQLite.
	rt.StartOffsetSamples = info.RekordboxOffset()
	// The encoder of the load that filled the row, as in 5.4.0.3 and before: a steady
	// grid in whole milliseconds is straight in both renders. Rules 9's fits must not
	// extend a UI-facing mount request.
	old, err = enginedb.EncodePerformanceOnDemand(rt, a)
	if err != nil {
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	nextOffset := offsetengine.RekordboxOffset(info)
	for _, cue := range a.Cues {
		// If both ends would be clamped, encoding fabricates a loop
		// length. Its inverse is ambiguous; retain the original instead.
		if cue.Loop && float64(cue.EndMS)*float64(rt.SampleRate)/1000 <= float64(max(rt.StartOffsetSamples, nextOffset)) {
			return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
		}
	}
	rt.StartOffsetSamples = nextOffset
	next, err = enginedb.EncodePerformanceOnDemand(rt, a)
	if err != nil {
		return enginedb.Performance{}, enginedb.Performance{}, migrateDeferred
	}
	return old, next, migrateDone
}

func (w *window) migrateKept(b *enginedb.Batch, c rulesCandidate, vt *ViewTrack, row enginedb.ImportRow, locked bool) (migrateOutcome, error) {
	t := c.t
	if c.fill != nil && c.fill.W != "" && c.fill.W != t.Row {
		return migrateDeferred, nil
	}
	old, next, outcome := w.renderRulePair(t, vt, false)
	if outcome != migrateDone {
		return outcome, w.ctx.Err()
	}
	wrote := func(p enginedb.Performance) bool {
		return bridgeWroteRow(c, enginedb.ImportRow{Beats: p.Beats, QuickCues: p.QuickCues, Loops: p.Loops, ActiveLoops: int64(p.ActiveLoops)})
	}
	synced := enginedb.SyncedDigest(nil, row.QuickCues, row.Loops, row.ActiveLoops, row.Genre, row.Comment, row.Label)
	// A previous write-back may have added pads absent from the original
	// hook fill. Only a fully settled, unchanged row earns the ms tolerance.
	settled := t.ANLZDeckOwned && t.WriteBackPending == 0 && bytes.Equal(t.Synced, synced) &&
		bytes.Equal(t.Written, enginedb.WrittenDigest(row.Beats, row.QuickCues, row.Loops))
	if !settled && !wrote(old) {
		if old, next, outcome = w.renderRulePair(t, vt, true); outcome != migrateDone {
			return outcome, w.ctx.Err()
		}
		if !wrote(old) {
			return migrateDeferred, nil
		}
	}
	ok, err := b.RealignImport(w.ctx, t.EngineID, row, old, next, locked, settled)
	if err == nil && !ok && settled { // nothing waits in it, so only its grid can say that 5.4.0.4 or 5.4.0.5 filled it
		if old, next, outcome = w.renderRulePair(t, vt, true); outcome != migrateDone {
			return outcome, w.ctx.Err()
		}
		ok, err = b.RealignImport(w.ctx, t.EngineID, row, old, next, locked, settled)
	}
	if err != nil {
		return migrateRetry, err
	}
	if !ok {
		return migrateDeferred, nil
	}
	edit, digest, err := b.Synced(w.ctx, t.EngineID)
	if err != nil {
		return migrateRetry, err
	}
	if r, ok := w.index[t.Key]; ok {
		r.Edit = edit
		w.index[t.Key] = r
	}
	base := enginedb.FastBaseForTrack(vt.Track)
	t.FastCues, t.FastLoops, t.FastActive, t.FastKnown = base.Cues, base.Loops, base.Active, true
	if settled {
		if bytes.Equal(t.SyncedColorTag, t.Synced) {
			t.SyncedColorTag = digest
		}
		t.Edit, t.Synced = edit, digest
	} else {
		// Adopt the new IMPORT baseline, never the edited row. In particular
		// deleting the last pad might equal the original fast (empty) stub.
		t.Synced = enginedb.SyncedDigest(nil, next.QuickCues, next.Loops, int64(next.ActiveLoops), vt.Track.Genre, vt.Track.Comment, vt.Track.Label)
		t.Written = enginedb.WrittenDigest(next.Beats, next.QuickCues, next.Loops)
		// The SQLite edit clock is only second-resolution.
		if edit == t.Edit && !bytes.Equal(t.Synced, digest) {
			// Keep the same dirty convention as new, unexported rows.
			t.Edit = 0
			if edit == 0 {
				t.Edit = -1
			}
		}
	}
	return migrateDone, nil
}

// refreshStaleRules gives the rows filled under other rules or stale export cues their import stub back (see above).
// What the window has no time for stays pending (w.rulesLeft, counted in Pending.Perf): the next
// window or the job's next library does it.
func (w *window) refreshStaleRules() error {
	if !w.o.OnDemand || w.lib == nil || w.snap == nil || w.ctx.Err() != nil {
		return nil
	}
	cands := rulesResetCandidates(w.snap, readFilledRules(w.lib.UUID()))
	exportDrop := make(map[string]bool)
	for _, c := range cands {
		if c.export {
			exportDrop[c.t.Key] = true
		}
	}
	dropStaleStageKeys(w.ctx, w.mount, w.view, w.lib.UUID(), exportDrop, w.exportChanged)
	w.rulesLeft = len(cands)
	if len(cands) == 0 || w.left {
		return nil
	}
	reset, kept, held := 0, 0, 0
	_, err := w.inBatches(len(cands), applyBatch, func(int) bool { return w.next || w.st.more(applyReserve) }, func(b *enginedb.Batch, i int) error {
		c := cands[i]
		t := c.t
		vt, hasView := (*ViewTrack)(nil), false
		if w.view != nil {
			vt, hasView = w.view.Track(t.Key)
		}
		fastCues, fastLoops, fastActive := t.FastCues, t.FastLoops, t.FastActive
		var newBase enginedb.FastBaseData
		if c.export && hasView {
			newBase = enginedb.FastBaseForTrack(vt.Track)
			fastCues, fastLoops, fastActive = newBase.Cues, newBase.Loops, newBase.Active
		}
		row, ok, err := b.ImportRow(w.ctx, t.EngineID)
		if err != nil {
			return err
		}
		updateSync := func() error {
			edit, digest, serr := b.Synced(w.ctx, t.EngineID)
			if serr != nil {
				return serr
			}
			// Write-back's note follows the row, as resetRemainingToImportStub keeps it: a row
			// whose tags write-back has not taken yet stays to be read.
			tagsInSync := len(t.MetaDigest) > 0 && bytes.Equal(t.MetaDigest, enginedb.MetadataDigest(row.Genre, row.Comment, row.Label))
			if row.LastEditTime != t.Edit && !tagsInSync {
				digest = nil
			}
			t.Edit, t.Synced = edit, digest
			t.SyncedColorTag, t.SyncedHotColors, t.SyncedLoopColors = nil, nil, nil
			if r, ok := w.index[t.Key]; ok {
				r.Edit = edit
				w.index[t.Key] = r
			}
			return nil
		}
		oldCoordinates := c.oldCoordinates()
		locked := false
		if oldCoordinates && ok && !row.Untouched {
			locked, err = b.ImportGridLocked(w.ctx, t.EngineID)
			if err != nil {
				return err
			}
		}
		deferred := false
		switch {
		case !ok: // row gone from library
			t.Written = nil
			t.ExportRefresh = false
		case row.Untouched: // nothing of the bridge's analysis left in it
			if oldCoordinates || c.export && hasView {
				stubUntouched := (len(row.QuickCues) == 0 && len(row.Loops) == 0 && row.ActiveLoops == 0) ||
					(t.FastKnown && bytes.Equal(
						enginedb.SyncedDigest(nil, row.QuickCues, row.Loops, row.ActiveLoops, "", "", ""),
						enginedb.SyncedDigest(nil, t.FastCues, t.FastLoops, int64(t.FastActive), "", "", ""),
					))
				if !stubUntouched {
					deferred = oldCoordinates
					t.Perf = rbstate.PerfDeck
					kept++
				} else if c.export && hasView {
					t.FastCues, t.FastLoops, t.FastActive, t.FastKnown = newBase.Cues, newBase.Loops, newBase.Active, true
					if !bytes.Equal(row.QuickCues, t.FastCues) || !bytes.Equal(row.Loops, t.FastLoops) || row.ActiveLoops != int64(t.FastActive) {
						if err = b.ResetToImportStub(w.ctx, t.EngineID, t.FastCues, t.FastLoops, t.FastActive); err != nil {
							return err
						}
						if err = updateSync(); err != nil {
							return err
						}
						reset++
					}
				}
			}
			if !deferred {
				t.Written = nil
			}
			t.ExportRefresh = false
		case !locked && t.Perf != rbstate.PerfDeck && !(oldCoordinates && t.ANLZDeckOwned) && bridgeWroteRow(c, row):
			if c.export && hasView {
				t.FastCues, t.FastLoops, t.FastActive, t.FastKnown = newBase.Cues, newBase.Loops, newBase.Active, true
			}
			if err = b.ResetToImportStub(w.ctx, t.EngineID, fastCues, fastLoops, fastActive); err != nil {
				return err
			}
			if err = updateSync(); err != nil {
				return err
			}
			t.Perf, t.Written = rbstate.PerfNone, nil
			t.CuesOwed, t.CuesKept = false, false
			t.ExportRefresh = false
			reset++
		default: // the deck's
			if oldCoordinates {
				outcome, err := w.migrateKept(b, c, vt, row, locked)
				if err != nil {
					return err
				}
				if outcome == migrateRetry {
					return nil
				}
				deferred = outcome == migrateDeferred
			}
			if c.fill != nil || c.written != nil {
				t.Perf = rbstate.PerfDeck
				kept++
			}
			t.ExportRefresh = false
		}
		if deferred {
			held++
			t.Built = rbstate.TrackSig{Rules: previousOffsetRules}
		} else if c.fill != nil || c.written != nil || t.Built.Rules != 0 {
			t.Built = rbstate.TrackSig{Rules: rbstate.Rules}
		}
		w.rulesLeft--
		return nil
	}, func(int) error { return nil })
	if err != nil {
		return err
	}
	w.res.Applied += reset
	w.st.done("rules", "%d rows filled under other rules or stale export given their import stub back, %d kept as the deck's (%d ambiguous, write-back deferred), %d left", reset, kept, held, w.rulesLeft)
	return nil
}
