package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.23.1: the track list's tint and stripe and the decks' stripe, each on or off on its own. They are the
// deck's own switches: on for settings saved before, kept over a restart, never in a stick's file, and nothing else changes.
func TestRowSwitches(t *testing.T) {
	e := newStickEnv(t, "MIX")
	post := func(q, body string) map[string]any {
		t.Helper()
		code, out := localDo(t, e.lh, "POST", "/deck/edit"+q, body)
		if code != 200 {
			t.Fatalf("%s: %d %v", body, code, out)
		}
		return out
	}
	cfg := func() map[string]any { c, _ := e.deckCfg(); return c }
	is := func(when string, tint, line, deck bool) {
		t.Helper()
		c := cfg()
		if c["rowTint"] != tint || c["rowLine"] != line || c["deckStripe"] != deck {
			t.Fatalf("%s: rowTint %v rowLine %v deckStripe %v", when, c["rowTint"], c["rowLine"], c["deckStripe"])
		}
	}
	is("settings without the switches", true, true, true)
	before := cfg()
	out := post("", `{"op":"deck","switch":"rowTint","on":false}`)
	if d := out["deck"].(map[string]any); d["rowTint"] != false || d["rowLine"] != true || d["deckStripe"] != true {
		t.Fatalf("answer: %v", d)
	}
	is("tint off", false, true, true)
	post("", `{"op":"deck","switch":"rowLine","on":false}`)
	is("list stripe off too", false, false, true)
	post("", `{"op":"deck","switch":"deckStripe","on":false}`)
	is("all off", false, false, false)
	post("", `{"op":"deck","switch":"rowLine","on":true}`)
	is("only the list stripe", false, true, false)
	after := cfg()
	for _, k := range []string{"tint", "stripe", "tintSet", "pendingMarks", "chips"} {
		if before[k] != after[k] {
			t.Errorf("%s changed: %v -> %v", k, before[k], after[k])
		}
	}
	// A stick with its own colours: tapped while editing it, it stays a deck switch and isn't written to the stick.
	post("?target=MIX", `{"op":"rules","set":0,"rules":[{"words":["warmup"],"color":"#112233"}]}`)
	post("?target=MIX", `{"op":"deck","switch":"rowLine","on":false}`)
	is("tapped on the stick's page", false, false, false)
	post("?target=MIX", `{"op":"look","tint":0.3}`)
	post("?target=MIX", `{"op":"todeck"}`)
	is("after using the stick's colours on the deck", false, false, false)
	post("?target=", `{"op":"copy","to":"MIX"}`)
	is("after a copy", false, false, false)
	b, err := os.ReadFile(filepath.Join(mediaRoot(), "MIX", "Track Tags", "colours.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"rowTint", "rowLine", "deckStripe"} {
		if strings.Contains(string(b), k) {
			t.Errorf("%s written to the stick: %s", k, b)
		}
	}
	// Read back from the disk, as after a restart.
	s2 := &state{dir: e.s.dir}
	s2.load()
	if d := s2.deck; onOr(d.RowTint) || onOr(d.RowLine) || onOr(d.DeckStripe) {
		t.Fatalf("after a restart: %v %v %v", onOr(d.RowTint), onOr(d.RowLine), onOr(d.DeckStripe))
	}
}
