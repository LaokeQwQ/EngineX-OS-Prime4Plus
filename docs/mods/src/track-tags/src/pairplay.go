package main

// What was played (0.24.0): the last songs that played for half a minute or more, for "Last 5 songs you played" and for
// the white mark in the track list, which stands on the songs that were saved to come after the one playing now. Kept
// in memory only. The deck tells it when a deck starts, stops or gets another track; nothing here runs by itself.

import (
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	playedAfter = 30 * time.Second // a song counts as played after this
	playedKeep  = 5
)

// pairRef is a song as the pages show it. On a stick with an Engine library, Why is empty when it can have pairs.
type pairRef struct {
	File   string `json:"file"`
	Drive  string `json:"drive"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Why    string `json:"why,omitempty"`
	At     int64  `json:"at,omitempty"`   // when it started (ms)
	Deck   int    `json:"deck,omitempty"` // playing there now
}

type playDeck struct {
	file, title, artist string
	start               time.Time // when this track first started ("" not yet)
	since               time.Time // playing since
	had                 time.Duration
	on, logged          bool
}

func (d *playDeck) played(now time.Time) time.Duration {
	if d.on {
		return d.had + now.Sub(d.since)
	}
	return d.had
}

type pairPlayed struct {
	decks map[int]*playDeck
	log   []pairRef // oldest first
	last  int       // the deck that started last of those that play, or did (0 none)
}

type playIn struct {
	Deck    int    `json:"deck"`
	Path    string `json:"path"`
	URI     string `json:"uri"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Playing bool   `json:"playing"`
}

// note takes in what the decks do now; files are known by their path under the media root.
func (p *pairPlayed) note(in []playIn, fileOf func(playIn) string, now time.Time) {
	if p.decks == nil {
		p.decks = map[int]*playDeck{}
	}
	p.count(now)
	here := map[int]bool{}
	for _, x := range in {
		here[x.Deck] = true
		f := fileOf(x)
		d := p.decks[x.Deck]
		if d == nil || d.file != f {
			d = &playDeck{file: f}
			p.decks[x.Deck] = d
		}
		d.title, d.artist = x.Title, x.Artist
		if x.Playing == d.on {
			continue
		}
		if d.on {
			d.had += now.Sub(d.since)
		} else {
			d.since = now
			if d.start.IsZero() {
				d.start = now
			}
		}
		d.on = x.Playing
	}
	for n := range p.decks {
		if !here[n] {
			delete(p.decks, n)
		}
	}
	p.follow()
}

// count adds songs that have played long enough by now.
func (p *pairPlayed) count(now time.Time) {
	for {
		var next *playDeck
		for _, d := range p.decks {
			if !d.logged && d.file != "" && d.played(now) >= playedAfter && (next == nil || d.start.Before(next.start)) {
				next = d
			}
		}
		if next == nil {
			return
		}
		next.logged = true
		for i, l := range p.log {
			if l.File == next.file {
				p.log = append(p.log[:i:i], p.log[i+1:]...)
				break
			}
		}
		p.log = append(p.log, pairRef{File: next.file, Title: next.title, Artist: next.artist, At: next.start.UnixMilli()})
		if len(p.log) > 4*playedKeep {
			p.log = p.log[1:]
		}
	}
}

// follow: the marks go with every deck that plays (0.47.0: the mark shows the deck's number). When nothing plays,
// the last one that did stays as long as its track is loaded.
func (p *pairPlayed) follow() {
	best := 0
	for n, d := range p.decks {
		if d.on && (best == 0 || d.start.After(p.decks[best].start) || d.start.Equal(p.decks[best].start) && n > best) {
			best = n
		}
	}
	if best != 0 {
		p.last = best
	} else if d := p.decks[p.last]; d == nil || d.start.IsZero() {
		p.last = 0
	}
}

// marking: the decks whose songs the marks go with, by number.
func (p *pairPlayed) marking() []int {
	var out []int
	for n, d := range p.decks {
		if d.file != "" && (d.on || n == p.last && !slices.ContainsFunc(slices.Collect(maps.Values(p.decks)), func(x *playDeck) bool { return x.on })) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

var pairNow = time.Now

// pairFileOf: a track's file under the media root, "" when it isn't on a stick here.
func pairFileOf(p, uri string) string {
	if k, err := mediaFile(DeckRow{Path: p, URI: uri}); err == nil {
		return k
	}
	return ""
}

// playedNow: the last songs that played, oldest first, only those that are still there.
func (s *state) playedNow() []pairRef {
	now := pairNow()
	p := &s.pairPlay
	p.count(now)
	out := []pairRef{}
	for i := len(p.log) - 1; i >= 0 && len(out) < playedKeep; i-- {
		r := p.log[i]
		x, ok := s.pairRefOf(r.File)
		if !ok {
			continue
		}
		x.At = r.At
		if r.Title != "" && x.Title == "" {
			x.Title, x.Artist = r.Title, r.Artist
		}
		for n, d := range p.decks {
			if d.on && d.file == r.File {
				x.Deck = n
			}
		}
		out = append([]pairRef{x}, out...)
	}
	return out
}

// pairMark is a part of the mark on a song in the track list: the song on Deck goes with it.
type pairMark struct {
	Deck  int    `json:"deck"`
	Both  bool   `json:"both,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
}

// pairMarks: the songs saved to come after one that plays, by file (lower case, as the rows look them up), each with
// the decks it goes with, by number.
func (s *state) pairMarks() map[string][]pairMark {
	out := map[string][]pairMark{}
	for _, n := range s.pairPlay.marking() {
		s.pairMarksOf(n, s.pairPlay.decks[n].file, out)
	}
	return out
}

func (s *state) pairMarksOf(deck int, playing string, out map[string][]pairMark) {
	drive := driveOfPath(playing)
	st, err := s.pairStoreOf(drive)
	if err != nil || !st.f.Opts.Mark || len(st.f.Pairs) == 0 {
		return
	}
	_ = idxWith(st.dir(), false, func(lib *idxLibrary) {
		at := map[int]string{}
		file := func(id int) string {
			f, ok := at[id]
			if !ok {
				if _, t, ok := pairFindSong(lib, st.f.Songs[id]); ok {
					f = path.Join(st.dir(), t.relPath)
				}
				at[id] = f
			}
			return f
		}
		for _, p := range st.f.Pairs {
			for _, id := range []int{p.A, p.B} {
				v := p.side(id)
				if v.rel == "from" || !strings.EqualFold(file(id), playing) || file(v.other) == "" {
					continue
				}
				m := pairMark{Deck: deck, Both: p.Dir == 0}
				if w := st.f.way(p.How); w != nil {
					m.Icon, m.Color = w.Icon, w.Color
				}
				k := strings.ToLower(file(v.other))
				if l := out[k]; len(l) > 0 && l[len(l)-1].Deck == deck { // the same two songs twice: the last pair
					l[len(l)-1] = m
				} else {
					out[k] = append(l, m)
				}
			}
		}
	})
}
