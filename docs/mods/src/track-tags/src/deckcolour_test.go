package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A drive with one track in its library, and a fake EngineX save that records what it was sent.
func deckColourSetup(t *testing.T, queue string) (s *state, h http.Handler, posts *[]map[string]any) {
	t.Helper()
	return deckSetupWith(t, queue, "banger, #red")
}

// deckSetupWith: a library of two tracks; the first has this comment, the second has none.
func deckSetupWith(t *testing.T, queue, comment string) (s *state, h http.Handler, posts *[]map[string]any) {
	t.Helper()
	idxNeedPython(t)
	idxReset()
	editScanCache.Lock()
	editScanCache.key = ""
	editScanCache.Unlock()
	root := t.TempDir()
	drive := filepath.Join(root, "USB")
	dbDir := filepath.Join(drive, "Engine Library", "Database2")
	os.MkdirAll(dbDir, 0o755)
	py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE Track (id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, title TEXT, artist TEXT, genre TEXT, comment TEXT, label TEXT)")
c.execute("INSERT INTO Track(path,title,artist,genre,comment,label) VALUES ('../Music/One.mp3','One','A','House',?,'Lbl')",(sys.argv[2],))
c.execute("INSERT INTO Track(path,title,artist,genre,comment,label) VALUES ('../Music/Two.mp3','Two','B',NULL,NULL,NULL)")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", py, filepath.Join(dbDir, "m.db"), comment).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if queue != "" {
		os.WriteFile(filepath.Join(dbDir, pendingFileName), []byte(queue), 0o644)
	}
	t.Setenv("TRACK_TAGS_MEDIA_ROOT", root)
	posts = &[]map[string]any{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		*posts = append(*posts, m)
		w.Write([]byte(`{"pending":true}`))
	}))
	t.Cleanup(fake.Close)
	old := enginexURL
	enginexURL = fake.URL
	t.Cleanup(func() { enginexURL = old })
	s = &state{dir: t.TempDir()}
	s.load()
	return s, wire(s.localMux()), posts
}

func deckColourPost(t *testing.T, h http.Handler, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest("POST", "http://127.0.0.1:21861/deck/colour", strings.NewReader(body))
	r.Host = "127.0.0.1:21861"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestDeckColourFromLibrary(t *testing.T) {
	s, h, posts := deckColourSetup(t, "")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	p := root + "/USB/Music/One.mp3"
	code, out := deckColourPost(t, h, `{"path":"`+p+`","deck":1,"word":"Green"}`)
	if code != 200 || out["comment"] != "#green, banger" || out["changed"] != true || out["pending"] != true {
		t.Fatalf("%d %v", code, out)
	}
	if len(*posts) != 1 {
		t.Fatalf("posts: %v", *posts)
	}
	got := (*posts)[0]
	if got["drive"] != "USB" || got["trackId"] != float64(1) || got["comment"] != "#green, banger" || got["genre"] != "House" || got["label"] != "Lbl" || got["trackNetworkPath"] != p {
		t.Errorf("sent %v", got)
	}
	s.mu.Lock()
	ov := s.overPath[p]
	s.mu.Unlock()
	if ov != "#green, banger" {
		t.Errorf("override %q", ov)
	}
}

func TestDeckColourFromQueue(t *testing.T) {
	// The newest queued edit is the track's current state: its comment, genre and label are used.
	q := `{"trackMetadata":[{"trackId":1,"genre":"Old","comment":"x, #blue","label":"O"},{"trackId":1,"genre":"Tech","comment":"peak, #blue","label":"LL"}]}`
	_, h, posts := deckColourSetup(t, q)
	p := os.Getenv("TRACK_TAGS_MEDIA_ROOT") + "/USB/Music/One.mp3"
	code, out := deckColourPost(t, h, `{"path":"`+p+`","word":"green"}`)
	if code != 200 || out["comment"] != "#green, peak" {
		t.Fatalf("%d %v", code, out)
	}
	got := (*posts)[0]
	if got["genre"] != "Tech" || got["label"] != "LL" {
		t.Errorf("sent %v", got)
	}
	// Clear.
	code, out = deckColourPost(t, h, `{"path":"`+p+`","word":""}`)
	if code != 200 || out["comment"] != "peak" {
		t.Fatalf("clear: %d %v", code, out)
	}
}

func TestDeckColourRefusals(t *testing.T) {
	_, h, posts := deckColourSetup(t, "")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	one := root + "/USB/Music/One.mp3"
	for _, tc := range []struct {
		body string
		code int
	}{
		{`{"path":"` + one + `","word":"mauve"}`, 422},                     // not a rule word
		{`{"path":"","word":"green"}`, 400},                                // no file
		{`{"path":"/elsewhere/x.mp3","word":"green"}`, 502},                // not on a drive
		{`{"path":"` + root + `/USB/Music/Nope.mp3","word":"green"}`, 502}, // not in the library
	} {
		if code, out := deckColourPost(t, h, tc.body); code != tc.code {
			t.Errorf("%s: %d %v", tc.body, code, out)
		}
	}
	// Already red: nothing is sent.
	if code, out := deckColourPost(t, h, `{"path":"`+one+`","word":"red"}`); code != 200 || out["changed"] != false {
		t.Errorf("same colour: %d %v", code, out)
	}
	// A track with no comment (NULL in the library) gets just the word.
	if code, out := deckColourPost(t, h, `{"path":"`+root+`/USB/Music/Two.mp3","word":"aqua"}`); code != 200 || out["comment"] != "#aqua" {
		t.Errorf("empty: %d %v", code, out)
	}
	if len(*posts) != 1 {
		t.Errorf("posts: %v", *posts)
	}
	// Other origins are refused.
	r := httptest.NewRequest("POST", "http://127.0.0.1:21861/deck/colour", strings.NewReader(`{}`))
	r.Header.Set("Origin", "http://evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("origin: %d", w.Code)
	}
}

func TestCleanChips(t *testing.T) {
	var c Config
	json.Unmarshal([]byte(`{"rules":[]}`), &c)
	cc, err := clean(c)
	if err != nil || !cc.chipsOn() || cc.ChipsAt != "bottom" {
		t.Errorf("old settings: %v %v %q", err, cc.chipsOn(), cc.ChipsAt)
	}
	json.Unmarshal([]byte(`{"rules":[],"chips":false,"chipsAt":"top"}`), &c)
	cc, _ = clean(c)
	if cc.chipsOn() || cc.ChipsAt != "top" {
		t.Errorf("%v %q", cc.chipsOn(), cc.ChipsAt)
	}
}

// 0.30.0: everything chosen in Track Info is one save, and one bad change saves nothing.
func TestDeckColourSeveralChanges(t *testing.T) {
	s, h, posts := deckSetupWith(t, "", "intro, #red, #banger")
	p := os.Getenv("TRACK_TAGS_MEDIA_ROOT") + "/USB/Music/One.mp3"
	s.mu.Lock()
	s.cfg = Config{Rules: []Rule{{Words: []string{"red"}, Color: "#ff3b30"}, {Words: []string{"blue"}, Color: "#0a84ff"}},
		Sets: []ColourSet{{}, {Kind: "icon", Rules: []Rule{{Words: []string{"banger"}, Color: "#0a84ff", Icon: "party"}, {Words: []string{"peak"}, Color: "#af52de", Icon: "rocket"}}}}}
	s.mu.Unlock()
	code, out := deckColourPost(t, h, `{"path":"`+p+`","changes":[{"set":0,"word":"blue"},{"set":1,"word":"nope","on":true}]}`)
	if code != 422 || len(*posts) != 0 {
		t.Fatalf("a bad change: %d %v %v", code, out, *posts)
	}
	code, out = deckColourPost(t, h, `{"path":"`+p+`","changes":[{"set":0,"word":"blue"},{"set":1,"word":"peak","on":true},{"set":1,"word":"banger","on":false}]}`)
	if code != 200 || len(*posts) != 1 || out["comment"] != "#blue, #peak, intro" || out["previous"] != "intro, #red, #banger" {
		t.Fatalf("%d %v %v", code, out, *posts)
	}
}
