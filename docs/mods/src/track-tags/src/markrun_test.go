package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func markStart(mark string, k, rule int, word, sys, sym string, drives ...string) string {
	b, _ := json.Marshal(map[string]any{"op": "start", "target": "", "set": k, "mark": mark, "rule": rule, "word": word, "sys": sys, "sym": sym, "drives": drives})
	return string(b)
}

var markIn = []string{"#Peak, [90s] great intro /* Peak / #peak */", "@club (#peak)", "#club stays", "play #peak after midnight", "nothing", "", "#peaktime", "@peak"}

// One tag gets another symbol, with its comments; Undo brings both back, also after a replug and a restart.
func TestMarkTag(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": markIn, "SD": {"#peak"}})
	before := e.group(0)
	_, q := localDo(t, e.h, "GET", "/deck/sys?target=&set=0&mark=tag&rule=0&sym=%40", "")
	eq(t, "question", fmt.Sprintln(q["word"], q["had"], q["has"], q["lose"], q["left"], q["sticks"], q["pairs"]),
		"#peak 4 1 4 0 [map[drive:SD n:1 ro:false] map[drive:USB n:3 ro:false]] [map[color:#ff0000 from:#peak to:@peak]]\n")
	e.post(422, markStart("tag", 0, 0, "#other", "", "@", "USB"))
	e.post(422, markStart("tag", 0, 0, "#peak", "", "[", "USB"))
	e.post(422, markStart("tag", 0, 2, "#club", "", "@", "USB")) // @club is there already
	e.post(422, markStart("tag", 0, 9, "", "", "@", "USB"))
	e.post(422, markStart("tag", 1, 0, "[90s]", "bracket", "@", "USB"))
	eq(t, "nothing yet", e.n, 0)
	e.post(200, markStart("tag", 0, 0, "#peak", "", "@", "USB"))
	r := e.wait()
	eq(t, "run", fmt.Sprintln(r["done"], r["ok"], r["left"], r["canUndo"], r["mark"], r["what"]), "true 3 0 true tag #peak › @peak\n")
	eq(t, "USB", e.comments("USB"), []string{"@Peak, [90s] great intro /* Peak / #peak */", "@club (@peak)", "#club stays", "play @peak after midnight", "nothing", "", "#peaktime", "@peak"})
	eq(t, "SD not ticked", e.comments("SD"), []string{"#peak"})
	eq(t, "only that tag", fmt.Sprint(e.group(0).Rules[0].Words, e.group(0).Rules[1:], e.group(0).Sym), fmt.Sprint([]string{"@peak"}, before.Rules[1:], ""))
	e.replug("USB")
	e.boot(e.root, e.s.dir)
	r = e.op("undo")
	eq(t, "undo", fmt.Sprint(r["done"], r["ok"], r["left"], r["canUndo"]), "true 3 0 false")
	eq(t, "comments back", e.comments("USB"), markIn)
	eq(t, "group back", e.group(0), before)
}

func TestMarkGroup(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": markIn})
	before := e.group(0)
	_, q := localDo(t, e.h, "GET", "/deck/sys?target=&set=0&mark=group&rule=-1&sym=%40", "")
	// "@club" is right already and keeps its colour; "#club" would become the same and is left out
	eq(t, "question", fmt.Sprintln(q["word"], q["had"], q["has"], q["lose"], q["left"], q["sticks"], q["dropped"]), "Energy 4 1 4 1 [map[drive:USB n:3 ro:false]] [#club]\n")
	e.post(200, markStart("group", 0, -1, "Energy", "", "@", "USB"))
	r := e.wait()
	eq(t, "run", fmt.Sprintln(r["done"], r["ok"], r["what"]), "true 3 Energy, # › @\n")
	eq(t, "comments", e.comments("USB"), []string{"@Peak, [90s] great intro /* Peak / #peak */", "@club (@peak)", "#club stays", "play @peak after midnight", "nothing", "", "#peaktime", "@peak"})
	eq(t, "group", fmt.Sprint(e.group(0).Sym, e.group(0).Rules[0].Words, len(e.group(0).Rules)), "@[@peak] 3")
	e.op("undo")
	eq(t, "comments back", e.comments("USB"), markIn)
	eq(t, "group back", e.group(0), before)

	// brackets, and only the settings
	_, q = localDo(t, e.h, "GET", "/deck/sys?target=&set=1&mark=group&rule=-1&sym=(", "")
	eq(t, "brackets", fmt.Sprintln(q["had"], q["pairs"]), "1 [map[color:#ffff00 from:[90s] to:(90s)]]\n")
	n := e.n
	if code, o := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"sys","set":1,"sys":"bracket","sym":"("}`); code != 200 {
		t.Fatal(o)
	}
	eq(t, "only the group", fmt.Sprint(e.group(1).Sym, e.group(1).Rules[0].Words, e.n-n), "([(90s)] 0")
	if code, _ := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"sys","set":1,"sys":"bracket","sym":"["}`); code != 200 {
		t.Fatal("back to [ ]")
	}
	eq(t, "back to [ ]", fmt.Sprint(e.group(1).Sym, e.group(1).Rules[0].Words), "[[90s]]")
}

// Made-up comments: only the symbols of the tags that change do, and the other group shows the same.
func TestMarkRandom(t *testing.T) {
	c := swCfg()
	r := rand.New(rand.NewSource(4))
	parts := []string{"#peak", "@Club", "#club", "@peak", "[90s]", "(90s)", "peak", "#r&b", "#late", "house", " ", " ", ", ", " - ", "/", "(", ")", "!", "'s", "/* ", " */", "\n", "é", "#", "@"}
	strip := strings.NewReplacer("#", "", "@", "", "!", "", "[", "", "]", "", "(", "", ")", "")
	done := 0
	for _, w := range []struct {
		mark    string
		k, rule int
		sym, to string
	}{{"tag", 0, 0, "@", ""}, {"tag", 0, 1, "!", ""}, {"tag", 0, 0, "#", "#late"}, {"tag", 1, 0, "[", "[Late Night]"}, {"group", 0, -1, "!", ""}, {"group", 0, -1, "@", ""}, {"group", 1, -1, "(", ""}} {
		next, _, _, has, now, re, err := markPlan(c, w.mark, w.k, w.rule, w.sym, w.to)
		if err != nil {
			t.Fatal(err)
		}
		o := 1 - w.k
		for n := 0; n < 15000; n++ {
			cm := ""
			for j := 0; j < 1+r.Intn(9); j++ {
				cm += parts[r.Intn(len(parts))]
			}
			to, ok := re(cm)
			if !ok {
				continue
			}
			done++
			same := strip.Replace(to) == strip.Replace(cm)
			if w.to != "" { // the rest of the comment stays: with a mark for the tag, old or new
				word := func(s, tag string) string {
					i := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(tag))
					return i.ReplaceAllString(s, "*")
				}
				old := map[int]string{0: "#peak", 1: "[90s]"}[w.k]
				same = word(word(to, w.to), old) == word(word(cm, w.to), old) || strings.Contains(cm, "/*") // in a block the old one stays
			}
			if !has(cm) || w.mark == "tag" && has(to) || !now(to) || !same && !(w.mark == "tag" && now(cm)) {
				t.Fatalf("%v: %q became %q", w, cm, to)
			}
			if !slices.Equal(matchAll(compileRules(c.setView(o)), cm), matchAll(compileRules(next.setView(o)), to)) {
				t.Fatalf("%v: %q became %q: another group changed", w, cm, to)
			}
		}
	}
	if done < 5000 {
		t.Fatalf("only %d", done)
	}
}

// Another word for a tag: "#peak" becomes "#late". A comment that has the new one already keeps one of it.
func TestRenameTag(t *testing.T) {
	in := []string{"#Peak, [90s] intro /* #peak */", "#late, #peak, note", "play #peak after midnight", "#peaktime", "#late", "#club (#peak)"}
	e := swNew(t, swCfg(), map[string][]string{"USB": in})
	before := e.group(0)
	start := func(k, rule int, word, sym, to string) string {
		b, _ := json.Marshal(map[string]any{"op": "start", "target": "", "set": k, "mark": "tag", "rule": rule, "word": word, "sym": sym, "to": to, "drives": []string{"USB"}})
		return string(b)
	}
	_, q := localDo(t, e.h, "GET", "/deck/sys?target=&set=0&mark=tag&rule=0&sym=%23&to=%23late", "")
	eq(t, "question", fmt.Sprintln(q["word"], q["had"], q["has"], q["lose"], q["left"], q["sticks"], q["pairs"]),
		"#peak 4 2 3 0 [map[drive:USB n:4 ro:false]] [map[color:#ff0000 from:#peak to:#late]]\n")
	for _, to := range []string{"#club", "[late]", "/*"} {
		e.post(422, start(0, 0, "#peak", "#", to))
	}
	e.post(422, start(1, 0, "[90s]", "[", "#peak"))
	eq(t, "nothing yet", e.n, 0)
	e.post(200, start(0, 0, "#peak", "#", "#late"))
	r := e.wait()
	eq(t, "run", fmt.Sprintln(r["done"], r["ok"], r["left"], r["what"]), "true 4 0 #peak › #late\n")
	eq(t, "comments", e.comments("USB"), []string{"#late, [90s] intro /* #peak */", "#late, note", "play #late after midnight", "#peaktime", "#late", "#club (#late)"})
	eq(t, "the tag", fmt.Sprint(e.group(0).Rules[0].Words, e.group(0).Rules[0].Color, e.group(0).Rules[1:]), fmt.Sprint([]string{"late"}, "#ff0000", before.Rules[1:]))
	e.replug("USB")
	e.boot(e.root, e.s.dir)
	e.op("undo")
	eq(t, "comments back", e.comments("USB"), in)
	eq(t, "group back", e.group(0), before)
}
