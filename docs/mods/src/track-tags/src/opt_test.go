package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// 0.11.1: a deck that names the rev it has gets a short answer while nothing changed.
func TestConfigSameRev(t *testing.T) {
	_, h, _ := deckColourSetup(t, `{"trackMetadata":[{"trackId":1,"comment":"q, blue"}]}`)
	_, full := localDo(t, h, "GET", "/config", "")
	rev := int64(full["rev"].(float64))
	if full["config"] == nil || full["same"] != nil {
		t.Fatalf("first answer %v", full)
	}
	_, same := localDo(t, h, "GET", "/config?rev="+strconv.FormatInt(rev, 10), "")
	if same["same"] != true || same["config"] != nil || same["overrides"] != nil || same["waiting"] != float64(1) {
		t.Fatalf("same rev: %v", same)
	}
	_, other := localDo(t, h, "GET", "/config?rev="+strconv.FormatInt(rev-1, 10), "")
	if other["same"] != nil || other["config"] == nil {
		t.Fatalf("old rev: %v", other)
	}
	// A save changes the overrides: the rev moves on and the full answer comes back.
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	if code, o := deckColourPost(t, h, `{"path":"`+root+`/USB/Music/Two.mp3","word":"aqua"}`); code != 200 {
		t.Fatalf("%d %v", code, o)
	}
	_, after := localDo(t, h, "GET", "/config?rev="+strconv.FormatInt(rev, 10), "")
	if after["same"] != nil || after["config"] == nil || int64(after["rev"].(float64)) == rev {
		t.Fatalf("after save: %v", after)
	}
}

// Queue files are parsed once while they stay the same, and again once they change.
func TestPendingReadCached(t *testing.T) {
	idxReset()
	dir := t.TempDir()
	p := filepath.Join(dir, pendingFileName)
	os.WriteFile(p, []byte(`{"trackMetadata":[{"trackId":1,"comment":"a"}]}`), 0o644)
	n0 := pendingReads
	for i := 0; i < 5; i++ {
		q, ok, err := pendingRead(p)
		if !ok || err != nil || len(q.TrackMetadata) != 1 {
			t.Fatalf("%v %v %v", q, ok, err)
		}
	}
	if pendingReads-n0 != 1 {
		t.Fatalf("reads %d, want 1", pendingReads-n0)
	}
	// EngineX's way: a new file renamed over the old one.
	tmp := filepath.Join(dir, ".enginex-pending-x")
	os.WriteFile(tmp, []byte(`{"trackMetadata":[{"trackId":1,"comment":"a"},{"trackId":2,"comment":"b"}]}`), 0o644)
	os.Rename(tmp, p)
	q, _, _ := pendingRead(p)
	if len(q.TrackMetadata) != 2 {
		t.Fatalf("after rename: %v", q)
	}
	// Gone: no queue.
	os.Remove(p)
	if _, ok, _ := pendingRead(p); ok {
		t.Fatal("removed queue still read")
	}
	// The cache also expires by age.
	os.WriteFile(p, []byte(`{"trackMetadata":[]}`), 0o644)
	pendingRead(p)
	old := pendingCacheMax
	pendingCacheMax = 0
	defer func() { pendingCacheMax = old }()
	n1 := pendingReads
	pendingRead(p)
	if pendingReads-n1 != 1 {
		t.Fatal("expired entry not re-read")
	}
}

// Display lookups get the old index at once while a new one is built in the background; saves
// always get the current library.
func TestIndexRebuiltInBackground(t *testing.T) {
	idxNeedPython(t)
	idxReset()
	old := idxRebuildEvery
	idxRebuildEvery = 0
	t.Cleanup(func() { idxRebuildEvery = old })
	root := t.TempDir()
	drive := idxTestDrive(t, root, "USB", []idxTestRow{{Path: "../Music/A.mp3", Title: "A"}})
	if m := idIndexInfoMany(drive, []int64{1}); m[1].title != "A" {
		t.Fatalf("first: %v", m)
	}
	py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1]); c.execute("UPDATE Track SET title='A2' WHERE id=1"); c.execute("INSERT INTO Track(path,title) VALUES ('../Music/B.mp3','B')"); c.commit()`
	time.Sleep(10 * time.Millisecond)
	if out, err := exec.Command("python3", "-I", "-c", py, idxDBPath(drive)).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	m := idIndexInfoMany(drive, []int64{1, 2})
	if m[1].title != "A" || len(m) != 1 {
		t.Fatalf("stale answer expected at once, got %v", m)
	}
	idxWait()
	m = idIndexInfoMany(drive, []int64{1, 2})
	if m[1].title != "A2" || m[2].title != "B" {
		t.Fatalf("after background rebuild: %v", m)
	}
	// A save-side lookup is always current.
	py2 := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1]); c.execute("UPDATE Track SET comment='new' WHERE id=2"); c.commit()`
	time.Sleep(10 * time.Millisecond)
	exec.Command("python3", "-I", "-c", py2, idxDBPath(drive)).Run()
	if _, tr, err := idIndexResolve(drive, "Music/B.mp3"); err != nil || tr.comment != "new" {
		t.Fatalf("fresh resolve: %v %v", tr, err)
	}
	idxWait()
}

// EngineX's "library is busy" refusal reads as a plain message.
func TestBusyMessage(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		w.Write([]byte(`{"error":"the library is busy, try again in a moment"}`))
	}))
	defer fake.Close()
	old := enginexURL
	enginexURL = fake.URL
	defer func() { enginexURL = old }()
	_, err := postEngineX(map[string]any{"drive": "USB", "trackId": 1})
	if err == nil || err.Error() != "the stick is busy with another edit right now. Nothing was saved: try again in a moment" {
		t.Fatalf("%v", err)
	}
}

// "+" and "/" are part of a word: "red+blue" and "red/blue" are words of their own, whatever the rule order.
func TestCombinedWordsWin(t *testing.T) {
	red, blue := Rule{Words: []string{"red"}, Color: "#ff0000"}, Rule{Words: []string{"blue"}, Color: "#0000ff"}
	rb, rs := Rule{Words: []string{"red+blue"}, Color: "#800080"}, Rule{Words: []string{"red/blue"}, Color: "#008080"}
	for _, order := range [][]Rule{{red, blue, rb, rs}, {rb, rs, red, blue}, {red, rb, blue, rs}} {
		c := Config{WholeWords: true, Rules: order}
		idx := func(col string) int {
			for i, r := range c.Rules {
				if r.Color == col {
					return i
				}
			}
			return -1
		}
		rules := compileRules(c)
		for comment, want := range map[string]string{
			"banger, red+blue": "#800080", "banger, red/blue": "#008080", "banger, red": "#ff0000", "blue": "#0000ff",
			"red + blue": "#ff0000", "Red+Blue": "#800080", "bluered": "", "red+blue+green": "", "banger/red": "", "banger / red": "#ff0000",
		} {
			if _, got := matchRule(rules, comment); got != want {
				if !(comment == "red + blue" && got == "#0000ff") { // two separate words: the first rule of the two
					t.Errorf("%v: %q -> %q, want %q", order[0].Words, comment, got, want)
				}
			}
		}
		// The deck's Colour button: from each colour to each other one and back (always as #tags).
		c.Tags = ptr(true)
		rules = compileRules(c)
		comment := "banger"
		for _, col := range []string{"#800080", "#ff0000", "#008080", "#0000ff", "#800080", "#008080", "#ff0000"} {
			out, _, err := setSetWord(c, 0, comment, idx(col))
			if err != nil {
				t.Fatalf("%v: %q to %s: %v", order[0].Words, comment, col, err)
			}
			if _, got := matchRule(rules, out); got != col {
				t.Fatalf("%q shows %s, want %s", out, got, col)
			}
			comment = out
		}
	}
}

// Display lookups start at most one background rebuild per idxRebuildEvery: Engine writing m.db
// during a set doesn't mean a whole-table read from the stick every few seconds.
func TestIndexRebuildThrottled(t *testing.T) {
	idxNeedPython(t)
	idxReset()
	root := t.TempDir()
	drive := idxTestDrive(t, root, "USB", []idxTestRow{{Path: "../Music/A.mp3", Title: "A"}})
	idIndexInfoMany(drive, []int64{1})
	idxBuildsMu.Lock()
	before := idxBuilds
	idxBuildsMu.Unlock()
	py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1]); c.execute("UPDATE Track SET title='A2' WHERE id=1"); c.commit()`
	time.Sleep(10 * time.Millisecond)
	if out, err := exec.Command("python3", "-I", "-c", py, idxDBPath(drive)).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for i := 0; i < 5; i++ {
		idIndexInfoMany(drive, []int64{1})
		idxWait()
	}
	idxBuildsMu.Lock()
	after := idxBuilds
	idxBuildsMu.Unlock()
	if after != before {
		t.Fatalf("display lookups rebuilt the index %d times within a minute of the last build", after-before)
	}
	if tr, ok := idIndexTrack(drive, 1); !ok || tr.title != "A2" { // a save-side lookup is current
		t.Fatalf("save-side lookup: %v %v", tr, ok)
	}
}

// 0.28.0: the waiting edits come along only when they changed; a settings change alone leaves them out.
func TestOverridesOnlyWhenChanged(t *testing.T) {
	s, h, _ := deckColourSetup(t, `{"trackMetadata":[{"trackId":1,"comment":"q, blue"}]}`)
	_, a := localDo(t, h, "GET", "/config", "")
	if a["overrides"] == nil || a["overRev"] == nil {
		t.Fatalf("first answer: %v", a)
	}
	over := strconv.FormatInt(int64(a["overRev"].(float64)), 10)
	s.mu.Lock()
	s.rev++ // any settings change
	s.mu.Unlock()
	_, b := localDo(t, h, "GET", "/config?rev=1&over="+over, "")
	if b["config"] == nil || b["overrides"] != nil {
		t.Errorf("same edits: %v", b["overrides"])
	}
	s.mu.Lock()
	s.noteSavedLocked(DeckRow{Path: "/x/New.mp3"}, "none", "#red", "")
	s.mu.Unlock()
	_, c := localDo(t, h, "GET", "/config?rev=1&over="+over, "")
	if ov, _ := c["overrides"].(map[string]any); ov == nil || ov["byFile"].(map[string]any)["/x/new.mp3"] != "#red" {
		t.Errorf("a new edit: %v", c["overrides"])
	}
	// two minutes later it no longer counts
	s.mu.Lock()
	s.overAt["/x/New.mp3"] = time.Now().Add(-3 * time.Minute)
	s.ovUntil = time.Now()
	s.mu.Unlock()
	_, d := localDo(t, h, "GET", "/config?rev=1&over="+strconv.FormatInt(int64(c["overRev"].(float64)), 10), "")
	if ov, _ := d["overrides"].(map[string]any); ov == nil || ov["byFile"].(map[string]any)["/x/new.mp3"] != nil {
		t.Errorf("an old edit: %v", d["overrides"])
	}
}
