package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.16.0: each stick's tracks in that stick's colours, at the same time.
func TestPerDriveLooks(t *testing.T) {
	e := newStickEnv(t, "MIX", "FRIEND", "SC LIVE 4")
	_, out := localDo(t, e.lh, "GET", "/config", "")
	if out["looks"] != nil {
		t.Fatalf("no stick file: no looks expected, got %v", out["looks"])
	}
	mix := cfgJSON(func(c *Config) { c.Rules = []Rule{{Words: []string{"warmup"}, Color: "#112233"}}; c.Tint = 0.3 })
	if code, out := e.edit("POST", "/api/config?target=MIX", mix); code != 200 {
		t.Fatalf("save MIX: %d %v", code, out)
	}
	fr := cfgJSON(func(c *Config) {
		c.Rules = []Rule{{Words: []string{"peak"}, Color: "#445566"}}
		c.Sets = []ColourSet{{Name: "Energy", Opacity: 1}, {Name: "Vibe", Opacity: 0.5, Rules: []Rule{{Words: []string{"dark"}, Color: "#778899"}}}}
		c.Stripe = 9
	})
	if code, out := e.edit("POST", "/api/config?target=FRIEND", fr); code != 200 {
		t.Fatalf("save FRIEND: %d %v", code, out)
	}
	e.s.mu.Lock()
	e.s.sticksAt = e.s.sticksAt.AddDate(-1, 0, 0)
	e.s.mu.Unlock()
	_, out = localDo(t, e.lh, "GET", "/config", "")
	lk, _ := out["looks"].(map[string]any)
	if len(lk) != 3 {
		t.Fatalf("looks for the deck, MIX and FRIEND expected, got %v", out["looks"])
	}
	if !strings.HasSuffix(out["looksRoot"].(string), "/") || !strings.HasPrefix(out["looksRoot"].(string), e.root) {
		t.Fatalf("looksRoot: %v", out["looksRoot"])
	}
	if firstColour(lk["MIX"].(map[string]any)) != "#112233" || firstColour(lk["FRIEND"].(map[string]any)) != "#445566" || firstColour(lk[""].(map[string]any)) != "#ff4fd8" {
		t.Fatalf("each look its own colours: %v", lk)
	}
	if sets, _ := lk["FRIEND"].(map[string]any)["sets"].([]any); len(sets) != 2 {
		t.Fatalf("FRIEND's sets travel: %v", lk["FRIEND"])
	}
	// The settings a track's tap uses: its own stick's.
	e.s.mu.Lock()
	cases := map[string]string{
		filepath.Join(e.root, "MIX", "Music", "a.mp3"):       "#112233",
		filepath.Join(e.root, "FRIEND", "Music", "b.mp3"):    "#445566",
		filepath.Join(e.root, "SC LIVE 4", "Music", "c.mp3"): "#ff4fd8",
		"/elsewhere/d.mp3": "#ff4fd8",
	}
	for p, want := range cases {
		if got := e.s.cfgForPathLocked(p).Rules[0].Color; got != want {
			t.Errorf("%s: %s, want %s", p, got, want)
		}
	}
	if n := e.s.cfgForPathLocked(filepath.Join(e.root, "FRIEND", "x.mp3")).setCount(); n != 2 {
		t.Errorf("FRIEND's track has 2 sets, got %d", n)
	}
	e.s.mu.Unlock()

	// Changing a stick that isn't shown still reaches the deck (rev moves).
	_, before := e.deckCfg()
	fr2 := strings.Replace(fr, "#445566", "#445567", 1)
	if code, out := e.edit("POST", "/api/config?target=FRIEND", fr2); code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	_, after := e.deckCfg()
	if after == before {
		t.Fatalf("rev didn't move after another stick's look changed")
	}

	// Use FRIEND's colours on this deck: the deck's own look becomes FRIEND's, FRIEND untouched.
	fBefore, _ := os.ReadFile(stickPath("FRIEND", stickName))
	if code, out := e.edit("POST", "/api/stick/todeck", `{"drive":"FRIEND"}`); code != 200 {
		t.Fatalf("todeck: %d %v", code, out)
	}
	e.s.mu.Lock()
	if e.s.deck.Rules[0].Color != e.s.sticks["FRIEND"].look.Rules[0].Color || e.s.deck.setCount() != 2 {
		t.Errorf("deck didn't take FRIEND's look: %v", e.s.deck.Rules)
	}
	e.s.mu.Unlock()
	if fAfter, _ := os.ReadFile(stickPath("FRIEND", stickName)); string(fAfter) != string(fBefore) {
		t.Errorf("todeck changed the stick's file")
	}

	// Stop using MIX's own colours: its file becomes the backup, its tracks use the deck's look; Undo brings it back.
	if code, out := e.edit("POST", "/api/stick/remove", `{"drive":"MIX"}`); code != 200 {
		t.Fatalf("remove: %d %v", code, out)
	}
	if _, err := os.Stat(stickPath("MIX", stickName)); !os.IsNotExist(err) {
		t.Fatalf("colours.json still there after remove")
	}
	e.s.mu.Lock()
	if got := e.s.cfgForPathLocked(filepath.Join(e.root, "MIX", "a.mp3")).Rules[0].Color; got == "#112233" {
		t.Errorf("MIX's own colours still used after remove")
	}
	e.s.mu.Unlock()
	if code, out := e.edit("POST", "/api/stick/remove", `{"drive":"MIX"}`); code != 422 {
		t.Errorf("remove twice: want 422, got %d %v", code, out)
	}
	if code, out := e.edit("POST", "/api/stick/undo", `{"drive":"MIX"}`); code != 200 {
		t.Fatalf("undo after remove: %d %v", code, out)
	}
	e.s.mu.Lock()
	if got := e.s.cfgForPathLocked(filepath.Join(e.root, "MIX", "a.mp3")).Rules[0].Color; got != "#112233" {
		t.Errorf("undo didn't bring MIX's colours back: %s", got)
	}
	e.s.mu.Unlock()
}
