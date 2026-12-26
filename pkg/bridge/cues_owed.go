package bridge

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// A row whose cues are owed.
//
// Engine read the row before rekordbox's data was in it: the stick was slower than the load can wait. OfflineAnalyzer
// then gets rekordbox's grid and waveforms (pkg/webui/rekordbox_file.go), but an analysis carries no cues. Engine keeps
// the track without rekordbox's hot cues and loops, and stores it like that, also over a row another read has filled
// meanwhile. The DJ deleted none of them.
//
// So the row is marked when that analysis is given out: an empty file named by Track.id in the deck's stage, "owed"
// beside filled.jsonl, a line in cuesOwedName on the stick, and at the next write-back pass CuesOwed in its snapshot.
//   - Write-back leaves the cues of a marked row alone: what is missing in it was never there.
//   - The next insert gives the row its import stub back, and the next load fills it whole. A row the DJ worked on
//     meanwhile stays as it is.
const cuesOwedDir = "owed"

func cuesOwedPath(uuid string) string {
	root, err := rbstate.StageRoot()
	if err != nil || !validStageUUID(uuid) {
		return ""
	}
	return filepath.Join(root, uuid, cuesOwedDir)
}

// NoteCuesOwed marks the row id of the library uuid.
func NoteCuesOwed(uuid string, id int64) error {
	dir := cuesOwedPath(uuid)
	if dir == "" || id <= 0 {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, strconv.FormatInt(id, 10)), nil, 0o600)
}

// cuesOwed is the marked rows of the library uuid on this deck.
func cuesOwed(uuid string) map[int64]bool {
	dir := cuesOwedPath(uuid)
	if dir == "" {
		return nil
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	ids := make(map[int64]bool, len(files))
	for _, f := range files {
		if id, err := strconv.ParseInt(f.Name(), 10, 64); err == nil && id > 0 {
			ids[id] = true
		}
	}
	return ids
}

// cuesOwedName is the same mark on the stick, beside m.db: "<library uuid> <Track.id>" lines. It is written before Engine can
// store the row there, so a stick that is pulled before the next pass still tells the next deck.
const cuesOwedName = ".rb-cues-owed"

// NoteCuesOwedOn marks the row id of the library uuid on this deck and on the stick. One of the two is enough.
func NoteCuesOwedOn(mount, uuid string, id int64) error {
	local := NoteCuesOwed(uuid, id)
	if errors.Is(local, os.ErrInvalid) {
		return local
	}
	f, err := os.OpenFile(filepath.Join(mount, "Engine Library", "Database2", cuesOwedName), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err == nil {
		_, err = fmt.Fprintf(f, "%s %d\n", uuid, id)
		if serr := f.Sync(); err == nil {
			err = serr
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil && local != nil {
		return errors.Join(local, err)
	}
	return nil
}

// cuesOwedOn is the marked rows of the library uuid in dir (Database2), by this deck's marks and the stick's.
func cuesOwedOn(dir, uuid string) map[int64]bool {
	ids := cuesOwed(uuid)
	b, err := os.ReadFile(filepath.Join(dir, cuesOwedName))
	if err != nil {
		return ids
	}
	for line := range strings.Lines(string(b)) {
		u, n, _ := strings.Cut(strings.TrimSpace(line), " ")
		if id, err := strconv.ParseInt(n, 10, 64); err == nil && id > 0 && u == uuid {
			if ids == nil {
				ids = map[int64]bool{}
			}
			ids[id] = true
		}
	}
	return ids
}

func dropCuesOwed(uuid string, ids []int64) {
	if dir := cuesOwedPath(uuid); dir != "" {
		for _, id := range ids {
			_ = os.Remove(filepath.Join(dir, strconv.FormatInt(id, 10)))
		}
		_ = os.Remove(dir) // when it is empty
	}
}

// snapshotOwesCues: another deck marked rows of this stick, and no window has looked at them since.
func snapshotOwesCues(snap *rbstate.Snapshot) bool {
	for _, t := range snap.Tracks {
		if t != nil && t.CuesOwed && !t.CuesKept {
			return true
		}
	}
	return false
}

// settleOwedAtMount is the insert of a stick whose exports are unchanged and which owes rows their cues or their stars: it looks
// at those rows alone. The full window, which reads the exports again, takes some seconds on a deck for 6,000 tracks.
func settleOwedAtMount(ctx context.Context, mount, dir string, o MountOptions, st *steps, res *MountResult) error {
	w := &window{ctx: ctx, mount: mount, dir: dir, st: st, o: o, res: res, owedOnly: true}
	defer w.close()
	err := w.open()
	if err != nil || w.lib == nil {
		return err
	}
	if h := &w.snap.Header; h.BrowseStamp == "" && rbstate.BrowseIndexMatches(dir, *h) {
		h.BrowseAt, h.BrowseStamp = h.Applied, h.Stamp // the list the browse hook reads stays right
	}
	if err = w.settleOwedCues(); err == nil {
		err = w.showStars()
	}
	if err == nil {
		err = w.saveIfChanged()
	}
	st.done("owed cues", "%d rows looked at again", res.Applied)
	return err
}

// settleOwedCues gives the marked rows their import stub back, so that the next load fills them whole. The window comes
// before Engine sees the drive: no copy of the row without its cues is loaded any more.
func (w *window) settleOwedCues() error {
	marks := cuesOwedOn(w.dir, w.lib.UUID())
	settled := map[int64]bool{}
	var owed []*rbstate.Track
	for _, t := range w.snap.Tracks {
		if t != nil && !t.Native && t.EngineID != 0 && (marks[t.EngineID] || t.CuesOwed && !t.CuesKept) {
			owed = append(owed, t)
			delete(marks, t.EngineID)
		}
	}
	for id := range marks { // of rows that are gone, or not the bridge's
		dropCuesOwed(w.lib.UUID(), []int64{id})
	}
	w.owedLeft = len(owed)
	if w.left && len(owed) > 0 {
		return nil
	}
	// The stick keeps the marks of the rows this window does not get to.
	defer func() {
		var lines []byte
		for _, t := range owed {
			if !settled[t.EngineID] {
				lines = fmt.Appendf(lines, "%s %d\n", w.lib.UUID(), t.EngineID)
			}
		}
		if name := filepath.Join(w.dir, cuesOwedName); len(lines) == 0 {
			_ = os.Remove(name)
		} else {
			_ = os.WriteFile(name, lines, 0o644)
		}
	}()
	if len(owed) == 0 {
		return nil
	}
	slices.SortFunc(owed, func(a, b *rbstate.Track) int { return cmp.Compare(a.EngineID, b.EngineID) })
	fills := readFilledRules(w.lib.UUID())
	reset, kept := 0, 0
	var done []int64
	_, err := w.inBatches(len(owed), applyBatch, func(int) bool { return w.st.more(applyReserve) }, func(b *enginedb.Batch, i int) error {
		t := owed[i]
		row, ok, err := b.ImportRow(w.ctx, t.EngineID)
		if err != nil {
			return err
		}
		fill, filled := fills[t.Key]
		switch {
		case !ok || row.Untouched: // gone, or Engine never stored it
			t.CuesOwed, t.CuesKept = false, false
		case filled && fill.ID == t.EngineID && bridgeWroteRow(rulesCandidate{t: t, fill: &fill}, row): // filled, and whole
			t.CuesOwed, t.CuesKept = false, false
		default:
			locked, err := b.ImportGridLocked(w.ctx, t.EngineID)
			if err != nil {
				return err
			}
			if locked || !row.LeftWithoutCues() {
				t.CuesOwed, t.CuesKept = true, true // the DJ's work on it stays, and write-back goes on leaving its cues alone
				kept++
				break
			}
			if err = b.ResetToImportStub(w.ctx, t.EngineID, t.FastCues, t.FastLoops, t.FastActive); err != nil {
				return err
			}
			edit, digest, err := b.Synced(w.ctx, t.EngineID)
			if err != nil {
				return err
			}
			// Tags write-back has not taken yet stay to be read.
			if row.LastEditTime != t.Edit && !bytes.Equal(t.MetaDigest, enginedb.MetadataDigest(row.Genre, row.Comment, row.Label)) {
				digest = nil
			}
			t.Edit, t.Synced = edit, digest
			t.SyncedColorTag, t.SyncedHotColors, t.SyncedLoopColors = nil, nil, nil
			if r, ok := w.index[t.Key]; ok {
				r.Edit = edit
				w.index[t.Key] = r
			}
			t.Perf, t.Written, t.Built = rbstate.PerfNone, nil, rbstate.TrackSig{Rules: rbstate.Rules}
			t.CuesOwed, t.CuesKept = false, false
			reset++
		}
		done = append(done, t.EngineID)
		w.owedLeft--
		return nil
	}, func(int) error {
		dropCuesOwed(w.lib.UUID(), done)
		for _, id := range done {
			settled[id] = true
		}
		done = done[:0]
		return nil
	})
	if err != nil {
		return err
	}
	w.res.Applied += reset
	log.Printf("rb-bridge: %d rows that Engine stored without rekordbox's cues are filled again at the next load, %d kept as the deck's, %d left", reset, kept, w.owedLeft)
	return nil
}
