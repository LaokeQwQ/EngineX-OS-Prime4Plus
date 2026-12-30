package main

// Deleting a tag or a group together with its tags in the comments (0.47.0). The work itself is a run like
// "Group and tracks" (sysrun.go): the plan is on the deck before anything changes, it can be stopped, finished and
// undone, also after a restart, and Undo puts back the settings and the comments in one go.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// delName: the tag or group a question is about.
func delName(c Config, del string, k, rule int) string {
	if del == "group" {
		if k >= 0 && k < len(c.Sets) {
			return c.Sets[k].Name
		}
		return ""
	}
	if l := c.setRules(k); rule >= 0 && rule < len(l) && len(l[rule].Words) > 0 {
		return tagText(l[rule].Words[0], plainSys(c.sysOf(k)))
	}
	return ""
}

// delPlan: the settings without rule of group k (del "tag"), or without the group; which comments show what goes, and
// what each of them becomes. The rest of a comment stays as it is and where it is.
func delPlan(c Config, del string, k, rule int) (next Config, has func(string) bool, re func(string) (string, bool), err error) {
	next = cloneCfg(c)
	switch {
	case k < 0 || k >= c.setCount() || del != "tag" && del != "group", del == "group" && c.setCount() < 2:
		return next, nil, nil, errors.New("there is no such group")
	case del == "group":
		rule = -1
		removeSet(&next, k)
	case rule < 0 || rule >= len(c.setRules(k)):
		return next, nil, nil, errors.New("that tag isn't in the settings any more")
	default:
		l := slices.Delete(slices.Clone(c.setRules(k)), rule, rule+1)
		if k == 0 {
			next.Rules = l
		} else {
			next.Sets[k].Rules = l
		}
	}
	if next, err = clean(next); err != nil {
		return
	}
	rules := make([][]colourRule, c.setCount())
	for g := range rules {
		rules[g] = compileRules(c.setView(g))
	}
	goes := func(i int) bool { return rule < 0 || i == rule }
	has = func(cm string) bool { return slices.ContainsFunc(matchAll(rules[k], cm), goes) }
	re = func(cm string) (string, bool) {
		to, err := tagEdit{c: c, rules: rules, k: k, rule: rule, one: rule >= 0, stay: true}.write(cm, false)
		if err != nil || to == cm {
			return "", false
		}
		for g := range rules { // every other tag still counts as before
			want := matchAll(rules[g], cm)
			if g == k {
				want = slices.DeleteFunc(want, goes)
			}
			if !slices.Equal(matchAll(rules[g], to), want) {
				return "", false
			}
		}
		return to, true
	}
	return
}

// delQuestion: the answer to GET /deck/sys with del. had: how many songs show what goes; sticks: how many comments can
// be changed on each; left: how many songs keep the tag in their comment then.
func (s *state) delQuestion(target, del string, k, rule int) (map[string]any, error) {
	s.refreshQueued()
	s.mu.Lock()
	c, err := s.targetCfgLocked(target)
	drives, deck, fresh := s.editDrivesLocked(target), s.deck, s.freshLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	_, has, re, err := delPlan(c, del, k, rule)
	if err != nil {
		return nil, err
	}
	had := 0
	if err := eachTrack(drives, deck.rbUsed, fresh, true, func(_ string, _ int64, t idxTrack, cm string) {
		if has(withGenre(cm, t.genre)) {
			had++
		}
	}); err != nil {
		return nil, err
	}
	sticks, left := []map[string]any{}, 0
	if readOnlySys(c.sysOf(k)) == nil {
		items, l, err := s.sysScan(has, re, drives, deck.rbUsed, fresh)
		if err != nil {
			return nil, err
		}
		sticks, left = sysSticks(drives, items), l
	}
	return map[string]any{"set": k, "del": del, "rule": rule, "word": delName(c, del, k, rule), "had": had, "sticks": sticks, "left": left}, nil
}

// delGroupLocked takes the run's group out of the settings, or (Undo) puts it back, with the bars as they were when
// nothing else changed since.
func (s *state) delGroupLocked(r *sysRun, target string, c Config, check bool) error {
	if r.Before == nil || r.After == nil {
		return errors.New("that change can't be read")
	}
	at := -1
	for k := 0; k < c.setCount(); k++ {
		if groupOf(c, k).same(r.Old) && (at < 0 || k == r.Set) && k < len(c.Sets) && c.Sets[k].Name == r.Name {
			at = k
		}
	}
	if (at >= 0) == r.Undo {
		return nil // so already
	}
	if target != "" {
		if err := s.stickWritableLocked(target); err != nil {
			return err
		}
	}
	cc := cloneCfg(c)
	if !r.Undo {
		if c.setCount() < 2 {
			return errors.New("there is only one group left")
		}
		removeSet(&cc, at)
	} else {
		if c.setCount() >= maxSets {
			return fmt.Errorf("there are %d groups again, so %s doesn't fit", maxSets, r.Name)
		}
		if r.Set >= len(r.Before.Sets) {
			return errors.New("that change can't be read")
		}
		k := min(r.Set, c.setCount())
		if samePart(partOf(c), *r.After) {
			r.Before.putIn(&cc)
		} else {
			insertSet(&cc, k, r.Before.Sets[r.Set], r.Old.Rules)
		}
		cc.setLive(c.live().remap(func(x int) int {
			if x >= k {
				return x + 1
			}
			return x
		}))
	}
	cc, err := clean(cc)
	if err != nil || check {
		return err
	}
	return s.saveConfigLocked(target, cc)
}

func samePart(a, b editPart) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// insertSet puts a group at place k; the bars start again with equal parts, as when a group is added.
func insertSet(c *Config, k int, set ColourSet, rules []Rule) {
	var all [][]Rule
	for x := 0; x < c.setCount(); x++ {
		all = append(all, c.setRules(x))
	}
	if len(c.Sets) == 0 {
		c.Sets = []ColourSet{{Name: "Group 1", Opacity: 1}}
	}
	c.Sets, all = slices.Insert(c.Sets, k, set), slices.Insert(all, k, rules)
	c.Rules = all[0]
	for x := range c.Sets {
		c.Sets[x].Rules = nil
		if x > 0 {
			c.Sets[x].Rules = all[x]
		}
	}
	if c.TintSet >= k {
		c.TintSet++
	}
	c.Split, c.StripeSplit, c.TintOrder, c.StripeOrder = nil, nil, nil, nil
}
