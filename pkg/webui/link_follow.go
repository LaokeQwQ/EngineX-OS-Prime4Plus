package webui

// SYNC on a deck of ours while a CDJ is MASTER on Pro DJ Link (#579). Engine keeps its own decks and those of our other units together, of a CDJ
// it knows nothing: the deck that leads in Engine went on at its own tempo. While that deck has SYNC on it follows the CDJ instead, and Engine's
// other decks with SYNC on follow it by themselves. The screen tells what its decks do anyway; the answer says at which pitch the deck has
// to play, and now and then where it has to be (scLinkFollow in the UI pack).

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// What SYNC does on a deck, as the screen says it (deckState.SyncTo).
const (
	syncTempo = 1 + iota
	syncBeat
	syncBar
)

// followOrder is what the deck has to do. The last one, when the CDJ is not MASTER any more or SYNC is off, has the CDJ's tempo without what was
// there to bring the beat back.
type followOrder struct {
	Deck  int     `json:"deck"`
	Pitch float64 `json:"pitch"`           // percent, of the song's own tempo
	Leads string  `json:"leads,omitempty"` // who is MASTER, for the header of the deck: "CDJ 1". Absent in the last one
	// Jump identifies a seek; with a new one the deck has to be at PositionMS (Engine's place in the song) at the
	// time At, and goes on from there with the pitch above.
	Jump       int     `json:"jump,omitempty"`
	PositionMS float64 `json:"positionMs,omitempty"`
	At         int64   `json:"at,omitempty"`
}

// linkFollow is under shadowState.mu.
type linkFollow struct {
	deck  int
	f     prolink.Follower
	even  float64 // the pitch that is the CDJ's tempo exactly
	jumps int
	moved time.Time // the last one: for a moment another deck leads, and it is not moved as well
	plays [5]bool   // each deck, by its last report
}

// followLink says what the deck that leads in Engine has to do to stay with a CDJ that is MASTER; nil: nothing, there is none, or SYNC is off.
func (s *Server) followLink(decks []deckState, d *deckState, now time.Time) *followOrder {
	follows := d != nil && d.SyncTo != 0 && d.Playing && !d.Scratch && !d.Loading && !d.SongLoading && d.Master != nil && *d.Master &&
		s.prolinkExport != nil && s.prolinkShareOn.Load()
	var beside prolink.Stand
	if follows {
		beside, follows = s.prolinkExport.Beside(now)
	}
	sh := s.shadow
	sh.mu.Lock()
	defer sh.mu.Unlock()
	l := &sh.follow
	starts := false
	for _, one := range decks {
		if one.Deck > 0 && one.Deck < len(l.plays) {
			starts = starts || d != nil && one.Deck == d.Deck && one.Playing && !l.plays[one.Deck]
			l.plays[one.Deck] = one.Playing
		}
	}
	if !follows {
		was := *l
		l.deck, l.f = 0, prolink.Follower{}
		if d != nil && d.Deck == was.deck && d.Playing { // the CDJ is gone, or SYNC is off, and its tempo stays: not a hair beside it
			return &followOrder{Deck: d.Deck, Pitch: was.even}
		}
		return nil
	}
	if l.deck != d.Deck {
		l.deck, l.f = d.Deck, prolink.Follower{}
	}
	if starts {
		l.f.Start()
	}
	still := now.Sub(l.moved) > time.Second || starts
	pitch, jump := l.f.Step(now, beside, d.SyncTo >= syncBeat && still, d.SyncTo == syncBar)
	l.even = pitch - l.f.Pull()
	o := &followOrder{Deck: d.Deck, Pitch: pitch, Leads: leadsAs(beside.Name, beside.Player)}
	if jump != 0 && !d.Loop { // out of a loop it would not come back
		const maxJumpID = 1<<31 - 1 // the page stores the last applied ID in a signed QML int
		if l.jumps == 0 {
			// Engine can keep the last applied ID across a restart of stream-sync.
			l.jumps = int(uint64(now.UnixMilli()) % maxJumpID)
		}
		l.jumps = l.jumps%maxJumpID + 1
		l.moved = now
		o.Jump, o.PositionMS, o.At = l.jumps, d.PositionMS+jump, d.At
	}
	return o
}

// leadsAs is how the header of a deck names the player that is MASTER, as short as the word that stands there else (LEAD).
func leadsAs(name string, number byte) string {
	kind, _, found := strings.Cut(name, "-")
	if !found || len(kind) == 0 || len(kind) > 4 {
		kind = "LINK"
	}
	return fmt.Sprintf("%s %d", kind, number)
}

// ownLead is the deck of the four-deck layout that is Engine's master, carried on to now; nil without one. The screen reports a deck only when
// something changes, and says in between that it goes on.
func (s *Server) ownLead(own []deckState, now time.Time) *deckState {
	for _, d := range own {
		if d.Master == nil || !*d.Master {
			continue
		}
		s.shadow.mu.Lock()
		d.SyncTo = s.shadow.ownSyncTo[d.Deck]
		s.shadow.mu.Unlock()
		if ms := now.UnixMilli(); ms > d.At {
			d.PositionMS, d.At = d.PositionMS+float64(ms-d.At)*(1+d.Pitch/100), ms
		}
		return &d
	}
	return nil
}

// respondDecks answers a report of the decks.
func (s *Server) respondDecks(w http.ResponseWriter, follow *followOrder) {
	v := map[string]any{"ok": true, "liveStemsMask": s.liveStemsActiveMask()}
	if follow != nil {
		v["follow"] = follow
	}
	respond(w, v)
}
