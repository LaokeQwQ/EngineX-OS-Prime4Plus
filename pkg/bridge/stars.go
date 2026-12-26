package bridge

import (
	"log"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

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
