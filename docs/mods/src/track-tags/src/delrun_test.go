package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func delStart(del string, k, rule int, word string, drives ...string) string {
	b, _ := json.Marshal(map[string]any{"op": "start", "target": "", "set": k, "del": del, "rule": rule, "word": word, "drives": drives})
	return string(b)
}

var delIn = []string{"#Peak, [90s] great intro /* Peak / #peak */", "@club (#peak)", "#peak", "play #peak after midnight", "note, #club #peak #x", "", "#peaktime", "#peak's", "#club, #peak, note"}
var delTag = []string{"[90s] great intro /* Peak / #peak */", "@club", "", "play after midnight", "note, #club #x", "", "#peaktime", "#peak's", "#club, note"}

// A tag goes, from the group and the comments; Undo brings both back, also after a replug and a restart.
func TestDeleteTagAndComments(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": delIn, "SD": {"#peak"}})
	before := e.group(0)
	_, q := localDo(t, e.h, "GET", "/deck/sys?target=&set=0&del=tag&rule=0", "")
	eq(t, "question", fmt.Sprintln(q["word"], q["had"], q["left"], q["sticks"]), "#peak 8 1 [map[drive:SD n:1 ro:false] map[drive:USB n:6 ro:false]]\n")
	e.post(422, delStart("tag", 0, 0, "#other", "USB"))
	e.post(422, delStart("tag", 0, 9, "", "USB"))
	e.post(422, delStart("tag", 0, 0, "#peak"))
	eq(t, "nothing yet", e.n, 0)
	e.post(200, delStart("tag", 0, 0, "#peak", "USB"))
	r := e.wait()
	eq(t, "run", fmt.Sprintln(r["done"], r["ok"], r["left"], r["canUndo"], r["del"], r["word"]), "true 6 0 true tag #peak\n")
	eq(t, "USB", e.comments("USB"), delTag)
	eq(t, "SD not ticked", e.comments("SD"), []string{"#peak"})
	eq(t, "rules left", len(e.group(0).Rules), 3)
	e.replug("USB")
	e.boot(e.root, e.s.dir)
	r = e.op("undo")
	eq(t, "undo", fmt.Sprint(r["done"], r["ok"], r["left"], r["canUndo"]), "true 6 0 false")
	eq(t, "comments back", e.comments("USB"), delIn)
	eq(t, "group back", e.group(0), before)
}

func TestDeleteGroupAndComments(t *testing.T) {
	for _, k := range []int{0, 1} {
		c := swCfg()
		c.Sets[k].Kind = "icon"
		c.TintSplit, c.Split = true, []float64{30, 70}
		e := swNew(t, c, map[string][]string{"USB": delIn})
		part := func() editPart { e.s.mu.Lock(); defer e.s.mu.Unlock(); return partOf(e.s.deck) }
		before, name := part(), []string{"Energy", "Decade"}[k]
		want := []string{"[90s] great intro /* Peak / #peak */", "", "", "play after midnight", "note, #x", "", "#peaktime", "#peak's", "note"}
		n := 6.0
		if k == 1 {
			want, n = slices.Clone(delIn), 1
			want[0] = "#Peak, great intro /* Peak / #peak */"
		}
		e.post(422, delStart("group", k, -1, "Other", "USB"))
		e.post(200, delStart("group", k, -1, name, "USB"))
		r := e.wait()
		eq(t, "run", fmt.Sprintln(r["done"], r["ok"], r["canUndo"], r["name"]), fmt.Sprintln("true", n, "true", name))
		eq(t, "comments", e.comments("USB"), want)
		eq(t, "one group left", len(part().Sets), 1)
		e.boot(e.root, e.s.dir)
		if k == 1 { // something else changed since: the group still comes back
			localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"look","tint":0.3}`)
		}
		r = e.op("undo")
		eq(t, "undo", fmt.Sprint(r["done"], r["ok"], r["left"]), fmt.Sprint("true ", n, " 0"))
		eq(t, "comments back", e.comments("USB"), delIn)
		eq(t, "group back", fmt.Sprint(part().Rules, part().Sets), fmt.Sprint(before.Rules, before.Sets))
		if k == 0 {
			eq(t, "all as it was", samePart(part(), before), true)
		}
	}
}

// Stopped or cut off at every moment: Finish ends it, Undo takes it back.
func TestDeleteCutOff(t *testing.T) {
	for _, del := range []string{"tag", "group"} {
		for cut := 1; cut <= 4; cut++ {
			for _, how := range []string{"finish", "undo"} {
				e := swNew(t, swCfg(), map[string][]string{"USB": delIn})
				before := e.group(0)
				e.onPost = func(n int, d string) error {
					if n == cut {
						return fmt.Errorf("Engine library is unavailable")
					}
					return nil
				}
				e.post(200, delStart(del, 0, 0, map[string]string{"tag": "#peak", "group": "Energy"}[del], "USB"))
				if r := e.wait(); r["done"] == true || r["ok"] != float64(cut-1) {
					t.Fatalf("%s %d: %v", del, cut, r)
				}
				e.onPost = nil
				e.boot(e.root, e.s.dir)
				if r := e.op(how); r["done"] != true || r["left"] != 0.0 {
					t.Fatalf("%s %d %s: %v", del, cut, how, r)
				}
				if how == "undo" {
					eq(t, "back", e.comments("USB"), delIn)
					eq(t, "group back", e.group(0), before)
				} else if s := strings.Join(e.comments("USB"), "|"); strings.Contains(s, "#peak,") || strings.Contains(s, "(#peak)") {
					t.Fatalf("not finished: %s", s)
				}
			}
		}
	}
}

// A genre group and My Tags are counted, but never offered for the comments.
func TestDeleteReadOnlyGroups(t *testing.T) {
	c := swCfg()
	c.Sets[1].Sys, c.Sets[1].Rules = "genre", []Rule{{Words: []string{"G1"}, Color: "#ff0000"}, {Words: []string{"G6"}, Color: "#00ff00"}}
	e := swNew(t, c, map[string][]string{"USB": delIn})
	_, q := localDo(t, e.h, "GET", "/deck/sys?target=&set=1&del=group&rule=-1", "")
	eq(t, "genre, also of a song without a comment", fmt.Sprintln(q["word"], q["had"], q["sticks"]), "Decade 2 []\n")
	e.post(422, delStart("group", 1, -1, "Decade", "USB"))
	c.Sets[1].Sys, c.Sets[1].Rules = "mytag", []Rule{{Words: []string{"Peak"}, Color: "#ff0000"}}
	e = swNew(t, c, map[string][]string{"USB": delIn})
	_, q = localDo(t, e.h, "GET", "/deck/sys?target=&set=1&del=tag&rule=0", "")
	eq(t, "My Tags", fmt.Sprintln(q["word"], q["had"], q["sticks"]), "Peak 1 []\n")
	e.post(422, delStart("tag", 1, 0, "Peak", "USB"))
	if _, err := filepath.Abs(e.root); err != nil || e.n != 0 {
		t.Fatal("something was saved")
	}
}

// Random comments: only the tag goes; the words around it stay, in their order, and so does every other tag.
func TestDeleteLeavesTheRest(t *testing.T) {
	_, has, re, err := delPlan(swCfg(), "tag", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	rnd := rand.New(rand.NewSource(1))
	parts := []string{"#peak", "@club", "#club", "[90s]", "great", "intro", "#x", "it's", "(hm)", "/* A / B */", "into Copper Sky: Bass swap;"}
	seps := []string{" ", ", ", "; ", " | ", " - ", "\n"}
	for i := 0; i < 20000; i++ {
		cm := ""
		for j := 0; j < 1+rnd.Intn(6); j++ {
			if j > 0 {
				cm += seps[rnd.Intn(len(seps))]
			}
			cm += parts[rnd.Intn(len(parts))]
		}
		if !has(cm) {
			continue
		}
		to, ok := re(cm)
		words := func(s string) string {
			return strings.Join(strings.FieldsFunc(strings.ReplaceAll(s, "#peak", " "), func(r rune) bool { return strings.ContainsRune(" ,;|-\n", r) }), " ")
		}
		if !ok || strings.Contains(to, "#peak") || words(cm) != words(to) {
			t.Fatalf("%q -> %q %v", cm, to, ok)
		}
	}
}
