package main

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
)

// TestWriteMatchCases writes made-up groups and comments with the rules the helper finds in them, for
// tests/qml/systems.py, which checks that the deck finds the same (CC_MATCH_OUT=file; skipped otherwise).
func TestWriteMatchCases(t *testing.T) {
	out := os.Getenv("CC_MATCH_OUT")
	if out == "" {
		t.Skip()
	}
	r := rand.New(rand.NewSource(22))
	pick := func(l []string) string { return l[r.Intn(len(l))] }
	cores := []string{"peak", "deep", "deep house", "house", "80s", "warm up", "red", "red+blue", "red/blue", "ünder", "beyoncé", "a", "8a", "hip-hop", "мир", "r&b", "x y z", "#1", "PEAK", "Straße"}
	type group struct {
		Sys   string   `json:"sys"`
		Rules []Rule   `json:"rules"`
		Cases []string `json:"cases"`
		Want  [][]int  `json:"want"`
	}
	var groups []group
	gcores := []string{"House", "Tech House", "Hip-Hop/Rap", "Minimal / Deep Tech", "Techno (Peak Time / Driving)", "Drum & Bass", "R&B", "İstanbul", "a (b, c)", "#deep", "x)", "(y"}
	for g := 0; g < 72; g++ {
		sys := pick([]string{sysSymbol, sysSymbol, sysBracket, sysMyTag})
		if g >= 60 { // 0.29.0
			sys = sysGenre
		}
		c := Config{Tags: ptr(true), mytag: sys == sysMyTag, genre: sys == sysGenre}
		word := func() string {
			w := pick(cores)
			switch sys {
			case sysGenre:
				w = pick(gcores)
			case sysSymbol:
				w = canonWord(pick([]string{"#", "#", "@", "!", "$", "%", "^", "&"})+w, false)
			case sysBracket:
				w = pick([]string{"[" + w + "]", "(" + w + ")"})
			}
			return w
		}
		for i := 1 + r.Intn(7); i > 0; i-- {
			ru := Rule{Color: "#112233", Words: []string{word()}}
			if r.Intn(4) == 0 {
				ru.Words = append(ru.Words, word())
			}
			c.Rules = append(c.Rules, ru)
		}
		rules := compileRules(c)
		gr := group{Sys: sys, Rules: c.Rules}
		for i := 0; i < 500; i++ {
			s := ""
			for j := r.Intn(9); j > 0; j-- {
				bit := pick(cores)
				switch r.Intn(9) {
				case 0, 1:
					bit = tagText(pick(c.Rules[r.Intn(len(c.Rules))].Words), plainSys(sys))
				case 2:
					bit = pick([]string{"#", "@", "!", "$", "%", "^", "&"}) + bit
				case 3:
					bit = pick([]string{"[", "(", "[ ", "#["}) + bit + pick([]string{"]", ")", " ]"})
				case 4:
					bit = pick([]string{"/*", "/* ", "*/", " */", "/", " / ", "/**/", "/*/", "note", "\x00", "\u00a0", "İ", "😀"})
				case 5, 6:
					bit = "/* " + bit + pick([]string{" / ", "/", " /", "/ "}) + pick(cores) + " */"
				}
				s += bit + pick([]string{" ", " ", ", ", "", "\n", "\t", "  ", " - ", ";", ".", "'", "_"})
			}
			if sys == sysGenre || r.Intn(6) == 0 {
				gn := ""
				for j := r.Intn(4); j > 0; j-- {
					gn += pick(gcores) + pick([]string{"", ", ", ";", " | ", " ", "  "})
				}
				s = withGenre(s, gn)
			}
			gr.Cases = append(gr.Cases, s)
			gr.Want = append(gr.Want, matchAll(rules, s))
		}
		groups = append(groups, gr)
	}
	b, _ := json.Marshal(groups)
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
