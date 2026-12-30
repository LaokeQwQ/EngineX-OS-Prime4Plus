package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// 0.42.0: a tap on the tile in the Control Center is remembered for a clock made just after it, not for later ones.
func TestDeckOpen(t *testing.T) {
	s, h, _ := deckColourSetup(t, "")
	is := func(want bool, when string) {
		t.Helper()
		if _, o := localDo(t, h, "GET", "/deck/open", ""); o["open"] != want {
			t.Errorf("%s: %v", when, o)
		}
	}
	is(false, "never tapped")
	localDo(t, h, "POST", "/deck/open", `{"on":true}`)
	is(true, "tapped")
	localDo(t, h, "POST", "/deck/open", `{"on":false}`)
	is(false, "opened")
	localDo(t, h, "POST", "/deck/open", `{"on":true}`)
	s.mu.Lock()
	s.openAt = time.Now().Add(-6 * time.Second)
	s.mu.Unlock()
	is(false, "long ago")
	if code, _ := localDo(t, h, "POST", "/deck/open", `{}`); code != 400 {
		t.Errorf("nothing said: %d", code)
	}
}

// 0.42.0: colour focus is gone. Settings and stick files that still have one load as before, without it.
func TestOldFocusIsDropped(t *testing.T) {
	var c Config
	if err := json.Unmarshal([]byte(`{"rules":[{"words":["red"],"color":"#ff0000"}],"focus":"#ff0000","focusSet":0,"focusWord":"x","focusMore":[{"focus":"#00ff00","set":1}],"focusAny":true,"focusButton":true,"hidden":[1],"sets":[{"name":"A"},{"name":"B"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	out, err := clean(c)
	if err != nil || len(out.Rules) != 1 || len(out.Hidden) != 1 {
		t.Fatalf("%+v %v", out, err)
	}
	if b, _ := json.Marshal(out); strings.Contains(string(b), "focus") {
		t.Errorf("still there: %s", b)
	}
}
