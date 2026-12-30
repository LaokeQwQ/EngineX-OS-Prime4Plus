package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A stick pulled at the wrong moment leaves a damaged colours.json: the backup is used, and no save, undo or removal
// puts the damaged file over it.
func TestDamagedStickFile(t *testing.T) {
	const good = `{"trackTags":1,"rules":[{"id":"r1","word":"#warmup","color":"#112233"}]}`
	const half = `{"trackTags":1,"rules":[{"id":"r1","wo`
	setup := func(t *testing.T, bak string) (*stickEnv, string, string) {
		e := newStickEnv(t, "MIX")
		dir := filepath.Join(e.root, "MIX", stickDir)
		os.MkdirAll(dir, 0o755)
		cur, b := filepath.Join(dir, stickName), filepath.Join(dir, stickBakName)
		os.WriteFile(cur, []byte(half), 0o644)
		if bak != "" {
			os.WriteFile(b, []byte(bak), 0o644)
		}
		e.deckCfg()
		return e, cur, b
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	bad := func(e *stickEnv) string {
		e.s.mu.Lock()
		defer e.s.mu.Unlock()
		v, _, err := e.s.deckEditViewLocked("")
		if err != nil {
			e.t.Fatal(err)
		}
		for _, x := range v["targets"].([]map[string]any) {
			if x["drive"] == "MIX" {
				w, _ := x["bad"].(string)
				return w
			}
		}
		return "no MIX"
	}

	t.Run("backup shown, save keeps it", func(t *testing.T) {
		e, cur, bak := setup(t, good)
		e.deckCfg() // a second look keeps it too
		st := e.s.sticks["MIX"]
		if !st.Has || !st.FromBak || st.Err == "" || len(st.look.Rules) != 1 {
			t.Fatalf("the backup isn't used: %+v", st)
		}
		if w := bad(e); !strings.Contains(w, "The save before that one is used") {
			t.Errorf("the page says %q", w)
		}
		e.s.mu.Lock()
		err := e.s.writeStickLocked("MIX", st.look)
		e.s.mu.Unlock()
		if err != nil || read(bak) != good || !stickUsable(cur) || bad(e) != "" {
			t.Errorf("after a save: %v, backup %s, page %q", err, read(bak), bad(e))
		}
	})
	t.Run("undo", func(t *testing.T) {
		e, cur, bak := setup(t, good)
		e.s.mu.Lock()
		err := e.s.undoStickLocked("MIX")
		e.s.mu.Unlock()
		if err != nil || read(cur) != good || read(bak) != good {
			t.Errorf("undo: %v, %s / %s", err, read(cur), read(bak))
		}
	})
	t.Run("remove", func(t *testing.T) {
		e, cur, bak := setup(t, good)
		e.s.mu.Lock()
		err := e.s.removeStickLocked("MIX")
		e.s.mu.Unlock()
		if _, serr := os.Stat(cur); err != nil || !os.IsNotExist(serr) || read(bak) != good {
			t.Errorf("remove: %v, %v, backup %s", err, serr, read(bak))
		}
	})
	t.Run("no good backup", func(t *testing.T) {
		for _, b := range []string{"", half} {
			e, _, _ := setup(t, b)
			if st := e.s.sticks["MIX"]; st.Has || st.Err == "" {
				t.Errorf("backup %q: %+v", b, st)
			}
			if w := bad(e); !strings.Contains(w, "uses this deck's settings") {
				t.Errorf("the page says %q", w)
			}
		}
	})
}
