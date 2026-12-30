package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tagDefaults() Config {
	c := defaults()
	c.Tags = ptr(true)
	return c
}

// With #tags on, ordinary words neither colour a track nor get taken out by a colour tap.
func TestTagsMatchOnlyTags(t *testing.T) {
	c := tagDefaults()
	rules := compileRules(c)
	for comment, want := range map[string]string{
		"Purple Rain edit":         "",
		"Simply Red remix":         "",
		"banger, #red":             "#ff3b30",
		"#RED":                     "#ff3b30",
		"Purple Rain edit, #green": "#34c759",
		"a#red":                    "",
		"(#red)":                   "#ff3b30",
		"# red":                    "",
		"#red+blue":                "",
		"#reddish":                 "",
	} {
		if _, got := matchRule(rules, comment); got != want {
			t.Errorf("%q: got %q, want %q", comment, got, want)
		}
	}
}

func TestTagsSetColourWord(t *testing.T) {
	c := tagDefaults()
	for _, tc := range []struct {
		in   string
		rule int
		out  string
	}{
		{"Purple Rain edit", 4, "#green, Purple Rain edit"},
		{"Simply Red remix, #blue", 4, "#green, Simply Red remix"},
		{"Blue Monday 12in, #red", -1, "Blue Monday 12in"},
		{"", 1, "#red"},
		{"#red, banger", 4, "#green, banger"},
		{"peak\n#red\nwarm", -1, "peak\nwarm"},
		{"banger, red", 1, "#red, banger, red"}, // a plain word is just text now
	} {
		got, _, err := setSetWord(c, 0, tc.in, tc.rule)
		if err != nil || got != tc.out {
			t.Errorf("setSetWord(%q, %d) = %q, %v; want %q", tc.in, tc.rule, got, err, tc.out)
		}
	}
	if _, changed, _ := setSetWord(c, 0, "x, #green", 4); changed {
		t.Error("tapping the colour it already has changed it")
	}
}

// A save that takes longer than the server's 3 s for reading a request still gets its answer to the deck.
func TestSlowSaveAnswered(t *testing.T) {
	_, h, _ := deckColourSetup(t, "")
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3500 * time.Millisecond)
		w.Write([]byte(`{"pending":true}`))
	}))
	t.Cleanup(slow.Close)
	enginexURL = slow.URL
	p := os.Getenv("TRACK_TAGS_MEDIA_ROOT") + "/USB/Music/One.mp3"
	code, out := localDo(t, h, "POST", "/deck/colour", `{"path":"`+p+`","word":"green"}`)
	if code != 200 || out["changed"] != true {
		t.Fatalf("%d %v", code, out)
	}
}

// The conversion: preview, run (through EngineX, with a log), then undo from the log.
func TestConvertRunAndUndo(t *testing.T) {
	s, h, posts := deckSetupWith(t, "", "banger, red")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	call := func(method, url, body string) map[string]any {
		t.Helper()
		code, out := localDo(t, h, method, url, body)
		if code != 200 {
			t.Fatalf("%s %s: %d %v", method, url, code, out)
		}
		return out
	}
	// The colour words written plain, with how many comments.
	v := call("GET", "/deck/convert?target=", "")
	if w := v["words"].([]any); len(w) != 1 || w[0].(map[string]any)["word"] != "red" || w[0].(map[string]any)["n"] != float64(1) {
		t.Fatalf("words: %v", v)
	}
	prev := call("GET", "/deck/convert?target=&mode=word&find=red", "")
	ex := prev["examples"].([]any)
	if prev["n"] != float64(1) || ex[0].(map[string]any)["to"] != "banger, #red" {
		t.Fatalf("preview: %v", prev)
	}
	call("POST", "/deck/convert?target=", `{"mode":"word","find":"red"}`)
	wait := func() map[string]any {
		for i := 0; i < 100; i++ {
			st := call("GET", "/deck/convert/status", "")
			if j, _ := st["job"].(map[string]any); j != nil && j["running"] == false {
				return j
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("conversion didn't finish")
		return nil
	}
	j := wait()
	if j["saved"] != float64(1) || len(*posts) != 1 || (*posts)[0]["comment"] != "banger, #red" || (*posts)[0]["genre"] != "House" {
		t.Fatalf("job %v posts %v", j, *posts)
	}
	logName := j["log"].(string)
	if last := call("GET", "/deck/convert/status", "")["last"].(map[string]any); last["what"] != "red → #red" || last["saved"] != float64(1) {
		t.Fatalf("last run: %v", last)
	}
	// EngineX queued it: the queue file shows the new comment, so the undo's check sees it.
	q := `{"trackMetadata":[{"trackId":1,"genre":"House","comment":"banger, #red","label":"Lbl"}]}`
	os.WriteFile(filepath.Join(root, "USB", "Engine Library", "Database2", pendingFileName), []byte(q), 0o644)
	time.Sleep(20 * time.Millisecond)
	call("POST", "/deck/convert/undo", `{"log":"`+logName+`"}`)
	j = wait()
	if j["saved"] != float64(1) || len(*posts) != 2 || (*posts)[1]["comment"] != "banger, red" {
		t.Fatalf("undo job %v posts %v", j, *posts)
	}
	var lg convLog
	lb, _ := os.ReadFile(filepath.Join(s.dir, logName))
	json.Unmarshal(lb, &lg)
	if len(lg.Items) != 1 || lg.Items[0].Status != "undone" {
		t.Fatalf("log after undo: %s", lb)
	}
	// Text → #tag: a phrase, capitals ignored, whole words only.
	q = `{"trackMetadata":[{"trackId":1,"genre":"House","comment":"Banger, red","label":"Lbl"}]}`
	os.WriteFile(filepath.Join(root, "USB", "Engine Library", "Database2", pendingFileName), []byte(q), 0o644)
	if v := call("GET", "/deck/convert?target=&mode=text&find=banger&make=%23liked", ""); v["n"] != float64(1) || v["examples"].([]any)[0].(map[string]any)["to"] != "#liked, red" {
		t.Fatalf("text: %v", v)
	}
	if code, _ := localDo(t, h, "GET", "/deck/convert?target=&mode=text&find=banger&make=two%20words", ""); code != 422 {
		t.Fatalf("a #tag of two words: %d", code)
	}
}

func TestPhraseTag(t *testing.T) {
	for _, c := range []struct{ in, find, tag, out string }{
		{"I like this, deep", "I like this", "liked", "#liked, deep"},
		{"warm, I like this!", "i like this", "liked", "warm, #liked!"},
		{"i like this one", "I like this", "liked", "#liked one"},
		{"I like thisone", "I like this", "liked", "I like thisone"},
		{"peak, #peak, peaks, peak+1", "peak", "peak", "#peak, #peak, peaks, peak+1"},
		{"Peak", "peak", "peak", "#peak"},
		{"ok!", "ok!", "fine", "#fine"},
	} {
		if got, _ := phraseTag(c.in, c.find, c.tag); got != c.out {
			t.Errorf("phraseTag(%q, %q) = %q, want %q", c.in, c.find, got, c.out)
		}
	}
}
