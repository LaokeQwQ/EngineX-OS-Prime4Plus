package webui

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// tgDuringScan runs fn once, from the backfill scan's own waiting (or a job's), the first time at least libs libraries
// have been read. The waits are made to look at the decks at every step, so fn lands where the scan is.
func tgDuringScan(f *tgFix, libs int, fn func()) {
	q := f.s.trackGainQ
	orig := q.busy
	q.holdPoll = time.Nanosecond
	var once sync.Once
	q.busy = func(bulk bool) (bool, string) {
		q.mu.Lock()
		read := q.bf.libs
		q.mu.Unlock()
		if read >= libs {
			once.Do(fn)
		}
		return orig(bulk)
	}
}

func tgSidecar(t *testing.T, uuid string) []byte {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(analyzer.LoudnessDir, uuid+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Review of #504, case (a): copy B of a library is listed when the scan starts and pulled before its turn. Its rows
// cannot be read any more, so nothing is dropped: the reading of a track only copy B has stays.
func TestTrackGainBackfillKeepsACopyPulledBeforeItsTurn(t *testing.T) {
	f := newTgFix(t, nil)
	tgCopy(t, f.media, "ZCOPY", tgLibUUID, 101) // only this copy has track 101
	tgReading(t, tgLibUUID, 101)
	tgReading(t, tgLibUUID, 99) // not in any copy
	tgDuringScan(f, 0, func() {
		if err := os.RemoveAll(filepath.Join(f.media, "ZCOPY")); err != nil {
			t.Error(err)
		}
	})
	tgRunBackfill(t, f)
	if !tgHas(tgLibUUID, 101) {
		t.Error("the reading of a track of the copy pulled during the scan was dropped")
	}
}

// Case (b): a streamed row is added to the library after the scan read it, and stream-sync records its reading
// (library uuid + track id, as the stream overview pass does). The prune reads the libraries again and keeps it.
func TestTrackGainBackfillKeepsARowAddedAfterTheRead(t *testing.T) {
	f := newTgFix(t, nil)
	tgReading(t, tgLibUUID, 99) // gone from the library: dropped
	mdb := filepath.Join(f.vol, "Engine Library", "Database2", "m.db")
	var added int64
	tgDuringScan(f, 1, func() {
		db, err := sql.Open("sqlite", mdb)
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		res, err := db.Exec(`INSERT INTO Track(path, filename) VALUES('streaming://tidal/777', '777')`)
		if err != nil {
			t.Error(err)
			return
		}
		added, _ = res.LastInsertId() // the next id Engine gives out: 1001
		tgReading(t, tgLibUUID, added)
	})
	tgRunBackfill(t, f)
	if added == 0 || !tgHas(tgLibUUID, added) {
		t.Error("the reading of a streamed row added after the scan read the library was dropped")
	}
	if tgHas(tgLibUUID, 99) {
		t.Error("the reading of a track not in the library stayed")
	}
}

// Case (c): a stick read completely and pulled before the prune: its sidecar is not touched (nor any other this time;
// the next backfill or boot tries again).
func TestTrackGainBackfillTouchesNoSidecarWhenAStickGoesBeforeThePrune(t *testing.T) {
	f := newTgFix(t, nil)
	tgCopy(t, f.media, "ZSTICK", tgOtherUUID, 1, 2, 3)
	tgReading(t, tgOtherUUID, 2)
	tgReading(t, tgOtherUUID, 50) // not on that stick
	tgReading(t, tgLibUUID, 99)
	before := tgSidecar(t, tgOtherUUID)
	tgDuringScan(f, 2, func() { // both libraries read: the stick goes during its own rows
		if err := os.RemoveAll(filepath.Join(f.media, "ZSTICK")); err != nil {
			t.Error(err)
		}
	})
	tgRunBackfill(t, f)
	if got := tgSidecar(t, tgOtherUUID); string(got) != string(before) {
		t.Errorf("the sidecar of the stick pulled before the prune changed:\n%s\nwas:\n%s", got, before)
	}
	if !tgHas(tgLibUUID, 99) {
		t.Error("a prune ran although the libraries changed between the two reads")
	}
}
