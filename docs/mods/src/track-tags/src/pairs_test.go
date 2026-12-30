package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type pairTrack struct {
	Title, Artist, Comment string
	Len                    int
	BPM                    float64
	Key                    int
}

const pairPy = `import sqlite3,sys,json
for db,rows in json.load(sys.stdin):
    c=sqlite3.connect(db)
    c.execute("CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)"); c.execute("INSERT INTO Information(uuid) VALUES (?)",(db,))
    c.execute("CREATE TABLE Track (id INTEGER PRIMARY KEY AUTOINCREMENT, length INTEGER, path TEXT, title TEXT, artist TEXT, genre TEXT, comment TEXT, label TEXT, bpm INTEGER, bpmAnalyzed REAL, key INTEGER)")
    for i,r in enumerate(rows): c.execute("INSERT INTO Track(length,path,title,artist,genre,comment,label,bpmAnalyzed,key) VALUES (?,?,?,?,?,?,?,?,?)",(r["Len"],"../Music/%d.mp3"%(i+1),r["Title"],r["Artist"],"G%d"%(i+1),r["Comment"],"L%d"%(i+1),r["BPM"] or None,r["Key"]))
    c.commit(); c.close()`

type pairEnv struct {
	*swEnv
	clock time.Time
}

func pairTestEnv(t *testing.T, sticks map[string][]pairTrack) *pairEnv {
	t.Helper()
	idxNeedPython(t)
	e := &pairEnv{swEnv: swNew(t, defaults(), nil), clock: time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)}
	in := []any{}
	for d, rows := range sticks {
		dir := filepath.Join(e.root, d, "Engine Library", "Database2")
		os.MkdirAll(dir, 0o755)
		os.MkdirAll(filepath.Join(e.root, d, "Music"), 0o755)
		in = append(in, []any{filepath.Join(dir, "m.db"), rows})
	}
	b, _ := json.Marshal(in)
	cmd := exec.Command("python3", "-I", "-c", pairPy)
	cmd.Stdin = strings.NewReader(string(b))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	oldW, oldN := pairWait, pairNow
	pairWait, pairNow = time.Hour, func() time.Time { return e.clock }
	t.Cleanup(func() { pairWait, pairNow = oldW, oldN })
	e.boot(e.root, e.s.dir)
	return e
}

func (e *pairEnv) file(d string, n int) string {
	return fmt.Sprintf("%s/%s/Music/%d.mp3", e.root, d, n)
}

func (e *pairEnv) in(d string, n int) map[string]any { return map[string]any{"path": e.file(d, n)} }

// op does one thing; it must work (code 200) unless want says part of the refusal.
func (e *pairEnv) op(req map[string]any, want ...string) map[string]any {
	e.t.Helper()
	b, _ := json.Marshal(req)
	code, v := localDo(e.t, e.h, "POST", "/deck/pairs", string(b))
	if len(want) > 0 {
		if code != 422 || !strings.Contains(fmt.Sprint(v["error"]), want[0]) {
			e.t.Fatalf("%s: %d %v, want a refusal with %q", b, code, v, want[0])
		}
	} else if code != 200 {
		e.t.Fatalf("%s: %d %v", b, code, v)
	}
	return v
}

func (e *pairEnv) comment(d string, n int) string {
	e.t.Helper()
	tg, err := resolveTarget(DeckRow{Path: e.file(d, n)}, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	return tg.Comment
}

func (e *pairEnv) done(d string) { e.t.Helper(); e.op(map[string]any{"op": "done", "drive": d}) }

func (e *pairEnv) has(n int, want string) {
	e.t.Helper()
	if got := e.comment("MIX", n); got != want {
		e.t.Errorf("comment %d: %q, want %q", n, got, want)
	}
}

func card(v map[string]any, i int) map[string]any { return v["songs"].([]any)[i].(map[string]any) }

func line(c map[string]any) string { return fmt.Sprint(c["before"], "«", c["mine"], "»", c["after"]) }

var pairLib1 = []pairTrack{
	{"Night Ferry", "Sola Reyes", "#chill", 300, 0, 0}, {"Copper Sky (Original Mix)", "Halden", "#peak", 301, 0, 0}, {"Low Tide", "Dana Wick; Juno Hale; Mira Voss; Omen", "#red, good intro", 302, 0, 0},
	{"Glass Harbour", "Mira Voss", "", 303, 0, 0}, {"Low Tide", "Kestrel Row", "8A /* a / b */", 304, 0, 0}, {"Fire / Water", "Lys", "", 305, 0, 0}, {"", "Nobody", "", 306, 0, 0}, {"Low Tide", "Kestrel Row", "", 307, 0, 0},
}

func TestPairs(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	v := e.op(map[string]any{"op": "check", "a": e.in(B, 1), "b": e.in(B, 2)})
	eq(t, "can", v["can"], true)
	eq(t, "not there yet", v["n"], nil)
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 2)})
	eq(t, "card 1", line(card(v, 0)), "#chill, «into Copper Sky Original Mix»")
	eq(t, "card 2", line(card(v, 1)), "#peak, «from Night Ferry»")
	eq(t, "undo", v["undo"], true)
	e.has(1, "#chill") // the comments follow a moment later
	f, err := pairRead(stickPath(B, pairName))
	if err != nil || len(f.Pairs) != 1 || !f.Songs[1].Todo || !f.Songs[2].Todo {
		t.Fatalf("the pair isn't in the file at once: %+v %v", f, err)
	}
	set := func(kv ...any) map[string]any {
		t.Helper()
		m := map[string]any{"op": "set", "drive": B, "n": 1}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return e.op(m)
	}
	v = set("how", "bass")
	eq(t, "how 1", line(card(v, 0)), "#chill, «into Copper Sky Original Mix: Bass swap»")
	eq(t, "how name", v["how"].(map[string]any)["name"], "Bass swap")
	e.done(B)
	e.has(1, "#chill, into Copper Sky Original Mix: Bass swap")
	e.has(2, "#peak, from Night Ferry: Bass swap")
	posts := e.n
	e.done(B)
	eq(t, "nothing written twice", e.n, posts)
	// the same two again, the other way around: the pair there is
	v = e.op(map[string]any{"op": "check", "a": e.in(B, 2), "b": e.in(B, 1)})
	eq(t, "already saved", v["n"], 1.0)
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 2), "b": e.in(B, 1)})
	eq(t, "opened", v["n"], 1.0)
	eq(t, "not new", v["saved"], nil)
	eq(t, "song 1 stays 1", card(v, 0)["title"], "Night Ferry")
	v = set("dir", 2)
	eq(t, "2 into 1", line(card(v, 0))+line(card(v, 1)), "#chill, «from Copper Sky Original Mix: Bass swap»#peak, «into Night Ferry: Bass swap»")
	v = set("dir", 0)
	eq(t, "both", line(card(v, 0))+line(card(v, 1)), "#chill, «with Copper Sky Original Mix: Bass swap»#peak, «with Night Ferry: Bass swap»")
	v = set("dir", 1)
	v = set("side", 2, "write", false)
	eq(t, "only 1", line(card(v, 1)), "#peak«»")
	e.done(B)
	e.has(2, "#peak")
	set("side", 2, "write", true)
	// a second and third pair of song 1
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 4)})
	e.op(map[string]any{"op": "set", "drive": B, "n": 2, "how": "cut"})
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 6), "b": e.in(B, 1)})
	eq(t, "third", line(card(v, 1)), "#chill, into Copper Sky Original Mix: Bass swap / Glass Harbour: Cut; «from Fire, Water»")
	e.done(B)
	e.has(1, "#chill, into Copper Sky Original Mix: Bass swap / Glass Harbour: Cut; from Fire, Water")
	e.has(2, "#peak, from Night Ferry: Bass swap")
	e.has(6, "into Night Ferry")
	v = e.op(map[string]any{"op": "song", "file": e.in(B, 1)})
	got := []string{}
	for _, p := range v["pairs"].([]any) {
		m := p.(map[string]any)
		got = append(got, fmt.Sprint(m["rel"], " ", m["title"], "|", m["sub"]))
	}
	eq(t, "pairs of 1", strings.Join(got, "; "), "into Copper Sky (Original Mix)|Bass swap; into Glass Harbour|Cut; from Fire / Water|")
	// remove the middle one, undo, remove again
	e.op(map[string]any{"op": "open", "drive": B, "n": 2})
	v = e.op(map[string]any{"op": "remove", "drive": B, "n": 2})
	eq(t, "removed", fmt.Sprint(v["names"]), "[Night Ferry Glass Harbour]")
	e.s.pairFlushAll()
	e.has(1, "#chill, into Copper Sky Original Mix: Bass swap; from Fire, Water")
	e.has(4, "")
	v = e.op(map[string]any{"op": "undo", "drive": B})
	eq(t, "back", v["n"], 2.0)
	e.done(B)
	e.has(1, "#chill, into Copper Sky Original Mix: Bass swap / Glass Harbour: Cut; from Fire, Water")
	e.has(4, "from Night Ferry: Cut")
	for _, n := range []int{1, 2, 3} {
		e.op(map[string]any{"op": "remove", "drive": B, "n": n})
	}
	e.done(B)
	for n, r := range pairLib1 {
		e.has(n+1, r.Comment)
	}
	f, _ = pairRead(stickPath(B, pairName))
	if len(f.Pairs) != 0 || len(f.Songs) != 0 {
		t.Errorf("left in the file: %+v", f)
	}
	// undo of a save
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 3), "b": e.in(B, 7)})
	e.s.pairFlushAll()
	e.has(3, "#red, into 7; good intro")
	v = e.op(map[string]any{"op": "undo", "drive": B})
	eq(t, "gone", v["gone"], true)
	e.done(B)
	e.has(3, "#red, good intro")
	e.op(map[string]any{"op": "undo", "drive": B}, "nothing to undo")
}

func TestPairArtist(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	v := e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 3)}) // Low Tide is there three times
	eq(t, "first artist", line(card(v, 0)), "#chill, «into Low Tide - Dana Wick»")
	art := card(v, 0)["art"].(map[string]any)
	eq(t, "button", fmt.Sprint(art["song"], art["now"], art["people"], art["full"]), "2Dana Wick[Dana Wick Juno Hale Mira Voss Omen]Dana Wick, Juno Hale, Mira Voss, Omen")
	eq(t, "no button for song 1", card(v, 1)["art"], nil)
	v = e.op(map[string]any{"op": "set", "drive": B, "n": 1, "side": 1, "artist": "Mira Voss & Omen"})
	eq(t, "chosen", line(card(v, 0)), "#chill, «into Low Tide - Mira Voss & Omen»")
	v = e.op(map[string]any{"op": "set", "drive": B, "n": 1, "side": 1, "artist": ""})
	eq(t, "none", line(card(v, 0)), "#chill, «into Low Tide»")
	eq(t, "button stays", card(v, 0)["art"].(map[string]any)["now"], "")
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 5), "b": e.in(B, 1)})
	eq(t, "short artist, no button", line(card(v, 1)), "#chill, into Low Tide; «from Low Tide - Kestrel Row»")
	eq(t, "before the My Tags", line(card(v, 0)), "«into Night Ferry»; 8A /* a / b */")
	eq(t, "no button", card(v, 1)["art"], nil)
	opts := func(o string) { e.op(map[string]any{"op": "opts", "drive": B, "opts": json.RawMessage(o)}) }
	show := func(a, b int) (string, any) {
		v := e.op(map[string]any{"op": "new", "a": e.in(B, a), "b": e.in(B, b)})
		e.op(map[string]any{"op": "remove", "drive": B, "n": v["n"]})
		return fmt.Sprint(card(v, 0)["mine"]), card(v, 0)["art"]
	}
	for _, c := range []struct {
		opts   string
		b      int
		want   string
		button bool
	}{
		{`{"artist":"off"}`, 3, "into Low Tide", false}, {`{"artist":"always"}`, 2, "into Copper Sky Original Mix - Halden", false}, {`{"artist":"always","long":"full"}`, 3, "into Low Tide - Dana Wick, Juno Hale, Mira Voss, Omen", false},
		{`{"long":"first"}`, 3, "into Low Tide - Dana Wick", false}, {`{"long":"choose"}`, 3, "into Low Tide", true}, {`{"long":"change","artist":"needed"}`, 2, "into Copper Sky Original Mix", false},
		{`{"how":"nonsense","long":"x","write":"3"}`, 3, "into Low Tide - Dana Wick", true},
	} {
		opts(c.opts)
		got, button := show(4, c.b)
		if got != c.want || (button != nil) != c.button {
			t.Errorf("%s: %q %v, want %q %v", c.opts, got, button, c.want, c.button)
		}
	}
	opts(`{"write":"2","how":"off"}`)
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 4), "b": e.in(B, 2)})
	eq(t, "only in song 2", fmt.Sprint(card(v, 0)["write"], card(v, 1)["write"]), "false true")
	v = e.op(map[string]any{"op": "set", "drive": B, "n": v["n"], "how": "echo"})
	eq(t, "how isn't written", card(v, 1)["mine"], "from Glass Harbour")
	opts(`{"how":"short"}`)
	v = e.op(map[string]any{"op": "set", "drive": B, "n": v["n"], "dir": 1})
	eq(t, "short", card(v, 1)["mine"], "from Glass Harbour: EO")
}

func TestPairFull(t *testing.T) {
	long := strings.Repeat("Long ", 16) + "Name" // 84
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": {{"Night Ferry", "A", "#chill, note", 1, 0, 0}, {long + " 1", "A", "", 1, 0, 0}, {long + " 2", "A", "", 1, 0, 0}, {long + " 3", "A", "", 1, 0, 0}, {"Low", "A", "", 1, 0, 0}, {"é" + strings.Repeat("ü", 225), "B", "", 1, 0, 0}}})
	B := "MIX"
	for b := 2; b <= 4; b++ {
		v := e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, b)})
		eq(t, "full", card(v, 0)["full"], b == 4)
		eq(t, "other side fits", card(v, 1)["mine"], "from Night Ferry")
	}
	e.done(B)
	want := "#chill, into " + long + " 1 / " + long + " 2; note"
	e.has(1, want)
	v := e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 5)}) // a short one still fits
	eq(t, "short fits", card(v, 0)["full"], false)
	e.done(B)
	e.has(1, strings.Replace(want, " 2;", " 2 / Low;", 1))
	e.op(map[string]any{"op": "remove", "drive": B, "n": 1})
	e.done(B)
	e.has(1, "#chill, into "+long+" 2 / "+long+" 3 / Low; note") // there is room for the third now
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 5), "b": e.in(B, 6)})
	eq(t, "counted in characters, not bytes", card(v, 0)["full"], false)
}

// The pair text was changed by hand, in the comment.
func TestPairByHand(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 2)})
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "how": "bass"})
	e.done(B)
	hand := func(n int, c string) {
		t.Helper()
		if code, v := localDo(t, e.h, "POST", "/deck/restore", fmt.Sprintf(`{"path":%q,"comment":%q,"expect":%q}`, e.file(B, n), c, e.comment(B, n))); code != 200 {
			t.Fatal(v)
		}
	}
	// a tag changed: nothing special
	hand(1, "#peak, into Copper Sky Original Mix: Bass swap; warm")
	v := e.op(map[string]any{"op": "set", "drive": B, "n": 1, "how": "cut"})
	eq(t, "tags may change", line(card(v, 0)), "#peak, «into Copper Sky Original Mix: Cut»; warm")
	e.done(B)
	hand(1, "#peak, into Copper Sky Original Mix: Echo out, 8 bars, leave at drop 2, careful; warm")
	v = e.op(map[string]any{"op": "open", "drive": B, "n": 1})
	eq(t, "asked", card(v, 0)["changed"], true)
	eq(t, "shown as it is", card(v, 0)["before"], "#peak, into Copper Sky Original Mix: Echo out, 8 bars, leave at drop 2, careful; warm")
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "dir": 0})
	e.done(B)
	e.has(1, "#peak, into Copper Sky Original Mix: Echo out, 8 bars, leave at drop 2, careful; warm") // not touched
	e.has(2, "#peak, with Night Ferry: Cut")
	v = e.op(map[string]any{"op": "use", "drive": B, "n": 1, "side": 1})
	eq(t, "used", line(card(v, 0)), "#peak, «into Copper Sky Original Mix: Echo out, 8 bars, leave at drop 2, careful»; warm")
	eq(t, "the other comment follows", line(card(v, 1)), "#peak, «from Night Ferry: Echo out, 8 bars»")
	e.done(B)
	e.has(2, "#peak, from Night Ferry: Echo out, 8 bars")
	hand(2, "#peak, from night ferry - Someone; from nowhere")
	v = e.op(map[string]any{"op": "open", "drive": B, "n": 1})
	eq(t, "asked for 2", card(v, 1)["changed"], true)
	v = e.op(map[string]any{"op": "keep", "drive": B, "n": 1, "side": 2})
	eq(t, "kept", line(card(v, 1)), "#peak, «from Night Ferry: Echo out, 8 bars»; from nowhere")
	e.done(B)
	e.has(2, "#peak, from Night Ferry: Echo out, 8 bars; from nowhere")
	// written by hand before the pair was saved here
	hand(4, "#x, into Fire, Water")
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 4), "b": e.in(B, 6)})
	eq(t, "the same text: nothing to ask", line(card(v, 0)), "#x, «into Fire, Water»")
	hand(7, "with Night Ferry: Cut")
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 7), "b": e.in(B, 1)})
	eq(t, "ask", card(v, 0)["changed"], true)
	// all pair text gone from the comment: written again with the next change
	e.op(map[string]any{"op": "keep", "drive": B, "n": v["n"], "side": 1})
	e.done(B)
	hand(7, "new note")
	e.op(map[string]any{"op": "set", "drive": B, "n": v["n"], "how": "cut"})
	e.done(B)
	e.has(7, "into Night Ferry: Cut; new note")
}

func TestPairRefusals(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1, "USB 2": pairLib1})
	v := e.op(map[string]any{"op": "check", "a": e.in("MIX", 1), "b": e.in("USB 2", 3)})
	eq(t, "two sticks", v["why"], "Night Ferry is on MIX and Low Tide is on USB 2. Both songs have to be on the same stick.")
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 1), "b": e.in("USB 2", 3)}, "same stick")
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 1), "b": e.in("MIX", 1)}, "different songs")
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 1), "b": e.in("MIX", 99)}, "no pairs")
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 1)}, "No song")
	e.op(map[string]any{"op": "open", "drive": "MIX", "n": 5}, "isn't there")
	e.op(map[string]any{"op": "open", "drive": "../x", "n": 5}, "No stick")
	// a file that can't be used stays as it is
	p := stickPath("MIX", pairName)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("{broken"), 0o644)
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 1), "b": e.in("MIX", 2)}, "can't be used")
	b, _ := os.ReadFile(p)
	eq(t, "not touched", string(b), "{broken")
	// read-only stick
	os.Remove(p)
	m := filepath.Join(t.TempDir(), "mounts")
	os.WriteFile(m, []byte("/dev/x "+e.root+"/MIX vfat ro 0 0\n"), 0o644)
	old := mountsFile
	mountsFile = m
	defer func() { mountsFile = old }()
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 1), "b": e.in("MIX", 2)}, "read-only")
}

func TestPairWays(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	way := func(w map[string]any, want ...string) map[string]any {
		return e.op(map[string]any{"op": "way", "drive": "MIX", "way": w}, want...)
	}
	on := func(v map[string]any) (out []string) {
		for _, w := range v["ways"].([]any) {
			if m := w.(map[string]any); m["on"] == true {
				out = append(out, m["name"].(string))
			}
		}
		return
	}
	v := e.op(map[string]any{"op": "options"})
	eq(t, "the only stick", v["drive"], "MIX")
	eq(t, "on", strings.Join(on(v), ","), "Blend,Bass swap,Cut,Fade out,Echo out,Vocal over beat")
	eq(t, "all", len(v["ways"].([]any)), 14)
	for _, w := range pairWays {
		if !iconByID[w.Icon] {
			t.Errorf("no icon %s", w.Icon)
		}
	}
	v = way(map[string]any{"id": "blend", "on": false})
	v = way(map[string]any{"id": "loop", "on": true})
	eq(t, "switched", strings.Join(on(v), ","), "Bass swap,Cut,Fade out,Echo out,Vocal over beat,Loop")
	way(map[string]any{"name": "#(", "icon": "bongos", "color": "#ff9500"}, "name first")
	way(map[string]any{"name": "cut", "icon": "bongos", "color": "#ff9500"}, "already")
	way(map[string]any{"name": "Bongo", "icon": "", "color": "#ff9500"}, "icon")
	way(map[string]any{"id": "nope", "on": true}, "isn't there")
	v = way(map[string]any{"name": "Bongo #break", "icon": "bongos", "color": "#FF9500"})
	id := v["made"].(string)
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 1), "b": e.in("MIX", 2)})
	v = e.op(map[string]any{"op": "set", "drive": "MIX", "n": 1, "how": id})
	eq(t, "own way", card(v, 0)["mine"], "into Copper Sky Original Mix: Bongo break")
	v = way(map[string]any{"id": id, "gone": true})
	if slices.Contains(on(v), "Bongo break") {
		t.Error("still offered")
	}
	v = e.op(map[string]any{"op": "open", "drive": "MIX", "n": 1})
	eq(t, "the pair keeps it", card(v, 0)["mine"], "into Copper Sky Original Mix: Bongo break")
	// another stick starts with the same options
	e.boot(e.root, e.s.dir)
	v = e.op(map[string]any{"op": "options"})
	eq(t, "still there", strings.Join(on(v), ","), "Bass swap,Cut,Fade out,Echo out,Vocal over beat,Loop")
	e.done("MIX")
	os.Remove(stickPath("MIX", pairName))
	v = e.op(map[string]any{"op": "options"})
	eq(t, "from the deck", strings.Join(on(v), ","), "Bass swap,Cut,Fade out,Echo out,Vocal over beat,Loop")
	eq(t, "no pairs", v["count"], 0.0)
}

func TestPairPlayed(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	deck := func(n, song int, on bool) map[string]any {
		return map[string]any{"deck": n, "path": e.file(B, song), "title": "x", "playing": on}
	}
	play := func(after time.Duration, decks ...map[string]any) map[string]any {
		t.Helper()
		e.clock = e.clock.Add(after)
		return e.op(map[string]any{"op": "play", "decks": decks})
	}
	marks := func(v map[string]any) string {
		out := []string{}
		for k, m := range v["marks"].(map[string]any) {
			x, _ := json.Marshal(m)
			out = append(out, strings.TrimSuffix(filepath.Base(k), ".mp3")+string(x))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	for _, p := range [][3]any{{1, 2, 1}, {1, 4, 0}, {6, 1, 1}, {2, 4, 1}, {3, 1, 2}} {
		v := e.op(map[string]any{"op": "new", "a": e.in(B, p[0].(int)), "b": e.in(B, p[1].(int))})
		e.op(map[string]any{"op": "set", "drive": B, "n": v["n"], "dir": p[2]})
	}
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "how": "bass"})
	of1 := `2[{"color":"#ff9500","deck":1,"icon":"bass"}] 3[{"deck":1}] 4[{"both":true,"deck":1}]`
	eq(t, "loaded, not playing", marks(play(0, deck(1, 1, false))), "")
	eq(t, "after song 1", marks(play(0, deck(1, 1, true))), of1)
	both := `2[{"color":"#ff9500","deck":1,"icon":"bass"}] 3[{"deck":1}] 4[{"both":true,"deck":1},{"deck":2}]`
	eq(t, "two decks at once, song 4 goes with both", marks(play(100*time.Second, deck(1, 1, true), deck(2, 2, true))), both)
	eq(t, "and a minute later", marks(play(time.Minute, deck(1, 1, true), deck(2, 2, true))), both)
	eq(t, "deck 2 stopped", marks(play(0, deck(1, 1, true), deck(2, 2, false))), of1)
	eq(t, "all stopped: the last one", marks(play(0, deck(1, 1, false), deck(2, 2, false))), of1)
	eq(t, "the same song on two decks", marks(play(0, deck(1, 1, true), deck(3, 1, true))), `2[{"color":"#ff9500","deck":1,"icon":"bass"},{"color":"#ff9500","deck":3,"icon":"bass"}] 3[{"deck":1},{"deck":3}] 4[{"both":true,"deck":1},{"both":true,"deck":3}]`)
	play(0, deck(1, 1, true), deck(2, 2, false))
	play(0, deck(1, 1, false), deck(2, 2, false))
	eq(t, "another track", marks(play(0, deck(1, 6, false), deck(2, 2, false))), "")
	last := func() string {
		out := []string{}
		for _, l := range e.op(map[string]any{"op": "page", "sel": []any{e.in(B, 5)}})["last"].([]any) {
			m := l.(map[string]any)
			out = append(out, fmt.Sprint(m["title"], m["deck"]))
		}
		return strings.Join(out, ",")
	}
	eq(t, "played", last(), "Night Ferry<nil>,Copper Sky (Original Mix)<nil>")
	play(0, deck(3, 3, true))
	play(29*time.Second, deck(3, 3, false))
	eq(t, "29 seconds is too short", last(), "Night Ferry<nil>,Copper Sky (Original Mix)<nil>")
	play(time.Minute, deck(3, 3, true))
	e.clock = e.clock.Add(time.Second)
	eq(t, "30 in all, without asking the decks", last(), "Night Ferry<nil>,Copper Sky (Original Mix)<nil>,Low Tide3")
	for _, n := range []int{4, 5, 6, 1} {
		play(0, deck(1, n, true))
		play(40*time.Second, deck(1, n, false))
	}
	eq(t, "five, a song once", last(), "Low Tide<nil>,Glass Harbour<nil>,Low Tide<nil>,Fire / Water<nil>,Night Ferry<nil>")
	e.op(map[string]any{"op": "opts", "drive": B, "opts": map[string]any{"mark": false}})
	eq(t, "marks off", marks(play(0, deck(1, 1, true))), "")
}

func TestPairPick(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	cfg := func() map[string]any { _, v := localDo(t, e.h, "GET", "/config", ""); return v }
	rev := cfg()["rev"]
	e.op(map[string]any{"op": "pick", "file": e.in("MIX", 4)})
	v := cfg()
	if v["rev"] == rev || v["pairPick"].(map[string]any)["title"] != "Glass Harbour" {
		t.Error(v["pairPick"])
	}
	eq(t, "on the other song's page", e.op(map[string]any{"op": "song", "file": e.in("MIX", 1)})["pick"].(map[string]any)["title"], "Glass Harbour")
	e.op(map[string]any{"op": "pick"})
	eq(t, "cancelled", cfg()["pairPick"], nil)
	e.op(map[string]any{"op": "pick", "file": e.in("MIX", 4)})
	e.op(map[string]any{"op": "new", "a": e.in("MIX", 4), "b": e.in("MIX", 1)})
	eq(t, "used", cfg()["pairPick"], nil)
}

// A song moved, renamed or added again is found again.
func TestPairFindSong(t *testing.T) {
	lib := &idxLibrary{byPath: map[string][]int64{}, byExact: map[string][]int64{}, info: map[int64]idxTrack{}}
	add := func(id int64, p, title, artist string, n int64) {
		lib.info[id] = idxTrack{title: title, artist: artist, relPath: p, length: n}
		lib.byExact[p] = append(lib.byExact[p], id)
		lib.byPath[strings.ToLower(p)] = append(lib.byPath[strings.ToLower(p)], id)
	}
	add(1, "a/One.mp3", "One", "A", 100)
	add(2, "a/two.mp3", "Two", "A", 100)
	add(3, "b/one.mp3", "One", "A", 100)
	add(4, "b/four.mp3", "Four", "A", 90)
	for _, c := range []struct {
		r    pairSong
		want int64
	}{
		{pairSong{ID: 1, Path: "a/One.mp3", Title: "One", Artist: "A", Len: 100}, 1}, {pairSong{ID: 1, Path: "a/one.mp3", Title: "Old name", Artist: "A"}, 1},
		{pairSong{ID: 2, Path: "elsewhere.mp3", Title: "Two", Artist: "A"}, 2}, {pairSong{ID: 2, Path: "b/four.mp3", Title: "Four", Artist: "A"}, 4},
		{pairSong{ID: 9, Path: "x/four.mp3", Title: "Four", Artist: "A", Len: 90}, 4}, {pairSong{ID: 9, Path: "x/one.mp3", Title: "One", Artist: "A", Len: 100}, 0},
		{pairSong{ID: 9, Path: "x/four.mp3", Title: "Four", Artist: "A", Len: 91}, 0}, {pairSong{ID: 9, Path: "gone.mp3"}, 0},
	} {
		if id, _, ok := pairFindSong(lib, &c.r); id != c.want || ok != (c.want != 0) {
			t.Errorf("%+v: %d %v, want %d", c.r, id, ok, c.want)
		}
	}
	eq(t, "same title", pairSameTitle(lib, "one"), 2)
	eq(t, "same title", pairSameTitle(lib, "Four"), 1)
}

// Trouble: the stick is pulled or the deck switched off at any moment, and later everything is as it should be.
func TestPairTrouble(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for round := 0; round < 12; round++ {
		e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
		B := "MIX"
		e.onPost = func(n int, drive string) error {
			if r.Intn(3) == 0 {
				return fmt.Errorf("Engine library is unavailable")
			}
			return nil
		}
		for i := 0; i < 25; i++ {
			a, b := 1+r.Intn(8), 1+r.Intn(8)
			if a == b {
				continue
			}
			v := e.op(map[string]any{"op": "new", "a": e.in(B, a), "b": e.in(B, b)})
			switch r.Intn(5) {
			case 0:
				e.op(map[string]any{"op": "remove", "drive": B, "n": v["n"]})
			case 1:
				e.op(map[string]any{"op": "set", "drive": B, "n": v["n"], "how": pairWays[r.Intn(6)].ID, "dir": r.Intn(3)})
			case 2:
				if v["undo"] == true {
					e.op(map[string]any{"op": "undo", "drive": B})
				}
			case 3:
				e.op(map[string]any{"op": "set", "drive": B, "n": v["n"], "side": 1 + r.Intn(2), "write": r.Intn(2) == 0})
			}
			switch r.Intn(4) {
			case 0:
				e.s.pairFlushAll() // may fail for some songs
			case 1: // switched off: what wasn't written in the file is lost, comments may be behind
				e.boot(e.root, e.s.dir)
			case 2:
				if err := os.Rename(e.root+"/MIX", e.root+"/.gone"); err != nil {
					t.Fatal(err)
				}
				e.s.refreshSticks(true)
				e.s.pairFlushAll()
				os.Rename(e.root+"/.gone", e.root+"/MIX")
				e.s.refreshSticks(true)
			}
		}
		e.onPost = nil
		e.s.pairMu.Lock()
		if _, err := e.s.pairStoreOf(B); err != nil {
			t.Fatal(err)
		}
		e.s.pairMu.Unlock()
		e.s.pairFlushAll()
		st := e.s.pairSt[B]
		if len(st.dirty) > 0 {
			t.Fatalf("not written: %v %s", st.dirty, st.err)
		}
		pairWant(t, e, B)
		for _, p := range slices.Clone(st.f.Pairs) {
			e.op(map[string]any{"op": "remove", "drive": B, "n": p.N})
		}
		e.done(B)
		for n, x := range pairLib1 {
			e.has(n+1, x.Comment)
		}
	}
}

// pairWant: every comment says exactly its song's pairs, and reads back as them.
func pairWant(t *testing.T, e *pairEnv, drive string) {
	t.Helper()
	st := e.s.pairSt[drive]
	f, err := pairRead(stickPath(drive, pairName))
	if err != nil || len(f.Pairs) != len(st.f.Pairs) {
		t.Fatalf("the file: %v, %d pairs, want %d", err, len(f.Pairs), len(st.f.Pairs))
	}
	for id, s := range st.f.Songs {
		var n int
		fmt.Sscanf(filepath.Base(s.Path), "%d.mp3", &n)
		c := e.comment(drive, n)
		if utf8.RuneCountInString(c) > pairMax {
			t.Errorf("too long: %q", c)
		}
		var hits []pairHit
		idxWith(st.dir(), true, func(lib *idxLibrary) { hits = st.mentions(lib, id, c) })
		got, want := []string{}, []string{}
		for _, h := range hits {
			how, _, _, _, note := st.f.readDetail(h.detail)
			if note != "" {
				t.Errorf("read as a note: %q in %q", note, c)
			}
			got = append(got, fmt.Sprint(h.rel, how))
		}
		for _, p := range st.pairsOf(id) {
			if d := p.side(id); d.write && slices.Contains(s.In, p.N) {
				want = append(want, fmt.Sprint(d.rel, p.How))
			} else if d.write && utf8.RuneCountInString(c) < 200 {
				t.Errorf("pair %d isn't in %q", p.N, c)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("song %d: %q reads as %v, want %v", id, c, got, want)
		}
	}
}

func pairSQL(t *testing.T, db, q string) {
	t.Helper()
	if out, err := exec.Command("python3", "-I", "-c", "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.execute(sys.argv[2]); c.commit()", db, q).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}
