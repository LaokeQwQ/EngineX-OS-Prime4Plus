package webui

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// #549: a track that is recalculated keeps its old Stems until the new ones are there.
//
// Engine deletes a track's Stems first and then only puts the track into its queue. A request counted as done at that moment, so
// with a whole library checked every old file was gone within minutes while the new ones took hours, and a unit that was switched
// off in between had lost the Stems of every track that still waited. Now
//   - the deck gets the next track only when Engine has at most one left to make (stemsDeckNext, ?left=);
//   - the file of that track is named in stemsAgainPath, and the hook moves it to <library>/.enginex/stems-old when Engine deletes
//     it (tools/ui-mod/stems_home.h). It goes for good when the new one is finished;
//   - an old file whose new one never came goes back: here while the unit runs, in the hook when the unit starts or a drive comes in.

// stemsAgainPath is SC_STEMS_AGAIN of the hook: the file that is made again, under every name its library has, a line each.
var stemsAgainPath = "/run/enginex/stems-again"

// stemsOldDir holds the old Stems that wait, relative to the library's folder; one from the folder of our own (stems.OursDir) has
// stemsOldOurs behind its name.
const (
	stemsOldDir  = stems.OldDir
	stemsOldOurs = stems.OldOurs
)

// stemsWaiting is a Recalculate, or the making of a song's first Stems, that the deck has taken, for as long as the new Stems may still
// be in Engine's queue.
type stemsWaiting struct {
	id, lib, name string
	paths         []string  // the file under every name its library has
	removing      bool      // the deck has it: Engine is to delete the file now
	first         bool      // there were none before: nothing waits, only the end is looked for
	began         time.Time // the deck gave it to Engine
	until         time.Time // it failed, or the deck never answered: a removal that comes late still counts as one of a Recalculate until then
}

const stemsLateRemoval = 2 * time.Minute

// beginAgain notes the Recalculate that the deck takes now; a Delete of the same file ends one that was waiting. The caller holds st.mu.
func (st *stemsManagerState) beginAgain(q stemsRequest) {
	if q.Pin != nil && stems.IsSafeStemFilename(q.outputName) {
		st.waiting = slices.DeleteFunc(st.waiting, func(w stemsWaiting) bool { return w.lib == q.Pin.LibraryRoot && w.name == q.outputName })
		if q.Action == stemsActionRecalc {
			w := stemsWaiting{id: q.ID, lib: q.Pin.LibraryRoot, name: q.outputName, removing: true}
			for _, root := range append([]string{w.lib}, stemsPlaceRoots(q.Pin.Places)...) {
				if f := filepath.Join(root, "Stems", w.name); !slices.Contains(w.paths, f) {
					w.paths = append(w.paths, f)
				}
			}
			st.waiting = append(st.waiting, w)
		}
		if q.Action == stemsActionRender {
			st.waiting = append(st.waiting, stemsWaiting{id: q.ID, lib: q.Pin.LibraryRoot, name: q.outputName, removing: true, first: true})
		}
	}
	st.nameAgain(time.Now())
}

func stemsPlaceRoots(places []stemsPlace) (out []string) {
	for _, p := range places {
		out = append(out, p.Root)
	}
	return out
}

// endAgain notes how a request ended. One that failed has no new Stems coming: its old ones, returned here, go back at once, and
// should Engine delete them only now, they wait and come back too. The caller holds st.mu.
func (st *stemsManagerState) endAgain(id string, done bool, now time.Time) []stemsWaiting {
	var back []stemsWaiting
	if !done { // no first Stems are coming, and there are no old ones
		st.waiting = slices.DeleteFunc(st.waiting, func(w stemsWaiting) bool { return w.id == id && w.first })
	}
	for i := range st.waiting {
		if w := &st.waiting[i]; w.id == id && w.removing {
			w.removing, w.began = false, now
			if !done {
				w.until = now.Add(stemsLateRemoval)
				back = append(back, *w)
			}
		}
	}
	st.nameAgain(now)
	return back
}

// nameAgain writes the files that the hook keeps when Engine deletes them. Without the list Engine deletes them for good, as it
// always did. The caller holds st.mu.
func (st *stemsManagerState) nameAgain(now time.Time) {
	var b strings.Builder
	for _, w := range st.waiting {
		if w.removing || now.Before(w.until) {
			for _, f := range w.paths {
				b.WriteString(f + "\n")
			}
		}
	}
	dir, name := filepath.Split(stemsAgainPath)
	if b.Len() == 0 || os.MkdirAll(dir, 0o755) != nil || writeAtomic(filepath.Clean(dir), name, []byte(b.String())) != nil {
		os.Remove(stemsAgainPath)
	}
}

// stemsLeft reads how many tracks the deck says Engine still has to make Stems of; -1 when it does not say.
func stemsLeft(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("left"))
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// settleWaiting ends the requests that Engine is through with: all but the newest `left` (its queue goes in order, and what else is
// in it only makes that number larger). With an empty queue nothing waits at all: then a late removal is looked for, and every
// library is looked through, once after a start and again whenever other drives are there.
func (s *Server) settleWaiting(left int, now time.Time) {
	st := &s.stemsMgr
	if left < 0 {
		return
	}
	var over, keep []stemsWaiting
	st.mu.Lock()
	queued, late := 0, st.sweptMounts == nil // a list that an earlier run of the service left behind counts no more
	for _, w := range st.waiting {
		if !w.removing && w.until.IsZero() {
			queued++
		}
	}
	for _, w := range st.waiting {
		switch {
		case w.removing:
			keep = append(keep, w)
		case w.until.IsZero():
			if queued > left {
				over = append(over, w)
			} else {
				keep = append(keep, w)
			}
			queued--
		default:
			if left == 0 {
				over = append(over, w)
			}
			// Too late for a removal to count as one of this Recalculate. While Engine has other tracks to make nobody has looked for
			// one that came in time: it stays until the queue is empty.
			if now.Before(w.until) {
				keep = append(keep, w)
			} else if late = true; left > 0 {
				keep = append(keep, w)
			}
		}
	}
	st.waiting = keep
	if late {
		st.nameAgain(now)
	}
	st.mu.Unlock()
	for _, w := range over {
		back := settleOldStems(w.lib, w.name)
		if back {
			st.correct(w.id, "failed", stemsWhyNotMade)
		} else if w.first {
			st.endFirst(w)
		}
		if w.until.IsZero() {
			st.songEnded(w, !back && stemsThere(w.lib, w.name), now) // the old ones in their place again are not new ones
		}
	}
	if left > 0 {
		return
	}
	mounts := strings.Join(slices.Sorted(maps.Keys(mountDevices())), "\n")
	st.mu.Lock()
	seen := st.sweptMounts != nil && *st.sweptMounts == mounts
	st.sweptMounts = &mounts
	st.mu.Unlock()
	if seen {
		return
	}
	for _, lib := range s.stemsLibraries() {
		if lib.ReadOnly {
			continue
		}
		sweepStemsParts(lib.LibRoot, func(p string) bool {
			st.mu.Lock()
			defer st.mu.Unlock()
			return st.computers.parts[p]
		})
		files, _ := os.ReadDir(filepath.Join(lib.LibRoot, filepath.FromSlash(stemsOldDir)))
		for _, f := range files {
			settleOldStems(lib.LibRoot, strings.TrimSuffix(f.Name(), stemsOldOurs))
		}
	}
}

// endFirst says how the making of a song's first Stems ended: Engine is through with it, so they are there or will not come (Engine
// could not read the song, found no room, or somebody stopped it). There are no old ones to put back.
func (st *stemsManagerState) endFirst(w stemsWaiting) {
	status, why := "failed", stemsWhyNoneMade
	if stemsThere(w.lib, w.name) {
		status, why = "done", stemsWhyMade
	} else if _, err := os.Stat(w.lib); err != nil {
		why = stemsWhyDriveGone
	}
	st.correct(w.id, status, why)
}

// correct changes how a request ended that counted as done when Engine took it, now that Engine is through with it.
func (st *stemsManagerState) correct(id, status, why string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.reqs {
		if st.reqs[i].ID == id && st.reqs[i].Status == "done" {
			st.reqs[i].Status, st.reqs[i].Reason = status, why
		}
	}
}

// stemsThere reports whether a library has this Stems file, in either place.
func stemsThere(lib, name string) bool {
	for _, ours := range []bool{false, true} {
		dir := stems.Dir(lib, ours)
		if stems.VerifyStemsDir(lib, dir) != nil {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, name)); err == nil && !emptyStems(fi) {
			return true
		}
	}
	return false
}

// emptyStems: an empty file is what a unit that was switched off while it wrote leaves on a FAT drive. It counts as none.
func emptyStems(fi os.FileInfo) bool { return fi.Mode().IsRegular() && fi.Size() == 0 }

// settleOldStems ends the wait of one file: gone when the new Stems are there, back in its place (true) when they are not.
func settleOldStems(lib, name string) (back bool) {
	dir := filepath.Join(lib, filepath.FromSlash(stemsOldDir))
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || !stems.IsSafeStemFilename(name) {
		return false
	}
	made := stemsThere(lib, name)
	for _, ours := range []bool{false, true} { // an empty one would stand in the way of the old
		if p := filepath.Join(stems.Dir(lib, ours), name); stems.VerifyStemsDir(lib, filepath.Dir(p)) == nil {
			if fi, err := os.Lstat(p); err == nil && emptyStems(fi) {
				os.Remove(p)
			}
		}
	}
	for _, ours := range []bool{false, true} {
		old := filepath.Join(dir, name)
		if ours {
			old += stemsOldOurs
		}
		if fi, err := os.Lstat(old); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		home := stems.Dir(lib, ours)
		if made {
			os.Remove(old)
		} else if err := os.MkdirAll(home, 0o755); err == nil && stems.VerifyStemsDir(lib, home) == nil {
			// Engine may finish the new ones at this very moment: they are never replaced, and never hidden by old ones in the other folder.
			made = renameDropNoReplace(old, filepath.Join(home, name)) == nil
			back = made
			if _, err := os.Lstat(filepath.Join(stems.Dir(lib, !ours), name)); made && err == nil {
				os.Remove(filepath.Join(home, name))
				back = false
			}
		}
	}
	return back
}
