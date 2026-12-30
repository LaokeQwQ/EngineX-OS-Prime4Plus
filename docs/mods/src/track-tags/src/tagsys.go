package main

// Tag systems (0.22.0). A tag is exactly what is written, its symbol included: "#club", "@club" and "[club]"
// are three tags. Each group uses one system:
//
//   - "" Symbols: # ! @ $ % ^ & right in front of a word.
//   - "bracket": [tag] or (tag).
//   - "mytag" (BETA): rekordbox My Tags, which rekordbox adds to a comment as "/* one / two */". Read-only: that
//     block is never changed, and tags of the other systems aren't looked for inside it.
//   - "genre" (0.29.0): not a tag: the track's genre, read-only (genre.go).
//
// A rule's word is kept as written, except that "#peak" is kept as "peak" (as all settings before 0.22.0 have it, so
// older versions still read them). A group's usual symbol (ColourSet.Sym) goes in front of a word typed without one.
//
// Writing (setTags): the groups' tags come first, in group order then list order, then the notes and other tags, then
// the My Tags. A tag inside a sentence (note words on both sides) stays where it is.

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	sysSymbol  = ""
	sysBracket = "bracket"
	sysMyTag   = "mytag"
	tagSymbols = "#!@$%^&"
)

// tagPat is a rule's word as it is looked for: open right before the first part, close right after the last.
type tagPat struct {
	open, close rune // 0: none (My Tags; plain words, which only the tests still use)
	parts       []string
}

// tagSplit takes a rule's word apart: its symbol or brackets, and the word itself. No symbol means "#".
func tagSplit(w string) (open, close rune, core string) {
	r := []rune(strings.TrimSpace(w))
	if n := len(r); n > 1 {
		if strings.ContainsRune(tagSymbols, r[0]) {
			return r[0], 0, string(r[1:])
		}
		if n > 2 && (r[0] == '[' && r[n-1] == ']' || r[0] == '(' && r[n-1] == ')') {
			return r[0], r[n-1], strings.TrimSpace(string(r[1 : n-1]))
		}
	}
	return '#', 0, string(r)
}

// tagText: a rule's word as it stands in a comment.
func tagText(w string, mytag bool) string {
	if mytag {
		return w
	}
	open, cl, core := tagSplit(w)
	if cl != 0 {
		return string(open) + core + string(cl)
	}
	return string(open) + core
}

// canonWord: a rule's word as the settings keep it ("#peak" as "peak", "[ 80s ]" as "[80s]").
func canonWord(w string, mytag bool) string {
	w = strings.TrimSpace(w)
	if mytag || w == "" {
		return w
	}
	return strings.TrimPrefix(tagText(w, false), "#")
}

func tagPatOf(w string, tags, mytag bool) tagPat {
	fields := func(s string) []string { return strings.FieldsFunc(strings.ToLower(s), jsSpace) }
	if !tags || mytag {
		return tagPat{parts: fields(w)}
	}
	open, cl, core := tagSplit(w)
	return tagPat{open, cl, fields(core)}
}

// sysOf: the tag system of group k; symOf: its usual symbol ("[" or "(" for brackets).
func (c Config) sysOf(k int) string {
	if k >= 0 && k < len(c.Sets) {
		return c.Sets[k].Sys
	}
	return sysSymbol
}

func (c Config) symOf(k int) string {
	if k >= 0 && k < len(c.Sets) && c.Sets[k].Sym != "" {
		return c.Sets[k].Sym
	}
	if c.sysOf(k) == sysBracket {
		return "["
	}
	return "#"
}

func cleanSys(s string) string {
	if s == sysBracket || plainSys(s) {
		return s
	}
	return sysSymbol
}

// cleanSym: a group's usual symbol; "" for the system's default ("#", "[") and for anything it can't be.
func cleanSym(sys, sym string) string {
	switch {
	case sys == sysSymbol && len(sym) == 1 && sym != "#" && strings.Contains(tagSymbols, sym):
		return sym
	case sys == sysBracket && sym == "(":
		return sym
	}
	return ""
}

// checkWords: a group only takes words of its own system.
func checkWords(sys string, rules []Rule) error {
	for _, r := range rules {
		for _, w := range r.Words {
			if strings.TrimSpace(w) == "" {
				continue
			}
			if strings.Contains(w, "/*") || strings.Contains(w, "*/") || strings.ContainsAny(w, "\r\n") {
				return fmt.Errorf("“%s” can't be a tag", short(w))
			}
			if plainSys(sys) {
				continue
			}
			_, cl, core := tagSplit(w)
			switch {
			case sys == sysBracket && cl == 0:
				return fmt.Errorf("“%s” isn't a [tag] or (tag): this group uses brackets", short(w))
			case sys == sysSymbol && cl != 0:
				return fmt.Errorf("“%s” is a bracket tag: this group uses symbols", short(w))
			case strings.ContainsAny(core, "[]()"), !strings.ContainsFunc(core, isWordRune):
				return fmt.Errorf("“%s” can't be a tag", short(w))
			}
		}
	}
	return nil
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// ---- finding ----

type span struct{ s, e int }

// tagBlocks: the "/* … */" blocks (rekordbox's My Tags). A "/*" that is never closed is ordinary text.
func tagBlocks(cs []rune) []span {
	var out []span
	for i := 0; i+3 < len(cs); i++ {
		if cs[i] != '/' || cs[i+1] != '*' {
			continue
		}
		j := i + 2
		for j+1 < len(cs) && !(cs[j] == '*' && cs[j+1] == '/') {
			j++
		}
		if j+1 >= len(cs) {
			break
		}
		out = append(out, span{i, j + 2})
		i = j + 1
	}
	return out
}

// tagMask: the text without its blocks, every character still at its place (a block reads as word gaps).
func tagMask(cs []rune, blocks []span) []rune {
	if len(blocks) == 0 {
		return cs
	}
	out := slices.Clone(cs)
	for _, b := range blocks {
		for i := b.s; i < b.e; i++ {
			out[i] = 0
		}
	}
	return out
}

// myTagItems: the My Tags in the blocks: split at each "/" with a space (or the block's edge) on both sides.
func myTagItems(cs []rune, blocks []span) []span {
	var out []span
	for _, b := range blocks {
		lo, hi := b.s+2, b.e-2
		add := func(s, e int) {
			for s < e && jsSpace(cs[s]) {
				s++
			}
			for e > s && jsSpace(cs[e-1]) {
				e--
			}
			if s < e {
				out = append(out, span{s, e})
			}
		}
		s := lo
		for i := lo; i < hi; i++ {
			if cs[i] == '/' && (i == lo || jsSpace(cs[i-1])) && (i == hi-1 || jsSpace(cs[i+1])) {
				add(s, i)
				s = i + 1
			}
		}
		add(s, hi)
	}
	return out
}

// tagFindAt: whether p stands at lc[s:] (s at its symbol or bracket), and where it ends.
func tagFindAt(lc []rune, s int, p tagPat) (int, bool) {
	n := len(lc)
	if s > 0 && colourAlnum(lc[s-1]) { // "a#red" isn't a tag
		return 0, false
	}
	q := s + 1
	for i, part := range p.parts {
		if i > 0 {
			q0 := q
			for q < n && jsSpace(lc[q]) {
				q++
			}
			if q == q0 {
				return 0, false
			}
		}
		pr := []rune(part)
		if !runesAt(lc, q, pr) {
			return 0, false
		}
		q += len(pr)
	}
	if p.close != 0 {
		if q >= n || lc[q] != p.close {
			return 0, false
		}
		q++
	}
	if q < n && colourAlnum(lc[q]) {
		return 0, false
	}
	return q, true
}

// tagFinds: every place a word of the rules (tags on) is found in lc.
func tagFinds(rules []colourRule, lc []rune) []colourFind {
	var out []colourFind
	lc, genre, genreAt := cutGenre(lc)
	blocks := tagBlocks(lc)
	own := tagMask(lc, blocks)
	var items []span
	for k, r := range rules {
		if r.genre {
			for _, it := range genreItems(genre) {
				f := strings.FieldsFunc(string(genre[it.s:it.e]), jsSpace)
				for _, p := range r.words {
					if slices.Equal(f, p.parts) {
						out = append(out, colourFind{genreAt + it.s, genreAt + it.e, k})
					}
				}
			}
			continue
		}
		if r.mytag {
			if items == nil && len(blocks) > 0 {
				items = myTagItems(lc, blocks)
			}
			for _, it := range items {
				f := strings.FieldsFunc(string(lc[it.s:it.e]), jsSpace)
				for _, p := range r.words {
					if slices.Equal(f, p.parts) {
						out = append(out, colourFind{it.s, it.e, k})
					}
				}
			}
			continue
		}
		for _, p := range r.words {
			if len(p.parts) == 0 {
				continue
			}
			for s := range own {
				if own[s] != p.open {
					continue
				}
				if e, ok := tagFindAt(own, s, p); ok {
					out = append(out, colourFind{s, e, k})
				}
			}
		}
	}
	return out
}

// uncovered: the finds that aren't inside a longer find of another rule.
func uncovered(f []colourFind) []colourFind {
	var out []colourFind
next:
	for _, a := range f {
		for _, b := range f {
			if b.k != a.k && b.s <= a.s && a.e <= b.e && (b.s != a.s || b.e != a.e) {
				continue next
			}
		}
		out = append(out, a)
	}
	return out
}

// matchAll: every rule found in a comment, in rule order (what an icon group shows; the deck's ccMatchAll).
func matchAll(rules []colourRule, comment string) []int {
	out := []int{}
	for _, f := range uncovered(colourFinds(rules, []rune(colourLower(comment)))) {
		if i := rules[f.k].i; !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	slices.Sort(out)
	return out
}

// anyTag: something written like a tag, whichever group it is or isn't in.
var anyTag = regexp.MustCompile(`[#!@$%^&][\p{L}\p{N}+/]+|\[[^\[\]]*\]|\([^()]*\)`)

// tagsInUse: the tags of a comment per system, as the settings keep them (lower case; My Tags as written), each once.
func tagsInUse(comment string) (sym, bracket, mytag []string) {
	cs := []rune(comment)
	lc := lowerRunes(cs)
	blocks := tagBlocks(cs)
	own := tagMask(lc, blocks)
	add := func(l *[]string, w string) {
		if n := len([]rune(w)); n > 0 && n <= 64 && !slices.Contains(*l, w) {
			*l = append(*l, w)
		}
	}
	for i := 0; i < len(own); i++ {
		if i > 0 && colourAlnum(own[i-1]) {
			continue
		}
		j := i + 1
		switch r := own[i]; {
		case r == '[' || r == '(':
			cl := ']'
			if r == '(' {
				cl = ')'
			}
			for j < len(own) && own[j] != cl && !strings.ContainsRune("[]()\n\x00", own[j]) {
				j++
			}
			if j < len(own) && own[j] == cl && (j+1 == len(own) || !colourAlnum(own[j+1])) {
				if core := strings.Join(strings.Fields(string(own[i+1:j])), " "); strings.ContainsFunc(core, isWordRune) {
					add(&bracket, string(r)+core+string(cl))
				}
			}
		case strings.ContainsRune(tagSymbols, r):
			for j < len(own) && colourAlnum(own[j]) {
				j++
			}
			if j > i+1 {
				add(&sym, canonWord(string(own[i:j]), false))
			}
		}
	}
	for _, it := range myTagItems(cs, blocks) {
		add(&mytag, strings.Join(strings.Fields(string(cs[it.s:it.e])), " "))
	}
	return
}

// ---- writing ----

var errMyTag = errors.New("rekordbox My Tags are read-only here: change them in rekordbox")

// setSetWord gives a comment the colour of rule (an index in group k's rules), or none (rule -1): the group's own
// tags go and the rule's first word is written (see setTags). changed is false when it already shows that.
func setSetWord(c Config, k int, comment string, rule int) (string, bool, error) {
	return setTags(c, k, comment, rule, false, false)
}

// toggleIconWord switches one tag of a group on or off in a comment; the group's other tags stay (icon groups since
// 0.21.0, every group since 0.44.0: Track Info sends only this).
func toggleIconWord(c Config, k int, comment string, rule int, on bool) (string, bool, error) {
	if rule < 0 {
		return "", false, errors.New("that icon isn't in the settings any more")
	}
	return setTags(c, k, comment, rule, true, on)
}

func setTags(c Config, k int, comment string, rule int, toggle, on bool) (string, bool, error) {
	n := c.setCount()
	if k < 0 || k >= n || rule >= len(c.setRules(k)) {
		return "", false, errors.New("that tag isn't in the settings any more")
	}
	if err := readOnlySys(c.sysOf(k)); err != nil {
		return "", false, err
	}
	word := ""
	if rule >= 0 {
		if word = colourWordOf(c.setView(k), rule); word == "" {
			return "", false, errors.New("that rule has no words")
		}
	}
	rules := make([][]colourRule, n)
	before := make([][]int, n)
	for g := range rules {
		rules[g] = compileRules(c.setView(g))
		before[g] = matchAll(rules[g], comment)
	}
	has := slices.Contains(before[k], rule)
	switch {
	case toggle && has == on,
		!toggle && rule < 0 && len(before[k]) == 0,
		!toggle && rule >= 0 && len(before[k]) > 0 && before[k][0] == rule:
		return comment, false, nil
	}
	// What the comment must show afterwards: this group's choice, every other group as it was.
	want := []int{}
	switch {
	case toggle && on:
		want = append(slices.Clone(before[k]), rule)
		slices.Sort(want)
	case toggle:
		want = slices.DeleteFunc(slices.Clone(before[k]), func(i int) bool { return i == rule })
	case rule >= 0:
		want = []int{rule}
	}
	shows := func(cm string) bool {
		for g := range rules {
			w := before[g]
			if g == k {
				w = want
			}
			if !slices.Equal(matchAll(rules[g], cm), w) {
				return false
			}
		}
		return true
	}
	ed := tagEdit{c: c, rules: rules, k: k, rule: rule, one: toggle, add: ""}
	if rule >= 0 && (!toggle || on) {
		ed.add = tagText(word, false)
	}
	// A tag that is replaced inside a sentence stays there; if it would read as another tag there (with the next
	// word: "#deep house"), it goes to the front like the others.
	for _, inPlace := range []bool{true, false} {
		out, err := ed.write(comment, inPlace)
		if err != nil {
			return "", false, err
		}
		if shows(out) {
			return out, out != comment, nil
		}
	}
	return "", false, fmt.Errorf("“%s” can't be changed without changing another tag: edit this comment in Track Info", short(comment))
}

type tagEdit struct {
	c     Config
	rules [][]colourRule
	k     int    // the group that changes
	rule  int    // the rule picked or switched
	one   bool   // only this rule's tags go, not the whole group's
	add   string // the tag to write ("" none)
	stay  bool   // the other tags stay where they stand (delrun.go)
}

// tagHit is a group's tag in the comment.
type tagHit struct {
	s, e, g, rule int
}

const (
	hardSeps = ",;|"
	softSeps = "-–—/·•" // separators only with a space (or the text's end) on both sides
)

func softSepAt(t []rune, i int) bool {
	gap := func(j int) bool { return j < 0 || j >= len(t) || jsSpace(t[j]) || t[j] == 0 }
	return strings.ContainsRune(softSeps, t[i]) && gap(i-1) && gap(i+1)
}

func (ed tagEdit) write(comment string, inPlace bool) (string, error) {
	cs := []rune(comment)
	lc := lowerRunes(cs)
	blocks := tagBlocks(cs)
	own := tagMask(cs, blocks)

	// Every group's tags, longest first where two overlap.
	var hits []tagHit
	for g := range ed.rules {
		if plainSys(ed.c.sysOf(g)) {
			continue
		}
		for _, f := range uncovered(tagFinds(ed.rules[g], lc)) {
			hits = append(hits, tagHit{f.s, f.e, g, ed.rules[g][f.k].i})
		}
	}
	slices.SortStableFunc(hits, func(a, b tagHit) int {
		if a.s != b.s {
			return a.s - b.s
		}
		return b.e - a.e
	})
	keep := hits[:0]
	end := 0
	for _, h := range hits {
		if h.s >= end {
			keep = append(keep, h)
			end = h.e
		}
	}
	hits = keep

	mine := func(h tagHit) bool { return h.g == ed.k && (!ed.one || h.rule == ed.rule) }
	type moved struct {
		g, rule int
		text    string
	}
	var front []moved
	var out []rune
	placed, last := false, 0
	for i, h := range hits {
		lo, hi := 0, len(own)
		if i > 0 {
			lo = hits[i-1].e
		}
		if i+1 < len(hits) {
			hi = hits[i+1].s
		}
		fixed := inSentence(own[lo:h.s], own[h.e:hi])
		a, b, stuck, joined := stuckTo(own, h, lo, hi)
		text := string(cs[h.s:h.e])
		out = append(out, cs[last:h.s]...)
		last = h.e
		switch {
		case !mine(h) && (fixed || stuck || ed.stay):
			out = append(out, cs[h.s:h.e]...)
		case !mine(h):
			front = append(front, moved{h.g, h.rule, text})
			out = append(out, 0)
		case ed.add != "" && !placed && inPlace && (fixed || stuck):
			out = append(out, []rune(ed.add)...)
			placed = true
		case joined:
			return "", fmt.Errorf("%s is part of a longer word in “%s”: edit this comment in Track Info", text, short(comment))
		default: // out it goes, with what is stuck to it ("(#peak)", "#peak!"; not half of a pair: "(great #peak)")
			if !paired(own[a:h.s], own[h.e:b]) {
				a, b = h.s, h.e
			}
			out = append(out[:len(out)-(h.s-a)], 0)
			last = b
		}
	}
	out = append(out, cs[last:]...)

	if ed.add != "" && !placed {
		front = append(front, moved{ed.k, ed.rule, ed.add})
	}
	slices.SortStableFunc(front, func(a, b moved) int {
		if a.g != b.g {
			return a.g - b.g
		}
		return a.rule - b.rule
	})
	sep := ", "
	if spacedTags(string(own)) {
		sep = " "
	}
	head := ""
	seen := map[string]bool{}
	for _, m := range front {
		if key := itemKey(m.text); !seen[key] {
			seen[key] = true
			if head != "" {
				head += sep
			}
			head += m.text
		}
	}
	rest := tidyTags(string(out))
	switch {
	case head == "":
		return rest, nil
	case rest == "":
		return head, nil
	case strings.HasPrefix(rest, "/*") && len(tagBlocks([]rune(rest))) > 0:
		return head + " " + rest, nil
	}
	return head + ", " + rest, nil // always a comma: "#deep" and the note "house" could read as "#deep house"
}

// inSentence: note words on both sides of a tag, with no separator or line break between them and the tag.
// left and right run to the tags next to it.
func inSentence(left, right []rune) bool {
	cut := func(t []rune, i int) bool {
		return t[i] == '\n' || t[i] == 0 || strings.ContainsRune(hardSeps, t[i]) || softSepAt(t, i)
	}
	s, e := 0, len(right)
	for i := len(left) - 1; i >= 0; i-- {
		if cut(left, i) {
			s = i + 1
			break
		}
	}
	for i := range right {
		if cut(right, i) {
			e = i
			break
		}
	}
	words := func(t []rune) bool { // other tags aren't note words: "#techno #peak #vocal" is a list of tags
		return strings.ContainsFunc(anyTag.ReplaceAllString(string(t), " "), isWordRune)
	}
	return words(left[s:]) && words(right[:e])
}

// stuckTo: the punctuation right against a tag ([a, b) with it), up to the tags next to it (lo, hi). stuck: there is
// some; joined: it ties the tag to a word ("#red's", "#deep-ish").
func stuckTo(t []rune, h tagHit, lo, hi int) (a, b int, stuck, joined bool) {
	a, b = h.s, h.e
	is := func(r rune) bool { return strings.ContainsRune(colourStuck, r) }
	for a > lo && is(t[a-1]) {
		a--
	}
	for b < hi && is(t[b]) {
		b++
	}
	stuck = a < h.s || b > h.e
	joined = a < h.s && a > lo && isWordRune(t[a-1]) || b > h.e && b < hi && isWordRune(t[b])
	return
}

// paired: every bracket in what is stuck to a tag has its other half on the tag's other side.
func paired(left, right []rune) bool {
	n := func(t []rune, r rune) int { return strings.Count(string(t), string(r)) }
	for _, p := range []string{"()", "[]", "{}"} {
		if n(left, rune(p[0])) != n(right, rune(p[1])) || n(left, rune(p[1]))+n(right, rune(p[0])) > 0 {
			return false
		}
	}
	return true
}

// spacedTags: the comment's first two neighbouring tags have only a space between them ("#deep @club").
func spacedTags(own string) bool {
	m := anyTag.FindAllStringIndex(own, -1)
	for i := 1; i < len(m); i++ {
		gap := own[m[i-1][1]:m[i][0]]
		if strings.Trim(gap, " \t"+hardSeps) == "" {
			return !strings.ContainsAny(gap, hardSeps)
		}
	}
	return false
}

// tidyTags closes the gaps where tags were taken out (a zero in s): one separator is left between what stood on both
// sides, the strongest there was; none at a line's end; a line that held only tags goes.
func tidyTags(s string) string {
	if strings.ContainsRune(s, 0) {
		var lines []string
		for _, line := range strings.Split(s, "\n") {
			if t, ok := tidyLine([]rune(line)); ok {
				lines = append(lines, t)
			}
		}
		s = strings.Join(lines, "\n")
	}
	return strings.TrimSpace(s)
}

func tidyLine(t []rune) (string, bool) {
	gone := false
	for {
		at := slices.Index(t, 0)
		if at < 0 {
			break
		}
		gone = true
		a, b := at, at+1
		for a > 0 && (jsSpace(t[a-1]) || strings.ContainsRune(hardSeps, t[a-1]) || softSepAt(t, a-1)) {
			a--
		}
		for b < len(t) && (t[b] == 0 || jsSpace(t[b]) || strings.ContainsRune(hardSeps, t[b]) || softSepAt(t, b)) {
			b++
		}
		joint := ""
		if a > 0 && b < len(t) {
			joint = " "
			soft := ""
			for i, r := range t[a:b] {
				if strings.ContainsRune(hardSeps, r) {
					soft = ""
					if joint = string(r) + " "; r == '|' {
						joint = " | "
					}
					break
				}
				if soft == "" && r != 0 && softSepAt(t, a+i) {
					soft = " " + string(r) + " "
				}
			}
			if soft != "" {
				joint = soft
			}
			if t[b] == '/' && b+1 < len(t) && t[b+1] == '*' { // only a space before the My Tags
				joint = " "
			}
			if strings.ContainsRune("([{", t[a-1]) || (joint == " " && strings.ContainsRune(")]}.!?:", t[b])) {
				joint = ""
			}
		}
		t = slices.Concat(t[:a], []rune(joint), t[b:])
	}
	return string(t), !gone || strings.TrimSpace(string(t)) != ""
}

// ---- another system for a group ----

type sysPair struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Color string `json:"color"`
	Icon  string `json:"icon,omitempty"`
}

// markTag: a word as a tag of that system, with the group's usual symbol or bracket sym ("": the system's first).
func markTag(core, sys, sym string) string {
	switch {
	case sys == sysBracket && sym == "(":
		return "(" + core + ")"
	case sys == sysBracket:
		return "[" + core + "]"
	case sym == "":
		sym = "#"
	}
	return sym + core
}

// switchSys gives group k another system; sym (0.31.0) is the symbol or bracket its tags get. Its words and colours stay, written the new way ("#peak" becomes "[peak]");
// comments are not touched. dropped: tags that would be the same as an earlier one ("@club" after "#club").
func switchSys(c Config, k int, sys, sym string) (out Config, pairs []sysPair, dropped []string, err error) {
	out = cloneCfg(c)
	old := c.sysOf(k)
	if sys != cleanSys(sys) || k < 0 || k >= c.setCount() {
		return out, nil, nil, errors.New("there is no such tag system")
	}
	if len(out.Sets) == 0 {
		out.Sets = []ColourSet{{Name: "Group 1", Opacity: 1}}
	}
	if sys == old && (sym == "" || plainSys(sys)) { // 0.51.0: with sym its tags get that one, the system stays
		return c, nil, nil, nil
	}
	sym = cleanSym(sys, sym)
	out.Sets[k].Sys, out.Sets[k].Sym = sys, sym
	seen := map[string]bool{}
	rules := []Rule{}
	from := c.setRules(k)
	if old == sysGenre || sys == sysGenre {
		from = nil // genres aren't tags: the group starts over (startGenres)
	}
	for _, r := range from {
		nr := r
		nr.Words = nil
		for _, w := range r.Words {
			core := strings.TrimLeft(w, tagSymbols)
			if old != sysMyTag {
				_, _, core = tagSplit(w)
			}
			nw := core
			switch sys {
			case sysBracket:
				nw = markTag(core, sys, sym)
			case sysSymbol:
				nw = canonWord(markTag(core, sys, sym), false)
			}
			if err := checkWords(sys, []Rule{{Words: []string{nw}}}); err != nil {
				return out, nil, nil, fmt.Errorf("“%s” can't be written that way: change or remove it first", tagText(w, old == sysMyTag))
			}
			if key := itemKey(nw); seen[key] {
				dropped = append(dropped, tagText(w, old == sysMyTag))
				continue
			} else {
				seen[key] = true
			}
			nr.Words = append(nr.Words, nw)
			pairs = append(pairs, sysPair{tagText(w, old == sysMyTag), tagText(nw, sys == sysMyTag), r.Color, r.Icon})
		}
		if len(nr.Words) > 0 {
			rules = append(rules, nr)
		}
	}
	if k == 0 {
		out.Rules = rules
	} else {
		out.Sets[k].Rules = rules
	}
	out, err = clean(out)
	return out, pairs, dropped, err
}
