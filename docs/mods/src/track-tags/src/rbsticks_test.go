package main

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// One made-up stick: the tracks of its Engine library ("name|comment", numbered from 1), rekordbox's export ("name|colour id") and
// what EngineX says it copied.
type rbTestStick struct {
	engine   []string // nil: no library
	export   []string // nil: no export.pdb
	newer    bool     // exportLibrary.db
	broken   bool     // a damaged export.pdb
	marker   []string // names copied from rekordbox; "!name": Engine's own that rekordbox lists too. nil: no list
	commit   int64    // the library's counter; the list says 3
	oldState bool     // the list from before 5.3.0.5
}

func rbTestSticks(t *testing.T, sticks map[string]rbTestStick) (s *state, h http.Handler, posts *[]map[string]any, root string) {
	t.Helper()
	s, h, posts = deckColourSetup(t, "")
	root = os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	os.RemoveAll(filepath.Join(root, "USB"))
	for name, st := range sticks {
		dir := filepath.Join(root, name)
		db := filepath.Join(dir, "Engine Library", "Database2")
		os.MkdirAll(db, 0o755)
		if st.engine != nil {
			py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE Track (id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, title TEXT, artist TEXT, genre TEXT, comment TEXT, label TEXT)")
c.execute("CREATE TABLE Information (id INTEGER PRIMARY KEY AUTOINCREMENT, uuid TEXT, schemaVersionMajor INTEGER, schemaVersionMinor INTEGER, schemaVersionPatch INTEGER, currentPlayedIndiciator INTEGER, lastRekordBoxLibraryImportReadCounter INTEGER)")
c.execute("INSERT INTO Information VALUES (1,'u',3,0,2,5,?)",(int(sys.argv[2]),))
for a in sys.argv[3:]:
    n,cm=a.split("|")
    c.execute("INSERT INTO Track(path,title,artist,genre,comment,label) VALUES (?,?,'A','G',?,'L')",("../Music/%s.mp3"%n,n,cm))
c.commit()`
			if out, err := exec.Command("python3", append([]string{"-I", "-c", py, filepath.Join(db, "m.db"), fmt.Sprint(st.commit)}, st.engine...)...).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}
		if st.export != nil {
			rows := [][]byte{}
			for i, e := range st.export {
				n, c, _ := strings.Cut(e, "|")
				rows = append(rows, rbtestTrackRow(rbtestTrack{id: uint32(i + 1), colour: c[0] - '0', path: "/Music/" + n + ".mp3", title: n}))
			}
			b := rbtestPDB(4096, []rbtestTable{{typ: 0, rows: rows}, {typ: 6, rows: [][]byte{rbtestColourRow(2, "Peak")}}}, nil)
			if st.broken {
				b = b[:len(b)-100]
			}
			rbtestWriteDrive(t, dir, b)
		}
		if st.newer {
			os.MkdirAll(filepath.Join(dir, "PIONEER", "rekordbox"), 0o755)
			os.WriteFile(filepath.Join(dir, "PIONEER", "rekordbox", "exportLibrary.db"), []byte("encrypted"), 0o644)
		}
		if st.marker != nil {
			body := rbsTestBody{}
			for _, m := range st.marker {
				n, native := strings.CutPrefix(m, "!")
				id := int64(0)
				for i, e := range st.engine {
					if strings.HasPrefix(e, n+"|") {
						id = int64(i + 1)
					}
				}
				body.Tracks = append(body.Tracks, &rbsTestTrack{Key: "music/" + strings.ToLower(n) + ".mp3", Rel: "Music/" + n + ".mp3", EngineID: id, Native: native})
			}
			os.WriteFile(filepath.Join(db, rbSnapshotName), rbsTestBytes(body), 0o644)
		}
		if st.oldState {
			os.WriteFile(filepath.Join(db, rbStateName), []byte("x"), 0o644)
		}
	}
	rbCacheMu.Lock()
	rbCache = map[string]*rbCacheEntry{}
	rbCacheMu.Unlock()
	rbImportMu.Lock()
	rbImportCache = map[string]*rbImport{}
	rbImportMu.Unlock()
	s.refreshSticks(true)
	return s, h, posts, root
}

func rbTestSwitch(t *testing.T, h http.Handler, body string) (int, map[string]any) {
	t.Helper()
	return localDo(t, h, "POST", "/deck/edit?target=", `{"op":"deck",`+body+`}`)
}

func rbTestList(v map[string]any) map[string]string {
	out := map[string]string{}
	d, _ := v["deck"].(map[string]any)
	l, _ := d["rbSticks"].([]any)
	for _, x := range l {
		m := x.(map[string]any)
		out[m["drive"].(string)] = fmt.Sprint(m["mode"], " ", m["shows"], " ", m["colours"])
	}
	return out
}

// The kinds of sticks there are, each choice on each: what the rows, a deck and a save do.
func TestRekordboxSticks(t *testing.T) {
	// Tagged, Plain (no tag) and Bare (no tag, no colour) are in rekordbox; Own only in Engine.
	engine := []string{"Tagged|#red, x", "Plain|", "Bare|", "Own|#blue"}
	export := []string{"Tagged|5", "Plain|2", "Bare|0"}
	sticks := map[string]rbTestStick{
		"ONLY":   {engine: engine[:3], export: export, marker: []string{"Tagged", "Plain", "Bare"}, commit: 3},
		"MIXED":  {engine: engine, export: export},                                                            // Engine's own library beside an export
		"MERGED": {engine: engine, export: export, marker: []string{"!Tagged", "Plain", "Bare"}, commit: 3},   // Tagged was in Engine already
		"NATIVE": {engine: engine, export: export, marker: []string{"!Tagged", "!Plain", "!Bare"}, commit: 3}, // all of them were
		"NEWER":  {engine: engine[:3], newer: true, marker: []string{"Tagged", "Plain", "Bare"}, commit: 3},   // no colours to read
		"DAMAGE": {engine: engine[:3], export: export, broken: true, marker: []string{"Tagged", "Plain", "Bare"}, commit: 3},
		"STALE":  {engine: engine, export: export, marker: []string{"Tagged", "Plain", "Bare"}, commit: 4}, // the library changed since
		"OLD":    {engine: engine, export: export, oldState: true},
		"BLANK":  {export: export},                     // EngineX hasn't copied it (yet)
		"EMPTY":  {engine: []string{}, export: export}, // an Engine library with nothing in it
		"ENGINE": {engine: engine},
	}
	s, h, posts, root := rbTestSticks(t, sticks)
	shows := map[string]string{"ONLY": "rb true", "MIXED": "engine true", "MERGED": "merged true", "NATIVE": "engine true", "NEWER": "rb false",
		"DAMAGE": "rb false", "STALE": " true", "OLD": " true", "BLANK": " true", "EMPTY": " true"}
	ro := func(stick, track string) bool { // came from rekordbox: never written
		st := sticks[stick]
		for _, m := range st.marker {
			if m == track {
				return true
			}
		}
		return st.oldState && track != "Own"
	}
	colour := map[string]string{"Tagged": "#34c759|Green", "Plain": "#ff3b30|Peak"}

	_, v := localDo(t, h, "GET", "/deck/edit?target=", "")
	if d := v["deck"].(map[string]any); d["rbBeta"] != false || d["rbSticks"] != nil {
		t.Fatalf("off at first: %v", d)
	}
	code, v := rbTestSwitch(t, h, `"switch":"rbBeta","on":true`)
	if code != 200 {
		t.Fatalf("switch: %d %v", code, v)
	}
	got := rbTestList(v)
	for n, want := range shows {
		if got[n] != "tags "+want {
			t.Errorf("%s: %q, want %q", n, got[n], "tags "+want)
		}
	}
	if len(got) != len(shows) {
		t.Errorf("listed: %v", got)
	}

	for _, mode := range []string{rbTags, rbColour, rbTagsRB, "off"} {
		for name := range sticks {
			if mode == "off" {
				rbTestSwitch(t, h, `"switch":"rbBeta","on":false`)
				continue
			}
			code, v := rbTestSwitch(t, h, `"switch":"rbMode","drive":"`+name+`","mode":"`+mode+`"`)
			want := 200
			readable := strings.HasSuffix(shows[name], "true")
			if name == "ENGINE" || mode != rbTags && !readable {
				want = 422
			}
			if code != want {
				t.Fatalf("%s %s: %d %v", name, mode, code, v)
			}
			if m := rbTestList(v)[name]; code == 200 && !strings.HasPrefix(m, mode+" ") {
				t.Errorf("%s %s: shown as %q", name, mode, m)
			}
		}
		for name, st := range sticks {
			readable := strings.HasSuffix(shows[name], "true")
			for i, e := range st.engine {
				track, comment, _ := strings.Cut(e, "|")
				p := root + "/" + name + "/Music/" + track + ".mp3"
				inRB := readable && track != "Own"
				wantRow, locked := "", ro(name, track)
				if locked {
					wantRow = "~"
				}
				if inRB && mode == rbColour {
					wantRow, locked = "-", true
					if c := colour[track]; c != "" {
						wantRow = c
					}
				}
				if c := colour[track]; inRB && mode == rbTagsRB && c != "" {
					if wantRow == "" {
						wantRow = "+"
					}
					wantRow += c
				}
				_, o := localDo(t, h, "POST", "/rbcolors", `{"paths":["`+p+`"]}`)
				if g := o["rb"].(map[string]any)[p]; g != wantRow {
					t.Errorf("%s %s %s: row %q, want %q", mode, name, track, g, wantRow)
				}
				_, o = localDo(t, h, "POST", "/deck/tracks", `{"decks":[{"deck":1,"path":"`+p+`"}]}`)
				d := o["decks"].([]any)[0].(map[string]any)
				hex, _, _ := strings.Cut(strings.TrimLeft(wantRow, "+~-"), "|")
				if d["comment"] != comment || (d["rbRO"] == true) != locked || (d["rbLib"] == true) != (inRB && mode == rbColour) || d["rb"] != hex {
					t.Errorf("%s %s %s: deck %v", mode, name, track, d)
				}
				*posts = nil
				code, o := deckColourPost(t, h, `{"path":"`+p+`","word":"green"}`)
				if locked != (code == 422 && len(*posts) == 0) || !locked && (code != 200 || len(*posts) != 1) {
					t.Errorf("%s %s %s: save %d %v %v", mode, name, track, code, o, *posts)
				}
				if len(*posts) == 1 && ((*posts)[0]["drive"] != name || (*posts)[0]["trackId"] != float64(i+1)) {
					t.Errorf("%s %s %s: wrong track %v", mode, name, track, *posts)
				}
				s.mu.Lock() // forget the save
				s.overPath, s.overAt, s.overPend = nil, nil, nil
				s.mu.Unlock()
			}
		}
	}
	// Switched off and on again: the choices are still there.
	_, v = rbTestSwitch(t, h, `"switch":"rbBeta","on":true`)
	if m := rbTestList(v); m["MIXED"] != "both engine true" || m["DAMAGE"] != "tags rb false" {
		t.Errorf("on again: %v", m)
	}
}

// Which sticks keep a colours file: not one that shows rekordbox colours only, unless they can't be read any more.
func TestRekordboxStickColoursFile(t *testing.T) {
	export := []string{"One|2"}
	s, h, _, root := rbTestSticks(t, map[string]rbTestStick{"RB": {engine: []string{"One|#red"}, export: export}})
	can := func() bool {
		_, v := localDo(t, h, "GET", "/deck/edit?target=RB", "")
		return v["ok"] == true
	}
	for _, x := range []struct {
		mode string
		ok   bool
	}{{rbTags, true}, {rbColour, false}, {rbTagsRB, true}, {rbColour, false}} {
		rbTestSwitch(t, h, `"switch":"rbMode","drive":"RB","mode":"`+x.mode+`"`)
		if can() != x.ok {
			t.Errorf("%s: colours file %v", x.mode, !x.ok)
		}
	}
	// The export is damaged after the choice.
	p := filepath.Join(root, "RB", "PIONEER", "rekordbox", "export.pdb")
	os.WriteFile(p, []byte("damaged"), 0o644)
	_, v := localDo(t, h, "GET", "/deck/edit?target=RB", "")
	if m := rbTestList(v)["RB"]; m != "tags engine false" || !can() {
		t.Errorf("damaged: %q %v", m, can())
	}
	if code, o := deckColourPost(t, h, `{"path":"`+root+`/RB/Music/One.mp3","word":"green"}`); code != 200 {
		t.Errorf("damaged: %d %v", code, o)
	}
	// ... and gone.
	os.Remove(p)
	if !can() {
		t.Error("no export any more, still not written")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deck.rbMode("RB") != rbColour {
		t.Error("the choice is lost")
	}
}

func TestRekordboxCounts(t *testing.T) {
	_, h, _, _ := rbTestSticks(t, map[string]rbTestStick{"RB": {engine: []string{"One|#red", "Two|#red", "Own|#red"}, export: []string{"One|2", "Two|0"}}})
	for mode, want := range map[string]float64{rbTags: 3, rbColour: 1, rbTagsRB: 3} {
		_, v := rbTestSwitch(t, h, `"switch":"rbMode","drive":"RB","mode":"`+mode+`"`)
		n := 0.0
		for _, l := range v["counts"].([]any) {
			for _, c := range l.([]any) {
				n += c.(float64)
			}
		}
		if n != want {
			t.Errorf("%s: %v tracks counted, want %v", mode, n, want)
		}
		if (v["rbHere"] == true) != (mode != rbTags) {
			t.Errorf("%s: rbHere %v", mode, v["rbHere"])
		}
	}
}

// Settings of older versions, and settings no deck would save.
func TestRekordboxSettings(t *testing.T) {
	for _, tc := range []struct {
		in         string
		beta       bool
		rb, both   string
		usb, other string
	}{
		{`{}`, false, "[]", "[]", rbTags, rbTags},
		{`{"rekordboxColours":true}`, false, "[]", "[]", rbTags, rbTags},
		{`{"rekordboxColours":true,"rbUse":["USB"]}`, true, "[USB]", "[]", rbColour, rbTags},
		{`{"rbUse":["USB"]}`, true, "[USB]", "[]", rbColour, rbTags},
		{`{"rekordboxColours":false,"rbUse":["USB"]}`, false, "[]", "[]", rbTags, rbTags},
		{`{"rbBeta":false,"rbUse":["USB"],"rbBoth":["SD"]}`, false, "[USB]", "[SD]", rbTags, rbTags},
		{`{"rbBeta":true,"rbBoth":["SD","USB","SD","","../x","a/b"],"rbUse":["USB","USB"]}`, true, "[USB]", "[SD]", rbColour, rbTagsRB},
		{`{"rbBeta":true}`, true, "[]", "[]", rbTags, rbTags},
	} {
		s := &state{dir: t.TempDir()}
		full := strings.Replace(tc.in, "{", `{"wholeWords":true,"tint":0.16,"stripe":6,"rules":[{"words":["red"],"color":"#ff3b30"}],`, 1)
		full = strings.Replace(full, ",}", "}", 1)
		os.WriteFile(filepath.Join(s.dir, "config.json"), []byte(full), 0o644)
		for i := 0; i < 2; i++ { // the second time as this version saved it
			s.load()
			c := s.deck
			if c.rbBeta() != tc.beta || fmt.Sprint(c.RBUse) != tc.rb || fmt.Sprint(c.RBBoth) != tc.both || c.rbMode("USB") != tc.usb || c.rbMode("SD") != tc.other || len(c.Rules) != 1 {
				t.Errorf("%s (%d): %v %v %v", tc.in, i, c.rbBeta(), c.RBUse, c.RBBoth)
			}
			if err := writeJSON(filepath.Join(s.dir, "config.json"), c); err != nil {
				t.Fatal(err)
			}
		}
	}
	// More sticks than are remembered: the newest choice always counts.
	c := defaults()
	c.RBBeta = ptr(true)
	for i := 0; i < 40; i++ {
		d := fmt.Sprintf("S%d", i)
		c.setRBMode(d, []string{rbColour, rbTagsRB}[i/20])
		var err error
		if c, err = clean(c); err != nil || c.rbMode(d) != []string{rbColour, rbTagsRB}[i/20] {
			t.Fatalf("%s: %v %v %v", d, err, c.RBUse, c.RBBoth)
		}
	}
	if len(c.RBUse) != rbMaxSave || len(c.RBBoth) != rbMaxSave || c.RBUse[0] != "S4" {
		t.Errorf("kept: %v %v", c.RBUse, c.RBBoth)
	}
	c.setRBMode("S39", rbColour)
	if c.rbMode("S39") != rbColour || strings.Contains(fmt.Sprint(c.RBBoth), "S39") {
		t.Errorf("moved: %v %v", c.RBUse, c.RBBoth)
	}
}

// EngineX's list with a header this version doesn't fully know still locks what it lists.
func TestSnapshotWithoutCounter(t *testing.T) {
	_, h, _, root := rbTestSticks(t, map[string]rbTestStick{"RB": {engine: []string{"One|"}, export: []string{"One|2"}, marker: []string{"One"}, commit: 3}})
	p := filepath.Join(root, "RB", "Engine Library", "Database2", rbSnapshotName)
	b, _ := os.ReadFile(p)
	b = bytes.Replace(b, []byte(`,"commit":3`), nil, 1)
	b = b[:bytes.LastIndex(b, []byte("E "))]
	b = fmt.Appendf(b, "E 1 %08x\n", crc32.ChecksumIEEE(b))
	os.WriteFile(p, b, 0o644)
	_, v := rbTestSwitch(t, h, `"switch":"rbBeta","on":true`)
	if m := rbTestList(v)["RB"]; m != "tags  true" {
		t.Errorf("shows %q", m)
	}
	if code, _ := deckColourPost(t, h, `{"path":"`+root+`/RB/Music/One.mp3","word":"green"}`); code != 422 {
		t.Error("an imported track was saved")
	}
}

// A stick exported again, or copied by EngineX while it is in: the deck hears of it and asks for its rows again.
func TestRekordboxStamp(t *testing.T) {
	s, h, _, root := rbTestSticks(t, map[string]rbTestStick{"RB": {engine: []string{"One|"}, export: []string{"One|2"}}, "PLAIN": {engine: []string{"One|"}}})
	look := func() (string, float64) {
		s.refreshSticks(true)
		_, v := localDo(t, h, "GET", "/config", "")
		return v["rbStamp"].(string), v["rev"].(float64)
	}
	st, rev := look()
	if !strings.HasPrefix(st, "RB|0 ") || strings.Contains(st, "PLAIN") {
		t.Fatalf("stamp %q", st)
	}
	if st2, rev2 := look(); st2 != st || rev2 != rev {
		t.Fatal("changed by itself")
	}
	for i, do := range []func(){
		func() { rb131ExportTo(t, root+"/RB", "/Music/One.mp3", "/Music/Two.mp3", "/Music/Three.mp3") },
		func() {
			os.WriteFile(filepath.Join(root, "RB", "Engine Library", "Database2", rbSnapshotName), rbsTestBytes(rbsTestBody{}), 0o644)
		},
		func() { os.RemoveAll(filepath.Join(root, "RB")) },
	} {
		do()
		st2, rev2 := look()
		if st2 == st || rev2 <= rev {
			t.Errorf("step %d: %q %v", i, st2, rev2)
		}
		st, rev = st2, rev2
	}
	if st != "" {
		t.Errorf("gone: %q", st)
	}
}
