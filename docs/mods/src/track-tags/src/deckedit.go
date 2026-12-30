package main

// Editing colours on the deck (0.18.0): the Edit tab of the deck's Colours pop-up. It changes the
// same settings the phone editor does (a set's rules, a set's name and line strength, adding a set), for
// the deck's own colours or one stick's colours file, and saves them the same way (saveConfigLocked).
// Every answer carries what was there before ("prev"), which the deck sends back for Undo.
// Read-only and rekordbox sticks are refused, as in the editor (stickWritableLocked).

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"track-tags/web"
)

// editPart is the colour part of a config that the deck's Edit tab changes (and Undo puts back).
// 0.19.0: also the Look (tint, stripe), so Undo covers the Look page and Copy; StickUndo: Undo is the
// stick's own "Undo the last save" (swaps colours.json and colours.bak.json), for Stop using / Save default.
type editPart struct {
	Rules           []Rule      `json:"rules"`
	Sets            []ColourSet `json:"sets,omitempty"`
	TintSet         int         `json:"tintSet"`
	Split           []float64   `json:"split,omitempty"`
	TintSplit       bool        `json:"tintSplit,omitempty"`
	StripeSplit     []float64   `json:"stripeSplit,omitempty"`
	TintOrder       []int       `json:"tintOrder,omitempty"`
	StripeOrder     []int       `json:"stripeOrder,omitempty"`
	TintDiag        bool        `json:"tintDiag,omitempty"`
	TintBack        bool        `json:"tintBack,omitempty"`
	TintTop         bool        `json:"tintTop,omitempty"`
	LineTop         bool        `json:"lineTop,omitempty"`
	BlankStart      float64     `json:"blankStart,omitempty"`
	BlankEnd        float64     `json:"blankEnd,omitempty"`
	BlankStartSlant bool        `json:"blankStartSlant,omitempty"`
	BlankEndSlant   bool        `json:"blankEndSlant,omitempty"`
	Tint            *float64    `json:"tint,omitempty"`
	Stripe          *int        `json:"stripe,omitempty"`
	StickUndo       bool        `json:"stickUndo,omitempty"`
	// StickRemove: Undo takes the stick's colours file away again (it had none before a Copy).
	StickRemove bool `json:"stickRemove,omitempty"`
}

func partOf(c Config) editPart {
	var p editPart
	tint, stripe := c.Tint, c.Stripe
	b, _ := json.Marshal(editPart{Rules: c.Rules, Sets: c.Sets, TintSet: c.TintSet, Split: c.Split, TintSplit: c.TintSplit, StripeSplit: c.StripeSplit, TintDiag: c.TintDiag, TintBack: c.TintBack, TintTop: c.TintTop, LineTop: c.LineTop, TintOrder: c.TintOrder, StripeOrder: c.StripeOrder, BlankStart: c.BlankStart, BlankEnd: c.BlankEnd, BlankStartSlant: c.BlankStartSlant, BlankEndSlant: c.BlankEndSlant, Tint: &tint, Stripe: &stripe})
	_ = json.Unmarshal(b, &p)
	if p.Rules == nil {
		p.Rules = []Rule{}
	}
	return p
}

// putIn gives c these settings (Undo).
func (p editPart) putIn(c *Config) {
	c.Rules, c.Sets, c.TintSet, c.Split, c.TintSplit = p.Rules, p.Sets, p.TintSet, p.Split, p.TintSplit
	c.StripeSplit, c.TintDiag, c.TintBack = p.StripeSplit, p.TintDiag, p.TintBack
	c.TintTop, c.LineTop = p.TintTop, p.LineTop
	c.TintOrder, c.StripeOrder = p.TintOrder, p.StripeOrder
	c.BlankStart, c.BlankEnd, c.BlankStartSlant, c.BlankEndSlant = p.BlankStart, p.BlankEnd, p.BlankStartSlant, p.BlankEndSlant
	if p.Tint != nil {
		c.Tint = *p.Tint
	}
	if p.Stripe != nil {
		c.Stripe = *p.Stripe
	}
	if c.Rules == nil {
		c.Rules = []Rule{}
	}
}

// cloneCfg is a deep copy (rules and sets are slices shared with the state otherwise).
func cloneCfg(c Config) Config {
	var out Config
	b, _ := json.Marshal(c)
	_ = json.Unmarshal(b, &out)
	return out
}

type deckTag struct {
	Word string `json:"word"`
	N    int    `json:"n"`
}

// tagsIn: the #tags of a comment, lower case, each once ("#" at the start or after a word gap, as the
// rules' tags; the word runs while its characters are word characters, see colourAlnum).
func tagsIn(comment string) []string {
	lc := []rune(strings.ToLower(comment))
	var out []string
	for i := 0; i < len(lc); i++ {
		if lc[i] != '#' || (i > 0 && colourAlnum(lc[i-1])) {
			continue
		}
		j := i + 1
		for j < len(lc) && colourAlnum(lc[j]) {
			j++
		}
		if j > i+1 && j-i-1 <= 64 {
			w := string(lc[i+1 : j])
			dup := false
			for _, o := range out {
				dup = dup || o == w
			}
			if !dup {
				out = append(out, w)
			}
		}
		i = j - 1
	}
	return out
}

// editScan counts, over the tracks of the given drives, the #tags in use and the tracks each rule of
// each set colours; inUse: the tags of every system in the comments;
// tagged: how many tracks have tags of each. Comments still queued in EngineX, or saved here moments ago, count as they will be.
func editScan(drives []string, c Config, fresh map[string]string) (tags []deckTag, inUse map[string][]deckTag, tagged map[string]int, counts [][]int) {
	root := mediaRoot()
	n := c.setCount()
	compiled := make([][]colourRule, n)
	counts = make([][]int, n)
	for k := 0; k < n; k++ {
		compiled[k] = compileRules(c.setView(k))
		counts[k] = make([]int, len(c.setRules(k)))
	}
	tagged = map[string]int{}
	byWord, syms, brackets, myTags := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	genres, genreAs := map[string]int{}, map[string]string{} // by lower case; as the first track writes it
	for _, d := range drives {
		dir := path.Join(root, d)
		queued := map[int64]string{}
		if qf, _, err := pendingRead(filepath.Join(dir, "Engine Library", "Database2", pendingFileName)); err == nil {
			for _, m := range qf.TrackMetadata {
				queued[m.TrackID] = m.Comment
			}
		}
		rb := c.rbUsed(d) && rbReadable(dir) // tracks that show their rekordbox colour only: not counted
		_ = idIndexEach(dir, func(id int64, t idxTrack) {
			if rb && rbInExport(dir, t.relPath) {
				return
			}
			cm := t.comment
			if q, ok := queued[id]; ok {
				cm = q
			}
			if f, ok := fresh[path.Join(dir, t.relPath)]; ok {
				cm = f
			}
			gs := genresIn(t.genre)
			if len(gs) > 0 {
				tagged[sysGenre]++
			}
			for _, w := range gs {
				key := itemKey(w)
				if genres[key]++; genreAs[key] == "" {
					genreAs[key] = w
				}
			}
			if cm == "" && len(gs) == 0 {
				return
			}
			for _, w := range tagsIn(cm) {
				byWord[w]++
			}
			sy, br, my := tagsInUse(cm)
			for i, l := range [][]string{sy, br, my} {
				if len(l) > 0 {
					tagged[[]string{"sym", "bracket", "mytag"}[i]]++
				}
				for _, w := range l {
					[]map[string]int{syms, brackets, myTags}[i][w]++
				}
			}
			for k := 0; k < n; k++ {
				for _, i := range matchAll(compiled[k], withGenre(cm, t.genre)) { // 0.44.0: a song counts for each of its tags
					if i < len(counts[k]) {
						counts[k][i]++
					}
				}
			}
		})
	}
	byGenre := map[string]int{}
	for key, x := range genres {
		byGenre[genreAs[key]] = x
	}
	return topTags(byWord), map[string][]deckTag{"sym": topTags(syms), "bracket": topTags(brackets), "mytag": topTags(myTags), sysGenre: topTags(byGenre)}, tagged, counts
}

// topTags: the 60 most used tags, most used first.
func topTags(byWord map[string]int) []deckTag {
	tags := []deckTag{}
	for w, k := range byWord {
		tags = append(tags, deckTag{w, k})
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].N != tags[j].N {
			return tags[i].N > tags[j].N
		}
		return tags[i].Word < tags[j].Word
	})
	if len(tags) > 60 {
		tags = tags[:60]
	}
	return tags
}

var editScanCache struct {
	sync.Mutex
	key    string
	at     time.Time
	tags   []deckTag
	inUse  map[string][]deckTag
	tagged map[string]int
	counts [][]int
}

// editDrivesLocked: the drives (with an Engine library) whose tracks a target's colours colour: the
// stick itself, or for the deck's own colours ("") every drive without a colours file of its own.
func (s *state) editDrivesLocked(target string) []string {
	root := mediaRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		d := e.Name()
		if !validDrive(d) || (target != "" && d != target) {
			continue
		}
		if st, err := os.Stat(idxDBPath(path.Join(root, d))); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if target == "" && s.lookKeyLocked(d) != "" {
			continue
		}
		out = append(out, d)
	}
	return out
}

// deckEditViewLocked: what the Edit tab shows for a target.
func (s *state) deckEditViewLocked(target string) (map[string]any, Config, error) {
	c, err := s.targetCfgLocked(target)
	if err != nil {
		return nil, c, err
	}
	targets := []map[string]any{{"drive": "", "name": "This deck", "has": true, "ok": true}}
	for _, st := range s.stickListLocked() {
		d := st["drive"].(string)
		t := map[string]any{"drive": d, "name": d, "has": st["has"], "ok": true}
		if err := s.stickWritableLocked(d); err != nil {
			t["ok"], t["why"] = false, capFirst(err.Error())
		}
		if st["fromBak"] == true {
			t["bad"] = "Its settings file is damaged. The save before that one is used, and your next change repairs the file."
		} else if st["error"] != nil {
			t["bad"] = "Its settings file is damaged, so it uses this deck's settings. Tap to give it new ones."
		}
		targets = append(targets, t)
	}
	v := map[string]any{"target": target, "active": s.active, "targets": targets, "rules": c.Rules, "sets": c.Sets,
		"setN": c.setCount(), "ok": true, "rev": s.rev,
		// 0.19.0: the Look page and the More page's switches (the switches are the deck's own).
		"tint": c.Tint, "stripe": c.Stripe, "tintSet": c.TintSet, "tintSplit": c.TintSplit, "split": c.Split,
		"stripeSplit": c.StripeSplit, "tintDiag": c.TintDiag, "tintBack": c.TintBack, "tintTop": c.TintTop, "lineTop": c.LineTop, "tintOrder": c.TintOrder, "stripeOrder": c.StripeOrder,
		"blankStart": c.BlankStart, "blankEnd": c.BlankEnd, "blankStartSlant": c.BlankStartSlant, "blankEndSlant": c.BlankEndSlant,
		"deck": s.deckSwitchesLocked(), "rbHere": s.rbHereLocked(target)}
	if c.Rules == nil {
		v["rules"] = []Rule{}
	}
	if target != "" {
		if err := s.stickWritableLocked(target); err != nil {
			v["ok"], v["why"] = false, capFirst(err.Error())
		}
		if st := s.sticks[target]; st != nil {
			v["has"], v["bak"] = st.Has, st.HasBak
		}
	}
	return v, c, nil
}

// addScan puts the #tags in use and the per-rule track counts into an Edit tab answer (no lock held).
func (s *state) addScan(v map[string]any, target string, c Config) (tagged map[string]int) {
	if d, ok := v["deck"].(map[string]any); ok && d["rbBeta"] == true {
		s.mu.Lock()
		deck := s.deck
		s.mu.Unlock()
		d["rbSticks"] = rbStickList(deck)
	}
	s.refreshQueued()
	s.mu.Lock()
	drives := s.editDrivesLocked(target)
	fresh := s.freshLocked()
	s.mu.Unlock()
	rb, _ := json.Marshal([]any{target, drives, c.Rules, c.Sets, fresh, c.rbBeta(), c.RBUse})
	key := string(rb)
	editScanCache.Lock()
	defer editScanCache.Unlock()
	if editScanCache.key != key || time.Since(editScanCache.at) > 10*time.Second {
		editScanCache.tags, editScanCache.inUse, editScanCache.tagged, editScanCache.counts = editScan(drives, c, fresh)
		editScanCache.key, editScanCache.at = key, time.Now()
	}
	v["tags"], v["inUse"], v["counts"], v["drives"] = editScanCache.tags, editScanCache.inUse, editScanCache.counts, drives
	if target == "" && s.askTags() {
		v["ask"] = askView(editScanCache.inUse, editScanCache.tagged)
	}
	v["how"] = target == "" && s.howTags()
	return editScanCache.tagged
}

// sysQuestion: the answer to GET /deck/sys. pairs: each tag as it is and as it will be; dropped: tags that would be the
// same as an earlier one; had, has: how many tracks show this group now, and will; lose: how many stop showing it
// (their comments keep the old tags).
func (s *state) sysQuestion(target string, k int, sys, sym string) (map[string]any, error) {
	s.refreshQueued()
	s.mu.Lock()
	c, err := s.targetCfgLocked(target)
	drives := s.editDrivesLocked(target)
	deck := s.deck
	fresh := s.freshLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	next, pairs, dropped, err := switchSys(c, k, sys, sym)
	if err != nil {
		return nil, err
	}
	if pairs == nil {
		pairs = []sysPair{}
	}
	if dropped == nil {
		dropped = []string{}
	}
	if sys == sysGenre || c.sysOf(k) == sysGenre { // 0.29.0: the group starts over, so there is nothing to compare
		return map[string]any{"set": k, "sys": sys, "pairs": pairs, "dropped": dropped, "had": 0, "has": 0, "lose": 0, "sticks": []any{}, "left": 0}, nil
	}
	// 0.23.0, "Group and tracks": the comments it would rewrite, per stick. My Tags can't be written.
	sticks, left := []map[string]any{}, 0
	if sys != c.sysOf(k) && sys != sysMyTag && c.sysOf(k) != sysMyTag {
		items, l, err := s.sysScan(sysShows(c, k), sysRewriter(c, next, k, sys), drives, deck.rbUsed, fresh)
		if err != nil {
			return nil, err
		}
		left, sticks = l, sysSticks(drives, items)
	}
	old, now := compileRules(c.setView(k)), compileRules(next.setView(k))
	had, has, lose := 0, 0, 0
	err = eachComment(drives, deck.rbUsed, fresh, true, func(_ string, _ int64, _ idxTrack, cm string) {
		a, _ := matchRule(old, cm)
		b, _ := matchRule(now, cm)
		if a >= 0 {
			had++
		}
		if b >= 0 {
			has++
		} else if a >= 0 {
			lose++
		}
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"set": k, "sys": sys, "pairs": pairs, "dropped": dropped, "had": had, "has": has, "lose": lose,
		"sticks": sticks, "left": left}, nil
}

func (s *state) deckEditRoutes(mux *web.Mux, guard func(web.Handler) web.Handler) {
	targetOf := func(r *web.Request) string {
		if t, ok := r.URL.Query()["target"]; ok {
			return t[0]
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.active
	}
	mux.Handle("GET /deck/edit", guard(func(w *web.Writer, r *web.Request) {
		s.refreshSticks(false)
		target := targetOf(r)
		s.mu.Lock()
		v, c, err := s.deckEditViewLocked(target)
		s.mu.Unlock()
		if err != nil {
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		s.addScan(v, target, c)
		v["run"] = s.sysView()
		reply(w, 200, v)
	}))
	// 0.26.1: the deck's Undo list. Engine throws the clock away and makes a new one, so the clock can't keep it.
	mux.Handle("GET /deck/undo", guard(func(w *web.Writer, r *web.Request) {
		s.mu.Lock()
		u := s.undoList
		s.mu.Unlock()
		if u == nil {
			u = json.RawMessage("[]")
		}
		reply(w, 200, u)
	}))
	mux.Handle("POST /deck/undo", guard(func(w *web.Writer, r *web.Request) {
		var u []json.RawMessage
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&u); err != nil || len(u) > 20 {
			reply(w, 400, map[string]string{"error": "expected a list"})
			return
		}
		b, _ := json.Marshal(u)
		s.mu.Lock()
		s.undoList = b
		s.mu.Unlock()
		reply(w, 200, map[string]any{"ok": true})
	}))
	// 0.39.0: the fields the Tags button ticked in Engine's search, to untick them later; kept here for a new clock, as Undo is.
	mux.Handle("GET /deck/tagfields", guard(func(w *web.Writer, r *web.Request) {
		s.mu.Lock()
		f := s.tagFields
		s.mu.Unlock()
		if f == nil {
			f = json.RawMessage("null")
		}
		reply(w, 200, f)
	}))
	mux.Handle("POST /deck/tagfields", guard(func(w *web.Writer, r *web.Request) {
		var f map[string][]string
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&f); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON"})
			return
		}
		b, _ := json.Marshal(f)
		s.mu.Lock()
		s.tagFields = b
		s.mu.Unlock()
		reply(w, 200, map[string]any{"ok": true})
	}))
	// 0.42.0: the tile in the Control Center was tapped (on) and the pop-up is open (off). A clock that Engine makes in between
	// asks, and opens it: only just after the tap.
	mux.Handle("GET /deck/open", guard(func(w *web.Writer, r *web.Request) {
		s.mu.Lock()
		open := !s.openAt.IsZero() && time.Since(s.openAt) < 5*time.Second
		s.mu.Unlock()
		reply(w, 200, map[string]any{"open": open})
	}))
	mux.Handle("POST /deck/open", guard(func(w *web.Writer, r *web.Request) {
		var req struct {
			On *bool `json:"on"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.On == nil {
			reply(w, 400, map[string]string{"error": "expected JSON {on}"})
			return
		}
		s.mu.Lock()
		s.openAt = time.Time{}
		if *req.On {
			s.openAt = time.Now()
		}
		s.mu.Unlock()
		reply(w, 200, map[string]any{"ok": true})
	}))
	// 0.22.0: what giving a group another tag system would do; nothing is changed.
	mux.Handle("GET /deck/sys", guard(func(w *web.Writer, r *web.Request) {
		s.refreshSticks(false)
		k, err := strconv.Atoi(r.URL.Query().Get("set"))
		if err != nil {
			reply(w, 400, map[string]string{"error": "which group?"})
			return
		}
		q := r.URL.Query()
		var v map[string]any
		if del := q.Get("del"); del != "" { // 0.47.0
			rule, _ := strconv.Atoi(q.Get("rule"))
			v, err = s.delQuestion(targetOf(r), del, k, rule)
		} else if mark := q.Get("mark"); mark != "" { // 0.51.0
			rule, _ := strconv.Atoi(q.Get("rule"))
			v, err = s.markQuestion(targetOf(r), mark, k, rule, q.Get("sym"), q.Get("to"))
		} else {
			v, err = s.sysQuestion(targetOf(r), k, q.Get("sys"), q.Get("sym"))
		}
		if err != nil {
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		reply(w, 200, v)
	}))
	mux.Handle("POST /deck/edit", guard(func(w *web.Writer, r *web.Request) {
		var req editReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON {op, ...}"})
			return
		}
		s.refreshSticks(true)
		target := targetOf(r)
		if req.Op == "start" || req.Op == "fresh" || req.Op == "sys" && req.Sys == sysGenre {
			s.readStartUse(target)
		}
		s.mu.Lock()
		v, err := s.deckEditLocked(target, req)
		var c Config
		if err == nil {
			prev, prevTarget := v["prev"], v["prevTarget"]
			if prevTarget == nil {
				prevTarget = target // the deck's Undo sends prev back to the colours it came from
			}
			v, c, err = s.deckEditViewLocked(target)
			if v != nil {
				v["prev"], v["prevTarget"] = prev, prevTarget
			}
		}
		s.mu.Unlock()
		if err != nil {
			// 422, never 409/410: Qt's QML XHR turns those into status 0 with no text (0.11.2)
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		s.addScan(v, target, c)
		v["run"] = s.sysView()
		reply(w, 200, v)
	}))
}

// deckEditLocked applies one Edit tab change to a target's colours and saves them.
func (s *state) deckEditLocked(target string, req editReq) (map[string]any, error) {
	op, k, rules, name, opacity, restore := req.Op, req.Set, req.Rules, req.Name, req.Opacity, req.Restore
	if s.sys != nil && s.sys.running && op != "deck" {
		return nil, s.changingLocked() // the groups stay as they are while their tags are being rewritten
	}
	switch op { // 0.19.0: changes that aren't one target's colour settings
	case "deck":
		return nil, s.deckSwitchLocked(req)
	case "copy":
		return s.copyLookLocked(target, req.To)
	case "startLater":
		return nil, s.askedTags(true)
	case "howDone":
		return nil, s.howDone()
	case "todeck", "stopUsing", "saveDefault":
		return s.stickOpLocked(target, op)
	}
	if target != "" {
		if err := s.stickWritableLocked(target); err != nil {
			return nil, err
		}
	}
	cur, err := s.targetCfgLocked(target)
	if err != nil {
		return nil, err
	}
	prev := partOf(cur)
	cc := cloneCfg(cur)
	n := cc.setCount()
	inSet := k >= 0 && k < n
	switch op {
	case "rules":
		if !inSet {
			return nil, fmt.Errorf("there is no group %d", k+1)
		}
		if rules == nil {
			rules = []Rule{}
		}
		if err := checkWords(cc.sysOf(k), rules); err != nil {
			return nil, err
		}
		if k == 0 {
			cc.Rules = rules
		} else {
			cc.Sets[k].Rules = rules
		}
	case "kind": // 0.21.0: a colour group or an icon group
		if !inSet {
			return nil, fmt.Errorf("there is no group %d", k+1)
		}
		kind := ""
		if req.Kind == "icon" {
			kind = "icon"
		}
		if len(cc.Sets) == 0 {
			cc.Sets = []ColourSet{{Name: "Group 1", Opacity: 1}}
		}
		cc.Sets[k].Kind = kind
	case "start": // 0.23.0: the answer to "How do you tag your tracks?" (firsttags.go)
		if target != "" || !s.askTags() {
			return nil, fmt.Errorf("the tags are set up already")
		}
		startTags(&cc, req.Sys, s.startUse)
		if req.Starter == "energy" {
			energyTags(&cc)
		}
		if err := s.askedTags(!plainSys(cleanSys(req.Sys))); err != nil {
			return nil, err
		}
	case "fresh": // 0.26.1: a stick without colours gets its own, not made from the deck's
		if target == "" || s.lookKeyLocked(target) != "" {
			return nil, fmt.Errorf("the tags are set up already")
		}
		if cc, err = withLook(s.deck, lookOf(defaults())); err != nil {
			return nil, err
		}
		sys := s.startBest
		if sys == "sym" {
			sys = sysSymbol
		}
		startTags(&cc, sys, s.startUse)
		prev = editPart{StickRemove: true}
	case "sys": // 0.22.0: another tag system for a group (GET /deck/sys is the question before it)
		was := cc.sysOf(k)
		if cc, _, _, err = switchSys(cc, k, req.Sys, req.Sym); err != nil {
			return nil, err
		}
		if req.Sys == sysGenre && was != sysGenre {
			startGenres(&cc, k, s.startUse)
		}
	case "sym": // 0.22.0: the symbol a group puts on a word typed without one
		if !inSet || (req.Sym != "#" && req.Sym != "[" && cleanSym(cc.sysOf(k), req.Sym) == "") {
			return nil, fmt.Errorf("that symbol can't be used here")
		}
		if len(cc.Sets) == 0 {
			cc.Sets = []ColourSet{{Name: "Group 1", Opacity: 1}}
		}
		cc.Sets[k].Sym = cleanSym(cc.sysOf(k), req.Sym)
	case "name", "opacity":
		if !inSet || n < 2 {
			return nil, fmt.Errorf("there is no group %d", k+1)
		}
		if op == "name" {
			cc.Sets[k].Name = name
		} else {
			cc.Sets[k].Opacity = opacity
		}
	case "addSet":
		if n >= maxSets {
			return nil, fmt.Errorf("at most %d groups", maxSets)
		}
		if n == 1 {
			one := ColourSet{}
			if len(cc.Sets) == 1 {
				one = cc.Sets[0] // its kind and tag system stay
			}
			if one.Opacity = 1; strings.TrimSpace(one.Name) == "" {
				one.Name = "Group 1"
			}
			cc.Sets = []ColourSet{one, {Name: "Group 2", Opacity: 1}}
			cc.TintSet = 0
		} else {
			cc.Sets = append(cc.Sets, ColourSet{Name: fmt.Sprintf("Group %d", n+1), Opacity: 1})
		}
		cc.Split, cc.StripeSplit, cc.TintOrder, cc.StripeOrder = nil, nil, nil, nil
	case "restore":
		if restore == nil {
			return nil, fmt.Errorf("nothing to restore")
		}
		if restore.StickUndo || restore.StickRemove {
			if target == "" {
				return nil, fmt.Errorf("nothing to restore")
			}
			if restore.StickRemove {
				return map[string]any{}, s.removeStickLocked(target)
			}
			return map[string]any{}, s.undoStickLocked(target)
		}
		restore.putIn(&cc)
	case "look":
		if req.Tint != nil {
			cc.Tint = math.Round(*req.Tint*200) / 200 // 0.19.3: half % steps
		}
		if req.Stripe != nil {
			cc.Stripe = *req.Stripe
		}
		if req.TintSet != nil {
			cc.TintSet = *req.TintSet
		}
		if req.TintSplit != nil {
			cc.TintSplit = *req.TintSplit
		}
		if req.Split != nil {
			cc.Split = req.Split
			if len(req.Split) == 0 {
				cc.Split = nil
			}
		}
		if req.TintOrder != nil { // 0.19.8: the order of the tint parts, left to right (set numbers)
			cc.TintOrder = req.TintOrder
			if len(req.TintOrder) == 0 {
				cc.TintOrder = nil
			}
		}
		if req.StripeOrder != nil { // ... and of the line parts, top to bottom
			cc.StripeOrder = req.StripeOrder
			if len(req.StripeOrder) == 0 {
				cc.StripeOrder = nil
			}
		}
		if req.StripeSplit != nil {
			cc.StripeSplit = req.StripeSplit
			if len(req.StripeSplit) == 0 {
				cc.StripeSplit = nil
			}
		}
		if req.TintBack != nil {
			cc.TintBack = *req.TintBack
		}
		if req.TintTop != nil {
			cc.TintTop = *req.TintTop
		}
		if req.LineTop != nil {
			cc.LineTop = *req.LineTop
		}
		if req.BlankStart != nil { // 0.19.9: blank blocks at the ends of the tint
			cc.BlankStart = *req.BlankStart
		}
		if req.BlankEnd != nil {
			cc.BlankEnd = *req.BlankEnd
		}
		if req.BlankStartSlant != nil {
			cc.BlankStartSlant = *req.BlankStartSlant
		}
		if req.BlankEndSlant != nil {
			cc.BlankEndSlant = *req.BlankEndSlant
		}
		if req.TintDiag != nil {
			cc.TintDiag = *req.TintDiag
		}
	case "setMove":
		j := k + req.Dir
		if !inSet || n < 2 || j < 0 || j >= n || (req.Dir != 1 && req.Dir != -1) {
			return nil, fmt.Errorf("that group can't move there")
		}
		moveSet(&cc, k, j)
	case "setRemove":
		if !inSet || n < 2 {
			return nil, fmt.Errorf("there is no group %d", k+1)
		}
		removeSet(&cc, k)
	case "rbReset":
		if !inSet {
			return nil, fmt.Errorf("there is no group %d", k+1)
		}
		d := defaults().Rules
		if len(cc.Sets) > 0 {
			cc.Sets[k].Sys, cc.Sets[k].Sym = sysSymbol, "" // the default words are #tags
		}
		if k == 0 {
			cc.Rules = d
		} else {
			cc.Sets[k].Rules = d
		}
	default:
		return nil, fmt.Errorf("unknown change %q", op)
	}
	clean2, err := clean(cc)
	if err != nil {
		return nil, err
	}
	if err := s.saveConfigLocked(target, clean2); err != nil {
		return nil, err
	}
	return map[string]any{"prev": prev}, nil
}
