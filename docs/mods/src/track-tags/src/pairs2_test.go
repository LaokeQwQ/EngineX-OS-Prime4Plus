package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func has(t *testing.T, what string, v any, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(js(v), w) {
			t.Errorf("%s: %s, want %s in it", what, js(v), w)
		}
	}
}

func (e *pairEnv) set(n int, kv ...any) map[string]any {
	e.t.Helper()
	m := map[string]any{"op": "set", "drive": "MIX", "n": n}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return e.op(m)
}

func (e *pairEnv) hand(n int, c string) {
	e.t.Helper()
	if code, v := localDo(e.t, e.h, "POST", "/deck/restore", fmt.Sprintf(`{"path":%q,"comment":%q,"expect":%q}`, e.file("MIX", n), c, e.comment("MIX", n))); code != 200 {
		e.t.Fatal(v)
	}
}

func TestPairDetails(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	v := e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 2)})
	has(t, "buttons 1", card(v, 0)["places"], `[{"at":"","leave":true,"song":1}]`)
	has(t, "buttons 2", card(v, 1)["places"], `[{"at":"","leave":false,"song":2}]`)
	eq(t, "length of the song", card(v, 0)["len"], 300.0)
	e.set(1, "how", "bass")
	e.set(1, "len", "16 bars")
	e.set(1, "side", 1, "at", "cue 3")
	e.set(1, "side", 2, "at", "drop 1")
	v = e.set(1, "side", 1, "note", "watch the vocal; #now (really)")
	eq(t, "1", line(card(v, 0)), "#chill, «into Copper Sky Original Mix: Bass swap, 16 bars, leave at cue 3, watch the vocal now really»")
	eq(t, "2", line(card(v, 1)), "#peak, «from Night Ferry: Bass swap, 16 bars, start at drop 1»")
	eq(t, "len", v["len"], "16 bars")
	// only in song 1: it tells both places, and has both buttons
	v = e.set(1, "side", 2, "write", false)
	eq(t, "only 1", card(v, 0)["mine"], "into Copper Sky Original Mix: Bass swap, 16 bars, leave at cue 3, start at drop 1, watch the vocal now really")
	has(t, "both buttons", card(v, 0)["places"], `[{"at":"cue 3","leave":true,"song":1},{"at":"drop 1","leave":false,"song":2}]`)
	eq(t, "none in 2", card(v, 1)["places"], nil)
	v = e.set(1, "side", 2, "write", true)
	v = e.set(1, "dir", 0)
	eq(t, "both ways has no places", card(v, 0)["mine"], "with Copper Sky Original Mix: Bass swap, 16 bars, watch the vocal now really")
	has(t, "no buttons", card(v, 0)["places"], `[]`)
	e.set(1, "dir", 1)
	// short
	e.op(map[string]any{"op": "preset", "drive": B, "preset": "short"})
	v = e.op(map[string]any{"op": "open", "drive": B, "n": 1})
	has(t, "a saved pair keeps its words", card(v, 0)["mine"], "leave at cue 3")
	v = e.set(1, "len", "4 bar loop")
	eq(t, "short 1", card(v, 0)["mine"], "into Copper Sky Original Mix: BS, 4b loop, out cue 3, watch the vocal now really")
	eq(t, "short 2", card(v, 1)["mine"], "from Night Ferry: BS, 4b loop, in drop 1")
	e.op(map[string]any{"op": "opts", "drive": B, "opts": map[string]any{"note": false, "place": "off", "len": "full"}})
	v = e.set(1, "len", "30 sec")
	eq(t, "own mix", card(v, 0)["mine"], "into Copper Sky Original Mix: BS, 30 sec")
	has(t, "still in the file", card(v, 0), `"note":"watch the vocal now really"`, `"at":"cue 3"`)
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "side": 1, "note": strings.Repeat("a", 101)}, "100 is the most")
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "side": 1, "note": "((("}, "at least one letter")
	// every detail goes empty again
	e.op(map[string]any{"op": "preset", "drive": B, "preset": "full"})
	e.set(1, "len", "")
	e.set(1, "side", 1, "at", "")
	e.set(1, "side", 2, "at", "")
	v = e.set(1, "side", 1, "note", "")
	eq(t, "empty", card(v, 0)["mine"], "into Copper Sky Original Mix: Bass swap")
	e.done(B)
	e.has(1, "#chill, into Copper Sky Original Mix: Bass swap")
}

func TestPairOwnText(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	e.op(map[string]any{"op": "new", "a": e.in(B, 3), "b": e.in(B, 2)})
	e.op(map[string]any{"op": "new", "a": e.in(B, 3), "b": e.in(B, 4)})
	v := e.set(1, "side", 1, "text", "goes great into Copper Sky, swap the bass early; #x")
	eq(t, "own text, behind the other pairs", line(card(v, 0)), "#red, into Glass Harbour; «goes great into Copper Sky, swap the bass early, x»; good intro")
	eq(t, "marked", card(v, 0)["own"], "goes great into Copper Sky, swap the bass early, x")
	eq(t, "song 2 has the usual text", card(v, 1)["mine"], "from Low Tide - Dana Wick")
	e.done(B)
	e.has(3, "#red, into Glass Harbour; goes great into Copper Sky, swap the bass early, x; good intro")
	v = e.set(1, "how", "cut")
	eq(t, "stays as typed", card(v, 0)["mine"], "goes great into Copper Sky, swap the bass early, x")
	eq(t, "2 follows", card(v, 1)["mine"], "from Low Tide - Dana Wick: Cut")
	v = e.op(map[string]any{"op": "undo", "drive": B})
	eq(t, "undo keeps the text", card(v, 0)["own"], "goes great into Copper Sky, swap the bass early, x")
	v = e.set(1, "side", 1, "text", "")
	eq(t, "back to the usual text", line(card(v, 0)), "#red, «into Copper Sky Original Mix» / Glass Harbour; good intro")
	e.done(B)
	e.has(3, "#red, into Copper Sky Original Mix / Glass Harbour; good intro")
	e.set(1, "side", 1, "text", "hello there")
	e.op(map[string]any{"op": "remove", "drive": B, "n": 1})
	e.op(map[string]any{"op": "remove", "drive": B, "n": 2})
	e.done(B)
	e.has(3, "#red, good intro")
}

func TestPairWords(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	for _, p := range [][3]int{{1, 2, 0}, {3, 4, 0}, {5, 6, 1}} {
		v := e.op(map[string]any{"op": "new", "a": e.in(B, p[0]), "b": e.in(B, p[1])})
		e.set(int(v["n"].(float64)), "dir", p[2])
	}
	e.done(B)
	word := func(m map[string]any, want ...string) map[string]any {
		t.Helper()
		m["op"], m["drive"] = "word", B
		return e.op(m, want...)
	}
	v := word(map[string]any{"key": "with", "word": "MWW"})
	has(t, "asks", v["ask"], `"new":"MWW"`, `"old":"with"`, `"total":3`, `"uses":2`)
	has(t, "nothing changed yet", v["words"], `{"full":"with","key":"with"`)
	v = word(map[string]any{"key": "with", "word": "MWW", "all": false})
	has(t, "only new", v["words"], `{"full":"MWW","key":"with"`)
	eq(t, "no question", v["ask"], nil)
	e.done(B)
	e.has(1, "#chill, with Copper Sky Original Mix")
	v = e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 7)})
	v = e.set(4, "dir", 0)
	eq(t, "new pair", line(card(v, 0)), "#chill, with Copper Sky Original Mix; «MWW 7»")
	v = word(map[string]any{"key": "with", "word": "goes w/"})
	has(t, "asks again", v["ask"], `"uses":3`)
	word(map[string]any{"key": "with", "word": "goes w/", "all": true})
	e.done(B)
	e.has(1, "#chill, goes w/ Copper Sky Original Mix / 7")
	e.has(4, "goes w/ Low Tide - Dana Wick")
	e.has(6, "from Low Tide - Kestrel Row")
	v = word(map[string]any{"key": "way:bass", "short": true, "word": "bs>"})
	has(t, "short word", v["words"], `"short":"bs\u003e"`)
	word(map[string]any{"key": "way:bass", "short": true, "word": "1234567890123"}, "12 characters")
	word(map[string]any{"key": "way:nope", "word": "x"}, "isn't there")
	word(map[string]any{"key": "into", "word": "#("}, "can't be used")
	v = word(map[string]any{"key": "with", "word": "", "all": true})
	has(t, "usual word again", v["words"], `{"full":"with","key":"with"`)
	e.done(B)
	e.has(1, "#chill, with Copper Sky Original Mix / 7")
	// the cards on the Options page
	has(t, "looks", v["looks"], `"label":"Full","on":true,"text":"into Copper Sky Original Mix: Bass swap"`, `"label":"Short","on":false,"text":"into Copper Sky Original Mix: bs`)
	if len(v["looks"].([]any)) != 2 {
		t.Error("My own is there too early")
	}
	v = e.op(map[string]any{"op": "opts", "drive": B, "opts": map[string]any{"how": "off"}})
	has(t, "My own", v["looks"], `"label":"My own","on":true,"text":"into Copper Sky Original Mix"`)
	e.op(map[string]any{"op": "preset", "drive": B, "preset": "short"})
	e.boot(e.root, e.s.dir)
	v = e.op(map[string]any{"op": "preset", "drive": B, "preset": "own"})
	has(t, "back to My own, after a restart", v["opts"], `"how":"off"`)
	// all pairs
	v = e.op(map[string]any{"op": "all", "drive": B})
	names := func() (s []string) {
		for _, p := range v["pairs"].([]any) {
			s = append(s, fmt.Sprint(p.(map[string]any)["a"], ">", p.(map[string]any)["b"]))
		}
		return
	}
	eq(t, "A to Z", strings.Join(names(), "|"), "Low Tide>Fire / Water|Low Tide>Glass Harbour|Night Ferry>7|Night Ferry>Copper Sky (Original Mix)")
	v = e.op(map[string]any{"op": "all", "drive": B, "sort": "new"})
	eq(t, "newest first", strings.Join(names(), "|"), "Night Ferry>7|Low Tide>Fire / Water|Low Tide>Glass Harbour|Night Ferry>Copper Sky (Original Mix)")
	eq(t, "count", v["count"], 4.0)
}

// Many comments to write: in parts, and all of them in the end.
func TestPairBatches(t *testing.T) {
	lib := []pairTrack{}
	for i := 0; i < 61; i++ {
		lib = append(lib, pairTrack{fmt.Sprintf("Song %d", i+1), "A", "#x", 100 + i, 0, 0})
	}
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": lib})
	for i := 2; i <= 61; i++ {
		e.op(map[string]any{"op": "new", "a": e.in("MIX", i), "b": e.in("MIX", 1)})
	}
	e.done("MIX")
	fail := e.n + 7
	e.onPost = func(n int, drive string) error {
		if n == fail {
			return fmt.Errorf("Engine library is unavailable")
		}
		return nil
	}
	e.op(map[string]any{"op": "word", "drive": "MIX", "key": "into", "word": "to", "all": true})
	st := e.s.pairSt["MIX"]
	rounds := 0
	for ; len(st.dirty) > 0 && rounds < 50; rounds++ {
		before := len(st.dirty)
		e.s.pairMu.Lock()
		_ = e.s.pairFlushSome(st, pairBatch)
		e.s.pairMu.Unlock()
		if rounds == 0 && before-len(st.dirty) > pairBatch {
			t.Error("too many at once")
		}
		if len(st.dirty) == 1 {
			break
		}
	}
	eq(t, "one couldn't be written", len(st.dirty), 1)
	if st.err == "" || rounds > 7 {
		t.Error(st.err, rounds)
	}
	e.onPost = nil
	e.done("MIX")
	for i := 2; i <= 61; i++ {
		e.has(i, "#x, to Song 1")
	}
}

var detLib = []pairTrack{
	{"Night Ferry", "Sola Reyes", "#chill, MWW Low Tide", 300, 124, 1}, {"Copper Sky (Original Mix)", "Halden", "", 301, 0, 0}, {"Low Tide", "Dana Wick", "#red", 302, 0, 0},
	{"Red Static", "Omen & Lys", "", 305, 128, 3}, {"Red Static", "Omen & Lys", "", 408, 126, 3}, {"Glass Harbour", "Mira Voss", "#deep, into Red Static: Cut, #late; warm", 303, 0, 0},
	{"Paper Moon", "Dana Wick", "mixes well with Copper Sky (Original Mix), great energy; from Mira Voss - Glass Harbour: BS, 16b, in drop 2", 304, 0, 0}, {"Far Away", "Ida", "into the night, with love, from Paris", 306, 0, 0},
	{"Blue Hour", "Reed", "from Far Away: Echo out, start at 1:12", 307, 0, 0}, {"Love", "Halden", "with Love - Somebody", 308, 0, 0},
}

func TestPairDetectNew(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": detLib})
	B := "MIX"
	v := e.op(map[string]any{"op": "detect", "drive": B})
	has(t, "counts", v, `"counts":{"new":6}`, `"songs":10`, `"pairs":0`, `"words":["from",`)
	look := func(m map[string]any) map[string]any {
		t.Helper()
		m["drive"] = B
		return e.op(m)
	}
	seen := []string{}
	for i := 0; i < 6; i++ {
		x := look(map[string]any{"op": "look", "group": "new", "item": i + 1})["look"].(map[string]any)
		seen = append(seen, fmt.Sprint(x["a"], " ", x["both"], " ", x["b"], ": ", x["sub"], " (", len(x["can"].([]any)), ") «", x["mine"], "» ", x["also"]))
	}
	slices.Sort(seen)
	want := []string{
		"Far Away false Blue Hour: Echo out, start at 1:12 (1) «from Far Away: Echo out, start at 1:12» Far Away",
		"Far Away true Love: Both ways, from Paris (1) «with love, from Paris» Love",
		"Glass Harbour false Paper Moon: Bass swap, 16 bars, start at drop 2 (1) «from Mira Voss - Glass Harbour: BS, 16b, in drop 2» Glass Harbour",
		"Glass Harbour false Red Static: Cut (2) «into Red Static: Cut» Red Static",
		"Night Ferry true Low Tide: Both ways, no way to mix chosen (1) «MWW Low Tide» Low Tide",
		"Paper Moon true Copper Sky (Original Mix): Both ways, great energy (1) «mixes well with Copper Sky (Original Mix), great energy» Copper Sky (Original Mix)",
	}
	if !slices.Equal(seen, want) {
		t.Errorf("found:\n%s\nwant\n%s", strings.Join(seen, "\n"), strings.Join(want, "\n"))
	}
	comments := func() (s string) {
		for i := range detLib {
			s += e.comment(B, i+1) + "\n"
		}
		return
	}
	was := comments()
	// Add all: what has to be chosen is left
	v = look(map[string]any{"op": "fixall", "group": "new"})
	has(t, "added", v, "5 pairs added. For 1 there is more than one song with that name", `"counts":{"new":1}`, `"undo":true`)
	e.s.pairFlushAll()
	e.has(1, "#chill, MWW Low Tide") // left as it was
	e.has(3, "#red, with Night Ferry")
	e.has(2, "with Paper Moon")                                                 // a note belongs to one song
	e.has(8, "into Blue Hour: Echo out; into the night, with love, from Paris") // what the DJ wrote stays
	e.op(map[string]any{"op": "undo", "drive": B})
	e.s.pairFlushAll()
	if got := comments(); got != was {
		t.Errorf("undo:\n%s\nwant\n%s", got, was)
	}
	eq(t, "no pairs", len(e.s.pairSt[B].f.Pairs), 0)
}

// Pairs are saved, then comments, titles and files change in every way; Detect has to say exactly what changed, and what
// the DJ chooses has to work out so that Detect finds nothing any more.
func TestPairDetectRandom(t *testing.T) {
	r := rand.New(rand.NewSource(8))
	for round := 0; round < 60; round++ {
		lib := []pairTrack{}
		for i := 0; i < 40; i++ {
			lib = append(lib, pairTrack{fmt.Sprintf("%s %s %c", []string{"Night", "Copper", "Glass", "Paper"}[i%4], []string{"Ferry (Original Mix)", "Sky", "Harbour / Two"}[i%3], 'A'+i), []string{"Halden", "Dana Wick; Kay"}[i%2], []string{"", "#peak", "good intro", "#deep, warm /* a / b */"}[r.Intn(4)], 200 + i, 0, 0})
		}
		e := pairTestEnv(t, map[string][]pairTrack{"MIX": lib})
		B := "MIX"
		if r.Intn(2) == 0 {
			e.op(map[string]any{"op": "preset", "drive": B, "preset": "short"})
		}
		want := map[string]int{}
		todo, byHand := []func(){}, map[int]bool{}
		for i := 0; i < 20; i++ {
			a, b := 2*i+1, 2*i+2
			if r.Intn(6) == 0 { // written by hand, not saved
				word := []string{"MWW", "into", "from", "mixes well with", "With:"}[r.Intn(5)]
				c := lib[a-1].Comment
				if strings.Contains(c, "/*") {
					c, byHand[a] = "#deep", true
				}
				todo = append(todo, func() { e.hand(a, strings.TrimPrefix(c+"; "+word+" "+lib[b-1].Title, "; ")) })
				want["new"]++
				continue
			}
			v := e.op(map[string]any{"op": "new", "a": e.in(B, a), "b": e.in(B, b)})
			n := int(v["n"].(float64))
			e.set(n, "how", []string{"", "bass", "cut", "echo"}[r.Intn(4)], "dir", r.Intn(3), "len", []string{"", "16 bars", "4 bar loop"}[r.Intn(3)], "side", 1, "note", []string{"", "loud"}[r.Intn(2)], "at", []string{"", "drop 2", "4:12"}[r.Intn(3)])
			if r.Intn(5) == 0 {
				e.set(n, "side", 2, "text", "my own words about it")
			}
			switch r.Intn(8) {
			case 0, 1:
				want["changed"]++
				todo = append(todo, func() {
					c := e.comment(B, a)
					s := e.s.pairSt[B].f.Songs[e.s.pairSt[B].songOf(e.file(B, a))]
					e.hand(a, strings.Replace(c, s.Text, s.Text+map[bool]string{true: ", ", false: ": "}[strings.Contains(s.Text, ": ")]+"new words", 1))
				})
			case 2:
				want["missing"]++
				byHand[a] = true
				todo = append(todo, func() { e.hand(a, "#peak") })
			case 3: // capitals and other notes: fine
				todo = append(todo, func() { e.hand(b, "#new, "+e.comment(B, b)+"") })
			}
		}
		e.done(B)
		for _, f := range todo {
			f()
		}
		counts := func(v map[string]any) map[string]int {
			m := map[string]int{}
			for k, n := range v["counts"].(map[string]any) {
				m[k] = int(n.(float64))
			}
			return m
		}
		v := e.op(map[string]any{"op": "detect", "drive": B})
		if got := counts(v); js(got) != js(want) {
			for _, x := range e.s.pairSt[B].det.items {
				t.Logf("%s %+v", x.group, x)
			}
			t.Fatalf("round %d: %v, want %v", round, got, want)
		}
		eq(t, "fine", int(v["fine"].(float64)), int(v["pairs"].(float64))-want["changed"]-want["missing"])
		for guard := 0; guard < 100 && v["counts"] != nil && len(counts(v)) > 0; guard++ {
			for _, g := range detGroups {
				if counts(v)[g] == 0 {
					continue
				}
				if r.Intn(3) == 0 && g != "changed" && g != "gone" {
					v = e.op(map[string]any{"op": "fixall", "drive": B, "group": g})
				} else {
					x := e.op(map[string]any{"op": "look", "drive": B, "group": g})["look"].(map[string]any)
					acts := map[string][]string{"new": {"add"}, "changed": {"saved", "comment"}, "missing": {"write", "without", "remove"}, "renamed": {"update"}, "gone": {"remove"}}[g]
					e.op(map[string]any{"op": "fix", "drive": B, "item": x["item"], "act": acts[r.Intn(len(acts))]})
					v = e.op(map[string]any{"op": "fixall", "drive": B, "group": "none"})
				}
				break
			}
		}
		e.s.pairFlushAll()
		v = e.op(map[string]any{"op": "detect", "drive": B})
		if got := counts(v); len(got) > 0 {
			for _, x := range e.s.pairSt[B].det.items {
				t.Logf("%s %+v", x.group, x)
			}
			t.Fatalf("round %d, afterwards: %v", round, got)
		}
		for i := range lib {
			c := e.comment(B, i+1)
			if utf8.RuneCountInString(c) > pairMax {
				t.Error("too long", c)
			}
			for _, part := range []string{"#peak", "good intro", "#deep", "warm", "/* a / b */"} {
				if strings.Contains(lib[i].Comment, part) && strings.Count(c, part) != 1 && !byHand[i+1] {
					t.Errorf("%q isn't in %q", part, c)
				}
			}
		}
	}
}

func TestPairDetectRest(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"MIX": pairLib1})
	B := "MIX"
	e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 2)})
	e.op(map[string]any{"op": "new", "a": e.in(B, 1), "b": e.in(B, 4)})
	e.set(1, "how", "bass")
	e.done(B)
	v := e.op(map[string]any{"op": "detect", "drive": B})
	has(t, "all fine", v, `"fine":2`, `"counts":{}`, `"pairs":2`, `"songs":8`)
	// renamed in Engine
	db := e.root + "/MIX/Engine Library/Database2/m.db"
	sql := func(q string) {
		t.Helper()
		pairSQL(t, db, q)
	}
	sql("UPDATE Track SET title='Glass Harbor' WHERE id=4")
	v = e.op(map[string]any{"op": "detect", "drive": B})
	has(t, "renamed", v, `"counts":{"renamed":1}`, `"fine":1`)
	v = e.op(map[string]any{"op": "look", "drive": B, "group": "renamed"})
	has(t, "names", v["look"], `"was":"Glass Harbour"`, `"now":"Glass Harbor"`, `"song":"Night Ferry"`)
	e.op(map[string]any{"op": "fix", "drive": B, "item": 1, "act": "update"})
	e.done(B)
	e.has(1, "#chill, into Copper Sky Original Mix: Bass swap / Glass Harbor")
	// changed by hand
	e.hand(1, "#chill, from Copper Sky Original Mix: Cut / Glass Harbor")
	v = e.op(map[string]any{"op": "detect", "drive": B})
	has(t, "changed", v, `"counts":{"changed":1}`, `"fine":0`)
	v = e.op(map[string]any{"op": "look", "drive": B, "group": "changed"})
	has(t, "changed: two pairs", v["look"], `"head":"Night Ferry: 2 pairs"`, `from Copper Sky (Original Mix): Cut`)
	v = e.op(map[string]any{"op": "fix", "drive": B, "item": 1, "act": "comment"})
	has(t, "back to the counts", v, `"left":0`, `"undo":true`)
	e.done(B)
	e.has(1, "#chill, from Copper Sky Original Mix: Cut / Glass Harbor")
	e.has(2, "#peak, into Night Ferry: Cut")
	has(t, "fine now", e.op(map[string]any{"op": "detect", "drive": B}), `"counts":{}`)
	// gone from the comment
	e.hand(2, "")
	v = e.op(map[string]any{"op": "detect", "drive": B})
	has(t, "missing", v, `"counts":{"missing":1}`)
	has(t, "missing, one", e.op(map[string]any{"op": "look", "drive": B, "group": "missing"}), `"head":"Copper Sky (Original Mix) into Night Ferry"`, `"sub":"Cut"`)
	e.op(map[string]any{"op": "fixall", "drive": B, "group": "missing"})
	e.done(B)
	e.has(2, "into Night Ferry: Cut")
	// gone from the stick
	sql("DELETE FROM Track WHERE id=2")
	v = e.op(map[string]any{"op": "detect", "drive": B})
	has(t, "gone", v, `"counts":{"gone":1}`, `"fine":1`)
	has(t, "gone, one", e.op(map[string]any{"op": "look", "drive": B, "group": "gone"}), `"head":"Night Ferry from Copper Sky (Original Mix)"`, `"song":"Copper Sky (Original Mix)"`)
	e.op(map[string]any{"op": "fix", "drive": B, "item": 1, "act": "remove"})
	e.done(B)
	e.has(1, "#chill, from Glass Harbor") // rewritten: the rest of the pairs in the usual words
	// the file is lost: everything comes back from the comments
	os.Remove(stickPath(B, pairName))
	v = e.op(map[string]any{"op": "detect", "drive": B})
	has(t, "found again", v, `"counts":{"new":1}`)
	e.op(map[string]any{"op": "fixall", "drive": B, "group": "new"})
	e.done(B)
	e.has(1, "#chill, from Glass Harbor")
	e.has(4, "into Night Ferry")
	has(t, "fine again", e.op(map[string]any{"op": "detect", "drive": B}), `"counts":{}`, `"fine":1`)
	v = e.op(map[string]any{"op": "open", "drive": B, "n": 1})
	eq(t, "marked in the comment", card(v, 0)["mine"], "into Night Ferry")
	v = e.set(1, "how", "echo")
	eq(t, "and it can be changed", card(v, 0)["mine"], "into Night Ferry: Echo out")
	e.done(B)
	e.has(1, "#chill, from Glass Harbor: Echo out")
}

func TestPairKeyName(t *testing.T) {
	for k, want := range map[int8]string{0: "", 1: "8B", 2: "8A", 3: "9B", 9: "12B", 10: "12A", 11: "1B", 24: "7A"} {
		eq(t, "key", pairKeyName(k), want)
	}
	eq(t, "line", pairTrackLine(idxTrack{artist: "Omen & Lys", bpm: 127.98, key: 4, length: 305}), "Omen & Lys · 128 · 9A · 5:05")
}

// 20,000 songs, a pair told in every tenth: how long Detect takes.
func BenchmarkPairDetect(b *testing.B) {
	tracks, cur := map[int64]idxTrack{}, map[int64]string{}
	for i := int64(1); i <= 20000; i++ {
		tracks[i] = idxTrack{title: fmt.Sprintf("Song %d (Extended Mix)", i), artist: "Some One; Kay", relPath: fmt.Sprint("Music/", i, ".mp3")}
		cur[i] = "#peak, good intro, long note about it; with a second part"
		if i%10 == 0 {
			cur[i] = fmt.Sprintf("#peak, into Song %d Extended Mix: Cut; warm", i-1)
		}
	}
	st := &pairStore{f: pairFile{Opts: pairOptsStd(), Ways: pairWays}}
	s := &state{}
	for b.Loop() {
		if n := len(st.detectNew(tracks, cur, nil, s)); n != 2000 {
			b.Fatal(n)
		}
	}
}
