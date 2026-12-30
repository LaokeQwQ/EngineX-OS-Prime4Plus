package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stickEnv struct {
	t    *testing.T
	s    *state
	root string
	lh   http.Handler
	eh   http.Handler
}

func newStickEnv(t *testing.T, drives ...string) *stickEnv {
	t.Helper()
	root := t.TempDir()
	for _, d := range drives {
		os.MkdirAll(filepath.Join(root, d, "Engine Library"), 0o755)
	}
	t.Setenv("TRACK_TAGS_MEDIA_ROOT", root)
	old := mountsFile
	mountsFile = filepath.Join(root, ".no-mounts")
	t.Cleanup(func() { mountsFile = old })
	s := &state{dir: t.TempDir()}
	s.load()
	return &stickEnv{t: t, s: s, root: root, lh: wire(s.localMux()), eh: s.editorMux()}
}

func (e *stickEnv) edit(method, path, body string) (int, map[string]any) {
	e.t.Helper()
	var r *http.Request
	if method == "GET" {
		r = httptest.NewRequest("GET", "http://192.168.1.5:8093"+path, nil)
	} else {
		r = httptest.NewRequest("POST", "http://192.168.1.5:8093"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Track-Tags", "1")
	}
	r.Host = "192.168.1.5:8093"
	r.AddCookie(&http.Cookie{Name: "cc_session", Value: "tok"})
	w := httptest.NewRecorder()
	e.eh.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (e *stickEnv) deckCfg() (map[string]any, float64) {
	e.t.Helper()
	e.s.mu.Lock()
	e.s.sticksAt = time.Time{} // look again now
	e.s.mu.Unlock()
	_, out := localDo(e.t, e.lh, "GET", "/config", "")
	c, _ := out["config"].(map[string]any)
	return c, out["rev"].(float64)
}

func firstColour(c map[string]any) string {
	rs, _ := c["rules"].([]any)
	if len(rs) == 0 {
		return ""
	}
	return rs[0].(map[string]any)["color"].(string)
}

func cfgJSON(f func(c *Config)) string {
	c := defaults()
	f(&c)
	b, _ := json.Marshal(c)
	return string(b)
}

func TestStickFileSaveLoadAndFallback(t *testing.T) {
	e := newStickEnv(t, "MIX", "SC LIVE 4")
	c, _ := e.deckCfg()
	if c["source"] != nil || firstColour(c) != "#ff4fd8" {
		t.Fatalf("no stick file: deck settings expected, got %v", c)
	}
	// Save colours for MIX: written to the stick, the deck's own settings unchanged.
	body := cfgJSON(func(c *Config) {
		c.Rules = []Rule{{Words: []string{"warmup"}, Color: "#112233"}}
		c.Tint = 0.3
		c.Chips = ptr(false)
	})
	code, out := e.edit("POST", "/api/config?target=MIX", body)
	if code != 200 || out["target"] != "MIX" {
		t.Fatalf("save: %d %v", code, out)
	}
	b, err := os.ReadFile(filepath.Join(e.root, "MIX", stickDir, stickName))
	if err != nil || !strings.Contains(string(b), "warmup") || !strings.Contains(string(b), `"trackTags": 1`) {
		t.Fatalf("stick file: %v %s", err, b)
	}
	if strings.Contains(string(b), "chips") {
		t.Errorf("deck buttons must not go to the stick: %s", b)
	}
	if _, err := os.Stat(filepath.Join(e.root, "MIX", stickDir, stickBakName)); err == nil {
		t.Errorf("first save: no backup expected")
	}
	e.s.mu.Lock()
	deckRule, chips := e.s.deck.Rules[0].Color, e.s.deck.chipsOn()
	e.s.mu.Unlock()
	if deckRule != "#ff4fd8" || chips {
		t.Errorf("deck's own: rule %s (want unchanged), chips %v (want off: deck setting)", deckRule, chips)
	}
	c, rev := e.deckCfg()
	if c["source"] != "MIX" || firstColour(c) != "#112233" || c["tint"] != 0.3 || c["chips"] != false {
		t.Fatalf("deck shows: %v", c)
	}
	// Second save keeps the first as the backup; undo swaps it back.
	body2 := cfgJSON(func(c *Config) { c.Rules = []Rule{{Words: []string{"peak"}, Color: "#445566"}}; c.Chips = ptr(false) })
	if code, out := e.edit("POST", "/api/config?target=MIX", body2); code != 200 {
		t.Fatalf("save 2: %d %v", code, out)
	}
	bak, _ := os.ReadFile(filepath.Join(e.root, "MIX", stickDir, stickBakName))
	if !strings.Contains(string(bak), "warmup") {
		t.Errorf("backup: %s", bak)
	}
	if c, r := e.deckCfg(); firstColour(c) != "#445566" || r <= rev {
		t.Errorf("after save 2: %v rev %v/%v", c, r, rev)
	}
	if code, out := e.edit("POST", "/api/stick/undo", `{"drive":"MIX"}`); code != 200 {
		t.Fatalf("undo: %d %v", code, out)
	}
	if c, _ := e.deckCfg(); firstColour(c) != "#112233" {
		t.Errorf("after undo: %v", c)
	}
	// Unplugged: the deck's own settings again.
	os.RemoveAll(filepath.Join(e.root, "MIX"))
	if c, _ := e.deckCfg(); c["source"] != nil || firstColour(c) != "#ff4fd8" || c["chips"] != false {
		t.Errorf("after unplug: %v", c)
	}
	// Plugged back in: loads by itself.
	os.MkdirAll(filepath.Join(e.root, "MIX", stickDir), 0o755)
	os.WriteFile(filepath.Join(e.root, "MIX", stickDir, stickName), b, 0o644)
	if c, _ := e.deckCfg(); c["source"] != "MIX" || firstColour(c) != "#112233" {
		t.Errorf("after replug: %v", c)
	}
}

func TestStickLiveTapsStayOnDeck(t *testing.T) {
	e := newStickEnv(t, "MIX")
	body := cfgJSON(func(c *Config) {
		c.Sets = []ColourSet{{Name: "Energy"}, {Name: "Genre", Rules: []Rule{{Words: []string{"house"}, Color: "#0a84ff"}}}}
	})
	if code, out := e.edit("POST", "/api/config?target=MIX", body); code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	stick := filepath.Join(e.root, "MIX", stickDir, stickName)
	before, _ := os.ReadFile(stick)
	e.deckCfg()
	if code, out := localDo(t, e.lh, "POST", "/deck/view", `{"hidden":[1]}`); code != 200 {
		t.Fatalf("view: %d %v", code, out)
	}
	if after, _ := os.ReadFile(stick); string(after) != string(before) {
		t.Errorf("a deck tap wrote the stick")
	}
	c, _ := e.deckCfg()
	if h, _ := c["hidden"].([]any); len(h) != 1 {
		t.Errorf("deck shows %v", c)
	}
	// Kept across a restart of the helper.
	s2 := &state{dir: e.s.dir}
	s2.load()
	s2.refreshSticks(true)
	if len(s2.cfg.Hidden) != 1 {
		t.Errorf("after restart: %+v", s2.cfg)
	}
	// Save as the stick's default.
	if code, out := e.edit("POST", "/api/stick/default", `{"drive":"MIX"}`); code != 200 {
		t.Fatalf("default: %d %v", code, out)
	}
	if after, _ := os.ReadFile(stick); !strings.Contains(string(after), `"hidden"`) {
		t.Errorf("default not in file: %s", after)
	}
	// A settings save keeps the deck's taps and the file's defaults.
	if code, out := e.edit("POST", "/api/config?target=MIX", body); code != 200 {
		t.Fatalf("save 2: %d %v", code, out)
	}
	if c, _ := e.deckCfg(); c["hidden"] == nil {
		t.Errorf("after save: %v", c)
	}
	// Changed elsewhere: the file's own defaults show, the deck's taps are dropped.
	l, _ := readStick("MIX")
	l.Hidden = nil
	nb, _ := json.Marshal(l)
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(stick, nb, 0o644)
	os.Chtimes(stick, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	if c, _ := e.deckCfg(); c["hidden"] != nil {
		t.Errorf("after outside change: %v", c)
	}
}

func TestStickRefusals(t *testing.T) {
	e := newStickEnv(t, "MIX", "RB")
	// Shows rekordbox colours: not written.
	rbtestWriteDrive(t, filepath.Join(e.root, "RB"), rbtestPDB(4096, []rbtestTable{{typ: 0, rows: [][]byte{
		rbtestTrackRow(rbtestTrack{id: 1, colour: 2, path: "/Music/One.mp3", title: "One"})}}}, nil))
	e.s.mu.Lock()
	e.s.deck.RBUse = []string{"RB"}
	e.s.cfg.RBUse = []string{"RB"}
	e.s.mu.Unlock()
	code, out := e.edit("POST", "/api/config?target=RB", cfgJSON(func(c *Config) { c.RBUse = []string{"RB"} }))
	if code != 422 || !strings.Contains(out["error"].(string), "shows rekordbox colours") {
		t.Errorf("rekordbox: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.root, "RB", stickDir)); err == nil {
		t.Errorf("rekordbox stick written")
	}
	// Read-only: refused, nothing kept.
	os.WriteFile(mountsFile, []byte("/dev/sda1 "+strings.ReplaceAll(filepath.Join(e.root, "MIX"), " ", `\040`)+" vfat ro,relatime 0 0\n"), 0o644)
	code, out = e.edit("POST", "/api/config?target=MIX", cfgJSON(func(c *Config) {}))
	if code != 422 || !strings.Contains(out["error"].(string), "read-only") || !strings.Contains(out["error"].(string), "nothing is kept") {
		t.Errorf("read-only: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.root, "MIX", stickDir)); err == nil {
		t.Errorf("read-only stick written")
	}
	// Not plugged in.
	if code, _ := e.edit("POST", "/api/config?target=NOPE", cfgJSON(func(c *Config) {})); code != 422 {
		t.Errorf("missing stick: %d", code)
	}
	// A broken file: deck settings, and the editor hears why.
	os.MkdirAll(filepath.Join(e.root, "MIX", stickDir), 0o755)
	os.WriteFile(filepath.Join(e.root, "MIX", stickDir, stickName), []byte("{nope"), 0o644)
	if c, _ := e.deckCfg(); c["source"] != nil {
		t.Errorf("broken file shown: %v", c)
	}
	_, out = e.edit("GET", "/api/sticks", "")
	if !strings.Contains(func() string { b, _ := json.Marshal(out); return string(b) }(), "can't be used") {
		t.Errorf("sticks: %v", out)
	}
}

func TestStickPickAndBright(t *testing.T) {
	e := newStickEnv(t, "A", "B")
	for _, d := range []string{"A", "B"} {
		col := map[string]string{"A": "#aa0000", "B": "#00bb00"}[d]
		if code, out := e.edit("POST", "/api/config?target="+d, cfgJSON(func(c *Config) { c.Rules = []Rule{{Words: []string{"x"}, Color: col}} })); code != 200 {
			t.Fatalf("%s: %d %v", d, code, out)
		}
	}
	c, _ := e.deckCfg()
	first := c["source"]
	other := map[any]string{"A": "B", "B": "A"}[first]
	if code, out := e.edit("POST", "/api/stick/pick", `{"drive":"`+other+`"}`); code != 200 {
		t.Fatalf("pick: %d %v", code, out)
	}
	if c, _ := e.deckCfg(); c["source"] != other {
		t.Errorf("picked %s, shows %v", other, c["source"])
	}
	// Brightness: on the deck, whatever stick.
	if code, out := localDo(t, e.lh, "POST", "/deck/bright", `{"bright":1.5}`); code != 200 || out["bright"] != 1.5 {
		t.Fatalf("bright: %d %v", code, out)
	}
	if c, _ := e.deckCfg(); c["bright"] != 1.5 {
		t.Errorf("bright not shown: %v", c)
	}
	if code, _ := localDo(t, e.lh, "POST", "/deck/bright", `{"bright":9}`); code != 400 {
		t.Errorf("bad bright: %d", code)
	}
	b, _ := os.ReadFile(filepath.Join(e.root, other, stickDir, stickName))
	if strings.Contains(string(b), "bright") {
		t.Errorf("brightness written to the stick")
	}
	// The editor's view of a target without a file starts from the deck's look.
	os.MkdirAll(filepath.Join(e.root, "C"), 0o755)
	e.deckCfg()
	_, out := e.edit("GET", "/api/config?target=C", "")
	if out["target"] != "C" || firstColour(out["config"].(map[string]any)) != "#ff4fd8" {
		t.Errorf("target C: %v", out)
	}
}
