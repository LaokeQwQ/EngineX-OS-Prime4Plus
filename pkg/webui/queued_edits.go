package webui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// The library edits that wait until Engine has let go of a drive (enginedb/pending.go). They are written at the Eject, and what is left
// at the drive's next insertion. For the Library page (#505): how many of which kind, why they were left, and a way to throw them away.

// queueUnreadable is the page's reason for a queue file that is damaged. Nothing in it can be applied.
const queueUnreadable = "unreadable"

type queuedEdits struct {
	Total int `json:"total"`
	enginedb.PendingCounts
	Applied int    `json:"applied,omitempty"` // by the last insertion
	Why     string `json:"why,omitempty"`     // why that one left these
}

// queueSeen is a queue file as it was read last. The drive list is asked for often and a large queue
// is half a megabyte on a card that plays: it is read again only when it is another file.
type queueSeen struct {
	mount string
	size  int64
	mod   time.Time
	edits queuedEdits
}

var (
	queueMu    sync.Mutex
	queueFiles = map[string]queueSeen{}
)

// queueRoots are the folders with an "Engine Library" of this drive. The deck's own storage has
// Engine's internal library beside the one other decks see.
func queueRoots(d dropDrive) []string {
	roots := []string{d.Path}
	if d.Kind == "internal" {
		roots = append(roots, filepath.Join(d.Path, "AppDataUser", "AIR Music Technology", "Engine"))
	}
	return roots
}

func readQueue(root, mount string) (queuedEdits, bool) {
	path := filepath.Join(root, "Engine Library", "Database2", enginedb.PendingFile)
	st, err := os.Lstat(path)
	queueMu.Lock()
	defer queueMu.Unlock()
	if err != nil || !st.Mode().IsRegular() {
		delete(queueFiles, path)
		return queuedEdits{}, false
	}
	if c, ok := queueFiles[path]; ok && c.mount == mount && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.edits, true
	}
	var q queuedEdits
	counts, note, err := enginedb.ReadPendingState(root)
	if err != nil {
		q.Why = queueUnreadable
	} else {
		q.PendingCounts, q.Total = counts, counts.Total()
		if note != nil {
			q.Why, q.Applied = note.Why, note.Applied
		}
	}
	queueFiles[path] = queueSeen{mount, st.Size(), st.ModTime(), q}
	return q, true
}

// driveQueue is what waits for the drive, nil when nothing does.
func driveQueue(d dropDrive) *queuedEdits {
	var sum *queuedEdits
	for _, root := range queueRoots(d) {
		q, ok := readQueue(root, d.Mount)
		switch {
		case !ok || q.Total == 0 && q.Why == "":
		case sum == nil:
			sum = &q
		default:
			sum.Total += q.Total
			sum.Applied += q.Applied
			sum.Relocate += q.Relocate
			sum.HotCues += q.HotCues
			sum.TrackMetadata += q.TrackMetadata
			sum.BeatGrids += q.BeatGrids
			sum.Traktor += q.Traktor
			sum.Serato += q.Serato
			if sum.Why == "" {
				sum.Why = q.Why
			}
		}
	}
	return sum
}

// queueDiscard answers POST /api/library/queue/discard?drive=<name>: the waiting edits of the drive are
// thrown away. The library is not touched; {discarded: how many}.
func (s *Server) queueDiscard(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("drive"))
	mount := queryMount(q)
	for _, d := range s.dropDrives() {
		if name == "" || d.Name != name {
			continue
		}
		ctx, err := s.guardMount(r.Context(), d.Path, mount)
		if err != nil {
			refuseChangedDrive(w)
			return
		}
		n := 0
		for _, root := range queueRoots(d) {
			if !enginedb.HasPending(root) {
				continue
			}
			counts, err := enginedb.DiscardPending(ctx, root)
			if err != nil {
				code := http.StatusConflict
				if isReadOnlyFSError(err) {
					code = http.StatusForbidden
				}
				fail(w, code, err)
				return
			}
			n += counts.Total()
		}
		log.Printf("stream-sync: %d queued library edits of a drive discarded from the Web Console", n)
		respond(w, map[string]int{"discarded": n})
		return
	}
	if mount != nil {
		refuseChangedDrive(w)
		return
	}
	fail(w, http.StatusNotFound, errors.New("drive not found"))
}

const (
	// saveQueuedTime is how long an Eject waits for the edits that go into the library. The mount hook waits a little longer (SAVE_EDITS_MS).
	saveQueuedTime = 3 * time.Second
	// saveQueuedRelease is how much of it Engine gets to close the library: it asks for the unmount when some of its threads still have it open.
	saveQueuedRelease = 800 * time.Millisecond
)

// saveQueued answers POST /v1/enginex/library/save-queued?drive=<name>, which the mount hook asks for at an Eject, between Engine's
// release of the library and the unmount (tools/edisksd-hook: save_waiting_edits). A genre typed on the unit used to wait for the next
// insertion into a unit, and Engine DJ on a computer showed the old one until then (#606). 200: what was written and what is left;
// 400: nothing could be written, for a library that Engine keeps open too: the unmount is refused then, and Engine's next try asks again.
func (s *Server) saveQueued(w http.ResponseWriter, r *http.Request) {
	if !writeBackFromDeck(r) {
		fail(w, http.StatusForbidden, errors.New("only the unit itself may ask for this"))
		return
	}
	root, err := validateDrive(s.mediaRoot(), r.URL.Query().Get("drive"))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	guarded, err := s.guardMount(r.Context(), root, queryMount(r.URL.Query()))
	if err != nil {
		refuseChangedDrive(w)
		return
	}
	ctx, cancel := context.WithTimeout(guarded, saveQueuedTime)
	defer cancel()
	asked := time.Now()
	res, err := enginedb.ApplyPendingEdits(ctx, root)
	for errors.Is(err, enginedb.ErrLibraryInUse) && time.Since(asked) < saveQueuedRelease && ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
		res, err = enginedb.ApplyPendingEdits(ctx, root)
	}
	if errors.Is(err, errDriveChanged) {
		refuseChangedDrive(w)
		return
	}
	if left := res.Left.Total(); left > 0 && !errors.Is(err, enginedb.ErrLibraryInUse) {
		_ = enginedb.NotePending(guarded, root, res.Why, res.Detail) // the page says why they still wait
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	respond(w, map[string]any{"saved": res.Applied, "left": res.Left.Total(), "why": res.Why})
}
