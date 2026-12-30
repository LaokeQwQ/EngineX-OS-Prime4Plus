package main

// "Group and tracks" (0.23.0): a group gets another tag system and its old tags in the comments are rewritten too
// ("#peak" becomes "[peak]"), on the sticks the DJ ticked.
//
// Everything needed to finish or take back a run is written on the deck (switch-run.json) before anything changes. After
// that the comments themselves say how far it got: a comment is either still the old one, already the new one, or was
// changed by somebody else (then it is left alone). So a pulled stick, a power cut or a stop at any moment loses nothing,
// and Finish and Undo work the same after each of them. Undo puts back the group and the comments in one go.
//
// Saves go through EngineX one by one like every edit. While Engine has the library open EngineX queues them on the
// stick, in one file that it writes again for every edit and applies in one go, in limited time, at the next replug.
// So at most sysQueueMax edits are left waiting per stick; for more tracks the deck asks for a replug first.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"track-tags/web"
)

const (
	sysRunFile    = "switch-run.json"
	sysCommentMax = 4096 // EngineX refuses longer ones (bytes)
)

var (
	sysQueueMax  = 2000
	sysPause     = 40 * time.Millisecond // leave the stick and EngineX room for the deck
	sysBusyPause = 1500 * time.Millisecond
)

// sysGroup: the part of a group a switch changes.
type sysGroup struct {
	Rules []Rule `json:"rules"`
	Sys   string `json:"sys,omitempty"`
	Sym   string `json:"sym,omitempty"`
}

type sysItem struct {
	Drive  string `json:"drive"`
	ID     int64  `json:"id"`
	Path   string `json:"path"` // from the drive's root
	Title  string `json:"title"`
	From   string `json:"from"`
	To     string `json:"to"`
	Status string `json:"status,omitempty"` // "" to do, sysOK, or why it was left alone
}

const sysOK = "ok"

type sysRun struct {
	At     int64             `json:"at"`
	Target string            `json:"target"` // whose settings: a stick, or "" the deck
	Lib    string            `json:"lib,omitempty"`
	Fresh  bool              `json:"fresh,omitempty"` // the target stick had no colours file yet: the run makes it (0.26.1)
	Set    int               `json:"set"`
	Name   string            `json:"name"`
	Libs   map[string]string `json:"libs"` // stick -> its library's own id ("" unknown)
	Old    sysGroup          `json:"old"`
	New    sysGroup          `json:"new"`
	Undo   bool              `json:"undo"` // on its way back to Old
	Done   bool              `json:"done"`
	Why    []string          `json:"why,omitempty"` // why it stopped before the end
	Items  []sysItem         `json:"items"`

	// 0.47.0, delrun.go: a tag ("tag") or group ("group") is deleted, and its tags go out of the comments.
	Del    string    `json:"del,omitempty"`
	Word   string    `json:"word,omitempty"`   // the tag, as it is written
	Before *editPart `json:"before,omitempty"` // a group: the settings with it and without it
	After  *editPart `json:"after,omitempty"`

	// 0.51.0, markrun.go: another symbol for a tag ("tag") or all of a group's ("group"); What says it in words.
	Mark string `json:"mark,omitempty"`
	What string `json:"what,omitempty"`

	running, stop bool
}

func groupOf(c Config, k int) sysGroup {
	g := sysGroup{Rules: c.setRules(k)}
	if k < len(c.Sets) {
		g.Sys, g.Sym = c.Sets[k].Sys, c.Sets[k].Sym
	}
	return g
}

// same: the usual symbol may have been changed since; the tags and their colours may not.
func (g sysGroup) same(o sysGroup) bool {
	a, _ := json.Marshal(append([]Rule{}, g.Rules...))
	b, _ := json.Marshal(append([]Rule{}, o.Rules...))
	return g.Sys == o.Sys && string(a) == string(b)
}

// ---- the comments ----

// sysRewriter returns what a comment becomes when group k of c gets the settings of next: each of the group's tags in its
// new form, right where it stands. ok is false when nothing changes, or when it can't be done without changing what a
// group shows. Tags the group loses (switchSys: dropped) stay as they are.
func sysRewriter(c, next Config, k int, sys string) func(string) (string, bool) {
	return tagRewriter(c, next, k, func(_ int, text string) string {
		_, _, core := tagSplit(text)
		return markTag(core, sys, next.Sets[k].Sym)
	})
}

// tagRewriter: the same for any change of the group's tags; newOf gives the new form of a tag (as it is written) of rule i.
func tagRewriter(c, next Config, k int, newOf func(i int, text string) string) func(string) (string, bool) {
	old, now := c.setRules(k), next.setRules(k)
	owner := map[string]int{} // a new tag -> the old rule it comes from (the first one keeps it)
	takes := map[string]int{} // an old tag that changes -> its rule
	for i, r := range old {
		for _, w := range r.Words {
			key := itemKey(newOf(i, tagText(w, false)))
			if _, ok := owner[key]; !ok {
				owner[key] = i
			}
			if owner[key] == i {
				takes[itemKey(tagText(w, false))] = i
			}
		}
	}
	place := make([]int, len(old)) // an old rule's place in next, -1 gone
	n := 0
	for i, r := range old {
		place[i] = -1
		for _, w := range r.Words {
			if owner[itemKey(newOf(i, tagText(w, false)))] == i {
				place[i] = n
				n++
				break
			}
		}
	}
	was, will := make([][]colourRule, c.setCount()), make([][]colourRule, c.setCount())
	for g := range was {
		was[g], will[g] = compileRules(c.setView(g)), compileRules(next.setView(g))
	}
	if n != len(now) { // never with switchSys's result
		return func(string) (string, bool) { return "", false }
	}
	return func(cm string) (string, bool) {
		cs := []rune(cm)
		finds := uncovered(tagFinds(was[k], []rune(colourLower(cm))))
		slices.SortStableFunc(finds, func(a, b colourFind) int {
			if a.s != b.s {
				return a.s - b.s
			}
			return b.e - a.e
		})
		var out []rune
		at, changed := 0, false
		for _, f := range finds {
			if f.s < at || f.e > len(cs) {
				continue
			}
			text := string(cs[f.s:f.e])
			i, ok := takes[itemKey(text)]
			if !ok {
				continue
			}
			out = append(append(out, cs[at:f.s]...), []rune(newOf(i, text))...)
			at, changed = f.e, true
		}
		if !changed {
			return "", false
		}
		to := string(append(out, cs[at:]...))
		if len(to) > sysCommentMax || to == cm {
			return "", false
		}
		for g := range was {
			want, got := matchAll(was[g], cm), matchAll(will[g], to)
			if g == k {
				// What the new comment shows: the old tags in their new form, and new tags that were already there.
				moved := matchAll(will[g], cm)
				for _, i := range want {
					if p := place[i]; p >= 0 && !slices.Contains(moved, p) {
						moved = append(moved, p)
					}
				}
				slices.Sort(moved)
				want = moved
			}
			if !slices.Equal(want, got) {
				return "", false
			}
		}
		return to, true
	}
}

// sysShows: whether a comment shows group k.
func sysShows(c Config, k int) func(string) bool {
	rules := compileRules(c.setView(k))
	return func(cm string) bool { i, _ := matchRule(rules, cm); return i >= 0 }
}

// sysSticks: the changes per stick, as the question lists them.
func sysSticks(drives []string, items []sysItem) []map[string]any {
	out, n := []map[string]any{}, map[string]int{}
	for _, it := range items {
		n[it.Drive]++
	}
	for _, d := range drives {
		if n[d] > 0 {
			out = append(out, map[string]any{"drive": d, "n": n[d], "ro": driveReadOnly(path.Join(mediaRoot(), d))})
		}
	}
	return out
}

// sysScan: per stick the comments re would rewrite. left: how many tracks with the tags (has) can't be changed (they
// came from rekordbox, or the comment can't take it).
func (s *state) sysScan(has func(string) bool, re func(string) (string, bool), drives []string, rbUsed func(string) bool, fresh map[string]string) (items []sysItem, left int, err error) {
	err = eachComment(drives, rbUsed, fresh, true, func(d string, id int64, t idxTrack, cm string) {
		if !has(cm) {
			return
		}
		to, ok := re(cm)
		dir := path.Join(mediaRoot(), d)
		if !ok || rbImportOf(dir).has(dir, t.relPath, id) {
			left++
			return
		}
		items = append(items, sysItem{Drive: d, ID: id, Path: t.relPath, Title: t.title, From: cm, To: to})
	})
	slices.SortFunc(items, func(a, b sysItem) int {
		return cmp.Or(strings.Compare(a.Drive, b.Drive), cmp.Compare(a.ID, b.ID))
	})
	return
}

// ---- which stick ----

// libID: the id Engine gave the drive's library, "" when it has none that can be read.
func libID(driveDir string) string {
	id, _ := libInfo(driveDir)
	return id
}

// libInfo: that id, and the counter EngineX raises with each change it makes to the library (rbimport.go).
func libInfo(driveDir string) (id string, commit int64) {
	defer func() {
		if recover() != nil {
			id, commit = "", 0
		}
	}()
	db, err := openSQLiteRO(idxDBPath(driveDir))
	if err != nil {
		return "", 0
	}
	defer db.Close()
	root, cols, err := db.table("Information")
	at, ok := cols["uuid"]
	if err != nil || !ok {
		return "", 0
	}
	ct, hasCt := cols[strings.ToLower("lastRekordBoxLibraryImportReadCounter")]
	_ = db.scanTable(root, func(_ int64, rec []byte) error {
		if c, err := db.columns(rec); err == nil && at >= 0 && at < len(c) && id == "" {
			id, _ = c[at].(string)
			if hasCt && ct >= 0 && ct < len(c) {
				commit, _ = c[ct].(int64)
			}
		}
		return nil
	})
	return id, commit
}

func hasLibrary(d string) bool {
	st, err := os.Stat(idxDBPath(path.Join(mediaRoot(), d)))
	return err == nil && st.Mode().IsRegular()
}

// sysDrive: the folder a run's stick is in now: its own name, or another one when it came back as that. A stick with
// the same name but another library isn't it.
func sysDrive(d, lib string) (string, error) {
	other := false
	if hasLibrary(d) {
		if libID(path.Join(mediaRoot(), d)) == lib {
			return d, nil
		}
		other = true
	}
	if lib != "" {
		ents, _ := os.ReadDir(mediaRoot())
		for _, e := range ents {
			if n := e.Name(); n != d && validDrive(n) && hasLibrary(n) && libID(path.Join(mediaRoot(), n)) == lib {
				return n, nil
			}
		}
	}
	if other {
		return "", fmt.Errorf("another stick called %s is plugged in", d)
	}
	return "", fmt.Errorf("%s isn't plugged in", d)
}

// ---- the group ----

// sysGroupLocked makes the group what the run is after (New, or Old for Undo), wherever it moved to since. Already
// so: nothing is saved.
func (s *state) sysGroupLocked(r *sysRun, check bool) error {
	target := r.Target
	if target != "" {
		var err error
		if target, err = sysDrive(target, r.Lib); err != nil {
			return err
		}
	}
	// A run that began on a stick without a file starts from the deck's colours, like any first change (also when the
	// power went before the file was there). Else the file was there and somebody took it away.
	if target != "" && !r.Fresh && (s.sticks[target] == nil || !s.sticks[target].Has) {
		return fmt.Errorf("%s has no settings of its own any more", target)
	}
	c, err := s.targetCfgLocked(target)
	if err != nil {
		return err
	}
	if r.Del == "group" {
		return s.delGroupLocked(r, target, c, check)
	}
	want, have := r.New, r.Old
	if r.Undo {
		want, have = r.Old, r.New
	}
	is := func(k int, g sysGroup) bool { // an empty group (its last tag deleted) is known by its name
		return k < c.setCount() && groupOf(c, k).same(g) && (len(g.Rules) > 0 || !c.multi() || c.Sets[k].Name == r.Name)
	}
	at := func(g sysGroup) int {
		if is(r.Set, g) {
			return r.Set
		}
		for k := 0; k < c.setCount(); k++ {
			if is(k, g) {
				return k
			}
		}
		return -1
	}
	if is(r.Set, want) {
		return nil
	}
	k := at(have)
	if k < 0 {
		if at(want) >= 0 {
			return nil
		}
		return fmt.Errorf("%s's tags or colours were changed since", r.Name)
	}
	if target != "" {
		if err := s.stickWritableLocked(target); err != nil {
			return err
		}
	}
	cc := cloneCfg(c)
	if len(cc.Sets) == 0 {
		cc.Sets = []ColourSet{{Name: "Group 1", Opacity: 1}}
	}
	cc.Sets[k].Sys, cc.Sets[k].Sym = want.Sys, want.Sym
	if k == 0 {
		cc.Rules = want.Rules
	} else {
		cc.Sets[k].Rules = want.Rules
	}
	if cc, err = clean(cc); err != nil {
		return err
	}
	if check {
		return nil
	}
	return s.saveConfigLocked(target, cc)
}

// ---- running ----

func (s *state) sysSave(r *sysRun) error { return writeJSON(filepath.Join(s.dir, sysRunFile), r) }

// sysLoad: the last run, after a restart of the deck.
func (s *state) sysLoad() {
	b, err := os.ReadFile(filepath.Join(s.dir, sysRunFile))
	if err != nil {
		return
	}
	var r sysRun
	if json.Unmarshal(b, &r) != nil {
		return
	}
	if !r.Done && len(r.Why) == 0 {
		r.Why = []string{"The deck was switched off"}
		s.sysStale = true
	}
	s.sys = &r
}

// changingLocked: comments are being changed by a run or the tag converter right now.
func (s *state) changingLocked() error {
	if s.sys != nil && s.sys.running || s.conv != nil && s.conv.Running {
		return errors.New("comments are still being changed: wait for it to finish")
	}
	return nil
}

// goal: the comment an item should end up with, and the one it should have until then.
func (r *sysRun) goal(it sysItem) (goal, from string) {
	if r.Undo {
		return it.From, it.To
	}
	return it.To, it.From
}

// sysLook sees how far each item on the sticks that are here is, by its comment. away: why a stick's items can't be
// looked at; their status stays what it was.
func (s *state) sysLook(r *sysRun, view bool) (at map[string]string, away map[string]string) {
	s.mu.Lock()
	rbUsed := s.deck.rbUsed
	items := slices.Clone(r.Items)
	undo := r.Undo
	s.mu.Unlock()
	at, away = map[string]string{}, map[string]string{}
	found := map[string]map[int64]sysItem{}
	for d, lib := range r.Libs {
		now, err := sysDrive(d, lib)
		if err != nil {
			away[d] = capFirst(err.Error())
			continue
		}
		m := map[int64]sysItem{}
		if err := eachTrack([]string{now}, rbUsed, nil, false, func(_ string, id int64, t idxTrack, cm string) {
			m[id] = sysItem{Path: t.relPath, From: cm}
		}); err != nil {
			away[d] = capFirst(err.Error())
			continue
		}
		at[d], found[d] = now, m
	}
	for i, it := range items {
		m, ok := found[it.Drive]
		if !ok {
			continue
		}
		goal, from := (&sysRun{Undo: undo}).goal(it)
		t, ok := m[it.ID]
		switch {
		case !ok || t.Path != it.Path:
			items[i].Status = "not found, or read-only now"
		case t.From == goal:
			items[i].Status = sysOK
		case t.From == from:
			items[i].Status = ""
		default:
			items[i].Status = "changed meanwhile"
		}
	}
	s.mu.Lock()
	if !view || !r.running { // a run that has just begun knows better
		r.Items = items
	}
	s.mu.Unlock()
	return
}

func sysQueued(d string) int {
	q, _, _ := pendingRead(filepath.Join(mediaRoot(), d, "Engine Library", "Database2", pendingFileName))
	return len(q.TrackMetadata)
}

// sysGo works through a run; the group is already changed. Each stick on its own: one that is pulled out, full or
// read-only doesn't hold up the others.
func (s *state) sysGo(r *sysRun) {
	at, away := s.sysLook(r, false)
	var why []string
	stopped := false
	for d := range r.Libs {
		if w := away[d]; w != "" && slices.ContainsFunc(r.Items, func(it sysItem) bool { return it.Drive == d && it.Status == "" }) {
			why = append(why, w)
		}
	}
	for i := range r.Items {
		s.mu.Lock()
		it, stop := r.Items[i], r.stop
		s.mu.Unlock()
		now := at[it.Drive]
		if it.Status != "" || away[it.Drive] != "" {
			continue
		}
		if stop {
			why, stopped = append(why, "Stopped"), true
			break
		}
		goal, from := r.goal(it)
		if sysQueued(now) >= sysQueueMax {
			away[it.Drive] = fmt.Sprintf("%d changes wait on %s. Eject it and plug it back in, so EngineX can write them", sysQueued(now), it.Drive)
			why = append(why, away[it.Drive])
			continue
		}
		st, err := "", error(nil)
		for try := 0; try < 4; try++ {
			st, err = s.convSave(convItem{Drive: now, ID: it.ID, Path: it.Path, Title: it.Title}, from, goal)
			if err == nil || !strings.Contains(err.Error(), "busy") {
				break
			}
			time.Sleep(sysBusyPause)
		}
		if st == "saved" {
			st = sysOK
		}
		if st != sysOK { // a stick that has just gone also reads as "not in the library"
			if _, gone := sysDrive(now, r.Libs[it.Drive]); gone != nil {
				away[it.Drive] = it.Drive + " was removed"
				why = append(why, away[it.Drive])
				continue
			}
		}
		if err != nil {
			why = append(why, capFirst(err.Error()))
			if strings.Contains(err.Error(), "didn't answer") {
				break
			}
			away[it.Drive] = err.Error()
			continue
		}
		s.mu.Lock()
		r.Items[i].Status = st
		s.mu.Unlock()
		time.Sleep(sysPause)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r.Done = !stopped && !slices.ContainsFunc(r.Items, func(it sysItem) bool { return it.Status == "" })
	if r.Why = why; r.Done {
		r.Why = nil
	}
	r.running, r.stop = false, false
	if err := s.sysSave(r); err != nil && !r.Done {
		r.Why = append(r.Why, "The deck couldn't note this: "+err.Error())
	}
	s.rev++
}

// sysReq: what to start: a switch of group Set to another tag system, or (Del) the deletion of it or one of its tags.
type sysReq struct {
	Target string   `json:"target"`
	Set    int      `json:"set"`
	Sys    string   `json:"sys"`
	Sym    string   `json:"sym"` // 0.31.0: the symbol or bracket the tags get
	Drives []string `json:"drives"`
	Del    string   `json:"del"`  // "tag" or "group"
	Mark   string   `json:"mark"` // "tag" or "group": only another symbol (Sym)
	To     string   `json:"to"`   // with Mark "tag": the new tag as it is written (1.0.0)
	Rule   int      `json:"rule"` // the tag's place in the group
	Word   string   `json:"word"` // what the question was about, so nothing else is deleted
}

// sysStart begins a run with the comments on these drives.
func (s *state) sysStart(q sysReq) error {
	target, k, drives := q.Target, q.Set, q.Drives
	s.mu.Lock()
	err := s.changingLocked()
	if err == nil && s.sys != nil && !s.sys.Done {
		err = errors.New("an earlier change isn't finished: finish it or undo it first")
	}
	c, err2 := s.targetCfgLocked(target)
	here, deck := s.editDrivesLocked(target), s.deck
	noFile := target != "" && s.lookKeyLocked(target) == ""
	fresh := s.freshLocked()
	s.mu.Unlock()
	if err = errors.Join(err, err2); err != nil {
		return err
	}
	if err := errors.Join(readOnlySys(c.sysOf(k)), readOnlySys(q.Sys)); err != nil {
		return err
	}
	if len(drives) == 0 {
		return errors.New("pick a stick")
	}
	r := &sysRun{At: time.Now().Unix(), Target: target, Fresh: noFile, Set: k, Libs: map[string]string{}}
	for _, d := range drives {
		if !slices.Contains(here, d) {
			return fmt.Errorf("%s isn't plugged in, or has its own settings", d)
		}
		if driveReadOnly(path.Join(mediaRoot(), d)) {
			return readOnlyErr(d)
		}
		r.Libs[d] = libID(path.Join(mediaRoot(), d))
	}
	if target != "" {
		r.Lib = libID(path.Join(mediaRoot(), target))
	}
	var next Config
	has, re := sysShows(c, k), (func(string) (string, bool))(nil)
	if q.Mark != "" {
		var pairs []sysPair
		if next, pairs, _, has, _, re, err = markPlan(c, q.Mark, k, q.Rule, q.Sym, q.To); err == nil {
			if r.Mark, r.What = q.Mark, markWhat(c, q.Mark, k, q.Sym, pairs); delName(c, q.Mark, k, q.Rule) != q.Word {
				err = errors.New("the tags were changed meanwhile: try again")
			}
		}
	} else if q.Del != "" {
		if next, has, re, err = delPlan(c, q.Del, k, q.Rule); err == nil && delName(c, q.Del, k, q.Rule) != q.Word {
			err = errors.New("the tags were changed meanwhile: try again")
		}
	} else if next, _, _, err = switchSys(c, k, q.Sys, q.Sym); err == nil {
		re = sysRewriter(c, next, k, q.Sys)
	}
	if err != nil {
		return err
	}
	if r.Items, _, err = s.sysScan(has, re, drives, deck.rbUsed, fresh); err != nil {
		return err
	}
	if len(r.Items) == 0 {
		return errors.New("no comment has these tags any more")
	}
	r.Old, r.Del = groupOf(c, k), q.Del
	if q.Del != "group" {
		r.New = groupOf(next, k)
	} else {
		a, b := partOf(c), partOf(next)
		r.Before, r.After = &a, &b
	}
	if q.Del == "tag" {
		r.Word = q.Word
	}
	if r.Name = "Colours"; c.multi() {
		r.Name = c.Sets[k].Name
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.changingLocked(); err != nil {
		return err
	}
	return s.sysBeginLocked(r)
}

// sysBeginLocked: the plan goes to the deck's disk first, then the group changes, then the comments, in the background.
func (s *state) sysBeginLocked(r *sysRun) error {
	if err := s.sysGroupLocked(r, true); err != nil {
		return err
	}
	r.Done, r.Why, r.stop = false, nil, false
	if err := s.sysSave(r); err != nil {
		return fmt.Errorf("couldn't write the plan on the deck, so nothing was changed: %v", err)
	}
	was := s.sys
	s.sys, s.sysStale = r, false
	if err := s.sysGroupLocked(r, false); err != nil {
		if was != r { // a new run that changed nothing: forget it
			if s.sys = was; was != nil {
				_ = s.sysSave(was)
			} else {
				_ = os.Remove(filepath.Join(s.dir, sysRunFile))
			}
		}
		return err
	}
	r.running = true
	go s.sysGo(r)
	return nil
}

// sysAgain: Finish, Undo, Stop and "Leave it so".
func (s *state) sysAgain(op string, at int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.sys
	if r == nil || r.At != at {
		return errors.New("that change is gone")
	}
	if op == "stop" {
		r.stop = r.running
		return nil
	}
	if err := s.changingLocked(); err != nil {
		return err
	}
	switch op {
	case "finish":
		if r.Done {
			return errors.New("that is finished already")
		}
		return s.sysBeginLocked(r)
	case "undo":
		if r.Undo && r.Done {
			return errors.New("that is undone already")
		}
		back := *r
		back.Undo, back.Items = true, slices.Clone(r.Items)
		if !r.Undo {
			for i := range back.Items {
				back.Items[i].Status = "" // on a stick that isn't here nobody knows
			}
		}
		if err := s.sysBeginLocked(&back); err != nil {
			s.sys = r
			return err
		}
		return nil
	case "leave":
		r.Done, r.Why = true, nil
		return s.sysSave(r)
	}
	return fmt.Errorf("unknown change %q", op)
}

func (s *state) freshLocked() map[string]string {
	fresh := map[string]string{}
	for p, cm := range s.overPath {
		if time.Since(s.overAt[p]) < 2*time.Minute {
			fresh[p] = cm
		}
	}
	return fresh
}

// sysView: the run as the deck shows it, nil when there is none.
func (s *state) sysView() map[string]any {
	s.mu.Lock()
	r := s.sys
	stale := s.sysStale && r != nil && !r.running
	s.sysStale = s.sysStale && !stale
	s.mu.Unlock()
	if r == nil {
		return nil
	}
	if stale { // after a power cut nobody noted how far it got: look at the comments
		s.sysLook(r, true)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ok, left := 0, 0
	for _, it := range r.Items {
		switch it.Status {
		case sysOK:
			ok++
		case "":
		default:
			left++
		}
	}
	v := map[string]any{"at": r.At, "target": r.Target, "set": r.Set, "name": r.Name, "from": r.Old.Sys, "to": r.New.Sys, "del": r.Del, "word": r.Word, "mark": r.Mark, "what": r.What, "undo": r.Undo,
		"done": r.Done, "running": r.running, "total": len(r.Items), "ok": ok, "left": left, "why": strings.Join(r.Why, ". ")}
	v["canUndo"] = !r.running && !(r.Undo && r.Done) && s.sysUndoableLocked(r)
	return v
}

func (s *state) sysUndoableLocked(r *sysRun) bool {
	b := *r
	b.Undo = true
	return s.sysGroupLocked(&b, true) == nil
}

func (s *state) sysRoutes(mux *web.Mux, guard func(web.Handler) web.Handler) {
	mux.Handle("GET /deck/sysrun", guard(func(w *web.Writer, r *web.Request) {
		s.refreshSticks(false)
		reply(w, 200, map[string]any{"run": s.sysView()})
	}))
	mux.Handle("POST /deck/sysrun", guard(func(w *web.Writer, r *web.Request) {
		var req struct {
			Op string `json:"op"` // start, finish, undo, stop, leave
			At int64  `json:"at"`
			sysReq
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON {op, ...}"})
			return
		}
		s.refreshSticks(true)
		var err error
		if req.Op == "start" {
			err = s.sysStart(req.sysReq)
		} else {
			err = s.sysAgain(req.Op, req.At)
		}
		if err != nil {
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		reply(w, 200, map[string]any{"run": s.sysView()})
	}))
}
