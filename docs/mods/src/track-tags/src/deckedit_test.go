package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTagsIn(t *testing.T) {
	for in, want := range map[string][]string{
		"#peak, #Warmup notes #peak": {"peak", "warmup"},
		"a#red #red+blue (#x)":       {"red+blue", "x"},
		"no tags # here":             nil,
		"#":                          nil,
	} {
		if got := tagsIn(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// 0.18.0: the deck's Edit tab (GET/POST /deck/edit on the deck port).
func TestDeckEdit(t *testing.T) {
	e := newStickEnv(t, "MIX", "RB")
	idxNeedPython(t)
	idxReset()
	db := filepath.Join(e.root, "MIX", "Engine Library", "Database2")
	os.MkdirAll(db, 0o755)
	py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE Track (id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, title TEXT, artist TEXT, genre TEXT, comment TEXT, label TEXT)")
for p,cm in (("../Music/One.mp3","#peak, #red"),("../Music/Two.mp3","#peak note"),("../Music/Three.mp3","#warmup"),("../Music/Four.mp3",None)):
    c.execute("INSERT INTO Track(path,title,artist,genre,comment,label) VALUES (?,?,?,?,?,?)",(p,"t","a","g",cm,""))
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", py, filepath.Join(db, "m.db")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	get := func(q string) map[string]any {
		t.Helper()
		code, out := localDo(t, e.lh, "GET", "/deck/edit"+q, "")
		if code != 200 {
			t.Fatalf("GET %s: %d %v", q, code, out)
		}
		return out
	}
	post := func(q, body string) (int, map[string]any) {
		t.Helper()
		return localDo(t, e.lh, "POST", "/deck/edit"+q, body)
	}
	v := get("")
	if v["target"] != "" || v["ok"] != true || len(v["targets"].([]any)) != 3 {
		t.Fatalf("view: %v", v)
	}
	tags := v["tags"].([]any)
	if len(tags) != 3 || tags[0].(map[string]any)["word"] != "peak" || tags[0].(map[string]any)["n"] != float64(2) {
		t.Fatalf("tags: %v", tags)
	}
	// Defaults: rule 2 is "red": One is red.
	if c := v["counts"].([]any)[0].([]any); c[1] != float64(1) {
		t.Fatalf("counts: %v", c)
	}
	// Replace set 1's rules: peak orange first.
	code, out := post("", `{"op":"rules","set":0,"rules":[{"words":["peak"],"color":"#ff9500"},{"words":["red"],"color":"#ff3b30"}]}`)
	if code != 200 {
		t.Fatalf("rules: %d %v", code, out)
	}
	prev := out["prev"].(map[string]any)
	if len(prev["rules"].([]any)) != 8 || len(out["rules"].([]any)) != 2 {
		t.Fatalf("prev / now: %v", out)
	}
	if c := out["counts"].([]any)[0].([]any); c[0] != float64(2) || c[1] != float64(1) {
		t.Fatalf("counts after (One has peak and red, and counts for both since 0.44.0): %v", c)
	}
	e.s.mu.Lock()
	if e.s.deck.Rules[0].Words[0] != "peak" {
		t.Errorf("deck's own settings not saved: %v", e.s.deck.Rules)
	}
	e.s.mu.Unlock()
	// Add a set, rename it, its strength; a word in two sets is refused.
	if code, out := post("", `{"op":"addSet"}`); code != 200 || out["setN"] != float64(2) {
		t.Fatalf("addSet: %d %v", code, out)
	}
	if code, out := post("", `{"op":"name","set":1,"name":"Vibe"}`); code != 200 || out["sets"].([]any)[1].(map[string]any)["name"] != "Vibe" {
		t.Fatalf("name: %d %v", code, out)
	}
	if code, out := post("", `{"op":"opacity","set":1,"opacity":0.5}`); code != 200 || out["sets"].([]any)[1].(map[string]any)["opacity"] != 0.5 {
		t.Fatalf("opacity: %d %v", code, out)
	}
	if code, out := post("", `{"op":"rules","set":1,"rules":[{"words":["peak"],"color":"#ffffff"}]}`); code != 422 || !strings.Contains(out["error"].(string), "one group only") {
		t.Fatalf("word in two sets: %d %v", code, out)
	}
	// Undo: the deck sends prev back.
	_, out = post("", `{"op":"rules","set":1,"rules":[{"words":["warmup"],"color":"#22c55e"}]}`)
	p, _ := json.Marshal(out["prev"])
	if code, out := post("", `{"op":"restore","restore":`+string(p)+`}`); code != 200 || out["sets"].([]any)[1].(map[string]any)["rules"] != nil {
		t.Fatalf("restore: %d %v", code, out)
	}
	// A stick target: its first change makes its colours file.
	if code, out := post("?target=MIX", `{"op":"rules","set":0,"rules":[{"words":["warmup"],"color":"#4d94ff"}]}`); code != 200 || out["has"] != true {
		t.Fatalf("stick: %d %v", code, out)
	}
	if _, err := os.Stat(stickPath("MIX", "colours.json")); err != nil {
		t.Fatalf("no colours file on MIX: %v", err)
	}
	// rekordbox and read-only sticks: refused, and the view says why.
	rbtestWriteDrive(t, filepath.Join(e.root, "RB"), rbtestPDB(4096, []rbtestTable{{typ: 0, rows: [][]byte{
		rbtestTrackRow(rbtestTrack{id: 1, colour: 2, path: "/Music/One.mp3", title: "One"})}}}, nil))
	e.s.mu.Lock()
	e.s.deck.RBUse = []string{"RB"}
	e.s.cfg.RBUse = []string{"RB"}
	e.s.mu.Unlock()
	if v := get("?target=RB"); v["ok"] != false || !strings.Contains(v["why"].(string), "rekordbox") {
		t.Fatalf("rekordbox view: %v", v)
	}
	if code, _ := post("?target=RB", `{"op":"rules","set":0,"rules":[]}`); code != 422 {
		t.Fatalf("rekordbox stick written: %d", code)
	}
	os.WriteFile(mountsFile, []byte("/dev/sda1 "+filepath.Join(e.root, "MIX")+" vfat ro,relatime 0 0\n"), 0o644)
	if code, out := post("?target=MIX", `{"op":"rules","set":0,"rules":[]}`); code != 422 || !strings.Contains(out["error"].(string), "read-only") {
		t.Fatalf("read-only: %d %v", code, out)
	}
	if code, _ := post("?target=NOPE", `{"op":"rules","set":0,"rules":[]}`); code != 422 {
		t.Fatalf("missing stick: %d", code)
	}
	if code, _ := post("", `{"op":"bogus"}`); code != 422 {
		t.Fatalf("unknown op: %d", code)
	}
}

// 0.19.0: every setting on the deck (Sets, Look, Copy, Editing, More).
func TestDeckEditAll(t *testing.T) {
	e := newStickEnv(t, "MIX", "PARTY")
	post := func(q, body string) map[string]any {
		t.Helper()
		code, out := localDo(t, e.lh, "POST", "/deck/edit"+q, body)
		if code != 200 {
			t.Fatalf("%s %s: %d %v", q, body, code, out)
		}
		return out
	}
	restore := func(out map[string]any) map[string]any {
		t.Helper()
		p, _ := json.Marshal(out["prev"])
		return post("?target="+out["prevTarget"].(string), `{"op":"restore","restore":`+string(p)+`}`)
	}
	// Look: tint, stripe, split; Undo puts them back.
	out := post("?target=", `{"op":"look","tint":0.3,"stripe":10}`)
	if out["tint"] != 0.3 || out["stripe"] != float64(10) {
		t.Fatalf("look: %v", out)
	}
	p, _ := json.Marshal(out["prev"])
	if out = post("?target=", `{"op":"restore","restore":`+string(p)+`}`); out["tint"] != 0.16 || out["stripe"] != float64(6) {
		t.Fatalf("look undo: %v", out)
	}
	// Sets: three sets, move, remove.
	post("", `{"op":"addSet"}`)
	post("", `{"op":"addSet"}`)
	post("", `{"op":"rules","set":1,"rules":[{"words":["chill"],"color":"#22c55e"}]}`)
	post("", `{"op":"look","tintSet":1,"tintSplit":true,"split":[50,25,25]}`)
	// 0.19.1: line shares and slanted tint edges; Undo puts them back.
	out = post("", `{"op":"look","stripeSplit":[60,20,20],"tintDiag":true}`)
	if out["stripeSplit"].([]any)[0] != float64(60) || out["tintDiag"] != true {
		t.Fatalf("stripeSplit/tintDiag: %v", out)
	}
	if u := restore(out); u["stripeSplit"] != nil || u["tintDiag"] != false {
		t.Fatalf("stripeSplit undo: %v", u)
	}
	if u := post("", `{"op":"look","stripeSplit":[1,2]}`); u["stripeSplit"] != nil {
		t.Fatalf("bad stripeSplit kept: %v", u)
	}
	post("", `{"op":"look","stripeSplit":[20,60,20]}`)
	out = post("", `{"op":"setMove","set":1,"dir":-1}`)
	if out["stripeSplit"].([]any)[0] != float64(20) || out["split"].([]any)[0] != float64(50) { // 0.19.6: shares stay with the place
		t.Fatalf("setMove keeps the shares in place: %v", out)
	}
	sets := out["sets"].([]any)
	if sets[0].(map[string]any)["name"] != "Group 2" || out["rules"].([]any)[0].(map[string]any)["words"].([]any)[0] != "chill" ||
		len(sets[1].(map[string]any)["rules"].([]any)) != 8 || out["tintSet"] != float64(0) || out["split"].([]any)[0] != float64(50) {
		t.Fatalf("setMove: %v", out)
	}
	out = post("", `{"op":"setRemove","set":0}`)
	if out["setN"] != float64(2) || len(out["rules"].([]any)) != 8 || fmt.Sprint(out["split"]) != "[25 25]" || fmt.Sprint(out["tintOrder"]) != "[0 1]" { // 0.21.7: the other places keep their shares
		t.Fatalf("setRemove: %v", out)
	}
	if out = restore(out); out["setN"] != float64(3) {
		t.Fatalf("setRemove undo: %v", out)
	}
	post("", `{"op":"setRemove","set":2}`)
	if out = post("", `{"op":"setRemove","set":1}`); out["setN"] != float64(1) || out["tintSplit"] != false {
		t.Fatalf("down to one set: %v", out)
	}
	// rekordbox reset: back to the 8 colours.
	post("", `{"op":"rules","set":0,"rules":[{"words":["x"],"color":"#ffffff"}]}`)
	if out = post("", `{"op":"rbReset","set":0}`); len(out["rules"].([]any)) != 8 || out["rbHere"] != false {
		t.Fatalf("rbReset: %v", out)
	}
	// Copy the deck's colours (and Look) to MIX, which has no file: Undo takes the file away again.
	post("", `{"op":"look","tint":0.4}`)
	out = post("?target=", `{"op":"copy","to":"MIX"}`)
	if out["prevTarget"] != "MIX" {
		t.Fatalf("copy: %v", out)
	}
	e.s.mu.Lock()
	if st := e.s.sticks["MIX"]; !st.Has || *st.look.Tint != 0.4 {
		t.Fatalf("MIX after copy: %+v", st)
	}
	e.s.mu.Unlock()
	restore(out)
	e.s.mu.Lock()
	if e.s.sticks["MIX"].Has {
		t.Fatal("MIX still has a file after undoing the copy")
	}
	e.s.mu.Unlock()
	if code, _ := localDo(t, e.lh, "POST", "/deck/edit?target=", `{"op":"copy","to":""}`); code != 422 {
		t.Fatal("copy onto itself")
	}
	// Editing page: MIX's own colours, use them on the deck, stop using them, undo.
	post("?target=MIX", `{"op":"rules","set":0,"rules":[{"words":["warmup"],"color":"#112233"}]}`)
	out = post("?target=MIX", `{"op":"todeck"}`)
	e.s.mu.Lock()
	if e.s.deck.Rules[0].Color != "#112233" {
		t.Fatalf("todeck: %v", e.s.deck.Rules)
	}
	e.s.mu.Unlock()
	restore(out)
	out = post("?target=MIX", `{"op":"stopUsing"}`)
	if out["has"] != false {
		t.Fatalf("stopUsing: %v", out)
	}
	if out = restore(out); out["has"] != true || out["rules"].([]any)[0].(map[string]any)["color"] != "#112233" {
		t.Fatalf("stopUsing undo: %v", out)
	}
	post("?target=MIX", `{"op":"saveDefault"}`)
	// More: the deck's switches.
	out = post("?target=MIX", `{"op":"deck","switch":"chips","on":false}`)
	if out["deck"].(map[string]any)["chips"] != false {
		t.Fatalf("switch: %v", out)
	}
	if code, _ := localDo(t, e.lh, "POST", "/deck/edit", `{"op":"deck","switch":"rbMode","drive":"PARTY","mode":"rb"}`); code != 422 {
		t.Fatal("rekordbox colours on a stick without rekordbox")
	}
}
