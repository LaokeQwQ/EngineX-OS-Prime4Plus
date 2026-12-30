package main

// 0.19.0 (mockups G): every setting on the deck. The Colours pop-up's Sets, Look, More and Editing
// pages and "Copy these colours to…" go through POST /deck/edit (deckedit.go) with these extra changes:
//
//   - look: tint, stripe, which set tints, split on/off and its shares (per deck / stick, like the rules).
//   - setMove, setRemove: a colour set's order, or removing it (its rules go with it; Undo brings it back).
//   - rbReset: a set's rules back to rekordbox's eight colours (the deck shows it only where a stick's
//     rekordbox export is in use, rbHere).
//   - copy: the target's colours and Look go to another target (the deck or a stick), replacing its own;
//     the answer's prev/prevTarget let the deck undo it.
//   - todeck, stopUsing, saveDefault: the stick buttons the phone editor had (Use X's colours on this
//     deck, Stop using X's own colours, Save what the deck shows as X's default).
//   - deck: one of the deck's own switches (Track Info Colour button, waiting marks, deck stripes,
//     rekordbox colours, a drive's rekordbox export). Not undone: the switch is simply switched back.

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
)

type editReq struct {
	Op      string    `json:"op"`
	Set     int       `json:"set"`
	Rules   []Rule    `json:"rules"`
	Name    string    `json:"name"`
	Opacity float64   `json:"opacity"`
	Restore *editPart `json:"restore"`
	Kind    string    `json:"kind"`    // 0.21.0, op "kind": "icon" or "" (colour)
	Sys     string    `json:"sys"`     // 0.22.0, op "sys": the group's tag system; its words are rewritten, comments aren't
	Starter string    `json:"starter"` // 0.46.0, op "start": the tags a deck without any begins with: "energy", else the colour words
	Sym     string    `json:"sym"`     // 0.22.0, op "sym": the group's usual symbol; words stay as they are
	// look
	Tint            *float64  `json:"tint"`
	Stripe          *int      `json:"stripe"`
	TintSet         *int      `json:"tintSet"`
	TintSplit       *bool     `json:"tintSplit"`
	Split           []float64 `json:"split"`
	StripeSplit     []float64 `json:"stripeSplit"`
	TintOrder       []int     `json:"tintOrder"`
	StripeOrder     []int     `json:"stripeOrder"`
	TintDiag        *bool     `json:"tintDiag"`
	TintBack        *bool     `json:"tintBack"`
	TintTop         *bool     `json:"tintTop"`
	LineTop         *bool     `json:"lineTop"`
	BlankStart      *float64  `json:"blankStart"`
	BlankEnd        *float64  `json:"blankEnd"`
	BlankStartSlant *bool     `json:"blankStartSlant"`
	BlankEndSlant   *bool     `json:"blankEndSlant"`
	// setMove: -1 up, 1 down
	Dir int `json:"dir"`
	// copy: where to
	To *string `json:"to"`
	// deck: which switch, on or off; rbMode: the drive and its choice (rbTags, rbColour, rbTagsRB)
	Switch string `json:"switch"`
	On     bool   `json:"on"`
	Drive  string `json:"drive"`
	Mode   string `json:"mode"`
}

// moveSet moves set i to place j (j = i±1), its rules, name and share with it.
func moveSet(c *Config, i, j int) {
	n := c.setCount()
	rules := make([][]Rule, n)
	for k := 0; k < n; k++ {
		rules[k] = c.setRules(k)
	}
	sets := slices.Clone(c.Sets[:n])
	sets[i], sets[j] = sets[j], sets[i]
	rules[i], rules[j] = rules[j], rules[i]
	c.Rules = rules[0]
	for k := range sets {
		sets[k].Rules = nil
		if k > 0 {
			sets[k].Rules = rules[k]
		}
	}
	c.Sets = sets
	switch c.TintSet {
	case i:
		c.TintSet = j
	case j:
		c.TintSet = i
	}
	// 0.19.6: tint and stripe shares belong to the place (1st, 2nd, 3rd), not to the set: they stay put.
	// 0.19.8: the tint / line orders name sets; they follow the sets, so the parts keep their places.
	c.TintOrder, c.StripeOrder = slices.Clone(c.TintOrder), slices.Clone(c.StripeOrder) // not shared with the saved copy
	for _, o := range [][]int{c.TintOrder, c.StripeOrder} {
		for x, v := range o {
			switch v {
			case i:
				o[x] = j
			case j:
				o[x] = i
			}
		}
	}
	// 0.21.7: the View switches (hidden, Tint / Line off) follow the groups (they were all reset).
	c.setLive(c.live().remap(func(x int) int {
		switch x {
		case i:
			return j
		case j:
			return i
		}
		return x
	}))
}

// dropFromOrder takes group k out of a bar's order (nil: groups in their own order) and the share of the place it
// had out of the bar's shares (by place; left nil when not one per group). Later groups are renumbered.
func dropFromOrder(order []int, sp []float64, n, k int) ([]int, []float64) {
	if len(order) != n {
		order = make([]int, n)
		for x := range order {
			order[x] = x
		}
	}
	okSp := len(sp) == n
	var no []int
	var ns []float64
	for p, v := range order {
		if v == k {
			continue
		}
		if v > k {
			v--
		}
		no = append(no, v)
		if okSp {
			ns = append(ns, sp[p])
		}
	}
	return no, ns
}

// removeSet takes set k out, with its rules.
func removeSet(c *Config, k int) {
	n := c.setCount()
	rules := make([][]Rule, 0, n)
	sets := []ColourSet{}
	for x := 0; x < n; x++ {
		if x == k {
			continue
		}
		rules = append(rules, c.setRules(x))
		sets = append(sets, c.Sets[x])
	}
	c.Rules = rules[0]
	for x := range sets {
		sets[x].Rules = nil
		if x > 0 {
			sets[x].Rules = rules[x]
		}
	}
	c.Sets = sets
	if len(sets) == 1 {
		c.Sets[0].Opacity = 1
	}
	switch {
	case c.TintSet == k:
		c.TintSet = 0
	case c.TintSet > k:
		c.TintSet--
	}
	// 0.21.7 (deleting a group reset the bars' order): the tint / line orders lose the group and the others
	// keep their order (renumbered); each bar loses the share of the place the group had, the other places keep
	// theirs (shares are by place). The View switches (hidden, Tint / Line off) follow the groups too.
	c.TintOrder, c.Split = dropFromOrder(c.TintOrder, c.Split, n, k)
	c.StripeOrder, c.StripeSplit = dropFromOrder(c.StripeOrder, c.StripeSplit, n, k)
	c.setLive(c.live().remap(func(x int) int {
		switch {
		case x == k:
			return -1
		case x > k:
			return x - 1
		}
		return x
	}))
	if len(sets) < 2 {
		c.TintSplit = false
	}
}

// deckSwitchesLocked: the deck's own switches for the More and Look pages.
func (s *state) deckSwitchesLocked() map[string]any {
	d := s.deck
	return map[string]any{"chips": d.chipsOn(), "pendingMarks": onOr(d.PendingMarks), "deckStripe": onOr(d.DeckStripe),
		"rowTint": onOr(d.RowTint), "rowLine": onOr(d.RowLine),
		"rbBeta": d.rbBeta()} // with it on, addScan adds rbSticks
}

// rbHereLocked: a target's colours colour tracks of a stick that shows rekordbox colours, alone or for tracks without
// a tag (where "Reset to rekordbox colours" makes sense).
func (s *state) rbHereLocked(target string) bool {
	for _, p := range rbDrivesUnder(mediaRoot()) {
		d := filepath.Base(p)
		if s.deck.rbMode(d) != rbTags && s.lookKeyLocked(d) == target {
			return true
		}
	}
	return false
}

func (s *state) deckSwitchLocked(req editReq) error {
	cc := cloneCfg(s.deck)
	on := req.On
	switch req.Switch {
	case "chips":
		cc.Chips = &on
	case "pendingMarks":
		cc.PendingMarks = &on
	case "deckStripe":
		cc.DeckStripe = &on
	case "rowTint":
		cc.RowTint = &on
	case "rowLine":
		cc.RowLine = &on
	case "rbBeta":
		cc.RBBeta = &on
	case "rbMode":
		dir := path.Join(mediaRoot(), req.Drive)
		switch {
		case !validDrive(req.Drive) || !rbOnStick(dir):
			return fmt.Errorf("%s has no rekordbox on it", req.Drive)
		case !slices.Contains([]string{rbTags, rbColour, rbTagsRB}, req.Mode):
			return fmt.Errorf("unknown choice %q", req.Mode)
		case req.Mode != rbTags && !rbReadable(dir):
			return fmt.Errorf("the rekordbox colours on %s can't be read", req.Drive)
		}
		cc.RBBeta = ptr(true)
		cc.setRBMode(req.Drive, req.Mode)
	default:
		return fmt.Errorf("unknown switch %q", req.Switch)
	}
	c2, err := clean(cc)
	if err != nil {
		return err
	}
	return s.saveConfigLocked("", c2)
}

// copyLookLocked: from's colours and Look become to's own (to: "" the deck, or a stick).
func (s *state) copyLookLocked(from string, to *string) (map[string]any, error) {
	if to == nil {
		return nil, fmt.Errorf("copy to where?")
	}
	dest := *to
	if dest == from {
		return nil, fmt.Errorf("those are the same settings")
	}
	if dest != "" {
		if err := s.stickWritableLocked(dest); err != nil {
			return nil, err
		}
	}
	src, err := s.targetCfgLocked(from)
	if err != nil {
		return nil, err
	}
	base, err := s.targetCfgLocked(dest)
	if err != nil {
		return nil, err
	}
	prev := partOf(base)
	if dest != "" && !s.sticks[dest].Has {
		prev = editPart{StickRemove: true} // Undo: the stick goes back to no file (the copy becomes its backup)
	}
	c, err := withLook(base, lookOf(src))
	if err != nil {
		return nil, err
	}
	if err := s.saveConfigLocked(dest, c); err != nil {
		return nil, err
	}
	return map[string]any{"prev": prev, "prevTarget": dest}, nil
}

// stickOpLocked: the Editing page's stick buttons, for the stick target.
func (s *state) stickOpLocked(target, op string) (map[string]any, error) {
	st := s.sticks[target]
	if target == "" || st == nil {
		return nil, fmt.Errorf("pick a stick first")
	}
	switch op {
	case "todeck":
		if !st.Has {
			return nil, fmt.Errorf("%s has no settings of its own to use", target)
		}
		prev := partOf(s.deck)
		c, err := withLook(s.deck, st.look)
		if err == nil {
			err = s.saveConfigLocked("", c)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"prev": prev, "prevTarget": ""}, nil
	case "stopUsing":
		if err := s.removeStickLocked(target); err != nil {
			return nil, err
		}
	case "saveDefault":
		if !st.Has {
			return nil, fmt.Errorf("%s has no settings of its own yet: change something on it first", target)
		}
		c, err := s.targetCfgLocked(target)
		if err != nil {
			return nil, err
		}
		l := st.look
		l.setLive(c.live())
		if err := s.writeStickLocked(target, l); err != nil {
			return nil, err
		}
	}
	return map[string]any{"prev": editPart{StickUndo: true}, "prevTarget": target}, nil
}
