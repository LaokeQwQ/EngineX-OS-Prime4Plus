package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Each kind of first edit on a stick without a colours file must land on the stick, and be what the deck reads back.
func TestFreshStickFirstEdits(t *testing.T) {
	red := []Rule{{Color: "#ff0000", Words: []string{"peak"}}}
	for name, body := range map[string]any{
		"rules":  map[string]any{"op": "rules", "set": 0, "rules": red},
		"kind":   map[string]any{"op": "kind", "set": 0, "kind": "icon"},
		"sys":    map[string]any{"op": "sys", "set": 0, "sys": "bracket"},
		"mytag":  map[string]any{"op": "sys", "set": 0, "sys": "mytag"},
		"sym":    map[string]any{"op": "sym", "set": 0, "sym": "@"},
		"addSet": map[string]any{"op": "addSet"},
		"look":   map[string]any{"op": "look", "tint": 0.4, "stripe": 9},
	} {
		e := swNew(t, defaults(), map[string][]string{"A": {"#peak", "x"}})
		b, _ := json.Marshal(body)
		code, v := localDo(t, e.h, "POST", "/deck/edit?target=A", string(b))
		if code != 200 || v["has"] != true {
			t.Errorf("%s: %d %v", name, code, v["error"])
			continue
		}
		if _, err := os.Stat(filepath.Join(e.root, "A", stickDir, stickName)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		was := partOf(func() Config { c, _ := e.s.targetCfgLocked("A"); return c }())
		e.boot(e.root, e.s.dir) // a restart reads the file
		if !e.s.sticks["A"].Has {
			t.Errorf("%s: not read back: %s", name, e.s.sticks["A"].Err)
		}
		c, _ := e.s.targetCfgLocked("A")
		eq(t, name, partOf(c), was)
	}
}

// "Group and tracks" as the very first change on such a stick (0.23.0: it was refused with "has no colours of its own").
func TestFreshStickGroupAndTracks(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": swIn, "SD": {"#peak"}})
	deck := e.group(0)
	e.post(200, `{"op":"start","target":"USB","set":0,"sys":"bracket","drives":["USB"]}`)
	r := e.wait()
	if r["done"] != true || r["ok"] != 4.0 {
		t.Fatalf("run %v", r)
	}
	eq(t, "comments", e.comments("USB"), swOut)
	eq(t, "the deck's own group", e.group(0), deck)
	l, err := readStick("USB")
	if err != nil || l.Sets[0].Sys != "bracket" {
		t.Fatalf("the stick's file: %v %v", err, l.Sets)
	}
}

// The power goes after the plan was written, before the stick has its file: Finish and Undo both still work.
func TestFreshStickPowerCut(t *testing.T) {
	for _, op := range []string{"finish", "undo"} {
		e := swNew(t, swCfg(), map[string][]string{"USB": swIn})
		e.post(200, `{"op":"start","target":"USB","set":0,"sys":"bracket","drives":["USB"]}`)
		e.wait()
		plan := *e.s.sys
		plan.Done = false
		plan.Items = append([]sysItem{}, plan.Items...)
		for i := range plan.Items {
			plan.Items[i].Status = ""
		}
		os.RemoveAll(filepath.Join(e.root, "USB", stickDir))
		os.Remove(filepath.Join(e.root, "USB", "Engine Library", "Database2", pendingFileName))
		writeJSON(filepath.Join(e.s.dir, sysRunFile), &plan)
		e.boot(e.root, e.s.dir)
		if r := e.op(op); r["done"] != true {
			t.Fatalf("%s: %v", op, r)
		}
		want := swOut
		if op == "undo" {
			want = swIn
		}
		eq(t, op, e.comments("USB"), want)
		eq(t, op+": a file", e.s.sticks["USB"].Has, op == "finish")
	}
}

// The first save on a stick, while the once-a-second look for sticks is going on.
func TestFreshStickSaveDuringLook(t *testing.T) {
	e := swNew(t, defaults(), map[string][]string{"A": {"#peak"}})
	stop, done := make(chan bool), make(chan bool)
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				e.s.refreshSticks(true)
			}
		}
	}()
	lost := 0
	for i := 0; i < 60; i++ {
		e.s.mu.Lock()
		err := e.s.saveConfigLocked("A", e.s.deck)
		e.s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 50; j++ {
			e.s.mu.Lock()
			if !e.s.sticks["A"].Has {
				lost++
				j = 50
			}
			e.s.mu.Unlock()
			time.Sleep(10 * time.Microsecond)
		}
		e.s.mu.Lock()
		if err := e.s.removeStickLocked("A"); err != nil && lost == 0 {
			t.Error(err)
		}
		e.s.mu.Unlock()
	}
	close(stop)
	<-done
	if lost > 0 {
		t.Errorf("%d of 60 first saves were forgotten for a moment", lost)
	}
}

// "Start fresh": the stick's own most used tags in the system most of them have, nothing of the deck's; Undo removes it.
func TestFreshStickStartFresh(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": {"[80s]", "[80s] x", "[90s]", "[90s]", "#one"}, "EMPTY": {"x"}})
	code, v := localDo(t, e.h, "POST", "/deck/edit?target=USB", `{"op":"fresh"}`)
	if code != 200 || v["has"] != true || v["setN"] != 1.0 {
		t.Fatalf("%d %v", code, v)
	}
	c, _ := e.s.targetCfgLocked("USB")
	if c.sysOf(0) != sysBracket || len(c.Rules) != 2 || c.Rules[0].Words[0] != "[80s]" {
		t.Fatalf("%v %v", c.Sets, c.Rules)
	}
	if code, _ = localDo(t, e.h, "POST", "/deck/edit?target=USB", `{"op":"fresh"}`); code != 422 {
		t.Fatal("made twice")
	}
	eq(t, "the deck's groups", e.s.deck.setCount(), 2)
	b, _ := json.Marshal(map[string]any{"op": "restore", "restore": v["prev"]})
	localDo(t, e.h, "POST", "/deck/edit?target=USB", string(b))
	eq(t, "undone", e.s.sticks["USB"].Has, false)
	localDo(t, e.h, "POST", "/deck/edit?target=EMPTY", `{"op":"fresh"}`)
	c, _ = e.s.targetCfgLocked("EMPTY")
	eq(t, "no tags: the starting colours", len(c.Rules), len(defaults().Rules))
}
