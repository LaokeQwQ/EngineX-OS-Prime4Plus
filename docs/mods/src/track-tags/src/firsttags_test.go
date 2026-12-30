package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHowDoYouTag(t *testing.T) {
	rows := []string{"[Deep], [80s]", "[deep]", "[80s] #x", "@club", "@club, @bar", "[once] /* Late / Warm up */", "/* Late */"}
	fresh := func() *swEnv {
		e := swNew(t, swCfg(), map[string][]string{"USB": rows})
		os.Remove(filepath.Join(e.s.dir, "config.json"))
		e.boot(e.root, e.s.dir)
		return e
	}
	get := func(e *swEnv) map[string]any {
		_, v := localDo(t, e.h, "GET", "/deck/edit?target=", "")
		a, _ := v["ask"].(map[string]any)
		return a
	}
	start := func(e *swEnv, sys string) sysGroup {
		t.Helper()
		code, v := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"start","sys":"`+sys+`"}`)
		if code != 200 || v["ask"] != nil || v["prev"] == nil {
			t.Fatalf("%s: %d %v", sys, code, v)
		}
		return e.group(0)
	}
	words := func(g sysGroup) string {
		var w []string
		for _, r := range g.Rules {
			w = append(w, r.Words...)
		}
		return strings.Join(w, ",")
	}
	e := fresh()
	a := get(e)
	if a["best"] != "bracket" || fmt.Sprint(a["bracket"]) != "map[n:4 top:[[80s] [deep]]]" || fmt.Sprint(a["mytag"]) != "map[n:2 top:[Late]]" || fmt.Sprint(a["sym"]) != "map[n:3 top:[@club]]" {
		t.Fatalf("ask %v", a)
	}
	if g := start(e, "bracket"); g.Sys != "bracket" || words(g) != "[80s],[deep]" {
		t.Fatalf("%+v", g)
	}
	if code, _ := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"start","sys":""}`); code != 422 {
		t.Fatal("asked twice")
	}
	if g := start(fresh(), ""); g.Sys != "" || g.Sym != "@" || words(g) != "@club" {
		t.Fatalf("%+v", g)
	}
	if g := start(fresh(), "mytag"); g.Sys != "mytag" || words(g) != "Late" {
		t.Fatalf("%+v", g)
	}
	// Later: never asked again, also after a restart; nothing else changes.
	e = fresh()
	if code, v := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"startLater"}`); code != 200 || v["ask"] != nil {
		t.Fatalf("later %v", v)
	}
	e.boot(e.root, e.s.dir)
	if get(e) != nil || words(e.group(0)) != "pink,red,orange,yellow,green,aqua,blue,purple" {
		t.Fatal("later")
	}
	// No tags at all: the words it starts with, written the picked way.
	e = swNew(t, swCfg(), map[string][]string{"USB": {"nice", ""}})
	os.Remove(filepath.Join(e.s.dir, "config.json"))
	e.boot(e.root, e.s.dir)
	if a := get(e); a["best"] != "sym" {
		t.Fatalf("%v", a)
	}
	if g := start(e, "bracket"); words(g) != "[pink],[red],[orange],[yellow],[green],[aqua],[blue],[purple]" {
		t.Fatalf("%+v", g)
	}
	// Somebody who has used the mod is never asked.
	if a := get(swNew(t, swCfg(), map[string][]string{"USB": rows})); a != nil {
		t.Fatal("asked with settings")
	}
	// 0.46.0: no tags: energy tags, and how a song gets one until "Got it"; an answer with genres never shows it.
	how := func(e *swEnv) any { _, v := localDo(t, e.h, "GET", "/deck/edit?target=", ""); return v["how"] }
	bare := func() *swEnv {
		e := swNew(t, swCfg(), map[string][]string{"USB": {"nice", ""}})
		os.Remove(filepath.Join(e.s.dir, "config.json"))
		e.boot(e.root, e.s.dir)
		return e
	}
	e = bare()
	if code, _ := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"start","sys":"","starter":"energy"}`); code != 200 || words(e.group(0)) != "warmup,groove,peak,closing" {
		t.Fatalf("energy %+v", e.group(0))
	}
	e.boot(e.root, e.s.dir)
	if how(e) != true {
		t.Fatal("how")
	}
	if code, _ := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"howDone"}`); code != 200 || how(e) != false {
		t.Fatal("how done")
	}
	e = bare()
	if start(e, "genre"); how(e) != false {
		t.Fatal("genre: nothing to tag")
	}
	if how(swNew(t, swCfg(), map[string][]string{"USB": rows})) != false {
		t.Fatal("a deck set up before")
	}
}
