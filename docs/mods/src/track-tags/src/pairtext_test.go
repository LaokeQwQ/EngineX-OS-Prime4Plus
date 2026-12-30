package main

import (
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPairArtists(t *testing.T) {
	same := func(s string) [2]string { return [2]string{s, s} }
	dw := func(s string) [2]string { return [2]string{s, "Dana Wick"} }
	for _, c := range [][2]string{
		same("AC/DC"), same("10,000 Maniacs Reunion Orchestra"), dw("Dana Wick,Juno Hale,Mira Voss"), same("Lil Nas X"), same("Earth, Wind & Fire"), same("Tyler, The Creator"), same("Simon & Garfunkel"),
		same("Tom Petty and the Heartbreakers"), same("Bob Marley and the Wailers"), {"Earth, Wind & Fire; Dana Wick; Juno Hale", "Earth, Wind & Fire"}, {"Tyler, The Creator feat. Dana Wick & Kay", "Tyler, The Creator"},
		{"AC/DC/Dana Wick/Juno Hale/Mira Voss", "AC/DC"}, {"Lil Nas X feat. Dana Wick & Juno Hale", "Lil Nas X"}, dw("Dana Wick;Juno Hale;Mira Voss"), dw("Dana Wick; Juno Hale; Mira Voss"), dw("Dana Wick/Juno Hale/Mira Voss"),
		dw("Dana Wick / Juno Hale / Mira Voss"), dw("Dana Wick | Juno Hale | Mira Voss"), dw("Dana Wick • Juno Hale • Mira Voss"), dw("Dana Wick · Juno Hale · Mira Voss"), dw("Dana Wick\x00Juno Hale\x00Mira Voss"),
		dw("Dana Wick, Juno Hale, Mira Voss"), dw("Dana Wick x Juno Hale x Mira Voss"), dw("Dana Wick × Juno Hale × Mira Voss"), dw("Dana Wick + Juno Hale + Mira Voss"), dw("Dana Wick & Juno Hale & Mira Voss"),
		dw("Dana Wick and Juno Hale and Kay"), dw("Dana Wick with Juno Hale Orchestra"), dw("Dana Wick (feat. Juno Hale & Kay)"), dw("Dana Wick [ft. Juno Hale, Mira Voss]"), dw("Dana Wick Featuring Juno Hale"),
		dw("Dana Wick vs. Juno Hale vs Mira Voss"), dw("Dana Wick pres. The Kestrel Row"), dw("Dana Wick b2b Juno Hale b2b Kay"), dw("Dana Wick w/ Juno Hale, Mira Voss"), {"Swift Hale & Weekend Fleet ft Kay", "Swift Hale"},
		same("Orquesta Sinfónica de la Ciudad Vieja"), {"東京アーティスト、大阪アーティスト、京都アーティスト、名古屋", "東京アーティスト"},
		{"東京アーティスト,大阪アーティスト,京都アーティスト,名古屋", "東京アーティスト"}, {"", ""}, {"; ;", ""}, {"Dana Wick: Live", "Dana Wick Live"},
	} {
		if got := artFirst(c[0]); got != c[1] {
			t.Errorf("first artist of %q: %q, want %q", c[0], got, c[1])
		}
	}
	for in, want := range map[string]string{
		"Earth, Wind & Fire; Dana Wick; Juno Hale & Kay": "Earth, Wind & Fire|Dana Wick|Juno Hale & Kay",
		"Dana Wick, Juno Hale feat. Kay & Lys":           "Dana Wick|Juno Hale|Kay|Lys",
		"AC/DC/Dana Wick/Juno Hale":                      "AC/DC|Dana Wick|Juno Hale",
	} {
		if got := strings.Join(artPeople(in), "|"); got != want {
			t.Errorf("people of %q: %q, want %q", in, got, want)
		}
	}
	if got := artFull("Dana Wick; Juno Hale | Kay"); got != "Dana Wick, Juno Hale, Kay" {
		t.Error(got)
	}
}

func TestPairTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Copper Sky (Original Mix)": "Copper Sky Original Mix", "Paper Moon [VIP]": "Paper Moon VIP", "Fire / Water": "Fire, Water", "A / B / C": "A, B, C",
		"#1 Hit": "1 Hit", "A$AP Song": "A$AP Song", "Salt & Pepper": "Salt & Pepper", "One, Two; Three|Four>Five": "One Two Three Four Five", "x /* y */ z": "x y z",
		"100% Pure": "100% Pure", "@night": "night", "Part 2: Home": "Part 2: Home", "24/7": "24/7", "": "file name", "()": "file name", " / ": "file name", "##": "##",
	} {
		if got := pairTitle(in, "Music/file (name).mp3"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := pairTitle("", ""); got == "" {
		t.Error("empty name")
	}
}

// Whatever a title is made of, its name in a comment never reads as a tag, a separator or the My Tags.
func TestPairTitleRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	bits := []string{"a", "Deep", " ", "  ", "#", "!", "@", "$", "%", "^", "&", "(", ")", "[", "]", ",", ";", "|", ">", "/", " / ", "/*", "*/", "*", "\n", "\x00", "é", "東", "-", ":", "'", "\xff", "7"}
	for i := 0; i < 60000; i++ {
		s := ""
		for n := r.Intn(9); n >= 0; n-- {
			s += bits[r.Intn(len(bits))]
		}
		for what, got := range map[string]string{"title": pairTitle(s, "x.mp3"), "artist": artFull(s)} {
			sym, br, my := tagsInUse("a " + got + " b")
			if len(sym)+len(br)+len(my) > 0 || strings.ContainsAny(got, ";|\n()[]") || strings.Contains(got, " / ") || !utf8.ValidString(got) || strings.TrimSpace(got) != got || (what == "title" && got == "") {
				t.Fatalf("%s %q -> %q: %v %v %v", what, s, got, sym, br, my)
			}
		}
		for _, p := range artPeople(s) {
			if p == "" || strings.ContainsAny(p, ";|") {
				t.Fatalf("people of %q: %q", s, p)
			}
		}
	}
}

func pairTestRules() []colourRule {
	c := defaults()
	c.Rules = []Rule{{Color: "#ff0000", Words: []string{"deep house"}}, {Color: "#00ff00", Words: []string{"[club]"}}, {Color: "#0000ff", Words: []string{"peak"}}}
	return compileRules(c)
}

func TestPairInsert(t *testing.T) {
	rules := pairTestRules()
	for _, c := range [][2]string{
		{"", "P"}, {"#chill", "#chill, P"}, {"#chill, good intro", "#chill, P; good intro"}, {"good intro", "P; good intro"}, {"good intro #peak", "P; good intro #peak"},
		{"#deep house", "#deep house, P"}, {"#deep house good intro", "#deep house, P; good intro"}, {"#big room, good intro", "#big room, P; good intro"}, {"#chill good intro", "#chill, P; good intro"},
		{"#a #b @c", "#a #b @c, P"}, {"#a, [club] (x), note, more", "#a, [club] (x), P; note, more"}, {"#chill /* a / b */", "#chill, P /* a / b */"}, {"/* a / b */", "P /* a / b */"},
		{"#chill\ngood\nintro", "#chill, P\ngood\nintro"}, {"8A - 124 - Energy 6", "P; 8A - 124 - Energy 6"}, {"#a; #b; c", "#a; #b, P; c"},
	} {
		out, gap := pairInsert(c[0], "P", rules)
		if out != c[1] {
			t.Errorf("%q: %q, want %q", c[0], out, c[1])
		}
		at, ok := pairFind(out, "P")
		if !ok {
			t.Errorf("not found again in %q", out)
			continue
		}
		if back := pairCut(out, at, gap); strings.TrimSpace(back) != strings.TrimSpace(c[0]) {
			t.Errorf("%q taken out: %q", out, back)
		}
	}
	// The tags changed since, or the notes went
	for _, c := range [][4]string{
		{"P; good", "#new, P; good", "", "#new, good"}, {"", "P", ", ", ""}, {"", "#a, P", "", "#a"}, {"", "P; x", ", ", "x"}, {"", "#a, P /* m */", ", ", "#a, /* m */"}, {"", "#a, P /* m */", "", "#a /* m */"},
	} {
		at, _ := pairFind(c[1], "P")
		if got := pairCut(c[1], at, c[2]); got != c[3] {
			t.Errorf("%q gap %q: %q, want %q", c[1], c[2], got, c[3])
		}
	}
	for _, c := range []string{"xP", "P, by hand", "Px", "into P"} {
		if _, ok := pairFind(c, "P"); ok {
			t.Errorf("%q isn't the text as written", c)
		}
	}
}

// Random comments: put in and taken out again, the comment is as before; the tags show the same colours all along,
// and changing a tag with the pair text there leaves that text alone.
func TestPairInsertRandom(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	cfg := defaults()
	cfg.Rules = []Rule{{Color: "#ff0000", Words: []string{"deep house"}}, {Color: "#00ff00", Words: []string{"deep"}}, {Color: "#0000ff", Words: []string{"peak"}}, {Color: "#0000aa", Words: []string{"@club"}}}
	rules := compileRules(cfg)
	parts := []string{"#deep house", "#deep", "#peak", "@club", "[x]", "(y)", "good intro", "house", "8A", "into the night", "mix / fast", "124 > 128", "#other", "it's: ok"}
	seps := []string{", ", " ", "; ", ",", " | ", " - ", "\n", "  "}
	n, kept := 0, 0
	for i := 0; i < 40000; i++ {
		c := ""
		for k := r.Intn(5); k > 0; k-- {
			if c != "" {
				c += seps[r.Intn(len(seps))]
			}
			c += parts[r.Intn(len(parts))]
		}
		if r.Intn(4) == 0 {
			c = strings.TrimLeft(c+" /* one / two */", " ")
		}
		items := []pairItem{{1, "into", []string{"Low Tide"}, "Bass swap", ""}, {2, "from", []string{"Deep House"}, "", ""}, {3, "into", []string{"Copper Sky Original Mix - Dana Wick, Kay"}, "Cut, 16 bars", ""}}[:1+r.Intn(3)]
		text, at := pairBlock(items)
		for _, it := range items {
			if p := text[at[it.n].s:at[it.n].e]; !strings.Contains(p, it.names[0]) || !strings.HasSuffix(p, it.detail) {
				t.Fatalf("%q isn't pair %d of %q", p, it.n, text)
			}
		}
		out, gap := pairInsert(c, text, rules)
		if len(matchAll(rules, out)) != len(matchAll(rules, c)) {
			t.Fatalf("%q -> %q shows other tags", c, out)
		}
		sp, ok := pairFind(out, text)
		if !ok {
			t.Fatalf("not found in %q", out)
		}
		if back := pairCut(out, sp, gap); back != strings.TrimRight(c, " ") && back != c {
			t.Fatalf("%q -> %q -> %q (gap %q)", c, out, back, gap)
		}
		n++
		next, changed, err := setTags(cfg, 0, out, r.Intn(5)-1, false, false)
		if err != nil || !changed {
			continue
		}
		kept++
		if _, ok := pairFind(next, text); !ok {
			t.Fatalf("a tag change broke the pair text: %q -> %q", out, next)
		}
	}
	t.Logf("%d comments, %d with a tag changed", n, kept)
}
