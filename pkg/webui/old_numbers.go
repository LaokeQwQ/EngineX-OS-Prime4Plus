package webui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Two players of an earlier version both counted from 1, so a number below idFirst can be two songs on one deck: its own, and one that the
// other player put on a drive. Engine asks for a row by its number alone, and names the track on the deck only once it has the file
// (measured on 5.4.0: nothing on the deck changes while the first answer is out). So the UI says at the press which row it is, and a load
// waits for that, but only when a library here has another song under the number (settleRow).
//
// Engine keeps the file of a stream under its number too, and plays it for every row with that number without asking again. So a row of
// this player's in such a clash gets a number of its own: Engine takes the number from the track info and writes it to the row it loads.

const toldSoon = 300 * time.Millisecond // a row told this long before a load began is that load's

// Tests shorten these.
var (
	toldWait = time.Second     // the longest a load waits for the UI to say its row
	toldLate = 5 * time.Second // a row told earlier than this is no load's any more; a refused one, when Engine has not asked for that long
)

type toldRow struct {
	row     providers.Track
	at      time.Time
	refused bool // a load of it was refused: Engine asks for it again, without a press, and `at` is when it did last
}

// loadRows are the rows the UI said a load is of, by their number.
type loadRows struct {
	ui      atomic.Bool // the UI pack is there to tell
	mu      sync.Mutex
	told    map[int64]toldRow        // not taken by a load yet
	waiting map[int64][]chan toldRow // loads, the first one first: two decks can ask for one number at once
	kept    map[int64]time.Time      // when a load of this player's row had to keep the old number
}

// tell notes the row that a deck loads.
func (l *loadRows) tell(id int64, row providers.Track) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := toldRow{row: row, at: time.Now()}
	if q := l.waiting[id]; len(q) > 0 {
		l.waiting[id] = q[1:]
		q[0] <- v
		return
	}
	l.note(id, v)
}

// note keeps a row for the load that asks for it next. Caller holds l.mu.
func (l *loadRows) note(id int64, v toldRow) {
	if l.told == nil {
		l.told = map[int64]toldRow{}
	}
	for n, old := range l.told {
		if time.Since(old.at) > toldLate {
			delete(l.told, n)
		}
	}
	l.told[id] = v
}

// take is the row that a load of the number which begins now is of; false when the UI does not say.
func (l *loadRows) take(ctx context.Context, id int64) (toldRow, bool) {
	if !l.ui.Load() {
		return toldRow{}, false
	}
	now := time.Now()
	l.mu.Lock()
	last, told := l.told[id]
	told = told && now.Sub(last.at) <= toldLate
	delete(l.told, id)
	if told && !last.refused && now.Sub(last.at) <= toldSoon {
		l.mu.Unlock()
		return last, true
	}
	next := make(chan toldRow, 1)
	if l.waiting == nil {
		l.waiting = map[int64][]chan toldRow{}
	}
	l.waiting[id] = append(l.waiting[id], next)
	l.mu.Unlock()
	wait := toldWait
	if told && last.refused { // most likely that load again: no press, so no news
		wait = min(wait, toldSoon)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case v := <-next:
		return v, true
	case <-timer.C:
	case <-ctx.Done():
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.waiting[id] = slices.DeleteFunc(l.waiting[id], func(c chan toldRow) bool { return c == next })
	if len(l.waiting[id]) == 0 {
		delete(l.waiting, id)
	}
	select {
	case v := <-next: // told in this very moment
		return v, true
	default:
		return last, told
	}
}

// twinLoad settles the load of an old number of this player's that is another song in a library here: whether it is of this player's own
// row, as the UI said it, and the number to give Engine for it. Without a word from the UI the row is this player's when it has listed the
// song itself since its start. start: the load begins with this request. The later ones have the new number, or belong to a refused load,
// but for a load that had to keep its old number.
func (g *tidalGateway) twinLoad(ctx context.Context, id int64, ref trackRef, listed, start bool) (int64, bool) {
	l := &g.loadRows
	if !start {
		l.mu.Lock()
		defer l.mu.Unlock()
		last := l.told[id]
		refused := last.refused && time.Since(last.at) <= toldLate
		if refused {
			last.at = time.Now()
			l.told[id] = last
		}
		return id, time.Since(l.kept[id]) <= toldLate || listed && !refused
	}
	v, told := l.take(ctx, id)
	if told && !sameRow(ref.track, v.row) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, newer := l.told[id]; !newer {
			v.refused, v.at = true, time.Now()
			l.note(id, v)
		}
		return id, false
	}
	if !told && !listed {
		return id, false
	}
	n := g.newNumber(id)
	if n == id {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.kept == nil {
			l.kept = map[int64]time.Time{}
		}
		l.kept[id] = time.Now()
	}
	return n, true
}

// sameRow reports whether the row that the UI told is of the track: by its title, or, when the DJ edited that, by an artist and the length,
// or by the very same length alone (sameLength).
// alike is not enough here: another song of the same artist must not get this one's number.
func sameRow(t, row providers.Track) bool {
	if deemixclient.SearchTitle(t.Title) == deemixclient.SearchTitle(row.Title) || sameLength(t, row) {
		return true
	}
	off := t.DurationMS - row.DurationMS
	return alike(t, row) && (t.DurationMS <= 0 || row.DurationMS <= 0 || max(off, -off) <= officialRowToleranceMS)
}

// newNumber gives the gateway's song under an old number one from idFirst up, or the old one when none can be given out now. The old one
// stays the song's too, for the rows that still have it.
func (g *tidalGateway) newNumber(id int64) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	ref, ok := g.tracks[id]
	if !ok { // dropped this moment
		return id
	}
	n := g.ids[refKey(ref)]
	if _, there := g.tracks[n]; n < idFirst || !there {
		if n = g.nextID(); n < idFirst {
			return id
		}
		g.ids[refKey(ref)], g.tracks[n] = n, ref
		g.journal.track(n)
		log.Printf("stream-sync: track=%d is another song in a library here; this player's song is track=%d from now on", id, n)
	}
	g.seq++
	g.trackSeen[n] = g.seq
	g.scheduleSave()
	return n
}

// handleLoadRow takes the row that a deck loads from the UI: POST /v1/enginex/load-row?uri=&title=&artist=&length=
func (g *tidalGateway) handleLoadRow(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, ok := gatewayTrackID(q.Get("uri"))
	title, artist := strings.TrimSpace(q.Get("title")), strings.TrimSpace(q.Get("artist"))
	if !ok || title == "" || len(title) > 1024 || len(artist) > 1024 || !utf8.ValidString(title+artist) {
		fail(w, http.StatusBadRequest, errors.New("a streaming row's uri and title are required"))
		return
	}
	g.loadRows.ui.Store(true)
	g.loadRows.tell(id, providers.Track{Title: title, Artist: artist, DurationMS: rowLengthMS(q.Get("length"))})
	w.WriteHeader(http.StatusNoContent)
}
