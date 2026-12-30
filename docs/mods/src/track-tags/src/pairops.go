package main

// POST /deck/pairs {op, …}: everything the Pairs pages do (the Colours pop-up and Track Info). Refusals answer 422 with
// an "error" to show. The answers hold all a page shows, so the deck keeps nothing itself.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"track-tags/web"
)

type pairFileIn struct {
	Path    string `json:"path"`
	URI     string `json:"uri"`
	Deck    int    `json:"deck"`
	TrackID int64  `json:"trackId"`
}

type pairReq struct {
	Op    string       `json:"op"`
	Drive string       `json:"drive"`
	N     int          `json:"n"`
	Sel   []pairFileIn `json:"sel"`   // page: the track list's selected row
	A     *pairFileIn  `json:"a"`     // check, new
	B     *pairFileIn  `json:"b"`     //
	File  *pairFileIn  `json:"file"`  // song, pick
	Decks []playIn     `json:"decks"` // play
	// set
	Dir    *int    `json:"dir"`
	How    *string `json:"how"`
	Side   int     `json:"side"`   // the song a change is for: 1 or 2
	Write  *bool   `json:"write"`  // write in side's comment
	Artist *string `json:"artist"` // the other song's artist in side's comment
	Len    *string `json:"len"`    // how long the mix is
	At     *string `json:"at"`     // the place in song side: leave at, or start at
	Note   *string `json:"note"`   // side's own note
	Text   *string `json:"text"`   // the DJ's own text in side's comment ("": the usual text)
	// opts, way
	Opts json.RawMessage `json:"opts"`
	Way  *pairWay        `json:"way"`
	// words, preset, all, detect: pairwords.go, pairdetect.go
	Key    string `json:"key"`
	Short  bool   `json:"short"`
	Word   string `json:"word"`
	All    *bool  `json:"all"` // word: also in the pairs that have it (nil: ask first)
	Preset string `json:"preset"`
	Sort   string `json:"sort"`
	Group  string `json:"group"`
	Item   int    `json:"item"`
	Act    string `json:"act"`
	Choice int64  `json:"choice"`
}

var (
	errPairRB    = errors.New("From a rekordbox export, so no pairs")
	errPairRBCol = errors.New("This stick shows rekordbox colours, so no pairs") // 0.26.0
)

func (s *state) pairRoutes(mux *web.Mux, guard func(web.Handler) web.Handler) {
	mux.Handle("POST /deck/pairs", guard(func(w *web.Writer, r *web.Request) {
		var req pairReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON"})
			return
		}
		s.refreshSticks(false)
		s.pairMu.Lock()
		defer s.pairMu.Unlock()
		v, err := s.pairOp(req)
		if err != nil {
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		v["ok"] = true
		reply(w, 200, v)
	}))
}

func (s *state) pairFlushAll() {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	for _, st := range s.pairSt {
		_ = s.pairFlush(st)
	}
}

// pairBump: the marks may have changed, so the deck asks for them again.
func (s *state) pairBump() {
	s.mu.Lock()
	s.pairRev++
	s.rev++
	s.mu.Unlock()
}

// pairRefOf: a file as the pages show it. ok is false when it isn't on a stick here any more.
func (s *state) pairRefOf(k string) (pairRef, bool) {
	r := pairRef{File: k, Drive: driveOfPath(k)}
	if r.Drive == "" {
		return r, false
	}
	s.mu.Lock()
	here := s.sticks[r.Drive] != nil
	cfg := s.cfgForDriveLocked(r.Drive)
	s.mu.Unlock()
	if !here {
		return r, false
	}
	_, t, err := idIndexResolveRecent(path.Join(mediaRoot(), r.Drive), strings.TrimPrefix(k, path.Join(mediaRoot(), r.Drive)+"/"))
	if err != nil {
		r.Title, r.Why = strings.TrimSuffix(path.Base(k), path.Ext(k)), "Not in the stick's Engine library (yet), so no pairs"
	} else if r.Title, r.Artist = t.title, t.artist; r.Title == "" {
		r.Title = strings.TrimSuffix(path.Base(k), path.Ext(k))
	}
	if importedFile(k) {
		r.Why = errPairRB.Error()
	} else if s.rbLocked(DeckRow{Path: k}, cfg) != "" {
		r.Why = errPairRBCol.Error()
	}
	return r, true
}

func (s *state) pairRefIn(in *pairFileIn) (pairRef, error) {
	if in == nil {
		return pairRef{}, errors.New("no song")
	}
	k, err := mediaFile(DeckRow{Path: in.Path, URI: in.URI})
	if err != nil {
		return pairRef{}, err
	}
	if in.Deck > 0 && in.TrackID > 0 { // a deck may name its track's file in another form than the library does
		drive := driveOfPath(k)
		dir := path.Join(mediaRoot(), drive)
		if _, _, err := idIndexResolveRecent(dir, strings.TrimPrefix(k, dir+"/")); err != nil {
			if t, ok := idIndexTrack(dir, in.TrackID); ok {
				k = path.Join(dir, t.relPath)
			}
		}
	}
	r, ok := s.pairRefOf(k)
	if !ok {
		return r, errors.New("this song isn't on a stick in the deck")
	}
	return r, nil
}

// pairSongOf: the number of a song in the stick's pairs (0: it has none).
func (st *pairStore) songOf(k string) (n int) {
	rel := strings.TrimPrefix(k, st.dir()+"/")
	_ = idxWith(st.dir(), false, func(lib *idxLibrary) {
		for id, r := range st.f.Songs {
			if _, t, ok := pairFindSong(lib, r); ok && strings.EqualFold(t.relPath, rel) && (n == 0 || id < n) {
				n = id
			}
		}
	})
	return n
}

func (st *pairStore) addSong(k string) (int, error) {
	if n := st.songOf(k); n > 0 {
		return n, nil
	}
	id, t, err := idIndexResolve(st.dir(), strings.TrimPrefix(k, st.dir()+"/"))
	if err != nil {
		return 0, err
	}
	n := st.f.NextSong
	st.f.NextSong++
	st.f.Songs[n] = &pairSong{ID: id, Path: t.relPath, Title: t.title, Artist: t.artist, Len: t.length}
	return n, nil
}

// touch: pair p changed; both comments follow, and the file. before is how it was (nil: new, or gone now). A comment in
// the DJ's own words is only rewritten when what it says about this pair changes.
func (s *state) pairTouch(st *pairStore, p, before *songPair) {
	for _, id := range []int{p.A, p.B} {
		if r := st.f.Songs[id]; r != nil && before != nil && p.side(id).hand && st.f.said(p, id) != st.f.said(before, id) {
			st.over(id, p)
		}
		st.dirty[id] = true
	}
	st.last = p.N
	s.pairLater(st, pairWait)
	s.pairBump()
}

// over: the DJ's own words for pair p in song id's comment make place for the usual text.
func (st *pairStore) over(id int, p *songPair) {
	r := st.f.Songs[id]
	if r.over == nil {
		r.over = map[int]bool{}
	}
	r.over[p.N], *p.hand(id) = true, false
}

// dropped: pair p was removed. Where a comment tells it in the DJ's own words, that goes too.
func (st *pairStore) dropped(p *songPair) {
	for _, id := range []int{p.A, p.B} {
		if r := st.f.Songs[id]; r != nil && p.side(id).hand {
			x := *p
			r.Drop = append(r.Drop, &x)
		}
	}
}

// said: what song id's comment says about pair p, to see whether a change matters for it.
func (f *pairFile) said(p *songPair, id int) string {
	d := p.side(id)
	art := "-"
	if d.art != nil {
		art = *d.art
	}
	return strings.Join([]string{strconv.FormatBool(d.write), d.rel, art, d.own, f.detail(p, d, f.Styles[p.Style])}, "\x00")
}

func (st *pairStore) step(n int, before *songPair) { st.stepIn(0, n, before) }

func (st *pairStore) stepIn(group, n int, before *songPair) {
	var c *songPair
	if before != nil {
		x := *before
		c = &x
	}
	st.undo = append(st.undo, pairStep{n: n, before: c, group: group})
	for len(st.undo) > pairUndoMax && st.undo[0].group != group { // one group stays whole
		st.undo = st.undo[1:]
	}
	if group == 0 && len(st.undo) > pairUndoMax {
		st.undo = st.undo[1:]
	}
}

func (st *pairStore) newGroup() int { st.group++; return st.group }

func (s *state) pairOp(req pairReq) (map[string]any, error) {
	switch req.Op {
	case "play":
		s.pairPlay.note(req.Decks, func(x playIn) string { return pairFileOf(x.Path, x.URI) }, pairNow())
		return map[string]any{"marks": s.pairMarks()}, nil
	case "page":
		if req.Decks != nil { // what plays at this moment
			s.pairPlay.note(req.Decks, func(x playIn) string { return pairFileOf(x.Path, x.URI) }, pairNow())
		}
		v := map[string]any{"last": s.playedNow()}
		for _, in := range req.Sel {
			if r, err := s.pairRefIn(&in); err == nil {
				v["sel"], req.Drive = r, r.Drive
				break
			}
		}
		v["drive"] = s.pairDrive(req.Drive)
		return v, nil
	case "check":
		return s.pairCheck(req)
	case "new":
		return s.pairNew(req)
	case "song":
		return s.pairsOfSong(req)
	case "pick":
		var ref *pairRef
		if req.File != nil {
			r, err := s.pairRefIn(req.File)
			if err != nil {
				return nil, err
			}
			if r.Why != "" {
				return nil, errors.New(r.Why)
			}
			ref = &r
		}
		s.setPairPick(ref)
		return map[string]any{"pick": ref}, nil
	case "options", "opts", "way", "preset", "word":
		return s.pairOptions(req)
	}
	st, err := s.pairStoreOf(req.Drive)
	if err != nil {
		return nil, err
	}
	switch req.Op {
	case "all":
		return s.pairAll(st, req.Sort), nil
	case "detect", "look", "fix", "fixall", "counts":
		return s.pairDetectOp(st, req)
	case "undo":
		return s.pairUndo(st)
	case "done":
		st.undo = nil
		err := s.pairFlush(st)
		return map[string]any{}, err
	}
	p := st.f.pair(req.N)
	if p == nil {
		return nil, errors.New("this pair isn't there any more")
	}
	switch req.Op {
	case "open":
		st.undo = nil
	case "state":
	case "set":
		if err := s.pairWritable(st.drive); err != nil {
			return nil, err
		}
		before := *p
		if req.Dir != nil && *req.Dir >= 0 && *req.Dir <= 2 {
			p.Dir = *req.Dir
		}
		if req.How != nil && (*req.How == "" || st.f.way(*req.How) != nil) {
			p.How = *req.How
		}
		if req.Write != nil {
			*pickOf(req.Side, &p.WA, &p.WB) = *req.Write
		}
		if req.Artist != nil { // in 1's comment stands the artist of 2
			a := artClean(*req.Artist)
			if utf8.RuneCountInString(a) > pairMax {
				return nil, errors.New("that is too long for a comment")
			}
			*pickOf(req.Side, &p.ArtB, &p.ArtA) = &a
		}
		if err := p.setTexts(req); err != nil {
			*p = before
			return nil, err
		}
		p.Style = st.f.style()
		st.step(p.N, &before)
		s.pairTouch(st, p, &before)
	case "remove":
		if err := s.pairWritable(st.drive); err != nil {
			return nil, err
		}
		st.step(p.N, p)
		st.f.Pairs = slices.DeleteFunc(st.f.Pairs, func(q *songPair) bool { return q == p })
		st.dropped(p)
		s.pairTouch(st, p, nil)
		a, b := st.f.Songs[p.A], st.f.Songs[p.B]
		return map[string]any{"removed": p.N, "drive": st.drive, "undo": true, "names": []string{pairShowName(a), pairShowName(b)}}, nil
	case "keep", "use":
		id := *pickOf(req.Side, &p.A, &p.B)
		if req.Op == "use" {
			if err := s.pairUse(st, id); err != nil {
				return nil, err
			}
		} else {
			st.f.Songs[id].force = true
			s.pairTouch(st, p, p)
		}
	default:
		return nil, errors.New("unknown op")
	}
	return s.pairView(st, p), nil
}

func pickOf[T any](side int, a, b *T) *T {
	if side == 2 {
		return b
	}
	return a
}

func pairShowName(r *pairSong) string {
	if r.Title != "" {
		return r.Title
	}
	return strings.TrimSuffix(path.Base(r.Path), path.Ext(r.Path))
}

// pairTwo: the two songs of a new pair, or why they can't be one.
func (s *state) pairTwo(req pairReq) (a, b pairRef, err error) {
	if a, err = s.pairRefIn(req.A); err != nil {
		return
	}
	if b, err = s.pairRefIn(req.B); err != nil {
		return
	}
	switch {
	case a.Why != "":
		err = fmt.Errorf("%s: %s", a.Title, a.Why)
	case b.Why != "":
		err = fmt.Errorf("%s: %s", b.Title, b.Why)
	case strings.EqualFold(a.File, b.File):
		err = errors.New("choose two different songs")
	case a.Drive != b.Drive:
		err = fmt.Errorf("%s is on %s and %s is on %s. Both songs have to be on the same stick.", a.Title, a.Drive, b.Title, b.Drive)
	}
	return
}

func (s *state) pairCheck(req pairReq) (map[string]any, error) {
	a, b, err := s.pairTwo(req)
	if err != nil {
		v := map[string]any{"why": capFirst(err.Error())}
		if a.Drive != "" && b.Drive != "" && a.Drive != b.Drive {
			v["drives"] = []string{a.Drive, b.Drive}
		}
		return v, nil
	}
	if err := s.pairWritable(a.Drive); err != nil {
		return map[string]any{"why": capFirst(err.Error())}, nil
	}
	st, err := s.pairStoreOf(a.Drive)
	if err != nil {
		return map[string]any{"why": capFirst(err.Error())}, nil
	}
	v := map[string]any{"can": true, "drive": a.Drive}
	if p := st.f.between(st.songOf(a.File), st.songOf(b.File)); p != nil {
		v["n"] = p.N
	}
	return v, nil
}

func (s *state) pairNew(req pairReq) (map[string]any, error) {
	a, b, err := s.pairTwo(req)
	if err != nil {
		return nil, err
	}
	if err := s.pairWritable(a.Drive); err != nil {
		return nil, err
	}
	st, err := s.pairStoreOf(a.Drive)
	if err != nil {
		return nil, err
	}
	na, err := st.addSong(a.File)
	if err != nil {
		return nil, err
	}
	nb, err := st.addSong(b.File)
	if err != nil {
		return nil, err
	}
	st.undo = nil
	if p := st.f.between(na, nb); p != nil { // the same two songs again: the pair there is
		s.setPairPick(nil)
		return s.pairView(st, p), nil
	}
	p := &songPair{N: st.f.Next, A: na, B: nb, Dir: 1, WA: st.f.Opts.Write != "2", WB: st.f.Opts.Write != "1", Style: st.f.style(), At: pairNow().Unix()}
	st.f.Next++
	st.f.Pairs = append(st.f.Pairs, p)
	st.step(p.N, nil)
	st.dirty[na], st.dirty[nb] = true, true
	if err := s.pairWrite(st); err != nil { // as if nothing happened
		st.f.Pairs = st.f.Pairs[:len(st.f.Pairs)-1]
		st.undo = nil
		return nil, err
	}
	s.setPairPick(nil)
	s.pairTouch(st, p, nil)
	v := s.pairView(st, p)
	v["saved"] = true
	return v, nil
}

func (s *state) setPairPick(r *pairRef) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r != nil || s.pairPick != nil {
		s.pairPick = r
		s.rev++
	}
}

func (s *state) pairUndo(st *pairStore) (map[string]any, error) {
	if len(st.undo) == 0 {
		return nil, errors.New("there is nothing to undo")
	}
	if err := s.pairWritable(st.drive); err != nil {
		return nil, err
	}
	group, n := st.undo[len(st.undo)-1].group, 0
	var p *songPair
	for i := len(st.undo) - 1; i >= 0 && (n == 0 || (group != 0 && st.undo[i].group == group)); i-- {
		p = s.pairUndoStep(st, st.undo[i])
		st.undo = st.undo[:i]
		n++
	}
	if group != 0 {
		return map[string]any{"gone": true, "drive": st.drive, "steps": n}, nil
	}
	if p != nil {
		return s.pairView(st, p), nil
	}
	return map[string]any{"gone": true, "drive": st.drive}, nil // the save itself was undone
}

func (s *state) pairUndoStep(st *pairStore, u pairStep) *songPair {
	now := st.f.pair(u.n)
	st.f.Pairs = slices.DeleteFunc(st.f.Pairs, func(q *songPair) bool { return q.N == u.n })
	if p := u.before; p != nil {
		st.f.Pairs = append(st.f.Pairs, p)
		slices.SortStableFunc(st.f.Pairs, func(a, b *songPair) int { return a.N - b.N })
		for _, id := range []int{p.A, p.B} {
			r := st.f.Songs[id]
			r.Drop = slices.DeleteFunc(r.Drop, func(q *songPair) bool { return q.N == p.N })
			delete(r.over, p.N)
		}
		if now == nil {
			now = p
		}
		s.pairTouch(st, p, now)
		return p
	}
	if now == nil {
		return nil
	}
	s.pairTouch(st, now, nil) // where it stood in the DJ's own words, those stay: they were there before
	return nil
}

// pairUse takes over what the comment of song id says about its pairs. The comment stays exactly as it is.
func (s *state) pairUse(st *pairStore, id int) error {
	v, ok := s.pairShow(st, id, s.pairRules(st.drive))
	if !ok {
		return errors.New("this song isn't on the stick any more")
	}
	var l pairLooked
	_ = idxWith(st.dir(), false, func(lib *idxLibrary) { l = st.look(lib, id, v.cur) })
	group := st.newGroup()
	for _, p := range st.pairsOf(id) {
		i := slices.IndexFunc(l.hits, func(h pairHit) bool { return h.n == p.N })
		before := *p
		mine := 1
		if id == p.B {
			mine = 2
		}
		own := *pickOf(mine, &p.TA, &p.TB)
		switch {
		case i >= 0:
			st.f.take(p, mine, l.hits[i])
			*p.hand(id) = true
		case l.have && slices.Contains(st.f.Songs[id].In, p.N), own != "" && strings.Contains(v.cur, own):
		default:
			*pickOf(mine, &p.WA, &p.WB) = false // not in the comment any more: this comment stays without it
		}
		if *p == before {
			continue
		}
		st.stepIn(group, p.N, &before)
		x := *p // the other song's comment follows; this one is how it should be
		s.pairTouch(st, p, &before)
		*p.hand(id) = *x.hand(id)
	}
	r := st.f.Songs[id]
	r.force, r.over = false, nil
	st.dirty[id] = true
	s.pairLater(st, pairWait)
	return nil
}

// take: pair p becomes what a hit in one of its songs (1 or 2) says.
func (f *pairFile) take(p *songPair, mine int, h pairHit) {
	how, length, leave, start, note := f.readDetail(h.detail)
	*pickOf(mine, &p.WA, &p.WB) = true
	*pickOf(mine, &p.TA, &p.TB) = ""
	p.How, p.Len = how, length
	switch h.rel {
	case "with":
		p.Dir = 0
	case "into":
		p.Dir = mine
	case "from":
		p.Dir = 3 - mine
	}
	own, other := pickOf(mine, &p.LA, &p.LB), pickOf(mine, &p.LB, &p.LA)
	if h.rel == "into" {
		*own = leave
		if start != "" {
			*other = start
		}
	} else if h.rel == "from" {
		*own = start
		if leave != "" {
			*other = leave
		}
	}
	*pickOf(mine, &p.NA, &p.NB) = note
}

// setTexts: the length, a place, a note or the DJ's own text for one comment.
func (p *songPair) setTexts(req pairReq) error {
	for _, x := range []struct {
		in  *string
		to  *string
		max int
		own bool
	}{{req.Len, &p.Len, 40, false}, {req.At, pickOf(req.Side, &p.LA, &p.LB), 40, false}, {req.Note, pickOf(req.Side, &p.NA, &p.NB), 100, false}, {req.Text, pickOf(req.Side, &p.TA, &p.TB), 200, true}} {
		if x.in == nil {
			continue
		}
		t := pairPlain(*x.in)
		if x.own {
			t = pairOwn(*x.in)
		}
		if n := utf8.RuneCountInString(t); n > x.max {
			return fmt.Errorf("that is %d characters. %d is the most that fits here", n, x.max)
		}
		if t == "" && strings.TrimSpace(*x.in) != "" {
			return errors.New("type at least one letter or number")
		}
		*x.to = t
	}
	return nil
}

// ---- what the pages show ----

func (f *pairFile) howView(id string) any {
	w := f.way(id)
	if w == nil {
		if id == "" {
			return nil
		}
		return map[string]any{"id": id, "name": id}
	}
	return map[string]any{"id": w.ID, "name": w.Name, "icon": w.Icon, "color": w.Color}
}

func (s *state) pairView(st *pairStore, p *songPair) map[string]any {
	rules := s.pairRules(st.drive)
	songs := []map[string]any{}
	changed := false
	for i, id := range []int{p.A, p.B} {
		r, d := st.f.Songs[id], p.side(id)
		c := map[string]any{"title": pairShowName(r), "artist": r.Artist, "write": d.write, "before": "", "mine": "", "after": ""}
		v, ok := s.pairShow(st, id, rules)
		if !ok {
			c["gone"] = true
			songs = append(songs, c)
			continue
		}
		show := v.out
		at, in := v.at[p.N]
		if in {
			c["before"], c["mine"], c["after"] = show[:at.s], show[at.s:at.e], show[at.e:]
		} else {
			c["before"] = show
		}
		c["full"], c["less"] = d.write && v.full[p.N], d.write && v.less[p.N]
		if d.write && v.changed {
			c["changed"], changed = true, true
		}
		if d.write {
			if d.own == "" {
				s.pairArtistView(st, p, d, 2-i, c)
			}
			c["own"] = d.own
			c["note"] = d.note
			c["places"] = p.places(i+1, d)
			c["len"] = st.f.songLen(st.dir(), r)
		}
		songs = append(songs, c)
	}
	return map[string]any{"drive": st.drive, "n": p.N, "dir": p.Dir, "how": st.f.howView(p.How), "len": p.Len, "songs": songs, "ways": st.f.waysOn(),
		"undo": len(st.undo) > 0, "dirty": len(st.dirty) > 0 && !changed, "err": st.err}
}

// pairArtistView: the button for the other song's artist: only when a long line was made shorter or has to be chosen, or
// when the DJ chose one. num is the other song's number on the page.
func (s *state) pairArtistView(st *pairStore, p *songPair, d pairSide, num int, c map[string]any) {
	o, y := st.f.Songs[d.other], st.f.Styles[p.Style]
	_ = idxWith(st.dir(), false, func(lib *idxLibrary) {
		_, t, ok := pairFindSong(lib, o)
		if !ok || artFull(t.artist) == "" {
			return
		}
		name := pairTitle(t.title, t.relPath)
		now := strings.TrimPrefix(strings.TrimPrefix(pairNames(lib, t, d.art, y)[0], name), " - ")
		long := artLong(t.artist) && y.Artist != "off" && (y.Artist == "always" || pairSameTitle(lib, name) > 1)
		if d.art == nil && !(long && (y.Long == "change" || y.Long == "choose")) {
			return
		}
		c["art"] = map[string]any{"song": num, "title": pairShowName(o), "now": now, "people": artPeople(t.artist), "full": artFull(t.artist)}
	})
}

// places: the buttons for leave at and start at in one card. A comment that is the only one written tells both.
func (p *songPair) places(num int, d pairSide) []any {
	out := []any{}
	if d.rel == "with" {
		return out
	}
	out = append(out, map[string]any{"song": num, "leave": d.rel == "into", "at": d.place})
	if !d.owr {
		out = append(out, map[string]any{"song": 3 - num, "leave": d.rel != "into", "at": d.place2})
	}
	return out
}

// songLen: a song's length in seconds (0: not known).
func (f *pairFile) songLen(dir string, r *pairSong) (n int64) {
	_ = idxWith(dir, false, func(lib *idxLibrary) {
		if _, t, ok := pairFindSong(lib, r); ok {
			n = t.length
		}
	})
	return n
}

func (f *pairFile) waysOn() []any {
	out := []any{}
	for _, w := range f.Ways {
		if !w.Gone {
			out = append(out, w)
		}
	}
	return out
}

// pairsOfSong: Track Info's Pairs tab.
func (s *state) pairsOfSong(req pairReq) (map[string]any, error) {
	r, err := s.pairRefIn(req.File)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	pick := s.pairPick
	s.mu.Unlock()
	v := map[string]any{"song": r, "pairs": []any{}, "pick": pick}
	if r.Why != "" {
		return v, nil
	}
	st, err := s.pairStoreOf(r.Drive)
	if err != nil {
		return nil, err
	}
	id := st.songOf(r.File)
	list := []any{}
	for _, p := range st.pairsOf(id) {
		d := p.side(id)
		full := pairOptsStd().pairStyle
		sub := st.f.detail(p, d, full)
		if p.Dir == 0 {
			if sub != "" {
				sub += ", "
			}
			sub = capFirst(sub + "both ways")
		}
		list = append(list, map[string]any{"n": p.N, "rel": d.rel, "title": pairShowName(st.f.Songs[d.other]), "sub": sub, "how": st.f.howView(p.How)})
	}
	v["pairs"], v["drive"], v["undo"] = list, st.drive, len(st.undo) > 0
	return v, nil
}

// pairDrive: the stick the options are for: the one named, else the one shown, else the only one with an Engine library.
func (s *state) pairDrive(named string) string {
	s.mu.Lock()
	try, all := []string{named, s.active}, []string{}
	for d := range s.sticks {
		all = append(all, d)
	}
	s.mu.Unlock()
	for _, d := range try {
		if d != "" && slices.Contains(all, d) {
			return d
		}
	}
	all = slices.DeleteFunc(all, func(d string) bool {
		st, err := idxStampOf(idxDBPath(path.Join(mediaRoot(), d)))
		return err != nil || !st.exists
	})
	if len(all) == 1 {
		return all[0]
	}
	return ""
}

// pairOptions: the options and ways of a stick (or, without one, the ones a new stick starts with).
func (s *state) pairOptions(req pairReq) (map[string]any, error) {
	drive := s.pairDrive(req.Drive)
	st := &pairStore{f: s.pairDeckFile()}
	if drive != "" && s.pairWritable(drive) != nil {
		drive = "" // nothing is written to this stick: the options are the deck's
	}
	if drive != "" {
		x, err := s.pairStoreOf(drive)
		if err != nil {
			return nil, err
		}
		st = x
	}
	made := ""
	if req.Op != "options" {
		opts, ways := st.f.Opts, slices.Clone(st.f.Ways)
		st.f.Opts.Words = maps.Clone(opts.Words)
		var err error
		var ask map[string]any
		var again []*songPair
		if req.Op == "word" {
			ask, again, err = st.f.setWord(req)
		} else if req.Op == "preset" {
			p, ok := pairPresets[req.Preset]
			if !ok && opts.Mine != nil {
				p, ok = *opts.Mine, true
			}
			if ok {
				st.f.Opts.setParts(p)
			}
		} else if req.Op == "opts" {
			if json.Unmarshal(req.Opts, &st.f.Opts) != nil {
				err = errors.New("those options can't be read")
			}
			st.f.Opts.tidy()
		} else if req.Way != nil {
			made, err = st.f.setWay(*req.Way)
		}
		if ask != nil { // nothing is saved yet
			st.f.Opts = opts
			return map[string]any{"drive": drive, "ask": ask, "opts": opts, "ways": st.f.waysOn(), "count": len(st.f.Pairs), "words": st.f.wordList(), "looks": st.f.examples()}, nil
		}
		if err == nil && drive != "" {
			err = s.pairWrite(st)
		}
		if err == nil { // the next new stick starts with these
			err = writeJSON(filepath.Join(s.dir, pairName), map[string]any{"trackTags": pairFormat, "opts": st.f.Opts, "ways": st.f.Ways})
			if err != nil && drive != "" {
				err = nil // saved on the stick
			}
		}
		if err != nil {
			st.f.Opts, st.f.Ways = opts, ways
			return nil, err
		}
		for _, p := range again {
			s.pairTouch(st, p, p)
		}
		s.pairBump()
	}
	return map[string]any{"drive": drive, "opts": st.f.Opts, "ways": st.f.waysOn(), "count": len(st.f.Pairs), "made": made, "words": st.f.wordList(), "looks": st.f.examples()}, nil
}

// setWay switches a way on or off, changes or removes one of the DJ's own (Gone), or adds one (no id).
func (f *pairFile) setWay(w pairWay) (id string, err error) {
	old := f.way(w.ID)
	if w.ID != "" && old == nil {
		return "", errors.New("this way to mix isn't there any more")
	}
	if old != nil && (!old.Own || w.Name == "") {
		old.On = w.On
		old.Gone = w.Gone && old.Own
		return old.ID, nil
	}
	w.Name, w.Color = pairPlain(w.Name), strings.ToLower(w.Color)
	switch {
	case !strings.ContainsFunc(w.Name, isWordRune):
		return "", errors.New("give it a name first")
	case utf8.RuneCountInString(w.Name) > 24:
		return "", errors.New("the name can have 24 characters at most")
	case cleanIcon(w.Icon) == "" || !hexColor.MatchString(w.Color):
		return "", errors.New("choose an icon and a colour")
	}
	for _, o := range f.Ways {
		if o.ID != w.ID && !o.Gone && strings.EqualFold(o.Name, w.Name) {
			return "", fmt.Errorf("there is already a way called %s", o.Name)
		}
	}
	w.Icon, w.Own, w.Gone = cleanIcon(w.Icon), true, false
	if w.Short = pairPlain(w.Short); w.Short == "" {
		w.Short = shortOf(w.Name)
	}
	if old != nil {
		*old = w
		return w.ID, nil
	}
	w.On = true
	w.ID = "own-" + strconv.FormatInt(pairNow().UnixMilli(), 36)
	for f.way(w.ID) != nil {
		w.ID += "x"
	}
	f.Ways = append(f.Ways, w)
	return w.ID, nil
}

// shortOf: "Bongo break" is BB, "Reverb" REV.
func shortOf(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return !isWordRune(r) })
	if len(words) == 1 {
		r := []rune(strings.ToUpper(words[0]))
		return string(r[:min(3, len(r))])
	}
	out := ""
	for _, w := range words {
		out += strings.ToUpper(string([]rune(w)[:1]))
	}
	return out
}
