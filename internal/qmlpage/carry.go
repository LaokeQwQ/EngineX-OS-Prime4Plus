package qmlpage

import (
	"cmp"
	"errors"
	"fmt"
	"hash/maphash"
	"slices"
	"strings"
)

// Report says what Carry did.
type Report struct {
	Carried int      // changes of ours that are in the page now
	Left    []string // the ones that are not, because the other side has changed or taken away the same thing
}

// edit is one change of ours on the bytes of their page.
type edit struct {
	from, to int
	text     string
	seq      int
	what     string
	key      string  // what it puts in, when that may be there only once
	drops    string  // a name that nothing declares any more
	holds    []*node // objects of our page in text
	needs    []*edit // goes only together with these
	off      bool
	words    map[string]bool
}

type carrier struct {
	b, m, n *page // the version theirs was made of, theirs, ours
	bm, bn  *pairs
	edits   []*edit
	left    []string
	ours    map[uint64]bool // entries of any version of ours: found in theirs, they are not a change of theirs
	moved   map[*node]bool  // objects of the old version that ours has put elsewhere: they are looked at there (compose)
}

// Carry gives the page theirs, which somebody made out of old, with everything that has changed from old to ours since. Where both
// have changed the same thing, theirs stays: what a Mod has made its own is the Mod's. versions are the other versions of ours: a
// function that theirs has copied from one of them counts as ours. An error means that the page cannot be carried over.
func Carry(old, theirs, ours string, versions ...string) (string, Report, error) {
	c := &carrier{ours: map[uint64]bool{}, moved: map[*node]bool{}}
	for _, v := range []struct {
		to       **page
		src, who string
	}{{&c.b, old, "the old page"}, {&c.m, theirs, "the changed page"}, {&c.n, ours, "the new page"}} {
		p, err := parse(v.src)
		if err != nil {
			return "", Report{}, fmt.Errorf("%s: %w", v.who, err)
		}
		*v.to = p
	}
	c.know(c.b)
	c.know(c.n)
	for _, src := range versions {
		if p, err := parse(src); err == nil {
			c.know(p)
		}
	}
	c.bm, c.bn = match(c.b, c.m), match(c.b, c.n)
	c.header()
	c.object(c.b.root)
	c.link()
	text, err := c.settle()
	if err != nil {
		return "", Report{}, err
	}
	r := Report{Left: c.left}
	for _, e := range c.edits {
		if e.off {
			r.Left = append(r.Left, e.what)
		} else {
			r.Carried++
		}
	}
	return text, r, nil
}

// Entries that declare a name of ours (sc…) and long ones: found in theirs, a copy of them is a copy. A short one ("width: 8") may
// well be a change of theirs that only looks the same.
func telling(m *member) bool { return strings.HasPrefix(m.declares, "sc") || m.last-m.first > 24 }

func (c *carrier) know(p *page) {
	p.root.each(func(n *node) {
		for _, m := range n.members {
			if telling(m) {
				c.ours[m.hash] = true
			}
		}
	})
}

func (p *page) text(first, last int) string { return p.src[p.toks[first].start:p.toks[last].end] }

// lines: the entry with the comments above it and the one behind it.
func (p *page) lines(m *member) (string, int) {
	from, before := p.toks[m.first].start, 0
	if m.first > 0 {
		before = p.toks[m.first-1].end
	}
	if i := strings.IndexByte(p.src[before:from], '\n'); i >= 0 {
		for from = before + i + 1; ; from += i + 1 {
			if i = strings.IndexByte(p.src[from:p.toks[m.first].start], '\n'); i < 0 || strings.TrimSpace(p.src[from:from+i]) != "" {
				break
			}
		}
	}
	return p.src[from:p.behind(m.last)], from
}

// behind is the end of a word, or of the comment that follows it on its line.
func (p *page) behind(i int) int {
	end, next := p.toks[i].end, len(p.src)
	if i+1 < len(p.toks) {
		next = p.toks[i+1].start
	}
	rest := p.src[end:next]
	if j := strings.IndexByte(rest, '\n'); j >= 0 {
		rest = rest[:j]
	} else if next < len(p.src) {
		return end
	}
	if s := strings.TrimSpace(rest); strings.HasPrefix(s, "//") || strings.HasPrefix(s, "/*") && strings.HasSuffix(s, "*/") {
		return end + len(strings.TrimRight(rest, " \t\r"))
	}
	return end
}

func (c *carrier) add(e *edit) *edit {
	e.seq = len(c.edits)
	c.edits = append(c.edits, e)
	return e
}

func (n *node) label() string {
	if n.id != "" {
		return n.id
	}
	return n.typ
}

func (c *carrier) leave(what string) { c.left = append(c.left, what) }

func (c *carrier) header() {
	find := func(p *page, key string) *member {
		for _, m := range p.header {
			if m.key == key {
				return m
			}
		}
		return nil
	}
	for _, n := range c.n.header {
		b, m := find(c.b, n.key), find(c.m, n.key)
		switch {
		case m == nil && b == nil:
			e := &edit{text: c.n.text(n.first, n.last) + "\n", what: n.key, key: n.key}
			if len(c.m.header) > 0 && strings.HasPrefix(n.key, "import") {
				e.from = c.m.behind(c.m.header[len(c.m.header)-1].last)
				e.text = "\n" + c.n.text(n.first, n.last)
			}
			e.to = e.from
			c.add(e)
		case m != nil && b != nil && b.hash != n.hash && m.hash == b.hash:
			c.replace(m, n, n.key)
		}
	}
}

// replace puts ours in the place of an entry of theirs.
func (c *carrier) replace(m, n *member, what string) {
	text, holds, ok := c.compose(n, c.n.text(n.first, n.last), c.n.toks[n.first].start, m)
	if !ok {
		c.leave(what)
		return
	}
	if c.m.word(m.last) == ";" && c.n.word(n.last) != ";" {
		text += ";"
	}
	c.add(&edit{from: c.m.toks[m.first].start, to: c.m.toks[m.last].end, text: text, what: what, holds: holds})
}

// compose is the text of an entry of ours (text, which begins at byte from) and the objects in it. An old object that ours has put into
// it from elsewhere comes with what theirs has changed in it; one that theirs has taken away is not brought back: then there is none.
// Objects that theirs has inside of the entry in are where they were.
func (c *carrier) compose(n *member, text string, from int, in *member) (string, []*node, bool) {
	var holds []*node
	type piece struct {
		from, to int
		text     string
	}
	var pieces []piece
	ok := true
	var look func(y *node, moved bool)
	look = func(y *node, moved bool) {
		holds = append(holds, y)
		if old := c.bn.from[y]; old != nil && !moved {
			their := c.bm.to[old]
			switch {
			case their != nil && in != nil && their.first >= in.first && their.close <= in.last:
			case their == nil:
				ok = false
			case their.hash != old.hash:
				mixed, r, err := Carry(c.b.text(old.first, old.close), c.m.text(their.first, their.close), c.n.text(y.first, y.close))
				if err != nil {
					ok = false
					break
				}
				for _, l := range r.Left {
					c.leave(l)
				}
				pieces = append(pieces, piece{c.n.toks[y.first].start - from, c.n.toks[y.close].end - from, mixed})
				moved = true
			default:
				moved = true
			}
		}
		for _, m := range y.members {
			if m.obj != nil {
				look(m.obj, moved)
			}
			for _, l := range m.list {
				look(l, moved)
			}
		}
	}
	for _, o := range append(slices.Clone(n.list), n.obj) {
		if o != nil {
			look(o, false)
		}
	}
	var out strings.Builder
	at := 0
	for _, p := range pieces {
		out.WriteString(text[at:p.from])
		out.WriteString(p.text)
		at = p.to
	}
	out.WriteString(text[at:])
	return out.String(), holds, ok
}

// both runs our start or stop handler and then theirs, where each side has given an object one of its own (two Mods on one screen,
// #603): with one of them left out its Mod does not start, or does not clean up. Each runs in a function of its own, so a "return" or
// a name in one does not reach the other, and an error in one is said in the journal and does not keep the other from running.
func (c *carrier) both(their, ours *member, what string) {
	step := "start"
	if their.key == "Component.onDestruction" {
		step = "stop"
	}
	call := func(p *page, m *member) string {
		i := m.first
		for p.word(i) != ":" {
			i++
		}
		i++
		last := m.last
		if p.word(last) == ";" {
			last--
		}
		behind := i // the word behind a parameter list
		for depth := 0; behind <= last; behind++ {
			if p.word(behind) == "(" {
				depth++
			} else if p.word(behind) == ")" {
				depth--
			}
			if depth == 0 {
				behind++
				break
			}
		}
		does := "(() => {\n" + p.text(i, last) + "\n})();"
		if p.word(i) == "function" || p.word(behind) == "=>" {
			does = "(" + p.text(i, last) + ")();"
		}
		return "try { " + does + " } catch (e) { console.warn(\"EngineX Mods: a " + step + " step failed: \" + e + (e && e.fileName ? \" (\" + e.fileName + \":\" + e.lineNumber + \")\" : \"\")) }"
	}
	c.add(&edit{from: c.m.toks[their.first].start, to: c.m.toks[their.last].end,
		text: their.key + ": {\n" + call(c.n, ours) + "\n" + call(c.m, their) + "\n}", what: what})
}

func (c *carrier) remove(m *member, what string) *edit {
	from, to := c.m.toks[m.first].start, c.m.toks[m.last].end
	line := strings.LastIndexByte(c.m.src[:from], '\n') + 1
	if end := strings.IndexByte(c.m.src[to:], '\n'); end >= 0 && strings.TrimSpace(c.m.src[line:from]) == "" && strings.TrimSpace(c.m.src[to:to+end]) == "" {
		from, to = line, to+end+1
	}
	return c.add(&edit{from: from, to: to, drops: m.declares, what: what})
}

// same: theirs has not touched this entry since b, or it is a copy out of another version of ours.
func (c *carrier) same(b, m *member) bool {
	return b != nil && m.hash == b.hash || telling(m) && c.ours[m.hash]
}

func (c *carrier) object(b *node) {
	if c.moved[b] {
		return
	}
	m, n := c.bm.to[b], c.bn.to[b]
	if m != nil && n != nil {
		child := func(x *node) bool { return x.in != nil && x.in.kind == mObject }
		if child(b) && child(m) && child(n) && m.hash == b.hash && n.hash != b.hash && c.whole(b, n) {
			c.replace(m.in, n.in, n.label())
			return
		}
		if b.typ != n.typ && m.typ == b.typ {
			c.add(&edit{from: c.m.toks[m.first].start, to: c.m.toks[m.open-1].end, text: c.n.text(n.first, n.open-1), what: "the kind of " + n.label()})
		}
		c.entries(b, m, n)
		c.kids(b, m, n)
	}
	for _, e := range b.members {
		if e.kind == mCode && m != nil && n != nil {
			if their := m.member(e.key); their != nil && their.hash == e.hash {
				continue // replaced as a whole, or as it was
			}
		}
		if e.obj != nil {
			c.object(e.obj)
		}
		for _, l := range e.list {
			c.object(l)
		}
	}
}

// whole: n holds the same objects of the old version as b, so one can stand for the other.
func (c *carrier) whole(b, n *node) bool {
	in, ok := map[*node]bool{}, true
	b.each(func(x *node) { in[x] = true })
	n.each(func(y *node) {
		if x := c.bn.from[y]; x != nil {
			ok = ok && in[x]
			delete(in, x)
		}
	})
	for x := range in {
		ok = ok && c.bn.to[x] == nil
	}
	return ok
}

func (c *carrier) entries(b, m, n *node) {
	for i, x := range n.members {
		if x.kind != mCode {
			continue
		}
		old, their := b.member(x.key), m.member(x.key)
		what := x.key + " of " + n.label()
		switch {
		case old != nil && old.hash == x.hash || their != nil && their.hash == x.hash:
		case their == nil && (old != nil || m.clash(x.key)): // theirs has taken it away, or says it in another way
			c.leave(what)
		case their == nil:
			c.insert(m, n, i, what)
		case c.same(old, their):
			c.replace(their, x, what)
		case old == nil && (x.key == "Component.onCompleted" || x.key == "Component.onDestruction"):
			c.both(their, x, what)
		case old == nil:
			c.leave(what)
		case old.obj != nil && their.obj != nil && x.obj != nil && c.bm.to[old.obj] == their.obj && c.bn.to[old.obj] == x.obj:
			// what is in it is looked at by itself
		case old.list != nil && their.list != nil && x.list != nil:
			if len(old.list) != len(x.list) {
				c.leave(what)
			}
		default:
			if text, ok := c.mix(old, their, x); ok {
				c.add(&edit{from: c.m.toks[their.first].start, to: c.m.toks[their.last].end, text: text, what: what})
			} else {
				c.leave(what)
			}
		}
	}
	for _, old := range b.members {
		if old.kind != mCode || n.member(old.key) != nil {
			continue
		}
		if their := m.member(old.key); their != nil && c.same(old, their) {
			c.remove(their, old.key+" of "+n.label())
		} else if their != nil {
			c.leave(old.key + " of " + n.label())
		}
	}
}

// clash: the object says the same thing in the other way of writing it ("anchors.left" and "anchors { left }").
func (n *node) clash(key string) bool {
	if group, _, dotted := strings.Cut(key, "."); dotted {
		return n.member(group+" {}") != nil || n.member(group) != nil
	}
	group, braces := strings.CutSuffix(key, " {}")
	for _, m := range n.members {
		if m.kind == mCode && (braces && (m.key == group || strings.HasPrefix(m.key, group+".")) || m.key == "property "+key || key == "property "+m.key) {
			return true
		}
	}
	return false
}

// placed: the object is still where it was in the old version.
func (c *carrier) placed(b, n *node) bool {
	return b.up == nil || n.up != nil && c.bn.from[n.up] == b.up && (b.in == nil || n.in == nil || b.in.kind == n.in.kind && b.in.key == n.in.key)
}

func (c *carrier) kids(b, m, n *node) {
	for i, x := range n.members {
		if x.kind != mObject {
			continue
		}
		if old := c.bn.from[x.obj]; old == nil || !c.placed(old, x.obj) {
			c.insert(m, n, i, x.obj.label())
		}
	}
	for _, old := range b.members {
		if old.kind != mObject {
			continue
		}
		our, their := c.bn.to[old.obj], c.bm.to[old.obj]
		if their == nil || their.in == nil || our != nil && c.placed(old.obj, our) {
			continue
		}
		switch {
		case their.in.kind != mObject || our == nil && their.hash != old.obj.hash:
			c.leave(old.obj.label())
		case our == nil:
			c.remove(their.in, old.obj.label())
		default: // it goes only when ours comes in elsewhere (link)
			e := c.remove(their.in, old.obj.label())
			e.key, e.holds = "moved", []*node{our}
			c.moved[old.obj] = true
		}
	}
}

// insert puts entry i of our object n into theirs, behind the entry it stands behind in ours.
func (c *carrier) insert(m, n *node, i int, what string) {
	x := n.members[i]
	text, from := c.n.lines(x)
	text, holds, ok := c.compose(x, text, from, nil)
	if !ok {
		c.leave(what)
		return
	}
	e := &edit{what: what, key: x.key, holds: holds}
	spot := func(y *member) *member { // theirs for an entry of ours
		if y.kind == mCode {
			return m.member(y.key)
		}
		if old := c.bn.from[y.obj]; old != nil {
			if t := c.bm.to[old]; t != nil && t.up == m && t.in != nil && t.in.kind == mObject {
				return t.in
			}
		}
		return nil
	}
	put := func(at int, before bool) {
		e.from, e.to = at, at
		if e.text = text; before {
			e.text += "\n"
		} else {
			e.text = "\n" + e.text
			if rest, _, _ := strings.Cut(c.m.src[at:], "\n"); strings.TrimSpace(rest) != "" {
				e.text += "\n"
			}
		}
		c.add(e)
	}
	for _, only := range []bool{x.kind == mObject, false} { // an object goes beside an object, if there is one
		for j := i - 1; j >= 0; j-- {
			if y := n.members[j]; !only || y.kind == mObject {
				if t := spot(y); t != nil {
					put(c.m.behind(t.last), false)
					return
				}
			}
		}
		for j := i + 1; j < len(n.members); j++ {
			if y := n.members[j]; !only || y.kind == mObject {
				if t := spot(y); t != nil {
					at := c.m.toks[t.first].start
					if line := strings.LastIndexByte(c.m.src[:at], '\n') + 1; strings.TrimSpace(c.m.src[line:at]) == "" {
						at = line
					}
					put(at, true)
					return
				}
			}
		}
	}
	if x.kind == mObject && len(m.members) > 0 {
		put(c.m.behind(m.members[len(m.members)-1].last), false)
		return
	}
	put(c.m.toks[m.open].end, false)
}

// link: an object that ours has moved goes from its old place only if it comes in at the new one, and the other way round.
func (c *carrier) link() {
	in := map[*node]*edit{}
	for _, e := range c.edits {
		if e.key != "moved" {
			for _, y := range e.holds {
				in[y] = e
			}
		}
	}
	for _, e := range c.edits {
		if e.key != "moved" {
			continue
		}
		if to := in[e.holds[0]]; to != nil {
			e.needs = append(e.needs, to)
			to.needs = append(to.needs, e)
		} else {
			e.off = true
		}
	}
}

func (e *edit) turnOff() {
	if !e.off {
		e.off = true
		for _, o := range e.needs {
			o.turnOff()
		}
	}
}

// mix brings the changes of ours into code that theirs has changed too, line by line and, where one line was changed by both, word by
// word. False when both have changed the same words.
func (c *carrier) mix(b, m, n *member) (string, bool) {
	type unit struct{ first, last int }
	units := func(p *page, from, to int, words bool) (us []unit, hs []uint64) {
		for i := from; i <= to; i++ {
			if words || i == from || p.toks[i].nl {
				us = append(us, unit{i, i})
			} else {
				us[len(us)-1].last = i
			}
		}
		for _, u := range us {
			hs = append(hs, p.hashLine(u.first, u.last))
		}
		return us, hs
	}
	type change struct {
		from, to int
		text     string
	}
	var changes []change
	var run func(b0, b1, m0, m1, n0, n1 int, words bool) bool
	run = func(b0, b1, m0, m1, n0, n1 int, words bool) bool {
		bu, bh := units(c.b, b0, b1, words)
		mu, mh := units(c.m, m0, m1, words)
		nu, nh := units(c.n, n0, n1, words)
		for _, s := range spans(bh, mh, nh) {
			old, their, our := bh[s.b0:s.b1], mh[s.m0:s.m1], nh[s.n0:s.n1]
			if slices.Equal(old, our) || slices.Equal(their, our) {
				continue
			}
			if !slices.Equal(old, their) {
				if words || len(old) == 0 || len(their) == 0 || len(our) == 0 ||
					!run(bu[s.b0].first, bu[s.b1-1].last, mu[s.m0].first, mu[s.m1-1].last, nu[s.n0].first, nu[s.n1-1].last, true) {
					return false
				}
				continue
			}
			// Theirs is as it was: ours in its place. The words on both sides are the same in both, and whether a line begins between
			// them and the new words is as ours has it: theirs may have written in one line what ours has in two.
			var ch change
			var before, behind int // the first words of the new piece and of what follows it, in theirs
			switch {
			case len(their) > 0:
				before, behind = mu[s.m0].first, mu[s.m1-1].last+1
				ch = change{from: c.m.toks[before].start, to: c.m.toks[behind-1].end}
			case s.m0 > 0:
				before = mu[s.m0-1].last + 1
				behind = before
				ch = change{from: c.m.toks[before-1].end, to: c.m.toks[before-1].end}
			default:
				before, behind = mu[0].first, mu[0].first
				ch = change{from: c.m.toks[before].start, to: c.m.toks[before].start}
			}
			if len(our) > 0 {
				ch.text = c.n.text(nu[s.n0].first, nu[s.n1-1].last)
			}
			follows := s.n1 < len(nu) && s.m1 < len(mu) && (s.m0 > 0 || len(our) > 0) // there is a word behind it that must stand apart from the one before
			switch {
			case s.m0 == 0 || s.n0 == 0:
			case len(our) == 0:
				ch.from = c.m.toks[before-1].end
			case len(their) == 0:
				ch.text = c.n.src[c.n.toks[nu[s.n0].first-1].end:c.n.toks[nu[s.n1-1].last].end]
			case c.n.toks[nu[s.n0].first].nl && !c.m.toks[before].nl:
				ch.text = "\n" + ch.text
			case !c.n.toks[nu[s.n0].first].nl && c.m.toks[before].nl && c.m.blank(before):
				ch.from, ch.text = c.m.toks[before-1].end, " "+ch.text
			}
			if follows {
				first := len(their) == 0 && s.m0 == 0 // right before that word: its line break is in front of the new ones
				switch line := c.n.toks[nu[s.n1].first].nl; {
				case line && (first || !c.m.toks[behind].nl):
					ch.text += "\n"
				case first:
					ch.text += " "
				case !line && c.m.toks[behind].nl && c.m.blank(behind):
					ch.to, ch.text = c.m.toks[behind].start, ch.text+" "
				}
			}
			changes = append(changes, ch)
		}
		return true
	}
	if !run(b.first, b.last, m.first, m.last, n.first, n.last, false) || len(changes) == 0 {
		return "", false
	}
	slices.SortStableFunc(changes, func(x, y change) int { return cmp.Compare(x.from, y.from) })
	var out strings.Builder
	at := c.m.toks[m.first].start
	for _, ch := range changes {
		if ch.from < at {
			return "", false
		}
		glue(&out, c.m.src[at:ch.from])
		glue(&out, ch.text)
		at = ch.to
	}
	glue(&out, c.m.src[at:c.m.toks[m.last].end])
	p, err := parse("Item {\n" + out.String() + "\n}")
	if err != nil || len(p.root.members) != 1 || p.root.members[0].key != m.key || p.twice() {
		return "", false
	}
	return out.String(), true
}

// blank: only white space lies in front of the word, no comment.
func (p *page) blank(i int) bool {
	return i > 0 && strings.TrimSpace(p.src[p.toks[i-1].end:p.toks[i].start]) == ""
}

// glue appends text and keeps two words from becoming one.
func glue(out *strings.Builder, text string) {
	if s := out.String(); s != "" && text != "" && wordByte(s[len(s)-1]) && wordByte(text[0]) {
		out.WriteByte(' ')
	}
	out.WriteString(text)
}

func wordByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// hashLine counts every word, a closing ";" too.
func (p *page) hashLine(first, last int) uint64 {
	var h maphash.Hash
	h.SetSeed(hashSeed)
	for i := first; i <= last; i++ {
		h.WriteString(p.word(i))
		h.WriteByte(0)
	}
	return h.Sum64()
}

// twice: a const or let that stands twice in the same braces, which Qt refuses to load.
func (p *page) twice() bool {
	scopes := []map[string]bool{{}}
	for i := range p.toks {
		switch w := p.word(i); {
		case p.toks[i].kind == tokPunct && (w == "{" || w == "("):
			scopes = append(scopes, map[string]bool{})
		case p.toks[i].kind == tokPunct && (w == "}" || w == ")") && len(scopes) > 1:
			scopes = scopes[:len(scopes)-1]
		case p.isWord(i) && (w == "const" || w == "let") && p.word(i-1) != "." && p.isWord(i+1):
			if name, top := p.word(i+1), scopes[len(scopes)-1]; top[name] {
				return true
			} else {
				top[name] = true
			}
		}
	}
	return false
}

func (c *carrier) apply() string {
	on := slices.DeleteFunc(slices.Clone(c.edits), func(e *edit) bool { return e.off })
	slices.SortStableFunc(on, func(x, y *edit) int {
		return cmp.Or(cmp.Compare(x.from, y.from), cmp.Compare(y.to, x.to), cmp.Compare(x.seq, y.seq))
	})
	var out strings.Builder
	at := 0
	for _, e := range on {
		if e.from < at { // inside of one that takes the whole
			e.turnOff()
			continue
		}
		out.WriteString(c.m.src[at:e.from])
		out.WriteString(e.text)
		at = e.to
	}
	out.WriteString(c.m.src[at:])
	return out.String()
}

var errCarry = errors.New("the page does not fit together")

// settle puts the changes in and takes those out again that leave the page with a name nobody declares, or with the same thing twice.
func (c *carrier) settle() (string, error) {
	for range 40 {
		text := c.apply()
		p, err := parse(text)
		if err != nil {
			return "", fmt.Errorf("%w: %v", errCarry, err)
		}
		if c.doubles(p) || c.dangling(p) {
			continue
		}
		return text, c.sound(p)
	}
	return "", errCarry
}

func (e *edit) uses(word string) bool {
	if e.words == nil {
		e.words = map[string]bool{}
		if toks, err := scan(e.text); err == nil {
			for _, t := range toks {
				if t.kind == tokWord {
					e.words[e.text[t.start:t.end]] = true
				}
			}
		}
	}
	return e.words[word]
}

// blame takes out what brought the word in, and if nothing did, what took its declaration away.
func (c *carrier) blame(word string) bool {
	for _, whose := range []func(*edit) bool{
		func(e *edit) bool { return e.uses(word) },
		func(e *edit) bool { return e.drops == word || c.covers(e, word) },
	} {
		found := false
		for _, e := range c.edits {
			if !e.off && whose(e) {
				e.turnOff()
				found = true
			}
		}
		if found {
			return true
		}
	}
	return false
}

// covers: the piece of theirs that the change replaces declares the word.
func (c *carrier) covers(e *edit, word string) bool {
	found := false
	c.m.root.each(func(n *node) {
		for _, m := range n.members {
			found = found || m.declares == word && c.m.toks[m.first].start >= e.from && c.m.toks[m.last].end <= e.to
		}
	})
	return found
}

// names: what a page declares, everywhere and for each object with an id.
type names struct {
	all map[string]bool
	of  map[string]map[string]bool
}

func (p *page) names() names {
	n := names{map[string]bool{}, map[string]map[string]bool{}}
	p.root.each(func(o *node) {
		for _, m := range o.members {
			if m.declares == "" {
				continue
			}
			n.all[m.declares] = true
			if o.id != "" {
				if n.of[o.id] == nil {
					n.of[o.id] = map[string]bool{}
				}
				n.of[o.id][m.declares] = true
			}
		}
	})
	return n
}

// dangling looks for a word that one of the three pages declares and that this one uses but does not declare, and takes out what is
// to blame for it. A page that is like that by itself (a name that a page around it gives, "typeof x") is not our business.
func (c *carrier) dangling(p *page) bool {
	have, theirs, ours := p.names(), c.m.names(), c.n.names()
	three := []names{c.b.names(), ours, theirs}
	local := p.locals()
	changed, seen := false, map[string]bool{}
	for i := range p.toks {
		if !p.isWord(i) {
			continue
		}
		w := p.word(i)
		if prev := p.word(i - 1); prev == "." || prev == "?." {
			o := p.word(i - 2)
			if p.word(i-3) == "." || !have.all[o] || have.of[o][w] || seen[o+"."+w] || !slices.ContainsFunc(three, func(n names) bool { return n.of[o][w] }) {
				continue
			}
			seen[o+"."+w] = true
			if !theirs.of[o][w] && c.m.has(o, w) || !ours.of[o][w] && c.n.has(o, w) {
				continue
			}
			changed = c.blame(w) || changed
			continue
		}
		if have.all[w] || local[w] || seen[w] || !slices.ContainsFunc(three, func(n names) bool { return n.all[w] }) {
			continue
		}
		if p.word(i+1) == ":" && p.toks[i].nl { // the name of an entry
			continue
		}
		seen[w] = true
		if !theirs.all[w] && c.m.has("", w) || !ours.all[w] && c.n.has("", w) {
			continue
		}
		changed = c.blame(w) || changed
	}
	return changed
}

// has: the page uses the word, by itself or as something of the object o.
func (p *page) has(o, word string) bool {
	for i := range p.toks {
		if p.isWord(i) && p.word(i) == word {
			if dot := p.word(i - 1); o == "" && dot != "." && dot != "?." || o != "" && (dot == "." || dot == "?.") && p.word(i-2) == o {
				return true
			}
		}
	}
	return false
}

// locals: names that code gives itself.
func (p *page) locals() map[string]bool {
	out := map[string]bool{}
	take := func(from, to int) {
		for j := from; j < to && j < len(p.toks); j++ {
			if p.isWord(j) {
				out[p.word(j)] = true
			}
		}
	}
	for i := range p.toks {
		switch p.word(i) {
		case "const", "let", "var":
			j := i + 1
			for j < len(p.toks) && p.word(j) != "=" && p.word(j) != "of" && p.word(j) != "in" && p.word(j) != ";" && !p.toks[j].nl {
				j++
			}
			take(i+1, j)
		case "=>":
			from := i - 1
			for depth := 0; from > 0; from-- {
				if p.word(from) == ")" {
					depth++
				} else if p.word(from) == "(" {
					depth--
				}
				if depth == 0 {
					break
				}
			}
			take(from, i)
		case "function", "catch":
			j := i + 1
			for j < len(p.toks) && p.word(j) != "(" {
				j++
			}
			from := j
			for j < len(p.toks) && p.word(j) != ")" {
				j++
			}
			take(from, j)
		}
	}
	return out
}

// doubles looks for an entry that stands twice in one object, or an id that this page has more often than theirs and ours.
func (c *carrier) doubles(p *page) bool {
	changed := false
	off := func(key, word string) {
		for i := len(c.edits) - 1; i >= 0; i-- {
			if e := c.edits[i]; !e.off && (key != "" && e.key == key || word != "" && e.uses(word)) {
				e.turnOff()
				changed = true
				return
			}
		}
	}
	p.root.each(func(o *node) {
		seen := map[string]bool{}
		for _, m := range o.members {
			if m.kind == mCode && seen[m.key] {
				off(m.key, m.declares)
			}
			seen[m.key] = true
		}
	})
	theirs, ours := c.m.ids(), c.n.ids()
	for id, n := range p.ids() {
		if n > max(1, theirs[id], ours[id]) {
			off("", id)
		}
	}
	return changed
}

func (p *page) ids() map[string]int {
	out := map[string]int{}
	p.root.each(func(n *node) {
		if n.id != "" {
			out[n.id]++
		}
	})
	return out
}

// sound: the last look at a page before it is used. Theirs may say a thing twice where Qt lets it.
func (c *carrier) sound(p *page) error {
	twice := func(p *page) map[string]bool {
		out := map[string]bool{}
		p.root.each(func(o *node) {
			seen := map[string]bool{}
			for _, m := range o.members {
				if m.kind == mCode && seen[m.key] {
					out[m.key] = true
				}
				seen[m.key] = true
			}
		})
		return out
	}
	theirs := twice(c.m)
	for key := range twice(p) {
		if !theirs[key] {
			return fmt.Errorf("%w: %s stands twice", errCarry, key)
		}
	}
	return nil
}

// Nearest says which of the versions a page was made of: the one with the fewest lines that only one of the two has, the last of equals.
func Nearest(theirs string, versions []string) int {
	lines := func(src string) map[uint64]int {
		out := map[uint64]int{}
		for l := range strings.Lines(src) {
			if l = strings.Join(strings.Fields(l), " "); len(l) > 1 {
				out[maphash.String(hashSeed, l)]++
			}
		}
		return out
	}
	mine := lines(theirs)
	best, least := -1, 0
	for i, v := range versions {
		other, apart := lines(v), 0
		for l, n := range mine {
			apart += max(0, n-other[l])
		}
		for l, n := range other {
			apart += max(0, n-mine[l])
		}
		if best < 0 || apart <= least {
			best, least = i, apart
		}
	}
	return best
}
