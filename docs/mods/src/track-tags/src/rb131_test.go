package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.13.1: a stick with an old or unrelated rekordbox export next to its Engine library. Only
// the tracks in the export are rekordbox tracks; the rest are ordinary Engine tracks.
func rb131Export(t *testing.T, root string, paths ...string) {
	t.Helper()
	rb131ExportTo(t, filepath.Join(root, "USB"), paths...)
}

func rb131ExportTo(t *testing.T, dir string, paths ...string) {
	t.Helper()
	var rows [][]byte
	for i, p := range paths {
		rows = append(rows, rbtestTrackRow(rbtestTrack{id: uint32(i + 1), colour: 2, path: p, title: "T"}))
	}
	rbtestWriteDrive(t, dir, rbtestPDB(4096, []rbtestTable{{typ: 0, rows: rows}}, nil))
	rbCacheMu.Lock()
	rbCache = map[string]*rbCacheEntry{}
	rbCacheMu.Unlock()
}

func rb131Editor(t *testing.T, s *state) func(method, url, body string) map[string]any {
	ed := s.editorMux()
	return func(method, url, body string) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		r.Host = "192.168.1.20:8093"
		r.Header.Set("X-Track-Tags", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		ed.ServeHTTP(w, r)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, url, w.Code, w.Body.String())
		}
		return out
	}
}

func TestRekordboxPerTrack(t *testing.T) {
	s, _, posts := deckColourSetup(t, "")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	rb131Export(t, root, "/Music/Two.mp3") // One is only in the Engine library
	s.cfg.RBUse = []string{"USB"}
	h := wire(s.localMux())
	one, two := root+"/USB/Music/One.mp3", root+"/USB/Music/Two.mp3"
	_, out := localDo(t, h, "POST", "/rbcolors", `{"paths":["`+one+`","`+two+`"]}`)
	rb := out["rb"].(map[string]any)
	if rb[one] != "" || !strings.HasPrefix(rb[two].(string), "#ff3b30|") {
		t.Fatalf("rb %v", rb)
	}
	if code, o := deckColourPost(t, h, `{"path":"`+two+`","word":"green"}`); code != 422 {
		t.Fatalf("export track: %d %v", code, o)
	}
	if code, o := deckColourPost(t, h, `{"path":"`+one+`","word":"green"}`); code != 200 || len(*posts) != 1 {
		t.Fatalf("Engine track beside an export: %d %v %v", code, o, *posts)
	}
	_, dt := localDo(t, h, "POST", "/deck/tracks", `{"decks":[{"deck":1,"path":"`+one+`"}]}`)
	if d := dt["decks"].([]any)[0].(map[string]any); d["rbRO"] != nil || d["rbLib"] != nil {
		t.Fatalf("deck %v", d)
	}
}

func TestConvertFindsEngineTracksBesideExport(t *testing.T) {
	s, _, _ := deckSetupWith(t, "", "banger, red")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	s.cfg.RBUse = []string{"USB"}
	s.deck.RBUse = []string{"USB"}
	h := wire(s.localMux())

	rb131Export(t, root, "/Music/Two.mp3")
	if _, out := localDo(t, h, "GET", "/deck/convert?target=&mode=word&find=red", ""); out["n"] != float64(1) {
		t.Fatalf("convert %v", out)
	}
	// One in the export too: nothing to convert (its tracks are read-only).
	rb131Export(t, root, "/Music/One.mp3", "/Music/Two.mp3")
	if _, out := localDo(t, h, "GET", "/deck/convert?target=&mode=word&find=red", ""); out["n"] != float64(0) {
		t.Fatalf("convert in export %v", out)
	}
}

// 0.13.3: a manual per-drive switch, off by default. Off: every track on the drive is an
// ordinary Engine track (no rekordbox colour, editable, convertible); on: the export's tracks are locked.
func TestRekordboxDriveSwitch(t *testing.T) {
	s, _, posts := deckColourSetup(t, "")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	rb131Export(t, root, "/Music/One.mp3", "/Music/Two.mp3")
	h := wire(s.localMux())
	one := root + "/USB/Music/One.mp3"
	call := rb131Editor(t, s)
	_, v := localDo(t, h, "GET", "/deck/edit?target=", "")
	if d := v["deck"].(map[string]any); d["rbBeta"] != false || d["rbSticks"] != nil {
		t.Fatalf("not off at first: %v", d)
	}
	// Off by default.
	_, out := localDo(t, h, "POST", "/rbcolors", `{"paths":["`+one+`"]}`)
	if rb := out["rb"].(map[string]any); rb[one] != "" {
		t.Fatalf("default: still rekordbox: %v", rb)
	}
	if code, o := deckColourPost(t, h, `{"path":"`+one+`","word":"green"}`); code != 200 || len(*posts) != 1 {
		t.Fatalf("default: %d %v", code, o)
	}
	if _, out := localDo(t, h, "GET", "/deck/convert?target=&mode=text&find=banger&make=x", ""); out["n"] != float64(1) {
		t.Fatalf("convert, switch off: %v", out)
	}
	// Switched on (the settings are cleaned on the way in).
	c := s.cfg
	c.RBUse = []string{"USB", "USB", "../x", "a/b", ""}
	b, _ := json.Marshal(c)
	v = call("POST", "http://192.168.1.20:8093/api/config", string(b))
	if u := v["config"].(map[string]any)["rbUse"].([]any); len(u) != 1 || u[0] != "USB" {
		t.Fatalf("cleaned rbUse %v", u)
	}
	_, out = localDo(t, h, "POST", "/rbcolors", `{"paths":["`+one+`"]}`)
	if rb := out["rb"].(map[string]any); !strings.HasPrefix(rb[one].(string), "#ff3b30|") {
		t.Fatalf("switch on: %v", rb)
	}
	if code, _ := deckColourPost(t, h, `{"path":"`+one+`","word":"green"}`); code != 422 {
		t.Fatalf("switch on: %d", code)
	}
}
