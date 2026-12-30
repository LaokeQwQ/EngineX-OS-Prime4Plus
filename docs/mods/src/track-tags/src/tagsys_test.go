package main

import (
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Four groups, one per kind of system, and an icon group.
func sysCfg(t *testing.T) Config {
	t.Helper()
	r := func(col string, w ...string) Rule { return Rule{Words: w, Color: col} }
	c := defaults()
	c.Rules = []Rule{r("#ff0000", "peak"), r("#00ff00", "chill"), r("#0000ff", "!banger")}
	c.Sets = []ColourSet{{Name: "Energy", Opacity: 1},
		{Name: "Venue", Opacity: 1, Sym: "@", Rules: []Rule{r("#111111", "@club"), r("#222222", "@bar"), r("#333333", "club")}},
		{Name: "Decade", Opacity: 1, Sys: "bracket", Rules: []Rule{r("#444444", "[80s]"), r("#555555", "(90s)"), r("#666666", "[slow dance]")}},
		{Name: "Moment", Opacity: 1, Sys: "mytag", Rules: []Rule{r("#777777", "Warm up"), r("#888888", "peak")}},
		{Name: "Vibe", Opacity: 1, Kind: "icon", Rules: []Rule{r("#999999", "deep"), r("#aaaaaa", "dark"), r("#bbbbbb", "deep house")}}}
	c, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func shown(c Config, comment string) [][]int {
	var out [][]int
	for k := 0; k < c.setCount(); k++ {
		out = append(out, matchAll(compileRules(c.setView(k)), comment))
	}
	return out
}

func TestTagSystemsMatch(t *testing.T) {
	c := sysCfg(t)
	x := func(v ...int) []int { return v }
	for _, tc := range []struct {
		in string
		w  [5][]int
	}{
		{"#club @club [club]", [5][]int{nil, x(0, 2)}},
		{"me@club.com", [5][]int{}},
		{"[80S], (90s)", [5][]int{nil, nil, x(0, 1)}},
		{"(80s) [90s]", [5][]int{}},
		{"[Slow  Dance]", [5][]int{nil, nil, x(2)}},
		{"80s", [5][]int{}},
		{"!Banger", [5][]int{x(2)}},
		{"#banger", [5][]int{}},
		{"x /* Warm up / Peak */", [5][]int{nil, nil, nil, x(0, 1)}},
		{"#peak /* #chill / Warm Up */", [5][]int{x(0), nil, nil, x(0)}}, // symbols aren't looked for in the block
		{"/* Warm up mix / peak/time */", [5][]int{}},
		{"Warm up / peak", [5][]int{}},
		{"/* Warm up", [5][]int{}},
		{"#deep house", [5][]int{nil, nil, nil, nil, x(2)}},
		{"#deep, house", [5][]int{nil, nil, nil, nil, x(0)}},
		{"[#peak]", [5][]int{x(0)}},
	} {
		for k, got := range shown(c, tc.in) {
			if !slices.Equal(got, tc.w[k]) {
				t.Errorf("%q group %d: %v, want %v", tc.in, k, got, tc.w[k])
			}
		}
	}
}

func TestTagsFirst(t *testing.T) {
	c := sysCfg(t)
	for _, tc := range []struct {
		in   string
		k, r int
		out  string
	}{
		// The picture (v7-5-order.png)
		{"good intro @club #peak /* Warm up / Classic */", 2, 0, "#peak @club [80s], good intro /* Warm up / Classic */"},
		{"#peak @club [80s], good intro /* Warm up / Classic */", 0, 1, "#chill @club [80s], good intro /* Warm up / Classic */"},
		{"play #deep after midnight, @club", 0, 0, "#peak, @club, play #deep after midnight"},
		{"play #peak after midnight", 0, 1, "play #chill after midnight"},
		{"play #peak after midnight", 0, -1, "play after midnight"},
		{"good intro, @club, #peak", 2, 0, "#peak, @club, [80s], good intro"},
		{"#techno #peak #vocal", 1, 0, "#peak @club, #techno #vocal"}, // tags in no group count as notes, after the groups' tags
		{"", 2, 0, "[80s]"},
		{"/* Warm up */", 1, 1, "@bar /* Warm up */"},
		{"note /* Warm up */, #peak", 0, 1, "#chill, note /* Warm up */"}, // how older versions wrote after the block
		{"note /* Warm up */, #peak", 0, -1, "note /* Warm up */"},
		{"#Peak, @CLUB", 2, 0, "#Peak, @CLUB, [80s]"}, // the other tags keep their capitals
		{"#peak x #peak", 1, 0, "#peak, @club, x"},    // the same tag twice: once
		{"good intro #peak.", 0, 1, "good intro #chill."},
		{"(great #peak) x", 0, -1, "(great) x"},
		{"8A - #peak - good", 1, 0, "#peak, @club, 8A - good"},
		{"#peak -5dB", 0, -1, "-5dB"},
		{"line one\n#peak\nline two", 0, 1, "#chill, line one\nline two"},
		{"wet/dry (feat. X) #peak", 1, 0, "#peak @club, wet/dry (feat. X)"},
	} {
		got, chg, err := setSetWord(c, tc.k, tc.in, tc.r)
		if err != nil || got != tc.out || !chg {
			t.Errorf("%q group %d rule %d:\n got %q %v %v\nwant %q", tc.in, tc.k, tc.r, got, chg, err, tc.out)
		}
	}
	// the tag it already has: nothing is saved, nothing is sorted
	if got, chg, err := setSetWord(c, 0, "x @club #peak", 0); chg || err != nil || got != "x @club #peak" {
		t.Errorf("same tag: %q %v %v", got, chg, err)
	}
	if _, _, err := setSetWord(c, 3, "x /* Warm up */", -1); err != errMyTag {
		t.Errorf("My Tags must be read-only: %v", err)
	}
	if _, _, err := setSetWord(c, 0, "#peak's best", -1); err == nil {
		t.Error("a tag tied to a word: want an error")
	}
	if got, _, _ := setSetWord(c, 0, "#peak's best", 1); got != "#chill's best" {
		t.Errorf("a tag tied to a word, replaced: %q", got)
	}
	// icons: one on or off, the others stay
	for _, tc := range []struct {
		in  string
		r   int
		on  bool
		out string
	}{
		{"x #dark", 0, true, "#deep, #dark, x"},
		{"#deep, #dark, x", 0, false, "#dark, x"},
		{"play #dark now", 0, true, "#deep, play #dark now"},
	} {
		if got, _, err := toggleIconWord(c, 4, tc.in, tc.r, tc.on); err != nil || got != tc.out {
			t.Errorf("icon %q %d %v: %q %v, want %q", tc.in, tc.r, tc.on, got, err, tc.out)
		}
	}
}

// Many made-up comments: the change asked for happens, and no other group's tags, no note and no My Tag changes.
func TestTagsFirstRandom(t *testing.T) {
	c := sysCfg(t)
	var bits []string
	for k := 0; k < c.setCount(); k++ {
		if c.sysOf(k) != sysMyTag {
			for _, r := range c.setRules(k) {
				bits = append(bits, tagText(r.Words[0], false))
			}
		}
	}
	bits = append(bits, "good intro", "play", "after midnight", "#foo", "@home", "[x y]", "(feat. Bob)", "me@club.com", "8A - Energy 7", "great peak!",
		"mix/club", "house vibes", "R&B", "50% off", "-5dB", "it's", "/* Peak / Warm up */", "/* #peak */", "#Peak", "line\ntwo", "Beyoncé", "#Ünder", "/*", "*/", "$100", "(", "]")
	seps := []string{" ", " ", " ", ", ", ", ", "; ", " - ", " / ", "\n", "", " | "}
	words := regexp.MustCompile(`[\p{L}\p{N}]+`)
	notes := func(s string) []string { // every word that isn't a group's tag, the My Tags block included
		cs := []rune(s)
		lc := lowerRunes(cs)
		for k := 0; k < c.setCount(); k++ {
			if c.sysOf(k) == sysMyTag {
				continue
			}
			for _, f := range tagFinds(compileRules(c.setView(k)), lc) {
				for i := f.s; i < f.e; i++ {
					cs[i] = ' '
				}
			}
		}
		return words.FindAllString(string(cs), -1)
	}
	r := rand.New(rand.NewSource(3))
	refused, again := 0, 0
	const n = 60000
	for i := 0; i < n; i++ {
		s := ""
		for j := r.Intn(8); j > 0; j-- {
			s += bits[r.Intn(len(bits))] + seps[r.Intn(len(seps))]
		}
		k := r.Intn(c.setCount())
		if c.sysOf(k) == sysMyTag {
			continue
		}
		rule := r.Intn(len(c.setRules(k))+1) - 1
		was := shown(c, s)
		var out string
		var err error
		want := []int{}
		one := rule >= 0 && (k == 4 || r.Intn(2) == 0) // 0.44.0: Track Info switches single tags in every group
		if one {
			on := r.Intn(2) == 0
			out, _, err = toggleIconWord(c, k, s, rule, on)
			want = slices.DeleteFunc(slices.Clone(was[k]), func(x int) bool { return x == rule })
			if on {
				want = append(want, rule)
				slices.Sort(want)
			}
		} else {
			out, _, err = setSetWord(c, k, s, rule)
			if rule >= 0 {
				want = []int{rule}
			}
			if err == nil && out == s && rule >= 0 {
				want = was[k] // it already showed that one
			}
		}
		if err != nil {
			refused++
			continue
		}
		now := shown(c, out)
		for g := range now {
			w := was[g]
			if g == k {
				w = want
			}
			if !slices.Equal(now[g], w) {
				t.Fatalf("%q group %d rule %d -> %q: group %d shows %v, want %v", s, k, rule, out, g, now[g], w)
			}
		}
		if a, b := notes(s), notes(out); !slices.Equal(a, b) {
			t.Fatalf("%q group %d rule %d -> %q: notes %q, were %q", s, k, rule, out, b, a)
		}
		blocks := func(s string) (o []string) {
			cs := []rune(s)
			for _, b := range tagBlocks(cs) {
				o = append(o, string(cs[b.s:b.e]))
			}
			return
		}
		if a, b := blocks(s), blocks(out); !slices.Equal(a, b) {
			t.Fatalf("%q -> %q: My Tags changed", s, out)
		}
		if strings.ContainsRune(out, 0) {
			t.Fatalf("%q -> %q: a gap was left", s, out)
		}
		if o2, chg, _ := setTags(c, k, out, rule, one, slices.Contains(want, rule)); chg {
			again++
			t.Fatalf("%q -> %q: the same tap again changed it to %q", s, out, o2)
		}
	}
	t.Logf("%d comments, %d refused, %d changed again", n, refused, again)
	if refused > n/50 {
		t.Errorf("%d of %d refused", refused, n)
	}
}

// #tags colour exactly what they did before 0.22.0 (the finder of 0.21.20, kept here), apart from the My Tags block.
func TestHashTagsAsBefore(t *testing.T) {
	old := func(words []string, lc []rune) int {
		best, n := -1, len(lc)
		type fd struct{ s, e, k int }
		var f []fd
		for k, w := range words {
			parts := strings.Fields(w)
			p0 := []rune(parts[0])
			for s := 0; s+len(p0) <= n; s++ {
				if !runesAt(lc, s, p0) || s > 0 && colourAlnum(lc[s-1]) || !(s >= 1 && lc[s-1] == '#' && (s == 1 || !colourAlnum(lc[s-2]))) {
					continue
				}
				q, ok := s+len(p0), true
				for _, part := range parts[1:] {
					q0 := q
					for q < n && jsSpace(lc[q]) {
						q++
					}
					if q == q0 || !runesAt(lc, q, []rune(part)) {
						ok = false
						break
					}
					q += len([]rune(part))
				}
				if ok && !(q < n && colourAlnum(lc[q])) {
					f = append(f, fd{s - 1, q, k})
				}
			}
		}
		for _, a := range f {
			in := false
			for _, b := range f {
				in = in || b.k != a.k && b.s <= a.s && a.e <= b.e && b != (fd{a.s, a.e, b.k})
			}
			if !in && (best < 0 || a.k < best) {
				best = a.k
			}
		}
		return best
	}
	words := []string{"red", "red+blue", "deep", "deep house", "80s", "hip-hop", "é"}
	c := defaults()
	c.Rules = nil
	for i, w := range words {
		c.Rules = append(c.Rules, Rule{Words: []string{w}, Color: "#00000" + string(rune('0'+i))})
	}
	c, _ = clean(c)
	rules := compileRules(c)
	bits := []string{"#", "##", "red", "blue", "+", "/", "deep", " ", "  ", "house", "80s", "hip-hop", "é", "É", "x", ",", "(", ")", "@", "!", "-", "\n", "'s", "İ"}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 60000; i++ {
		s := ""
		for j := r.Intn(9); j > 0; j-- {
			s += bits[r.Intn(len(bits))]
		}
		if got, _ := matchRule(rules, s); got != old(words, []rune(colourLower(s))) {
			t.Fatalf("%q: rule %d, was %d", s, got, old(words, []rune(colourLower(s))))
		}
	}
}

func TestTagWordsKept(t *testing.T) {
	for in, want := range map[string]string{"peak": "peak", "#peak": "peak", " @club ": "@club", "[ 80s ]": "[80s]", "(80s)": "(80s)", "#": "#", "@": "@"} {
		if got := canonWord(in, false); got != want {
			t.Errorf("canonWord(%q) = %q, want %q", in, got, want)
		}
	}
	if got := canonWord("#deep", true); got != "#deep" {
		t.Errorf("a My Tag's own # went: %q", got)
	}
	c := sysCfg(t)
	c.Sets[1].Rules = append(c.Sets[1].Rules, Rule{Words: []string{"#Peak"}, Color: "#ffffff"})
	if _, err := clean(c); err == nil || !strings.Contains(err.Error(), "#Peak is in both Energy and Venue") {
		t.Errorf("one tag in two groups: %v", err)
	}
	for _, tc := range []struct {
		sys, w string
		ok     bool
	}{{"", "peak", true}, {"", "[peak]", false}, {"bracket", "[peak]", true}, {"bracket", "peak", false}, {"bracket", "[]", false}, {"", "@", false},
		{"mytag", "Warm up", true}, {"mytag", "a */ b", false}, {"bracket", "[a[b]", false}} {
		if err := checkWords(tc.sys, []Rule{{Words: []string{tc.w}}}); (err == nil) != tc.ok {
			t.Errorf("checkWords(%q, %q) = %v", tc.sys, tc.w, err)
		}
	}
}

func TestSwitchSys(t *testing.T) {
	c := sysCfg(t)
	out, pairs, dropped, err := switchSys(c, 0, sysBracket, "")
	if err != nil || len(dropped) != 0 || out.Rules[0].Words[0] != "[peak]" || out.Rules[2].Words[0] != "[banger]" || out.Rules[0].Color != "#ff0000" || out.Sets[0].Sys != "bracket" {
		t.Fatalf("to brackets: %+v %v %v %v", out.Rules, pairs, dropped, err)
	}
	if pairs[0].From != "#peak" || pairs[0].To != "[peak]" || pairs[2].From != "!banger" {
		t.Errorf("pairs %+v", pairs)
	}
	if c.Rules[0].Words[0] != "peak" {
		t.Error("the old settings changed")
	}
	// #club and @club become one tag: the first stays
	out, _, dropped, err = switchSys(c, 1, sysBracket, "")
	if err != nil || !slices.Equal(dropped, []string{"#club"}) || len(out.Sets[1].Rules) != 2 {
		t.Errorf("two become one: %+v %v %v", out.Sets[1].Rules, dropped, err)
	}
	if out.Sets[1].Sym != "" {
		t.Errorf("the usual symbol @ stayed for brackets: %q", out.Sets[1].Sym)
	}
	// to My Tags and from them
	out, _, _, err = switchSys(c, 2, sysMyTag, "")
	if err != nil || out.Sets[2].Rules[2].Words[0] != "slow dance" {
		t.Errorf("to My Tags: %+v %v", out.Sets[2].Rules, err)
	}
	c2 := c
	if _, _, _, err = switchSys(c2, 3, sysSymbol, ""); err == nil {
		t.Error("My Tag peak -> #peak, which is in Energy: want an error")
	}
	if _, _, _, err = switchSys(c, 9, sysBracket, ""); err == nil {
		t.Error("no such group: want an error")
	}
	one := tagDefaults()
	if out, _, _, err = switchSys(one, 0, sysBracket, ""); err != nil || out.sysOf(0) != sysBracket || out.Rules[0].Words[0] != "[pink]" {
		t.Errorf("one group: %+v %v", out.Sets, err)
	}
	if got, _, err := setSetWord(out, 0, "note", 0); err != nil || got != "[pink], note" {
		t.Errorf("one group in brackets: %q %v", got, err)
	}
}

func TestTagsInUse(t *testing.T) {
	s, b, m := tagsInUse("#Peak @club, #peak 50% R&B me@x.com [80s] [ slow  dance ] (feat. X) [] /* Warm up / #Deep / 80s/90s */ !go")
	if !slices.Equal(s, []string{"peak", "@club", "!go"}) || !slices.Equal(b, []string{"[80s]", "[slow dance]", "(feat. x)"}) || !slices.Equal(m, []string{"Warm up", "#Deep", "80s/90s"}) {
		t.Errorf("%q %q %q", s, b, m)
	}
}

// 0.31.0: the bracket or symbol is chosen before the switch: the rules, the comments and the way back all follow it.
func TestSwitchSysMark(t *testing.T) {
	c := Config{Rules: []Rule{{Words: []string{"red"}, Color: "#ff3b30"}},
		Sets: []ColourSet{{Name: "Energy"}, {Name: "Vibe", Rules: []Rule{{Words: []string{"peak"}, Color: "#af52de"}, {Words: []string{"deep house"}, Color: "#0a84ff"}}}}}
	round, pairs, _, err := switchSys(c, 1, sysBracket, "(")
	if err != nil || round.Sets[1].Sym != "(" || pairs[0].To != "(peak)" || round.Sets[1].Rules[1].Words[0] != "(deep house)" {
		t.Fatalf("%v %+v %+v", err, pairs, round.Sets[1])
	}
	if to, ok := sysRewriter(c, round, 1, sysBracket)("#red, #peak, great [intro]"); !ok || to != "#red, (peak), great [intro]" {
		t.Fatalf("%q %v", to, ok)
	}
	at, pairs, _, err := switchSys(round, 1, sysSymbol, "@")
	if err != nil || at.Sets[1].Sym != "@" || pairs[0].To != "@peak" {
		t.Fatalf("%v %+v", err, pairs)
	}
	if to, ok := sysRewriter(round, at, 1, sysSymbol)("(peak), #red"); !ok || to != "@peak, #red" {
		t.Fatalf("%q %v", to, ok)
	}
	if x, _, _, _ := switchSys(c, 1, sysBracket, "@"); x.Sets[1].Sym != "" || x.Sets[1].Rules[0].Words[0] != "[peak]" {
		t.Fatalf("a symbol isn't a bracket: %+v", x.Sets[1])
	}
}
