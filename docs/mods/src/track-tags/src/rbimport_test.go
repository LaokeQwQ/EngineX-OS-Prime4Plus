package main

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The parts of EngineX's own types (pkg/rbstate, main d653bb9) that shape the file: more fields than the mod reads.
type rbsTestTrack struct {
	Key          string
	EngineID     int64
	Rel          string
	AnalysisPath string
	Duration     float64
	Resolved     bool
	Refs         []struct {
		Kind uint8
		ID   uint32
	}
	Perf    uint8
	Written []byte
	Native  bool
}

type rbsTestList struct {
	Key      string
	EngineID int64
	Hash     string
}

type rbsTestBody struct {
	Lists  []*rbsTestList
	Tracks []*rbsTestTrack
}

func rbsTestBytes(recs ...rbsTestBody) []byte {
	var b bytes.Buffer
	b.WriteString(`RBS2 {"format":2,"rules":7,"uuid":"u","stamp":"s","layout":"l","sources":null,"tracks":2,"lists":1,"pending":{},"applied":1,"commit":3}` + "\n")
	n := 0
	e := gob.NewEncoder(&b)
	for _, r := range recs {
		n += len(r.Lists) + len(r.Tracks)
		if err := e.Encode(&r); err != nil {
			panic(err)
		}
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "E %d %08x\n", n, crc32.ChecksumIEEE(b.Bytes()))
	return b.Bytes()
}

var rbsStep int

func rbsTestWrite(t *testing.T, root, name string, b []byte) {
	t.Helper()
	p := filepath.Join(root, "USB", "Engine Library", "Database2", name)
	if b == nil {
		os.Remove(p)
		return
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	rbsStep++
	at := time.Now().Add(time.Duration(rbsStep) * time.Second) // each write its own time stamp
	os.Chtimes(p, at, at)
}

func TestImportedTracksReadOnly(t *testing.T) {
	s, h, posts := deckColourSetup(t, "")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	one, two := root+"/USB/Music/One.mp3", root+"/USB/Music/Two.mp3"
	refs := []struct {
		Kind uint8
		ID   uint32
	}{{1, 9}}
	good := rbsTestBytes(rbsTestBody{Lists: []*rbsTestList{{"L", 1, "h"}}, Tracks: []*rbsTestTrack{
		{Key: "music/one.mp3", EngineID: 1, Rel: "Music/One.mp3", AnalysisPath: "x", Refs: refs, Written: []byte{1}},
		{Key: "music/two.mp3", EngineID: 2, Rel: "Music/Two.mp3", Native: true}}})
	other := rbsTestBytes(rbsTestBody{Tracks: []*rbsTestTrack{{Key: "music/else.mp3", EngineID: 9, Rel: "Music/Else.mp3"}}})
	byID := rbsTestBytes(rbsTestBody{Tracks: []*rbsTestTrack{{Key: "music/moved.mp3", EngineID: 1, Rel: "Music/Moved.mp3"}}})
	twoRecs := rbsTestBytes(rbsTestBody{Tracks: []*rbsTestTrack{{Key: "music/two.mp3", EngineID: 2, Rel: "Music/Two.mp3"}}},
		rbsTestBody{Tracks: []*rbsTestTrack{{Key: "music/one.mp3", EngineID: 1, Rel: "Music/One.mp3"}}})
	flip := bytes.Clone(good)
	flip[len(flip)/2] ^= 1
	format3 := []byte(strings.Replace(string(good), `"format":2`, `"format":3`, 1))
	format3 = format3[:bytes.LastIndex(format3, []byte("E "))]
	format3 = fmt.Appendf(format3, "E 3 %08x\n", crc32.ChecksumIEEE(format3))
	short := good[:len(good)-30]

	for _, tc := range []struct {
		name     string
		marker   []byte
		oldState bool
		export   []string // nil: none
		one, two bool     // read-only
	}{
		{"no marker", nil, false, nil, false, false},
		{"no marker, an export beside it", nil, false, []string{"/Music/One.mp3"}, false, false},
		{"imported / native", good, false, nil, true, false},
		{"other tracks", other, false, []string{"/Music/One.mp3"}, false, false},
		{"by number", byID, false, nil, true, false},
		{"two records", twoRecs, false, nil, true, true},
		{"damaged, with export", flip, false, []string{"/Music/Two.mp3"}, false, true},
		{"damaged, no export", flip, false, nil, true, true},
		{"cut off", short, false, nil, true, true},
		{"empty", []byte{}, false, nil, true, true},
		{"newer format", format3, false, []string{"/Music/One.mp3"}, true, false},
		{"only the old state file", nil, true, []string{"/Music/One.mp3"}, true, false},
		{"old state file, no export", nil, true, nil, true, true},
		{"both files", good, true, nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rbsTestWrite(t, root, rbSnapshotName, tc.marker)
			rbsTestWrite(t, root, rbStateName, nil)
			if tc.oldState {
				rbsTestWrite(t, root, rbStateName, []byte("x"))
			}
			os.RemoveAll(filepath.Join(root, "USB", "PIONEER"))
			if tc.export != nil {
				rb131Export(t, root, tc.export...)
			}
			forget := func() { // saves made here moments ago
				s.mu.Lock()
				s.overPath, s.overAt, s.overPend = nil, nil, nil
				s.mu.Unlock()
			}
			for _, x := range []struct {
				path, prev string
				ro         bool
			}{{one, "banger, #red", tc.one}, {two, "", tc.two}} {
				*posts = nil
				code, o := deckColourPost(t, h, `{"path":"`+x.path+`","word":"green"}`)
				if x.ro != (code == 422 && len(*posts) == 0) || !x.ro && (code != 200 || len(*posts) != 1) {
					t.Errorf("%s: %d %v %v", x.path, code, o, *posts)
				}
				if x.ro && !strings.Contains(fmt.Sprint(o["error"]), "came from rekordbox") {
					t.Errorf("why: %v", o)
				}
				// Undo, and the converter's way to save.
				*posts = nil
				code, _ = localDo(t, h, "POST", "/deck/restore", `{"path":"`+x.path+`","comment":"zzz","expect":"`+x.prev+`"}`)
				if x.ro != (code == 422 && len(*posts) == 0) {
					t.Errorf("restore %s: %d %v", x.path, code, *posts)
				}
				forget()
				want := ""
				if x.ro {
					want = "~"
				}
				_, o = localDo(t, h, "POST", "/rbcolors", `{"paths":["`+x.path+`"]}`)
				if got := o["rb"].(map[string]any)[x.path]; got != want {
					t.Errorf("rbcolors %s: %v", x.path, got)
				}
				_, o = localDo(t, h, "POST", "/deck/tracks", `{"decks":[{"deck":1,"path":"`+x.path+`"}]}`)
				if d := o["decks"].([]any)[0].(map[string]any); (d["rbRO"] == true) != x.ro || d["rbLib"] != nil || d["comment"] != x.prev {
					t.Errorf("deck %s: %v", x.path, d)
				}
			}
			// The converter leaves them out; the counts of what the list shows don't.
			n := 0.0
			if !tc.one {
				n = 1
			}
			if _, o := localDo(t, h, "GET", "/deck/convert?target=&mode=text&find=banger&make=x", ""); o["n"] != n {
				t.Errorf("convert: %v", o["n"])
			}
			_, o := localDo(t, h, "GET", "/deck/edit?target=", "")
			if tags := fmt.Sprint(o["tags"]); !strings.Contains(tags, "word:red") {
				t.Errorf("tags in use: %v", tags)
			}
			// The last check before EngineX is asked, on its own.
			_, err := saveToTarget(editTarget{Drive: "USB", Rel: "Music/One.mp3", ID: 1}, DeckRow{Path: one}, "x")
			if (err == errImported) != tc.one {
				t.Errorf("saveToTarget: %v", err)
			}
			st, err := s.convSave(convItem{Drive: "USB", ID: 1, Path: "Music/One.mp3"}, "banger, #red", "y")
			if err != nil || (st != "saved") != tc.one {
				t.Errorf("convSave: %q %v", st, err)
			}
			forget()
		})
	}
}

func TestSnapshotReadOnce(t *testing.T) {
	deckColourSetup(t, "")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	dir := root + "/USB"
	rbsTestWrite(t, root, rbSnapshotName, rbsTestBytes(rbsTestBody{Tracks: []*rbsTestTrack{{Key: "a.mp3", Rel: "A.mp3"}}}))
	a := rbImportOf(dir)
	if b := rbImportOf(dir); a != b || !a.has(dir, "a.MP3", 0) || a.has(dir, "b.mp3", 0) {
		t.Fatalf("%+v", a)
	}
	rbsTestWrite(t, root, rbSnapshotName, rbsTestBytes(rbsTestBody{Tracks: []*rbsTestTrack{{Key: "b.mp3", Rel: "B.mp3"}}}))
	if !rbImportOf(dir).has(dir, "b.mp3", 0) {
		t.Fatal("a changed list isn't read again")
	}
}
