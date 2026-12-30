package main

// Another symbol or bracket for a group or one of its tags ("#peak" becomes "@peak"), the tag system staying the same
// (0.51.0: it has to ask whether the tracks change too), or another word for a tag ("#peaktime", 1.0.0). "Tag and tracks" is a run like "Group and tracks" (sysrun.go).

import (
	"errors"
	"fmt"
	"slices"
)

// markPlan: the settings with the new mark on tag rule of group k (mark "tag") or on all of the group's tags ("group");
// to: tag
// rule becomes this one, as it is written, instead (1.0.0); which comments have a tag that changes (has) or already have one in its new form (new), and what they become (re).
func markPlan(c Config, mark string, k, rule int, sym, to string) (next Config, pairs []sysPair, dropped []string, has, now func(string) bool, re func(string) (string, bool), err error) {
	sys := c.sysOf(k)
	switch {
	case k < 0 || k >= c.setCount() || mark != "tag" && mark != "group":
		err = errors.New("there is no such group")
	case plainSys(sys):
		err = readOnlySys(sys)
	case sym != "#" && sym != "[" && cleanSym(sys, sym) == "" || (sym == "[") != (sys == sysBracket) && sym != "(":
		err = errors.New("that symbol can't be used here")
	case mark == "tag" && (rule < 0 || rule >= len(c.setRules(k))):
		err = errors.New("that tag isn't in the settings any more")
	}
	if err == nil && to != "" {
		if mark != "tag" {
			err = errors.New("only a tag gets another word")
		} else if err = checkWords(sys, []Rule{{Words: []string{to}}}); err == nil {
			to = tagText(canonWord(to, false), false)
		}
	}
	if err != nil {
		return
	}
	newOf := func(i int, text string) string {
		if mark == "tag" && i != rule {
			return text
		}
		if to != "" {
			return to
		}
		_, _, core := tagSplit(text)
		return markTag(core, sys, sym)
	}
	old := c.setRules(k)
	if mark == "group" {
		if next, pairs, dropped, err = switchSys(c, k, sys, sym); err != nil {
			return
		}
	} else {
		next = cloneCfg(c)
		l := slices.Clone(old)
		l[rule].Words = nil
		for _, w := range old[rule].Words {
			from := tagText(w, false)
			form := newOf(rule, from)
			for i, r := range old {
				if i != rule && slices.ContainsFunc(r.Words, func(x string) bool { return itemKey(tagText(x, false)) == itemKey(form) }) {
					err = fmt.Errorf("%s is already in this group", form)
					return
				}
			}
			l[rule].Words = append(l[rule].Words, canonWord(form, false))
			pairs = append(pairs, sysPair{from, form, old[rule].Color, old[rule].Icon})
		}
		if k == 0 {
			next.Rules = l
		} else {
			next.Sets[k].Rules = l
		}
		if to != "" && len(l[rule].Words) > 1 {
			l[rule].Words = l[rule].Words[:1]
		}
		if next, err = clean(next); err != nil {
			return
		}
	}
	goes, comes, taken := map[int]bool{}, map[string]bool{}, map[string]bool{} // taken: an earlier tag has that form, so this one is left out
	for i, r := range old {
		for _, w := range r.Words {
			from := tagText(w, false)
			to := itemKey(newOf(i, from))
			if to != itemKey(from) {
				goes[i] = true
				comes[to] = comes[to] || !taken[to]
			}
			taken[to] = true
		}
	}
	was, will, l := compileRules(c.setView(k)), compileRules(next.setView(k)), next.setRules(k)
	has = func(cm string) bool {
		return slices.ContainsFunc(matchAll(was, cm), func(i int) bool { return goes[i] })
	}
	now = func(cm string) bool {
		return slices.ContainsFunc(matchAll(will, cm), func(i int) bool {
			return slices.ContainsFunc(l[i].Words, func(w string) bool { return comes[itemKey(tagText(w, false))] })
		})
	}
	re = tagRewriter(c, next, k, newOf)
	if mark == "tag" { // a comment that has the new tag already doesn't get it twice: the old one goes out
		put := re
		_, _, out, e := delPlan(c, "tag", k, rule)
		if err = e; err != nil {
			return
		}
		re = func(cm string) (string, bool) {
			if has(cm) && now(cm) {
				return out(cm)
			}
			return put(cm)
		}
	}
	return
}

// markWhat: the change in a few words, for the run's page and the Undo line.
func markWhat(c Config, mark string, k int, sym string, pairs []sysPair) string {
	if mark == "tag" && len(pairs) > 0 {
		return pairs[0].From + " › " + pairs[0].To
	}
	name := "Colours"
	if c.multi() {
		name = c.Sets[k].Name
	}
	show := func(s string) string {
		switch s {
		case "[":
			return "[ ]"
		case "(":
			return "( )"
		}
		return s
	}
	return name + ", " + show(c.symOf(k)) + " › " + show(sym)
}

// markQuestion: the answer to GET /deck/sys with mark, as sysQuestion's. had: how many songs have a tag that changes,
// has: how many have one in its new form already, lose: how many show it no more when their comment stays.
func (s *state) markQuestion(target, mark string, k, rule int, sym, to string) (map[string]any, error) {
	s.refreshQueued()
	s.mu.Lock()
	c, err := s.targetCfgLocked(target)
	drives, deck, fresh := s.editDrivesLocked(target), s.deck, s.freshLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	_, pairs, dropped, hasOld, hasNew, re, err := markPlan(c, mark, k, rule, sym, to)
	if err != nil {
		return nil, err
	}
	had, has, lose := 0, 0, 0
	if err := eachComment(drives, deck.rbUsed, fresh, true, func(_ string, _ int64, _ idxTrack, cm string) {
		a, b := hasOld(cm), hasNew(cm)
		if a {
			had++
		}
		if b {
			has++
		} else if a {
			lose++
		}
	}); err != nil {
		return nil, err
	}
	items, left, err := s.sysScan(hasOld, re, drives, deck.rbUsed, fresh)
	if err != nil {
		return nil, err
	}
	pairs = slices.DeleteFunc(pairs, func(p sysPair) bool { return itemKey(p.From) == itemKey(p.To) })
	return map[string]any{"set": k, "sys": c.sysOf(k), "sym": sym, "mark": mark, "rule": rule, "word": delName(c, mark, k, rule),
		"pairs": append([]sysPair{}, pairs...), "dropped": append([]string{}, dropped...),
		"had": had, "has": has, "lose": lose, "sticks": sysSticks(drives, items), "left": left}, nil
}
