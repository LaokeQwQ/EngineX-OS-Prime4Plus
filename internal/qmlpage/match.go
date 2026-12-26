package qmlpage

import (
	"cmp"
	"hash/maphash"
	"slices"
)

// pairs says which object of one version of a page is which of another version.
type pairs struct {
	a, b     *page
	to, from map[*node]*node
}

func match(a, b *page) *pairs {
	p := &pairs{a, b, map[*node]*node{}, map[*node]*node{}}
	p.pair(a.root, b.root)
	p.moved()
	return p
}

func (n *node) children() (out []*node) {
	for _, m := range n.members {
		if m.kind == mObject {
			out = append(out, m.obj)
		}
	}
	return out
}

func (n *node) member(key string) *member {
	for _, m := range n.members {
		if m.kind == mCode && m.key == key {
			return m
		}
	}
	return nil
}

// each walks over an object and everything in it, outer ones first.
func (n *node) each(f func(*node)) {
	f(n)
	for _, m := range n.members {
		if m.obj != nil {
			m.obj.each(f)
		}
		for _, l := range m.list {
			l.each(f)
		}
	}
}

func (p *pairs) free(x, y *node) bool { return p.to[x] == nil && p.from[y] == nil }

// pair takes x and y for the same object and looks for the ones in them.
func (p *pairs) pair(x, y *node) {
	p.to[x], p.from[y] = y, x
	for _, m := range x.members {
		if m.kind != mCode || m.obj == nil && m.list == nil {
			continue
		}
		o := y.member(m.key)
		switch {
		case o == nil:
		case m.obj != nil && o.obj != nil && m.obj.typ == o.obj.typ && p.free(m.obj, o.obj):
			p.pair(m.obj, o.obj)
		case m.list != nil && o.list != nil:
			p.siblings(m.list, o.list)
		}
	}
	p.siblings(x.children(), y.children())
}

func (p *pairs) siblings(xs, ys []*node) {
	by := func(same func(x, y *node) bool) {
		for _, x := range xs {
			for _, y := range ys {
				if p.free(x, y) && same(x, y) {
					p.pair(x, y)
					break
				}
			}
		}
	}
	by(func(x, y *node) bool { return x.id != "" && x.id == y.id })
	by(func(x, y *node) bool { return x.name != "" && x.name == y.name && x.typ == y.typ && !otherID(x, y) })
	by(func(x, y *node) bool { return x.hash == y.hash })
	type like struct {
		x, y   *node
		much   float64
		apart  int
		ix, iy int
	}
	var all []like
	for i, x := range xs {
		for j, y := range ys {
			if p.free(x, y) && x.typ == y.typ && !otherID(x, y) {
				if much := p.like(x, y); much >= 0.4 {
					all = append(all, like{x, y, much, max(i-j, j-i), i, j})
				}
			}
		}
	}
	slices.SortStableFunc(all, func(a, b like) int {
		return cmp.Or(cmp.Compare(b.much, a.much), cmp.Compare(a.apart, b.apart), cmp.Compare(a.ix, b.ix), cmp.Compare(a.iy, b.iy))
	})
	for _, l := range all {
		if p.free(l.x, l.y) {
			p.pair(l.x, l.y)
		}
	}
}

func otherID(x, y *node) bool { return x.id != "" && y.id != "" && x.id != y.id }

// moved finds the objects that one of the two has put into another object, by id, name or content. Small ones without a name are left:
// one "Item { width: 4 }" is as good as the next.
func (p *pairs) moved() {
	var rest []*node
	p.b.root.each(func(y *node) {
		if p.from[y] == nil && y.typ != "" && upper(y.typ) {
			rest = append(rest, y)
		}
	})
	p.a.root.each(func(x *node) {
		if p.to[x] != nil {
			return
		}
		var best *node
		much, second := 0.0, 0.0
		for _, y := range rest {
			if p.from[y] != nil || x.typ != y.typ || otherID(x, y) {
				continue
			}
			l := 0.0
			switch {
			case x.id != "" && x.id == y.id:
				l = 3
			case x.name != "" && x.name == y.name:
				l = 2
			case x.close-x.first < 12:
				continue
			case x.hash == y.hash:
				l = 1
			default:
				l = p.like(x, y)
			}
			if l > much {
				best, much, second = y, l, much
			} else if l > second {
				second = l
			}
		}
		if best != nil && (much >= 1 || much >= 0.7 && much-second > 0.05) {
			p.pair(x, best)
		}
	})
}

// words counts the words, numbers and texts of an object and everything in it.
func (p *page) words(n *node) map[uint64]int {
	if n.bag == nil {
		n.bag = map[uint64]int{}
		for i := n.first; i <= n.close; i++ {
			if p.toks[i].kind != tokPunct {
				n.bag[maphash.String(hashSeed, p.word(i))]++
			}
		}
	}
	return n.bag
}

// like: how much two objects have in common, 0 to 1.
func (p *pairs) like(x, y *node) float64 {
	xs, ys := p.a.words(x), p.b.words(y)
	both, all := 0, 0
	for w, n := range xs {
		both += min(n, ys[w])
		all += n
	}
	for _, n := range ys {
		all += n
	}
	if all == 0 {
		return 1
	}
	return 2 * float64(both) / float64(all)
}
