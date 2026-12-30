package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func rbtestColourRow(id uint16, name string) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint16(b[5:], id)
	return append(b, rbtestString(name)...)
}

// A stick with a rekordbox export: Two is red (renamed "Peak" in rekordbox), One has no colour.
func rb12Setup(t *testing.T) (s *state, root string) {
	t.Helper()
	s, _, _ = deckColourSetup(t, "")
	root = os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	data := rbtestPDB(4096, []rbtestTable{
		{typ: 0, rows: [][]byte{
			rbtestTrackRow(rbtestTrack{id: 1, colour: 0, path: "/Music/One.mp3", title: "One"}),
			rbtestTrackRow(rbtestTrack{id: 2, colour: 2, path: "/Music/Two.mp3", title: "Two"}),
		}},
		{typ: 6, rows: [][]byte{rbtestColourRow(1, "Pink"), rbtestColourRow(2, "Peak"), rbtestColourRow(3, "Orange")}},
	}, nil)
	rbtestWriteDrive(t, filepath.Join(root, "USB"), data)
	s.cfg.RBUse = []string{"USB"} // chosen on the deck: rekordbox colours
	s.deck.RBUse = []string{"USB"}
	rbCacheMu.Lock()
	rbCache = map[string]*rbCacheEntry{}
	rbCacheMu.Unlock()
	return s, root
}

func TestRbColourNames(t *testing.T) {
	_, root := rb12Setup(t)
	n := rbColourNames(filepath.Join(root, "USB"))
	if n[2] != "Peak" || n[1] != "Pink" || n[3] != "Orange" || len(n) != 3 {
		t.Fatalf("names %v", n)
	}
}

func TestRekordboxStickOnly(t *testing.T) {
	s, root := rb12Setup(t)
	h := wire(s.localMux())
	one, two := root+"/USB/Music/One.mp3", root+"/USB/Music/Two.mp3"
	other := root + "/SD/Music/X.mp3"
	_, out := localDo(t, h, "POST", "/rbcolors", `{"paths":["`+one+`","`+two+`","`+other+`"]}`)
	rb := out["rb"].(map[string]any)
	if rb[two] != "#ff3b30|Peak" || rb[one] != "-" || rb[other] != "" {
		t.Fatalf("rb %v", rb)
	}
	// Colouring from the deck is refused on a rekordbox stick, with the reason.
	code, o := deckColourPost(t, h, `{"path":"`+one+`","word":"green"}`)
	if code != 422 || o["error"] != "this stick's colours come from rekordbox. Change the colour in rekordbox and export the stick again" {
		t.Fatalf("%d %v", code, o)
	}
	// The loaded track's colour on the deck header: rekordbox only.
	_, dt := localDo(t, h, "POST", "/deck/tracks", `{"decks":[{"deck":1,"path":"`+two+`"}]}`)
	d := dt["decks"].([]any)[0].(map[string]any)
	if d["rbLib"] != true || d["rb"] != "#ff3b30" || d["rbName"] != "Peak" {
		t.Fatalf("deck %v", d)
	}
	// Settings from before 0.26.0 with "Show rekordbox track colours" off: the tags in comments.
	old := s.deck
	old.RekordboxColours = ptr(false)
	c, err := clean(old)
	if err != nil || c.rbBeta() || c.rbMode("USB") != rbTags || !*c.RekordboxColours {
		t.Fatalf("off: %v %+v", err, c)
	}
	s.mu.Lock()
	s.cfg = c
	s.mu.Unlock()
	_, out = localDo(t, h, "POST", "/rbcolors", `{"paths":["`+one+`","`+other+`"]}`)
	if rb := out["rb"].(map[string]any); rb[one] != "" || rb[other] != "" {
		t.Fatalf("off: %v", out)
	}
	_, dt = localDo(t, h, "POST", "/deck/tracks", `{"decks":[{"deck":1,"path":"`+two+`"}]}`)
	d = dt["decks"].([]any)[0].(map[string]any)
	if d["rbRO"] != nil || d["rbLib"] != nil || d["rb"] != "" {
		t.Fatalf("off deck %v", d)
	}
}

// For the desktop QML harness: CC_WRITE_PDB=<drive folder> writes the export used above there.
func TestWriteHarnessPDB(t *testing.T) {
	d := os.Getenv("CC_WRITE_PDB")
	if d == "" {
		t.Skip("set CC_WRITE_PDB")
	}
	data := rbtestPDB(4096, []rbtestTable{
		{typ: 0, rows: [][]byte{
			rbtestTrackRow(rbtestTrack{id: 1, colour: 0, path: "/Music/One.mp3", title: "One"}),
			rbtestTrackRow(rbtestTrack{id: 2, colour: 2, path: "/Music/Two.mp3", title: "Two"}),
			rbtestTrackRow(rbtestTrack{id: 3, colour: 5, path: "/Music/Three.mp3", title: "Three"}),
		}},
		{typ: 6, rows: [][]byte{rbtestColourRow(2, "Peak")}},
	}, nil)
	rbtestWriteDrive(t, d, data)
	// CC_RB_IMPORTED=1: EngineX's list of what it copied from rekordbox: Two (One and Three are Engine's own).
	if os.Getenv("CC_RB_IMPORTED") != "" {
		b := rbsTestBytes(rbsTestBody{Tracks: []*rbsTestTrack{{Key: "music/two.mp3", EngineID: 2, Rel: "Music/Two.mp3"}}})
		if err := os.WriteFile(filepath.Join(d, "Engine Library", "Database2", rbSnapshotName), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
