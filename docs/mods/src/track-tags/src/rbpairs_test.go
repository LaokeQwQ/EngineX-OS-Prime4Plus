package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Pairs on a stick with rekordbox, for each choice of what the stick shows (0.26.0). In the export: songs 1 to 3; song 3
// was copied by EngineX, 1 and 2 are Engine's own.
func TestPairsOnRekordboxStick(t *testing.T) {
	e := pairTestEnv(t, map[string][]pairTrack{"USB": pairLib1})
	const B = "USB"
	rb131Export(t, e.root, "/Music/1.mp3", "/Music/2.mp3", "/Music/3.mp3")
	rbsTestWrite(t, e.root, rbSnapshotName, rbsTestBytes(rbsTestBody{Tracks: []*rbsTestTrack{
		{Key: "/Music/1.mp3", EngineID: 1, Native: true}, {Key: "/Music/2.mp3", EngineID: 2, Native: true}, {Key: "/Music/3.mp3", EngineID: 3}}}))
	mode := func(m string) {
		t.Helper()
		if code, v := localDo(t, e.h, "POST", "/deck/edit?target=", fmt.Sprintf(`{"op":"deck","switch":"rbMode","drive":"USB","mode":%q}`, m)); code != 200 {
			t.Fatal(code, v)
		}
	}
	if code, v := localDo(t, e.h, "POST", "/deck/edit?target=", `{"op":"deck","switch":"rbBeta","on":true}`); code != 200 {
		t.Fatal(code, v)
	}
	two := func(op string, a, b int) map[string]any {
		return map[string]any{"op": op, "a": e.in(B, a), "b": e.in(B, b)}
	}
	why := func(a, b int, want string) {
		t.Helper()
		v := e.op(two("check", a, b))
		if got := fmt.Sprint(v["why"]); v["can"] == true && want != "" || v["can"] != true && (want == "" || !strings.Contains(got, want)) {
			t.Errorf("%d and %d: %v, want %q", a, b, v, want)
		}
	}
	const colours, imported = "shows rekordbox colours", "From a rekordbox export"
	for _, m := range []string{rbTags, rbTagsRB} {
		mode(m)
		why(1, 2, "")
		why(4, 5, "")
		why(1, 3, imported)
	}
	e.op(two("new", 1, 2))
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "how": "bass"})
	e.done(B)
	c := e.comment(B, 1)
	if !strings.Contains(c, "into Copper Sky") {
		t.Fatalf("the pair in the comment: %q", c)
	}
	file, err := os.ReadFile(stickPath(B, pairName))
	if err != nil {
		t.Fatal(err)
	}
	mode(rbColour)
	why(1, 2, colours)
	why(4, 3, imported)
	why(4, 5, colours) // not in the export, but nothing is written to this stick
	e.op(two("new", 1, 4), colours)
	e.op(two("new", 4, 5), colours)
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "how": "cut"}, colours)
	e.op(map[string]any{"op": "remove", "drive": B, "n": 1}, colours)
	e.done(B)
	eq(t, "the comment stays", e.comment(B, 1), c)
	b, _ := os.ReadFile(stickPath(B, pairName))
	eq(t, "the pairs file stays", string(b), string(file))
	// the same choice, but the export can't be read: the stick shows its tags, so pairs work
	os.WriteFile(e.root+"/USB/PIONEER/rekordbox/export.pdb", []byte("damaged"), 0o644)
	why(1, 2, "")
	rb131Export(t, e.root, "/Music/1.mp3", "/Music/2.mp3", "/Music/3.mp3")
	mode(rbTagsRB)
	e.op(map[string]any{"op": "set", "drive": B, "n": 1, "how": "cut"})
	e.done(B)
	if c := e.comment(B, 1); !strings.Contains(c, "Cut") {
		t.Errorf("both: changed again: %q", c)
	}
}
