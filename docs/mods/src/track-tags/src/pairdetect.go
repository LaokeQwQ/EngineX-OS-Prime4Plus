package main

// Detect (0.25.0): compares the saved pairs with the comments of every song on the stick, only when the DJ opens
// the page. It changes nothing by itself: it makes lists, and each thing found is decided there, one by one or a list at
// once. A pair found in a comment is saved as it is told there, and those words stay as the DJ wrote them, until the pair is changed.

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// detSaid is a pair one comment tells: song is the track it stands in, can the tracks the other one can be.
type detSaid struct {
	song int64
	can  []int64
	hit  pairHit
}

type detItem struct {
	id    int
	group string // new, changed, missing, renamed, gone
	done  bool
	n     int // the saved pair (missing, gone)
	song  int // the song in the file whose comment it is about
	said  []detSaid
	cur   string // that comment
	was   string // renamed: the name in the comment, or its whole pair text
	now   string
	diffs []detDiff
}

type detDiff struct{ title, saved, said string }

type pairDetect struct {
	songs, pairs, fine int
	words              []string
	items              []detItem
}

var detGroups = []string{"new", "changed", "missing", "renamed", "gone"}

func (s *state) pairDetectOp(st *pairStore, req pairReq) (map[string]any, error) {
	if err := s.pairWritable(st.drive); err != nil {
		return nil, err
	}
	if req.Op == "detect" || st.det == nil {
		if len(st.dirty) > 5*pairBatch {
			return nil, fmt.Errorf("still writing %d comments. Try again in a moment", len(st.dirty))
		}
		_ = s.pairFlush(st)
		st.undo = nil
		if err := s.pairDetectRun(st); err != nil {
			return nil, err
		}
		return s.pairDetectView(st), nil
	}
	msg := ""
	switch req.Op {
	case "fix":
		i := slices.IndexFunc(st.det.items, func(x detItem) bool { return x.id == req.Item && !x.done })
		if i < 0 {
			return nil, errors.New("this one is already done")
		}
		req.Group = st.det.items[i].group
		if err := s.pairFix(st, &st.det.items[i], req); err != nil {
			return nil, err
		}
	case "fixall":
		done, left, group := 0, 0, st.newGroup()
		for i := range st.det.items {
			x := &st.det.items[i]
			if x.done || x.group != req.Group {
				continue
			}
			if x.group == "new" && len(x.said[0].can) > 1 {
				left++
				continue
			}
			var err error
			switch x.group {
			case "new":
				err = s.pairAddFound(st, x, x.said[0].can[0], group)
			case "missing", "renamed":
				s.pairRewrite(st, x.song)
			default:
				err = errors.New("look at these one by one")
			}
			if err != nil {
				return nil, err
			}
			done++
			x.done = true
		}
		if req.Group == "new" {
			if msg = plural(done, "pair") + " added."; left > 0 {
				msg += fmt.Sprintf(" For %d there is more than one song with that name: tap Look to choose.", left)
			}
		}
		if err := s.pairWrite(st); err != nil {
			return nil, err
		}
	}
	if req.Op == "look" || req.Op == "fix" {
		if v := s.pairLook(st, req.Group, req.Item); v != nil {
			return v, nil
		}
	}
	v := s.pairDetectView(st)
	if msg != "" {
		v["msg"] = msg
	}
	return v, nil
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

func (s *state) pairDetectView(st *pairStore) map[string]any {
	d := st.det
	counts := map[string]int{}
	left := 0
	for _, x := range d.items {
		if !x.done {
			counts[x.group]++
			left++
		}
	}
	return map[string]any{"drive": st.drive, "songs": d.songs, "pairs": len(st.f.Pairs), "fine": d.fine, "words": d.words, "counts": counts, "left": left, "undo": len(st.undo) > 0, "err": st.err}
}

// pairDetectRun makes the lists.
func (s *state) pairDetectRun(st *pairStore) error {
	tracks := map[int64]idxTrack{}
	at := map[int]int64{} // the songs in the file, as tracks
	if err := idxWith(st.dir(), true, func(lib *idxLibrary) {
		for id, t := range lib.info {
			tracks[id] = t
		}
		for n, r := range st.f.Songs {
			if id, _, ok := pairFindSong(lib, r); ok {
				at[n] = id
			}
		}
	}); err != nil {
		return err
	}
	queue := pairQueue(st.drive)
	cur := make(map[int64]string, len(tracks))
	for id, t := range tracks {
		cur[id] = s.pairCommentIn(queue, path.Join(st.dir(), t.relPath), id, t)
	}
	d := &pairDetect{songs: len(tracks), pairs: len(st.f.Pairs)}
	bad := map[int]bool{} // pairs that aren't fine
	add := func(x detItem) {
		x.id = len(d.items) + 1
		d.items = append(d.items, x)
	}
	for _, x := range st.detectNew(tracks, cur, at, s) {
		for _, h := range x.said {
			w := h.hit.word
			if w == "mww" {
				w = "MWW"
			}
			if len(d.words) < 3 && !slices.Contains(d.words, w) {
				d.words = append(d.words, w)
			}
		}
		add(x)
	}
	for _, p := range st.f.Pairs {
		for _, id := range []int{p.A, p.B} {
			if _, ok := at[id]; !ok && !bad[p.N] {
				bad[p.N] = true
				add(detItem{group: "gone", n: p.N, song: id})
			}
		}
	}
	rules := s.pairRules(st.drive)
	ids := []int{}
	for id := range st.f.Songs {
		if _, ok := at[id]; ok {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	err := idxWith(st.dir(), false, func(lib *idxLibrary) {
		for _, id := range ids {
			want := slices.DeleteFunc(st.pairsOf(id), func(p *songPair) bool { return bad[p.N] && !st.here(at, p) || !p.side(id).write })
			if len(want) == 0 {
				continue
			}
			for _, x := range st.detectSong(lib, id, cur[at[id]], want, rules) {
				if x.n > 0 {
					bad[x.n] = true
				} else {
					for _, p := range want {
						bad[p.N] = bad[p.N] || slices.ContainsFunc(x.said, func(h detSaid) bool { return h.hit.n == p.N })
					}
				}
				x.said = nil
				add(x)
			}
		}
	})
	for _, p := range st.f.Pairs {
		if !bad[p.N] {
			d.fine++
		}
	}
	st.det = d
	return err
}

func (st *pairStore) here(at map[int]int64, p *songPair) bool {
	_, a := at[p.A]
	_, b := at[p.B]
	return a && b
}

// detectSong compares one comment with the pairs it should tell.
func (st *pairStore) detectSong(lib *idxLibrary, id int, cur string, want []*songPair, rules []colourRule) (out []detItem) {
	r := st.f.Songs[id]
	v := st.show(lib, id, cur, rules)
	l := st.look(lib, id, cur)
	x := detItem{group: "changed", song: id, cur: cur}
	old := detItem{group: "renamed", song: id, cur: cur, was: r.Text, now: v.text}
	for _, p := range want {
		d := p.side(id)
		i := slices.IndexFunc(l.hits, func(h pairHit) bool { return h.n == p.N })
		switch {
		case v.full[p.N] || (d.own != "" && strings.Contains(cur, d.own)):
		case i >= 0:
			h := l.hits[i]
			if h.rel == d.rel && st.sameDetail(p, d, h.detail) {
				continue
			}
			title, said := pairShowName(st.f.Songs[d.other]), h.detail
			if h.rel != d.rel {
				said = strings.TrimSuffix(h.rel+" "+title+": "+said, ": ")
			} else if said == "" {
				said = "No details"
			}
			x.diffs = append(x.diffs, detDiff{d.rel + " " + title, st.saved(p, id), said})
			x.said = append(x.said, detSaid{hit: h})
		case l.have && slices.Contains(r.In, p.N): // the text of last time; would it be another now?
			if v.changed || v.text == cur[l.old.s:l.old.e] {
				continue
			}
			o := st.f.Songs[d.other]
			_, t, _ := pairFindSong(lib, o)
			if a, b := pairTitle(o.Title, o.Path), pairTitle(t.title, t.relPath); a != b && strings.Contains(r.Text, a) {
				old.was, old.now = a, b
				old.said = append(old.said, detSaid{hit: pairHit{n: p.N}})
			}
		case l.ask: // the others were changed by hand, and this one isn't there any more
			title := pairShowName(st.f.Songs[d.other])
			x.diffs = append(x.diffs, detDiff{d.rel + " " + title, st.saved(p, id), "Not in this comment"})
			x.said = append(x.said, detSaid{hit: pairHit{n: p.N}})
		default:
			out = append(out, detItem{group: "missing", song: id, n: p.N, cur: cur})
		}
	}
	if l.have && !v.changed && len(out)+len(x.diffs) == 0 && v.text != cur[l.old.s:l.old.e] {
		if len(old.said) == 0 { // something else in the words changed: a way with another name, a second song with that title
			for _, p := range want {
				old.said = append(old.said, detSaid{hit: pairHit{n: p.N}})
			}
		}
		return []detItem{old}
	}
	if len(x.diffs) > 0 {
		out = append(out, x)
	}
	return out
}

func (st *pairStore) saved(p *songPair, id int) string {
	d := p.side(id)
	if d.own != "" {
		return d.own
	}
	if t := st.f.detail(p, d, st.f.Styles[p.Style]); t != "" {
		return t
	}
	return "No details"
}

// sameDetail: whether a comment's words mean what is saved (capitals, short or full words don't matter).
func (st *pairStore) sameDetail(p *songPair, d pairSide, said string) bool {
	mine := st.f.detail(p, d, st.f.Styles[p.Style])
	if strings.EqualFold(mine, said) {
		return true
	}
	read := func(t string) string {
		how, length, leave, start, note := st.f.readDetail(t)
		return strings.ToLower(strings.Join([]string{how, length, leave, start, note}, "\x00"))
	}
	return read(mine) == read(said) || read(st.f.detail(p, d, pairOptsStd().pairStyle)) == read(said)
}

// detectNew: the pairs comments tell that aren't saved. Told in both songs, it is one pair.
func (st *pairStore) detectNew(tracks map[int64]idxTrack, cur map[int64]string, at map[int]int64, s *state) (out []detItem) {
	names := make(map[string][]int64, len(tracks))
	put := func(k string, id int64) {
		if k = strings.ToLower(strings.TrimSpace(k)); k != "" && !slices.Contains(names[k], id) {
			names[k] = append(names[k], id)
		}
	}
	ids := make([]int64, 0, len(tracks))
	for id := range tracks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		t := tracks[id]
		put(pairTitle(t.title, t.relPath), id)
		put(t.title, id) // written by hand with its brackets
	}
	byArtist := func(can []int64, a string) (out []int64) {
		a = strings.ToLower(strings.TrimSpace(a))
		for _, id := range can {
			t := tracks[id].artist
			if a == strings.ToLower(artFull(t)) || a == strings.ToLower(artFirst(t)) || a == strings.ToLower(strings.TrimSpace(t)) ||
				slices.ContainsFunc(artPeople(t), func(p string) bool { return strings.ToLower(p) == a }) {
				out = append(out, id)
			}
		}
		return out
	}
	longest := func(s string) (int, []int64) {
		low := strings.ToLower(s)
		if len(low) != len(s) {
			return 0, nil
		}
		for e := len(s); e > 0; e-- {
			if s[e-1] != ' ' && (e == len(s) || pairNameEnd(s[e:])) {
				if can := names[low[:e]]; can != nil {
					return e, can
				}
			}
		}
		return 0, nil
	}
	found := [][]int64{}
	name := func(t string) (int, int, bool) {
		n, can := longest(t)
		if n > 0 && strings.HasPrefix(t[n:], " - ") { // "Low Tide - Dana Wick"
			end := len(t)
			for _, stop := range []string{": ", " / ", ", "} {
				for i := n; i < end; {
					j := strings.Index(t[i:end], stop)
					if j < 0 {
						break
					}
					if some := byArtist(can, t[n+3:i+j]); some != nil || stop != ", " { // an artist line can have commas
						end = i + j
						break
					}
					i += j + 1
				}
			}
			if can = byArtist(can, t[n+3:end]); can == nil {
				n = 0
			} else {
				n = end
			}
		}
		if n == 0 { // "Dana Wick - Low Tide"
			for i := 0; ; {
				j := strings.Index(t[i:], " - ")
				if j < 0 {
					break
				}
				i += j
				if m, c := longest(t[i+3:]); m > 0 {
					if c = byArtist(c, t[:i]); c != nil {
						n, can = i+3+m, c
						break
					}
				}
				i += 3
			}
		}
		if n == 0 {
			return 0, 0, false
		}
		found = append(found, can)
		return n, len(found) - 1, true
	}
	words := st.words()
	said := map[int64][]detSaid{}
	for _, id := range ids {
		if cur[id] == "" {
			continue
		}
		found = found[:0]
		for _, h := range pairParse(cur[id], words, name) {
			can := slices.DeleteFunc(slices.Clone(found[h.n]), func(o int64) bool { return o == id })
			if len(can) == 0 {
				continue
			}
			if rels := st.wordRels(h.word); len(rels) > 0 {
				h.rel = rels[0]
			}
			said[id] = append(said[id], detSaid{id, can, h})
		}
	}
	if len(said) == 0 {
		return nil
	}
	known := map[[2]int64]bool{}
	for _, p := range st.f.Pairs {
		a, okA := at[p.A]
		b, okB := at[p.B]
		if okA && okB {
			known[[2]int64{a, b}], known[[2]int64{b, a}] = true, true
		}
	}
	s.mu.Lock()
	cfg := s.cfgForDriveLocked(st.drive)
	s.mu.Unlock()
	lock := map[int64]bool{}
	locked := func(id int64) bool {
		v, ok := lock[id]
		if !ok {
			v = s.rbLocked(DeckRow{Path: path.Join(st.dir(), tracks[id].relPath)}, cfg) != ""
			lock[id] = v
		}
		return v
	}
	seen := map[[2]int64]int{} // -> index in out + 1
	for _, id := range ids {
		for _, h := range said[id] {
			if locked(id) || slices.ContainsFunc(h.can, func(o int64) bool { return known[[2]int64{id, o}] }) {
				continue
			}
			h.can = slices.DeleteFunc(h.can, locked)
			if len(h.can) > 1 { // more songs with this name: one of them may tell this pair too
				if back := slices.DeleteFunc(slices.Clone(h.can), func(o int64) bool {
					return !slices.ContainsFunc(said[o], func(x detSaid) bool { return slices.Contains(x.can, id) })
				}); len(back) == 1 {
					h.can = back
				}
			}
			if len(h.can) == 0 {
				continue
			}
			k := [2]int64{min(id, h.can[0]), max(id, h.can[0])}
			if i := seen[k]; i > 0 && len(h.can) == 1 {
				if x := &out[i-1]; !slices.ContainsFunc(x.said, func(y detSaid) bool { return y.song == id }) {
					x.said = append(x.said, h)
				}
				continue
			}
			out = append(out, detItem{group: "new", cur: cur[id], said: []detSaid{h}})
			if len(h.can) == 1 {
				seen[k] = len(out)
			}
		}
	}
	title := func(x detItem) string { return strings.ToLower(tracks[x.said[0].song].title) }
	slices.SortStableFunc(out, func(a, b detItem) int { return strings.Compare(title(a), title(b)) })
	return out
}

// foundPair: the pair an item of "new" would be, with other as the second song. Song 1 is the one played first.
func (st *pairStore) foundPair(x *detItem, na, nb int) (p *songPair, first bool) {
	h := x.said[0].hit
	first = h.rel != "from"
	p = &songPair{A: na, B: nb, Style: st.f.style()}
	mine := 1
	if !first {
		p.A, p.B, mine = nb, na, 2
	}
	st.f.take(p, mine, h)
	if len(x.said) > 1 { // the other comment tells it too
		b := x.said[1].hit
		q := *p
		st.f.take(&q, 3-mine, b)
		if q.Dir != p.Dir {
			p.Dir = 0
		}
		if p.How == "" {
			p.How = q.How
		}
		if p.Len == "" {
			p.Len = q.Len
		}
		*pickOf(3-mine, &p.LA, &p.LB), *pickOf(3-mine, &p.NA, &p.NB) = *pickOf(3-mine, &q.LA, &q.LB), *pickOf(3-mine, &q.NA, &q.NB)
	}
	other := pickOf(3-mine, &p.WA, &p.WB)
	*other = len(x.said) > 1 || st.f.Opts.Write == "both" || st.f.Opts.Write == strconv.Itoa(3-mine)
	return p, first
}

func (s *state) pairTrackFile(st *pairStore, id int64) (string, idxTrack, bool) {
	t, ok := idIndexTrack(st.dir(), id)
	return path.Join(st.dir(), t.relPath), t, ok
}

// pairAddFound saves a pair that comments tell. Those comments stay as they are; the other song's gets the usual text.
func (s *state) pairAddFound(st *pairStore, x *detItem, other int64, group int) error {
	fa, _, okA := s.pairTrackFile(st, x.said[0].song)
	fb, _, okB := s.pairTrackFile(st, other)
	if !okA || !okB {
		return errors.New("a song isn't on the stick any more. Tap Check again")
	}
	na, err := st.addSong(fa)
	if err != nil {
		return err
	}
	nb, err := st.addSong(fb)
	if err != nil {
		return err
	}
	if st.f.between(na, nb) != nil {
		return nil // saved meanwhile
	}
	p, _ := st.foundPair(x, na, nb)
	p.N, p.At = st.f.Next, pairNow().Unix()
	st.f.Next++
	st.f.Pairs = append(st.f.Pairs, p)
	found := []int{na}
	if len(x.said) > 1 {
		found = append(found, nb)
	}
	st.stepIn(group, p.N, nil)
	for _, id := range []int{na, nb} {
		if slices.Contains(found, id) {
			*p.hand(id) = true
		} else if p.side(id).write {
			st.dirty[id] = true
		}
	}
	st.last = p.N
	s.pairLater(st, pairWait)
	s.pairBump()
	return nil
}

// pairRewrite: a song's comment is written again as it is saved.
func (s *state) pairRewrite(st *pairStore, id int) {
	if r := st.f.Songs[id]; r != nil {
		r.force = true
		for _, p := range st.pairsOf(id) {
			*p.hand(id) = false
		}
		st.dirty[id] = true
		s.pairLater(st, pairWait)
	}
}

// pairFix does what the DJ chose for one item.
func (s *state) pairFix(st *pairStore, x *detItem, req pairReq) error {
	p := st.f.pair(x.n)
	if x.n > 0 && p == nil {
		x.done = true
		return nil
	}
	others := func(is func(*detItem) bool) {
		for i := range st.det.items {
			if y := &st.det.items[i]; is(y) {
				y.done = true
			}
		}
	}
	switch x.group + " " + req.Act {
	case "new add":
		o := x.said[0].can[0]
		if len(x.said[0].can) > 1 {
			if !slices.Contains(x.said[0].can, req.Choice) {
				return errors.New("tap the song it is first")
			}
			o = req.Choice
		}
		if err := s.pairAddFound(st, x, o, 0); err != nil {
			return err
		}
		if err := s.pairWrite(st); err != nil {
			return err
		}
	case "new skip", "changed skip", "renamed skip", "missing skip", "gone keep":
	case "changed saved", "renamed update":
		s.pairRewrite(st, x.song)
	case "changed comment":
		if err := s.pairUse(st, x.song); err != nil {
			return err
		}
	case "missing write":
		s.pairRewrite(st, x.song)
		others(func(y *detItem) bool { return y.group == "missing" && y.song == x.song })
	case "missing without":
		before := *p
		if x.song == p.A {
			p.WA = false
		} else {
			p.WB = false
		}
		st.step(p.N, &before)
		st.dirty[p.side(x.song).other] = true // the only comment now, so it tells everything
		if err := s.pairWrite(st); err != nil {
			return err
		}
		s.pairLater(st, pairWait)
	case "missing remove", "gone remove":
		st.step(p.N, p)
		st.f.Pairs = slices.DeleteFunc(st.f.Pairs, func(q *songPair) bool { return q == p })
		st.dropped(p)
		s.pairTouch(st, p, nil)
		others(func(y *detItem) bool { return y.n == p.N })
	default:
		return errors.New("unknown choice")
	}
	x.done = true
	return nil
}

// pairKeyName: Engine's number of a key as DJs read it: 0 is C major, 1 A minor, and so on around the wheel.
func pairKeyName(k int8) string {
	if k == 0 {
		return ""
	}
	k--
	return strconv.Itoa(int(k/2+7)%12+1) + map[bool]string{true: "B", false: "A"}[k%2 == 0]
}

func pairTrackLine(t idxTrack) string {
	var out []string
	if a := strings.TrimSpace(t.artist); a != "" {
		out = append(out, a)
	}
	if t.bpm > 0 {
		out = append(out, strconv.Itoa(int(t.bpm+0.5)))
	}
	if k := pairKeyName(t.key); k != "" {
		out = append(out, k)
	}
	if t.length > 0 {
		out = append(out, fmt.Sprintf("%d:%02d", t.length/60, t.length%60))
	}
	return strings.Join(out, " · ")
}

// pairLook: an item of a list: the one asked for if it is still open, else the next one (nil: none left).
func (s *state) pairLook(st *pairStore, group string, item int) map[string]any {
	at, of, i := -1, 0, 0
	for k, x := range st.det.items {
		if x.group != group {
			continue
		}
		of++
		if !x.done && (at < 0 || (st.det.items[at].id < item && x.id >= item)) {
			at, i = k, of
		}
	}
	if at < 0 {
		return nil
	}
	x := &st.det.items[at]
	v := map[string]any{"group": group, "item": x.id, "i": i, "of": of}
	comment := func(title, cur string, sp pairSpan) {
		v["song"], v["before"], v["mine"], v["after"] = title, cur[:sp.s], cur[sp.s:sp.e], cur[sp.e:]
	}
	switch group {
	case "new":
		h := x.said[0]
		_, t, ok := s.pairTrackFile(st, h.song)
		if !ok {
			break
		}
		title := func(t idxTrack) string {
			if t.title != "" {
				return t.title
			}
			return strings.TrimSuffix(path.Base(t.relPath), path.Ext(t.relPath))
		}
		comment(title(t), x.cur, h.hit.part)
		can, lines := []any{}, map[string]int{}
		var ot idxTrack
		for _, id := range h.can {
			_, ot, _ = s.pairTrackFile(st, id)
			lines[pairTrackLine(ot)]++
		}
		for _, id := range h.can {
			_, o, _ := s.pairTrackFile(st, id)
			line := pairTrackLine(o)
			if lines[line] > 1 { // the same in everything: then by its file
				line += " · " + path.Base(o.relPath)
			}
			can = append(can, map[string]any{"id": id, "title": title(o), "sub": line})
		}
		p, first := st.foundPair(x, 1, 2)
		a, b := title(t), title(ot)
		if !first {
			a, b = b, a
		}
		sub := st.f.detail(p, p.sideAll(1), pairOptsStd().pairStyle)
		if sub == "" {
			sub = "no way to mix chosen"
		}
		if p.Dir == 0 {
			sub = "both ways, " + sub
		}
		v["can"], v["a"], v["b"], v["both"], v["sub"], v["how"] = can, a, b, p.Dir == 0, capFirst(sub), st.f.howView(p.How)
		if len(x.said) == 1 && p.WA && p.WB {
			v["also"] = title(ot)
		}
	default:
		r := st.f.Songs[x.song]
		if r == nil {
			break
		}
		comment(pairShowName(r), x.cur, pairSpan{len(x.cur), len(x.cur)})
		if p := st.f.pair(x.n); p != nil {
			from := x.song
			if group == "gone" { // seen from the song that is there
				from = p.side(x.song).other
			}
			d := p.side(from)
			v["head"] = pairShowName(st.f.Songs[from]) + " " + d.rel + " " + pairShowName(st.f.Songs[d.other])
			v["sub"] = st.f.detail(p, p.sideAll(from), pairOptsStd().pairStyle)
		}
		if len(x.diffs) > 0 {
			var saved, said []string
			for _, f := range x.diffs {
				if len(x.diffs) == 1 {
					v["head"] = pairShowName(r) + " " + f.title
					saved, said = []string{f.saved}, []string{f.said}
					break
				}
				v["head"] = pairShowName(r) + ": " + strconv.Itoa(len(x.diffs)) + " pairs"
				saved, said = append(saved, f.title+": "+f.saved), append(said, f.title+": "+f.said)
			}
			v["saved"], v["said"] = strings.Join(saved, "\n"), strings.Join(said, "\n")
		}
		v["was"], v["now"] = x.was, x.now
	}
	return map[string]any{"drive": st.drive, "look": v, "undo": len(st.undo) > 0, "err": st.err}
}
