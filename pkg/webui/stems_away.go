package webui

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// A list of songs whose Stems a computer makes, while the DJ is away or plays (#576).

// stemsListMark tells the deck's Stems helper that it makes songs of a list: they wait for the computer the DJ chose (stems.ListMark,
// beside the list of the files that are made again).
func stemsListMark() string {
	return filepath.Join(filepath.Dir(stemsAgainPath), filepath.Base(stems.ListMark))
}

// markList puts the mark there while a song of the list is with the deck or still to come. Engine makes one song at a time: when one
// waits for its computer and the DJ has asked for others at the deck, which stand behind it, the list stops waiting until those are
// through (left: how many Engine has in all), and the deck makes its songs itself. The caller holds st.mu.
func (st *stemsManagerState) markList(left int) {
	own := 0
	for _, w := range st.waiting {
		if !w.removing && w.until.IsZero() {
			own++
		}
	}
	if left <= 1 {
		st.yields = false
	} else if left > own && stems.WaitsFor() != nil {
		st.yields = true
	}
	mark, on := stemsListMark(), st.engineToMake() && !st.yields
	if st.marked != nil && *st.marked == on {
		return
	}
	st.marked = &on
	if !on {
		_ = os.Remove(mark)
		return
	}
	_ = os.MkdirAll(filepath.Dir(mark), 0o755)
	if os.WriteFile(mark, []byte(strconv.Itoa(os.Getpid())), 0o644) != nil {
		st.marked = nil // again at the next look
	}
}

// engineToMake: songs of the list are with Engine, or will be; those that computers make without it do not count (stems_computers.go). The caller holds st.mu.
func (st *stemsManagerState) engineToMake() bool {
	now := time.Now()
	return slices.ContainsFunc(st.reqs, func(q stemsRequest) bool {
		return q.Action != stemsActionDelete && (q.onDeck() || q.Status == "pending" && !st.computers.keeps(q, now))
	}) || slices.ContainsFunc(st.waiting, func(w stemsWaiting) bool { return !w.removing && w.until.IsZero() })
}

// stemsAskAgain and stemsAskPause: a request that came just as a song was being loaded ("a deck's state is unknown") has not failed.
// The deck gets it again a moment later, so often that a deck that never says how it is ends it all the same.
const (
	stemsAskAgain = 40
	stemsAskPause = 3 * time.Second
)

// askAgain puts a request back that the deck could not look at. The caller holds st.mu and has called endAgain.
func (q *stemsRequest) askAgain(status, reason string, now time.Time) bool {
	if status != "failed" || reason != "deck_unknown" || q.asked >= stemsAskAgain {
		return false
	}
	q.asked++
	q.Status, q.Reason, q.notBefore = "pending", "", now.Add(stemsAskPause)
	return true
}
