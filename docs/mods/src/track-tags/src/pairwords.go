package main

// Song pairs, step 2 (0.25.0): the words pairs are written with, Full / Short / My own, and the list of all pairs.

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	pairWordMax  = 24
	pairShortMax = 12
)

var pairRels = []struct{ key, label string }{{"into", "Goes into the other song"}, {"from", "Comes from the other song"}, {"with", "Works both ways"}}

// wordList: what the Words page shows: the three directions and every way that is on, full and short.
func (f *pairFile) wordList() []any {
	out := []any{}
	y := f.Opts.pairStyle
	add := func(key, label, full, short string) {
		out = append(out, map[string]any{"key": key, "label": label, "full": full, "short": short})
	}
	for _, r := range pairRels {
		add(r.key, r.label, y.word(r.key, false), y.word(r.key, true))
	}
	for _, w := range f.Ways {
		if w.On && !w.Gone {
			add("way:"+w.ID, w.Name, f.wayWord(y, w.ID, false), f.wayWord(y, w.ID, true))
		}
	}
	return out
}

// pairWord: a word as it can stand in comments.
func pairWord(s string) string {
	s = strings.NewReplacer("/*", " ", "*/", " ", "(", " ", ")", " ", "[", " ", "]", " ", ",", " ", ";", " ", "|", " ", "\n", " ").Replace(strings.ToValidUTF8(s, ""))
	for t := ""; t != s; {
		t, s = s, strings.ReplaceAll(oneSpace(dropSymbols(s)), " / ", " ")
	}
	return strings.TrimSpace(strings.TrimRight(s, ": "+tagSymbols))
}

func (f *pairFile) wordOf(y pairStyle, key string, short bool) string {
	if id, ok := strings.CutPrefix(key, "way:"); ok {
		return f.wayWord(y, id, short)
	}
	return y.word(key, short)
}

func (y *pairStyle) putWord(key string, short bool, word string) {
	if short {
		key = "s:" + key
	}
	y.Words = maps.Clone(y.Words)
	if y.Words == nil {
		y.Words = map[string]string{}
	}
	if word == "" {
		delete(y.Words, key)
	} else {
		y.Words[key] = word
	}
	if len(y.Words) == 0 {
		y.Words = nil
	}
}

// saysWord: whether a comment of pair p has this word.
func (f *pairFile) saysWord(p *songPair, key string, short bool) bool {
	y := f.Styles[p.Style]
	way, isWay := strings.CutPrefix(key, "way:")
	for _, id := range []int{p.A, p.B} {
		d := p.side(id)
		switch {
		case !d.write || d.own != "":
		case isWay && p.How == way && y.How == map[bool]string{false: "full", true: "short"}[short]:
			return true
		case !isWay && d.rel == key && (y.How == "short") == short:
			return true
		}
	}
	return false
}

// setWord changes one word. ask: some pairs have it, so the DJ chooses first whether they change too (req.All). again:
// the pairs whose comments have to be written again.
func (f *pairFile) setWord(req pairReq) (ask map[string]any, again []*songPair, err error) {
	way, isWay := strings.CutPrefix(req.Key, "way:")
	if isWay && f.way(way) == nil || !isWay && !slices.ContainsFunc(pairRels, func(r struct{ key, label string }) bool { return r.key == req.Key }) {
		return nil, nil, errors.New("this word isn't there any more")
	}
	std := f.wordOf(pairStyle{}, req.Key, req.Short)
	word, most := pairWord(req.Word), pairWordMax
	if req.Short {
		most = pairShortMax
	}
	switch {
	case word == "" && strings.TrimSpace(req.Word) != "":
		return nil, nil, errors.New("that can't be used: these signs separate things in comments, or make a tag")
	case word == "": // back to the usual word
		word = std
	case utf8.RuneCountInString(word) > most:
		return nil, nil, fmt.Errorf("%d characters at most", most)
	}
	old := f.wordOf(f.Opts.pairStyle, req.Key, req.Short)
	if word == old {
		return nil, nil, nil
	}
	for _, p := range f.Pairs {
		if f.saysWord(p, req.Key, req.Short) && f.wordOf(f.Styles[p.Style], req.Key, req.Short) != word {
			again = append(again, p)
		}
	}
	if len(again) > 0 && req.All == nil {
		return map[string]any{"key": req.Key, "short": req.Short, "old": old, "new": word, "total": len(f.Pairs), "uses": len(again)}, nil, nil
	}
	if word == std {
		word = ""
	}
	f.Opts.putWord(req.Key, req.Short, word)
	if req.All == nil || !*req.All {
		return nil, nil, nil
	}
	for _, p := range again {
		y := f.Styles[p.Style]
		y.putWord(req.Key, req.Short, word)
		p.Style = f.styleOf(y)
	}
	return nil, again, nil
}

// examples: the cards on the Options page, each with what it writes for the same two songs.
func (f *pairFile) examples() []any {
	out := []any{}
	now := f.Opts.preset()
	t := idxTrack{title: "Copper Sky (Original Mix)", artist: "Halden"}
	lib := &idxLibrary{info: map[int64]idxTrack{1: t}}
	for _, c := range []struct{ id, label string }{{"full", "Full"}, {"short", "Short"}, {"own", "My own"}} {
		y := f.Opts.pairStyle
		if p, ok := pairPresets[c.id]; ok {
			y.setParts(p)
		} else if f.Opts.Mine == nil {
			continue
		} else {
			y.setParts(*f.Opts.Mine)
		}
		p := &songPair{A: 1, B: 2, Dir: 1, WA: true, WB: true, How: "bass"}
		text := y.word("into", y.How == "short") + " " + pairNames(lib, t, nil, y)[0]
		if d := f.detail(p, p.side(1), y); d != "" {
			text += ": " + d
		}
		out = append(out, map[string]any{"id": c.id, "label": c.label, "text": text, "on": c.id == now})
	}
	return out
}

// ---- all pairs ----

// pairLine: a pair in a list: the song that is played first, the other one, and how.
func (st *pairStore) line(p *songPair) map[string]any {
	a, b := p.A, p.B
	if p.Dir == 2 {
		a, b = b, a
	}
	sub := st.f.detail(p, p.sideAll(a), pairOptsStd().pairStyle)
	if p.Dir == 0 {
		if sub != "" {
			sub += ", "
		}
		sub = capFirst(sub + "both ways")
	} else if sub == "" {
		sub = "No way to mix chosen"
	}
	return map[string]any{"n": p.N, "a": pairShowName(st.f.Songs[a]), "b": pairShowName(st.f.Songs[b]), "both": p.Dir == 0, "sub": sub, "how": st.f.howView(p.How)}
}

// sideAll: a pair seen from song id with everything there is to tell, whichever comment it is in.
func (p *songPair) sideAll(id int) pairSide {
	d := p.side(id)
	d.owr = false
	var notes []string
	for _, n := range []string{p.NA, p.NB} {
		if n != "" {
			notes = append(notes, n)
		}
	}
	d.note = strings.Join(notes, ", ")
	return d
}

func (s *state) pairAll(st *pairStore, sort string) map[string]any {
	ps := slices.Clone(st.f.Pairs)
	name := func(p *songPair) string {
		a, b := p.A, p.B
		if p.Dir == 2 {
			a, b = b, a
		}
		return strings.ToLower(pairShowName(st.f.Songs[a]) + "\x00" + pairShowName(st.f.Songs[b]))
	}
	if sort == "new" {
		slices.SortStableFunc(ps, func(a, b *songPair) int { return b.N - a.N })
	} else {
		names := map[int]string{}
		for _, p := range ps {
			names[p.N] = name(p)
		}
		slices.SortStableFunc(ps, func(a, b *songPair) int { return strings.Compare(names[a.N], names[b.N]) })
	}
	out := []any{}
	for _, p := range ps {
		out = append(out, st.line(p))
	}
	return map[string]any{"drive": st.drive, "pairs": out, "count": len(out), "undo": len(st.undo) > 0, "err": st.err}
}
