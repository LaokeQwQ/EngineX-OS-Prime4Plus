package webui

import (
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

// The library edits that wait for a drive's next insertion (enginedb/pending.go), for the Library
// page (#505): how many of which kind, why the last insertion left them, and a way to throw them away.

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

func readQueue(root string) (queuedEdits, bool) {
	path := filepath.Join(root, "Engine Library", "Database2", enginedb.PendingFile)
	st, err := os.Lstat(path)
	queueMu.Lock()
	defer queueMu.Unlock()
	if err != nil || !st.Mode().IsRegular() {
		delete(queueFiles, path)
		return queuedEdits{}, false
	}
	if c, ok := queueFiles[path]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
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
	queueFiles[path] = queueSeen{st.Size(), st.ModTime(), q}
	return q, true
}

// driveQueue is what waits for the drive, nil when nothing does.
func driveQueue(d dropDrive) *queuedEdits {
	var sum *queuedEdits
	for _, root := range queueRoots(d) {
		q, ok := readQueue(root)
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
	name := strings.TrimSpace(r.URL.Query().Get("drive"))
	for _, d := range s.dropDrives() {
		if name == "" || d.Name != name {
			continue
		}
		n := 0
		for _, root := range queueRoots(d) {
			if !enginedb.HasPending(root) {
				continue
			}
			counts, err := enginedb.DiscardPending(r.Context(), root)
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
	fail(w, http.StatusNotFound, errors.New("drive not found"))
}
