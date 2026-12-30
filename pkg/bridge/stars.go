package bridge

import (
	"log"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// The way back (discussion 567): stars the DJ gave on the unit go into the stick's libraries with the cues (writeback.go). rbstate.Track.Rating is
// the export's number as the row was last written from it, or as the last pass wrote it back.

// deckStars is the number of stars of a row whose rating is Engine's, and whether it is the DJ's to write back. base is the export's number, -1
// when nobody knows it (a library that was taken over): then nothing is. A rating of 1 to 5 is the bare number an earlier version wrote (showStars).
func deckStars(rating, base int) (stars int, edited bool) {
	if base < 0 || rating == base || rating == enginedb.EngineRating(base) || rating >= 1 && rating <= 5 {
		return base, false
	}
	stars = min(max((rating+10)/20, 0), 5)
	return stars, stars != base
}

// starChanges names the libraries that get the row's stars: those that say something else, when the DJ changed them. When they did not, only a
// library that already got their stars gets the old ones again: the DJ took the change back before it had reached every library.
func starChanges(row dbCandidate, refs map[rbstate.LibraryKind]rekordbox.Track) map[rbstate.LibraryKind]bool {
	out := map[rbstate.LibraryKind]bool{}
	for _, ref := range row.track.Refs {
		tr, ok := refs[ref.Kind]
		if !ok || tr.ID != ref.ID || row.track.Rating < 0 || tr.Rating == row.stars {
			continue
		}
		if row.starsEdit || row.track.WriteBackPending != 0 && ref.PartialStars && ref.RecordHash != "" && ref.RecordHash == tr.RecordHash {
			out[ref.Kind] = true
		}
	}
	return out
}

// rowBehind reports a row that does not have the export's fields. The stars are compared by themselves: write-back changes them in the export and
// not the row's hash, so when rekordbox then writes its old number again the hash is the one of before, and the stars are not.
func rowBehind(t *rbstate.Track, vt *ViewTrack) bool {
	return t.Row != vt.Hash || t.Rating != vt.Track.Rating
}

// showStars gives the songs of an earlier import their stars (discussion 567). Until 5.4.0.5 r9 the import wrote rekordbox's number of stars,
// 1 to 5, and Engine counts 20 for each (enginedb.EngineRating), so it showed none. Engine keeps such a number as it is, through loads and
// plays (tried in the real 5.4.0 Engine), and writes multiples of 20 itself: 1 to 5 is never the DJ's, and a 0 always is. The rows keep the time
// of their last edit, which write-back and Engine DJ on a computer go by.
//
// It is optional work with the window's time for that, and the clock is asked before every row: thousands of them on a slow stick take longer than an
// insert may. What is left is done at the next one. The history has a copy of the songs it names; those are few, and dbhealer does them.
func (w *window) showStars() error {
	ids, err := w.lib.TracksWithBareStars(w.ctx)
	if err != nil || len(ids) == 0 {
		return err
	}
	n, err := w.inBatches(len(ids), applyBatch, func(int) bool { return w.st.more(applyReserve) }, func(b *enginedb.Batch, i int) error {
		return b.ShowStars(w.ctx, ids[i])
	}, func(int) error { return nil })
	if err != nil {
		return err
	}
	w.res.Updated += n
	log.Printf("rb-bridge: %d of %d songs show the stars of rekordbox now", n, len(ids))
	return nil
}
