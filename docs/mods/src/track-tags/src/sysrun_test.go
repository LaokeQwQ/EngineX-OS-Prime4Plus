package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// swEnv: a deck with sticks and an EngineX that keeps edits in each stick's queue file, as the real one does while Engine
// has the library open. onPost runs before the nth save (from 1) is taken; an error answers it instead.
type swEnv struct {
	t      *testing.T
	root   string
	s      *state
	h      http.Handler
	mu     sync.Mutex
	n      int
	onPost func(n int, drive string) error
	after  func(n int)
}

const swPy = `import sqlite3,sys,json,os
for db,uuid,rows in json.load(sys.stdin):
    c=sqlite3.connect(db)
    c.execute("CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)"); c.execute("INSERT INTO Information(uuid) VALUES (?)",(uuid,))
    c.execute("CREATE TABLE Track (id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, title TEXT, artist TEXT, genre TEXT, comment TEXT, label TEXT)")
    for i,cm in enumerate(rows): c.execute("INSERT INTO Track(path,title,artist,genre,comment,label) VALUES (?,?,'A',?,?,?)",("../Music/%d.mp3"%(i+1),"T%d"%(i+1),"G%d"%(i+1),cm,"L%d"%(i+1)))
    c.commit(); c.close()`

func swLib(t *testing.T, root, d, uuid string, rows []string) {
	t.Helper()
	dir := filepath.Join(root, d, "Engine Library", "Database2")
	os.MkdirAll(dir, 0o755)
	in, _ := json.Marshal([]any{[]any{filepath.Join(dir, "m.db"), uuid, rows}})
	cmd := exec.Command("python3", "-I", "-c", swPy)
	cmd.Stdin = strings.NewReader(string(in))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func swNew(t *testing.T, cfg Config, sticks map[string][]string) *swEnv {
	t.Helper()
	idxNeedPython(t)
	e := &swEnv{t: t, root: t.TempDir()}
	for d, rows := range sticks {
		swLib(t, e.root, d, "id-"+d, rows)
	}
	oldP, oldB := sysPause, sysBusyPause
	sysPause, sysBusyPause = 0, time.Millisecond
	t.Cleanup(func() { sysPause, sysBusyPause = oldP, oldB })
	srv := httptest.NewServer(http.HandlerFunc(e.enginex))
	old := enginexURL
	enginexURL = srv.URL
	t.Cleanup(func() { srv.Close(); enginexURL = old })
	dir := t.TempDir()
	writeJSON(filepath.Join(dir, "config.json"), cfg)
	e.boot(e.root, dir)
	return e
}

// boot: the helper starts, with these sticks and this folder on the deck.
func (e *swEnv) boot(root, dir string) {
	e.root = root
	e.t.Setenv("TRACK_TAGS_MEDIA_ROOT", root)
	idxReset()
	pendingCacheMu.Lock()
	pendingCache = map[string]*pendingCached{}
	pendingCacheMu.Unlock()
	editScanCache.Lock()
	editScanCache.key = ""
	editScanCache.Unlock()
	e.s = &state{dir: dir}
	e.s.load()
	e.h = wire(e.s.localMux())
	e.s.refreshSticks(true)
}

func (e *swEnv) enginex(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var m struct {
		Drive                 string
		TrackID               int64
		Genre, Comment, Label string
	}
	json.NewDecoder(r.Body).Decode(&m)
	e.n++
	if e.onPost != nil {
		if err := e.onPost(e.n, m.Drive); err != nil {
			w.WriteHeader(409)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
	}
	if m.Genre != fmt.Sprintf("G%d", m.TrackID) || m.Label != fmt.Sprintf("L%d", m.TrackID) {
		e.t.Errorf("genre or label lost: %+v", m)
	}
	p := filepath.Join(e.root, m.Drive, "Engine Library", "Database2", pendingFileName)
	var q struct {
		TrackMetadata []map[string]any `json:"trackMetadata"`
	}
	if b, err := os.ReadFile(p); err == nil {
		json.Unmarshal(b, &q)
	}
	q.TrackMetadata = append(q.TrackMetadata, map[string]any{"trackId": m.TrackID, "genre": m.Genre, "comment": m.Comment, "label": m.Label})
	if err := writeJSON(p, q); err != nil {
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(map[string]string{"error": "Engine library is unavailable"})
		return
	}
	if e.after != nil {
		e.after(e.n)
	}
	w.Write([]byte(`{"pending":true}`))
}

// replug: EngineX writes a stick's queue into its library.
func (e *swEnv) replug(d string) {
	dir := filepath.Join(e.root, d, "Engine Library", "Database2")
	py := `import sqlite3,sys,json,os
q=sys.argv[1]+"/enginex-pending.json"
if os.path.exists(q):
    c=sqlite3.connect(sys.argv[1]+"/m.db")
    for m in json.load(open(q))["trackMetadata"]: c.execute("UPDATE Track SET genre=?,comment=?,label=? WHERE id=?",(m["genre"],m["comment"],m["label"],m["trackId"]))
    c.commit(); os.remove(q)`
	if out, err := exec.Command("python3", "-I", "-c", py, dir).CombinedOutput(); err != nil {
		e.t.Fatalf("%v %s", err, out)
	}
	e.s.refreshSticks(true)
}

// comments: a stick's comments as they will be.
func (e *swEnv) comments(d string) []string {
	e.t.Helper()
	idxReset()
	m := map[int64]string{}
	n := 0
	dir := filepath.Join(e.root, d)
	if err := idIndexEach(dir, func(id int64, t idxTrack) { m[id] = t.comment; n++ }); err != nil {
		e.t.Fatal(err)
	}
	q, _, err := pendingReadFile(filepath.Join(dir, "Engine Library", "Database2", pendingFileName))
	if err != nil {
		e.t.Fatal(err)
	}
	for _, p := range q.TrackMetadata {
		m[p.TrackID] = p.Comment
	}
	out := make([]string, n)
	for i := range out {
		out[i] = m[int64(i+1)]
	}
	return out
}

func (e *swEnv) post(want int, body string) map[string]any {
	e.t.Helper()
	code, o := localDo(e.t, e.h, "POST", "/deck/sysrun", body)
	if code != want {
		e.t.Fatalf("%s: %d %v", body, code, o)
	}
	return o
}

func (e *swEnv) run() map[string]any {
	e.t.Helper()
	_, o := localDo(e.t, e.h, "GET", "/deck/sysrun", "")
	r, _ := o["run"].(map[string]any)
	return r
}

func (e *swEnv) wait() map[string]any {
	e.t.Helper()
	for i := 0; i < 4000; i++ {
		if r := e.run(); r == nil || r["running"] != true {
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatal("the run never ended")
	return nil
}

func (e *swEnv) op(op string) map[string]any {
	e.t.Helper()
	e.post(200, fmt.Sprintf(`{"op":%q,"at":%.0f}`, op, e.run()["at"]))
	return e.wait()
}

func (e *swEnv) group(k int) sysGroup {
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	return groupOf(e.s.deck, k)
}

func swCfg() Config {
	c := defaults()
	c.Rules = []Rule{{Words: []string{"peak"}, Color: "#ff0000"}, {Words: []string{"@club"}, Color: "#00ff00"}, {Words: []string{"club"}, Color: "#0000ff"}, {Words: []string{"r&b"}, Color: "#123456"}}
	c.Sets = []ColourSet{{Name: "Energy", Opacity: 1}, {Name: "Decade", Opacity: 1, Sys: "bracket", Rules: []Rule{{Words: []string{"[90s]"}, Color: "#ffff00"}}}}
	c, err := clean(c)
	if err != nil {
		panic(err)
	}
	return c
}

var swIn = []string{"#Peak, [90s] great intro /* Peak / #peak */", "@club (#peak)", "#club stays", "play #peak after midnight", "nothing", "", "#peaktime", "[peak] #peak"}
var swOut = []string{"[Peak], [90s] great intro /* Peak / #peak */", "[club] ([peak])", "#club stays", "play [peak] after midnight", "nothing", "", "#peaktime", "[peak] [peak]"}

func swStart(drives ...string) string {
	b, _ := json.Marshal(map[string]any{"op": "start", "target": "", "set": 0, "sys": "bracket", "drives": drives})
	return string(b)
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got %#v\nwant %#v", what, got, want)
	}
}

// The whole way: the question, the run, a replug, a restart of the deck, Undo.
func TestSwitchGroupAndTracks(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": swIn, "SD": {"#peak", "x"}, "OWN": {"#peak"}})
	os.MkdirAll(filepath.Join(e.root, "OWN", "Track Tags"), 0o755)
	e.s.mu.Lock()
	own := lookOf(e.s.deck)
	e.s.mu.Unlock()
	writeJSON(stickPath("OWN", stickName), own)
	e.s.refreshSticks(true)
	before := e.group(0)

	_, q := localDo(t, e.h, "GET", "/deck/sys?target=&set=0&sys=bracket", "")
	eq(t, "sticks", fmt.Sprint(q["sticks"]), "[map[drive:SD n:1 ro:false] map[drive:USB n:4 ro:false]]")
	eq(t, "dropped", fmt.Sprint(q["dropped"]), "[#club]")
	_, q = localDo(t, e.h, "GET", "/deck/sys?target=&set=0&sys=mytag", "")
	eq(t, "My Tags: no comments", fmt.Sprint(q["sticks"]), "[]")

	e.post(422, swStart())
	e.post(422, swStart("OWN"))
	e.post(422, swStart("NONE"))
	e.post(422, strings.Replace(swStart("USB"), "bracket", "mytag", 1))
	eq(t, "nothing yet", e.n, 0)

	e.post(200, swStart("USB"))
	r := e.wait()
	if r["done"] != true || r["ok"] != 4.0 || r["left"] != 0.0 || r["canUndo"] != true {
		t.Fatalf("run %v", r)
	}
	eq(t, "USB", e.comments("USB"), swOut)
	eq(t, "SD, not ticked", e.comments("SD"), []string{"#peak", "x"})
	eq(t, "OWN, its own colours", e.comments("OWN"), []string{"#peak"})
	eq(t, "system", e.group(0).Sys, "bracket")
	e.post(422, fmt.Sprintf(`{"op":"finish","at":%.0f}`, r["at"]))

	// After a replug and a restart Undo still works, once.
	e.replug("USB")
	e.boot(e.root, e.s.dir)
	r = e.op("undo")
	if r["done"] != true || r["undo"] != true || r["ok"] != 4.0 || r["canUndo"] != false {
		t.Fatalf("undo %v", r)
	}
	eq(t, "undone", e.comments("USB"), swIn)
	eq(t, "group", e.group(0), before)
	e.post(422, fmt.Sprintf(`{"op":"undo","at":%.0f}`, r["at"]))
}

// Undo leaves a comment alone that was changed since, and says so; a group changed since isn't overwritten.
func TestSwitchUndoAfterEdits(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": swIn})
	e.post(200, swStart("USB"))
	e.wait()
	one := filepath.Join(e.root, "USB", "Music", "1.mp3")
	if code, o := deckColourPost(t, e.h, `{"path":"`+one+`","word":"[club]","set":0}`); code != 200 {
		t.Fatal(o)
	}
	_, v := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"setMove","set":0,"dir":1}`)
	if v["error"] != nil {
		t.Fatal(v)
	}
	r := e.op("undo")
	if r["ok"] != 3.0 || r["left"] != 1.0 || r["done"] != true {
		t.Fatalf("undo %v", r)
	}
	eq(t, "the group moved, its tags are back", e.group(1).Rules[0].Words, []string{"peak"})
	if cm := e.comments("USB")[0]; !strings.HasPrefix(cm, "[club], [90s], great") {
		t.Fatalf("the new edit is lost: %q", cm)
	}

	e = swNew(t, swCfg(), map[string][]string{"USB": swIn})
	e.post(200, swStart("USB"))
	e.wait()
	localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"rules","set":0,"rules":[{"words":["[new]"],"color":"#ff0000"}]}`)
	n := e.n
	if r := e.run(); r["canUndo"] != false {
		t.Fatalf("can undo %v", r)
	}
	e.post(422, fmt.Sprintf(`{"op":"undo","at":%.0f}`, e.run()["at"]))
	eq(t, "nothing saved", e.n, n)
	eq(t, "comments", e.comments("USB"), swOut)
}

// A stick pulled out halfway: the other goes on; another stick with the same name isn't touched; Finish and Undo once
// the right one is back, also under another name.
func TestSwitchPulledStick(t *testing.T) {
	for _, how := range []string{"finish", "undo", "renamed"} {
		e := swNew(t, swCfg(), map[string][]string{"A": swIn, "B": swIn})
		away := filepath.Join(t.TempDir(), "A")
		seen := 0
		e.onPost = func(n int, d string) error {
			if d == "A" {
				if seen++; seen == 3 {
					os.Rename(filepath.Join(e.root, "A"), away)
					return fmt.Errorf("Engine library is unavailable")
				}
			}
			return nil
		}
		e.post(200, swStart("A", "B"))
		r := e.wait()
		if r["done"] != false || r["ok"] != 6.0 || r["why"] != "A was removed" {
			t.Fatalf("%s: %v", how, r)
		}
		eq(t, "B is done", e.comments("B"), swOut)
		// not here: Finish changes nothing
		if r = e.op("finish"); r["done"] != false || r["ok"] != 6.0 || r["why"] != "A isn't plugged in" {
			t.Fatalf("%s: finish without it %v", how, r)
		}
		// another stick called A, with the same tracks
		swLib(t, e.root, "A", "somebody else's", swIn)
		if r = e.op("finish"); r["done"] != false || !strings.Contains(r["why"].(string), "nother stick called A") {
			t.Fatalf("%s: %v", how, r)
		}
		eq(t, "the other A", e.comments("A"), swIn)
		os.RemoveAll(filepath.Join(e.root, "A"))
		name := "A"
		if how == "renamed" {
			name = "A 1"
		}
		os.Rename(away, filepath.Join(e.root, name))
		e.replug(name)
		want, op := swOut, "finish"
		if how == "undo" {
			want, op = swIn, "undo"
		}
		if r = e.op(op); r["done"] != true || r["ok"] != 8.0 {
			t.Fatalf("%s: %v", how, r)
		}
		eq(t, how+" A", e.comments(name), want)
		eq(t, how+" B", e.comments("B"), want)
		eq(t, how+" system", e.group(0).Sys, map[string]string{"finish": "bracket", "renamed": "bracket", "undo": ""}[how])
	}
}

// Undo with a stick away: the group and the other stick go back, and Finish does the rest of the undo later.
func TestSwitchUndoStickAway(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"A": swIn, "B": swIn})
	e.post(200, swStart("A", "B"))
	e.wait()
	away := filepath.Join(t.TempDir(), "A")
	os.Rename(filepath.Join(e.root, "A"), away)
	if r := e.op("undo"); r["done"] != false || r["undo"] != true || r["ok"] != 4.0 {
		t.Fatalf("%v", r)
	}
	eq(t, "B", e.comments("B"), swIn)
	eq(t, "system", e.group(0).Sys, "")
	e.post(422, swStart("B")) // one at a time
	os.Rename(away, filepath.Join(e.root, "A"))
	if r := e.op("finish"); r["done"] != true || r["ok"] != 8.0 {
		t.Fatalf("%v", r)
	}
	eq(t, "A", e.comments("A"), swIn)
}

func TestSwitchTrouble(t *testing.T) {
	// EngineX busy for a moment: tried again.
	e := swNew(t, swCfg(), map[string][]string{"USB": swIn})
	e.onPost = func(n int, _ string) error {
		if n == 2 || n == 3 {
			return fmt.Errorf("the library is busy")
		}
		return nil
	}
	e.post(200, swStart("USB"))
	if r := e.wait(); r["done"] != true || r["ok"] != 4.0 {
		t.Fatalf("busy: %v", r)
	}
	eq(t, "busy", e.comments("USB"), swOut)

	// The stick turns read-only; "Leave it so" closes it and a new switch may start.
	e = swNew(t, swCfg(), map[string][]string{"USB": swIn})
	e.onPost = func(n int, _ string) error {
		if n >= 3 {
			return fmt.Errorf("open x: read-only file system")
		}
		return nil
	}
	e.post(200, swStart("USB"))
	r := e.wait()
	if r["done"] != false || r["ok"] != 2.0 || !strings.Contains(r["why"].(string), "read-only") {
		t.Fatalf("read-only: %v", r)
	}
	e.post(422, swStart("USB"))
	if r = e.op("leave"); r["done"] != true || r["ok"] != 2.0 {
		t.Fatalf("leave: %v", r)
	}
	e.onPost = nil
	if r = e.op("undo"); r["done"] != true || r["ok"] != 4.0 {
		t.Fatalf("undo after leaving: %v", r)
	}
	eq(t, "undo after leaving", e.comments("USB"), swIn)

	// Stop, then Undo. While it runs the groups can't be edited and the converter waits.
	e = swNew(t, swCfg(), map[string][]string{"USB": swIn})
	hold, here := make(chan int), make(chan int)
	e.onPost = func(n int, _ string) error {
		if n == 2 {
			here <- 1
			<-hold
		}
		return nil
	}
	e.post(200, swStart("USB"))
	<-here
	if code, _ := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"setMove","set":0,"dir":1}`); code != 422 {
		t.Fatalf("edit during a run: %d", code)
	}
	if code, _ := localDo(t, e.h, "POST", "/deck/convert?target=", `{"mode":"text","find":"great","make":"x"}`); code != 422 {
		t.Fatalf("converter during a run: %d", code)
	}
	e.post(422, swStart("USB"))
	e.post(200, fmt.Sprintf(`{"op":"stop","at":%.0f}`, e.run()["at"]))
	hold <- 1
	if r = e.wait(); r["done"] != false || r["ok"] != 2.0 || r["why"] != "Stopped" {
		t.Fatalf("stop: %v", r)
	}
	if r = e.op("undo"); r["done"] != true {
		t.Fatalf("undo: %v", r)
	}
	eq(t, "stopped, undone", e.comments("USB"), swIn)

	// A tap on a track that is still to come is kept.
	e = swNew(t, swCfg(), map[string][]string{"USB": swIn})
	e.onPost = func(n int, _ string) error {
		if n == 1 {
			p := filepath.Join(e.root, "USB", "Engine Library", "Database2", pendingFileName)
			writeJSON(p, map[string]any{"trackMetadata": []any{map[string]any{"trackId": 4, "genre": "G4", "comment": "mine", "label": "L4"}}})
		}
		return nil
	}
	e.post(200, swStart("USB"))
	if r = e.wait(); r["done"] != true || r["ok"] != 3.0 || r["left"] != 1.0 {
		t.Fatalf("tap: %v", r)
	}
	eq(t, "tap", e.comments("USB")[3], "mine")

	// The deck's disk is full: nothing changes.
	e = swNew(t, swCfg(), map[string][]string{"USB": swIn})
	dir := e.s.dir
	e.s.dir = filepath.Join(dir, "gone")
	e.post(422, swStart("USB"))
	e.s.dir = dir
	eq(t, "full disk", e.n, 0)
	eq(t, "full disk", e.group(0).Sys, "")
	if e.run() != nil {
		t.Fatal("a run that never began is shown")
	}
}

// Too many edits for one replug: it asks for a replug, and Finish goes on.
func TestSwitchQueueLimit(t *testing.T) {
	old := sysQueueMax
	sysQueueMax = 3
	defer func() { sysQueueMax = old }()
	rows := make([]string, 8)
	for i := range rows {
		rows[i] = fmt.Sprintf("#peak %d", i)
	}
	e := swNew(t, swCfg(), map[string][]string{"USB": rows})
	e.post(200, swStart("USB"))
	r := e.wait()
	for i, want := range []float64{3, 6, 8} {
		if r["ok"] != want || r["done"] != (i == 2) || (i < 2 && !strings.Contains(r["why"].(string), "Eject it and plug it back in")) {
			t.Fatalf("%d: %v", i, r)
		}
		if i < 2 {
			e.replug("USB")
			r = e.op("finish")
		}
	}
}

// Tracks EngineX imported from rekordbox are counted as left, never written.
func TestSwitchImported(t *testing.T) {
	e := swNew(t, swCfg(), map[string][]string{"USB": swIn, "RB": swIn})
	os.WriteFile(filepath.Join(e.root, "RB", "Engine Library", "Database2", rbSnapshotName), []byte("unreadable"), 0o644)
	_, q := localDo(t, e.h, "GET", "/deck/sys?target=&set=0&sys=bracket", "")
	if fmt.Sprint(q["sticks"]) != "[map[drive:USB n:4 ro:false]]" || q["left"] != 6.0 { // #club stays, on both sticks
		t.Fatalf("%v", q)
	}
	e.post(422, swStart("RB"))
	eq(t, "nothing written", e.n, 0)
}

func swCopy(t *testing.T, from string) string {
	t.Helper()
	to := t.TempDir()
	if err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // a temporary file that just went
		}
		rel, _ := filepath.Rel(from, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		o, err := os.Create(filepath.Join(to, rel))
		if err != nil {
			return err
		}
		defer o.Close()
		_, err = io.Copy(o, f)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return to
}

// The power goes at every possible moment of a run and of an undo: from what is on the disks then, Finish ends up
// exactly where an undisturbed run does, and Undo exactly at the start. Also when EngineX's last write was lost.
func TestSwitchPowerCut(t *testing.T) {
	sticks := map[string][]string{"A": swIn, "B": {"#peak a", "@club b", "#peak, @club c"}}
	outB := []string{"[peak] a", "[club] b", "[peak], [club] c"}
	type cut struct{ name, root, dir string }
	for _, undoing := range []bool{false, true} {
		e := swNew(t, swCfg(), sticks)
		start := e.group(0)
		var cuts []cut
		dir := e.s.dir
		snap := func(name string) { cuts = append(cuts, cut{name, swCopy(t, e.root), swCopy(t, dir)}) }
		arm := func() {
			first := true
			e.onPost = func(n int, _ string) error {
				if first { // the plan is written, the group isn't changed yet
					first = false
					c := cut{"before the group", swCopy(t, e.root), swCopy(t, dir)}
					cfg := swCfg()
					if undoing {
						cfg, _, _, _ = switchSys(cfg, 0, "bracket", "")
					}
					writeJSON(filepath.Join(c.dir, "config.json"), cfg)
					cuts = append(cuts, c)
				}
				snap(fmt.Sprintf("before save %d", n))
				return nil
			}
			e.after = func(n int) { snap(fmt.Sprintf("after save %d", n)) }
		}
		if !undoing {
			arm()
		}
		e.post(200, swStart("A", "B"))
		e.wait()
		if undoing {
			arm()
			e.op("undo")
		}
		e.onPost, e.after = nil, nil
		if len(cuts) != 1+2*7 {
			t.Fatalf("%d cuts", len(cuts))
		}
		for _, c := range cuts {
			for _, op := range []string{"finish", "undo", "leave"} {
				if op == "undo" && undoing {
					continue // Finish is the only way there: it finishes the undo
				}
				name := fmt.Sprintf("undoing %v, power cut %s, then %s", undoing, c.name, op)
				e.boot(swCopy(t, c.root), swCopy(t, c.dir))
				r := e.run()
				if r == nil || r["done"] != false || r["running"] != false || r["total"] != 7.0 || r["why"] != "The deck was switched off" {
					t.Fatalf("%s: %v", name, r)
				}
				done := 0
				for d, in := range sticks {
					for i, cm := range e.comments(d) {
						if (cm != in[i]) != undoing && (swOut[min(i, 7)] != swIn[min(i, 7)] || d == "B") {
							done++
						}
					}
				}
				if r["ok"] != float64(done) {
					t.Fatalf("%s: says %v are done, really %d", name, r["ok"], done)
				}
				a, b := e.comments("A"), e.comments("B")
				if r = e.op(op); r["done"] != true {
					t.Fatalf("%s: %v", name, r)
				}
				switch {
				case op == "leave":
					eq(t, name, e.comments("A"), a)
					eq(t, name, e.comments("B"), b)
				case op == "finish" && !undoing:
					eq(t, name, e.comments("A"), swOut)
					eq(t, name, e.comments("B"), outB)
					eq(t, name, e.group(0).Sys, "bracket")
				default:
					eq(t, name, e.comments("A"), swIn)
					eq(t, name, e.comments("B"), sticks["B"])
					eq(t, name, e.group(0), start)
				}
			}
		}
	}
}

// Many random interruptions in a row, then Undo: every comment and the group are back exactly.
func TestSwitchRandomTrouble(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	parts := []string{"#peak", "#Peak", "@club", "#club", "[90s]", "[peak]", "intro", "great", ",", ",", "-", "(#peak)", "/* a / #peak */", "é#peak", "#peak!"}
	for round := 0; round < 25; round++ {
		sticks := map[string][]string{}
		for _, d := range []string{"A", "B"} {
			for i := 0; i < 12; i++ {
				var cm []string
				for j := 0; j < 1+r.Intn(6); j++ {
					cm = append(cm, parts[r.Intn(len(parts))])
				}
				sticks[d] = append(sticks[d], strings.Join(cm, " "))
			}
		}
		e := swNew(t, swCfg(), sticks)
		start := e.group(0)
		c := swCfg()
		next, _, _, _ := switchSys(c, 0, "bracket", "")
		re := sysRewriter(c, next, 0, "bracket")
		away := t.TempDir()
		pull := map[string]bool{}
		e.onPost = func(n int, d string) error {
			switch r.Intn(7) {
			case 0:
				os.Rename(filepath.Join(e.root, d), filepath.Join(away, d))
				pull[d] = true
				return fmt.Errorf("Engine library is unavailable")
			case 1:
				return fmt.Errorf("busy")
			case 2:
				return fmt.Errorf("something else")
			}
			return nil
		}
		if code, o := localDo(t, e.h, "POST", "/deck/sysrun", swStart("A", "B")); code != 200 {
			t.Fatal(o)
		}
		back := func() {
			for d := range pull {
				os.Rename(filepath.Join(away, d), filepath.Join(e.root, d))
				e.replug(d)
			}
			pull = map[string]bool{}
		}
		finish := func(what string) {
			for i := 0; ; i++ {
				v := e.wait()
				back()
				if v["done"] == true {
					return
				}
				if i == 200 {
					t.Fatalf("%s never finished: %v", what, v)
				}
				if r.Intn(4) == 0 {
					e.boot(e.root, e.s.dir)
				}
				e.post(200, fmt.Sprintf(`{"op":"finish","at":%.0f}`, v["at"]))
			}
		}
		finish("switch")
		for d, in := range sticks {
			got := e.comments(d)
			for i, cm := range in {
				want := cm
				if to, ok := re(cm); ok {
					want = to
				}
				if got[i] != want {
					t.Fatalf("round %d: %q became %q, want %q", round, cm, got[i], want)
				}
			}
		}
		e.post(200, fmt.Sprintf(`{"op":"undo","at":%.0f}`, e.run()["at"]))
		finish("undo")
		for d, in := range sticks {
			eq(t, "undone", e.comments(d), in)
		}
		eq(t, "group", e.group(0), start)
	}
}

// 60,000 made-up comments, both ways: only the group's tags change, and every group shows the same as before.
func TestSwitchRewriteRandom(t *testing.T) {
	c := swCfg()
	b, _, _, err := switchSys(c, 0, "bracket", "")
	if err != nil {
		t.Fatal(err)
	}
	y, _, _, err := switchSys(b, 1, "", "") // [90s] as #90s
	if err != nil {
		t.Fatal(err)
	}
	type way struct {
		c, next Config
		k       int
		sys     string
	}
	r := rand.New(rand.NewSource(3))
	parts := []string{"#peak", "@Club", "#club", "[90s]", "(90s)", "[peak]", "peak", "#90s", "house", "x", " ", " ", ", ", " - ", "/", "(", ")", "[", "]", "!", "'s", "/* ", " */", "\n", "é", "#", "@"}
	done := 0
	for _, w := range []way{{c, b, 0, "bracket"}, {b, y, 1, ""}} {
		re := sysRewriter(w.c, w.next, w.k, w.sys)
		strip := func(s string) string {
			return strings.NewReplacer("#", "", "@", "", "[", "", "]", "", "(", "", ")", "").Replace(s)
		}
		for n := 0; n < 30000; n++ {
			cm := ""
			for j := 0; j < 1+r.Intn(9); j++ {
				cm += parts[r.Intn(len(parts))]
			}
			to, ok := re(cm)
			if !ok {
				continue
			}
			done++
			if strip(to) != strip(cm) {
				t.Fatalf("%q became %q: more than the tags changed", cm, to)
			}
			o := 1 - w.k
			if !slices.Equal(matchAll(compileRules(w.c.setView(o)), cm), matchAll(compileRules(w.next.setView(o)), to)) {
				t.Fatalf("%q became %q: another group changed", cm, to)
			}
			if len(matchAll(compileRules(w.next.setView(w.k)), to)) == 0 {
				t.Fatalf("%q became %q: no colour", cm, to)
			}
		}
	}
	if done < 5000 {
		t.Fatalf("only %d rewritten", done)
	}
}
