package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// A stick in another deck holds the same song in the same folders as USB here: nothing may reach USB's copy.
func TestOtherDecksStick(t *testing.T) {
	const me, other = "11e89023-6723-40ab-bb13-fdcbee75e4ef", "99e89023-6723-40ab-bb13-fdcbee75e4ef"
	s, h, posts := deckColourSetup(t, "")
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	os.MkdirAll(root+"/USB/Music", 0o755)
	os.WriteFile(root+"/USB/Music/One.mp3", []byte("x"), 0o644)
	forget := func() { ownNet.Store("") }
	forget()
	t.Cleanup(forget)
	post := func(where, id, body string) (int, map[string]any) {
		r := httptest.NewRequest("POST", "http://127.0.0.1:21861"+where, strings.NewReader(body))
		r.Host = "127.0.0.1:21861"
		if id != "" {
			r.Header.Set("X-Track-Tags-Net", id)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	file := func(id, stick string) string { return `"path":"net://` + id + `/` + stick + `/Music/One.mp3"` }
	refused := func(why, id, f string) {
		t.Helper()
		for where, body := range map[string]string{
			"/deck/colour":  `{` + f + `,"deck":1,"word":"blue"}`,
			"/deck/restore": `{` + f + `,"deck":1,"comment":"x","expect":"banger, #red"}`,
			"/deck/pairs":   `{"op":"song","file":{` + f + `,"deck":1}}`,
		} {
			if code, out := post(where, id, body); code == 200 || !strings.Contains(strings.ToLower(out["error"].(string)), strings.ToLower(why)) {
				t.Errorf("%s %s: %d %v", where, f, code, out)
			}
		}
		if len(*posts) != 0 {
			t.Fatalf("something was saved: %v", *posts)
		}
	}
	shown := func(id, f string) map[string]any {
		_, out := post("/deck/tracks", id, `{"decks":[{"deck":1,`+f+`}]}`)
		return out["decks"].([]any)[0].(map[string]any)
	}

	// This deck's own id isn't known: refused, and still shown when the stick's name fits.
	refused("can't tell which deck", "", file(other, "USB"))
	if v := shown("", file(other, "USB%20(USB%201)")); v["known"] != true || v["file"] != nil {
		t.Errorf("unsure: %v", v)
	}
	if v := shown("", file(other, "ELSE")); v["known"] != false {
		t.Errorf("another stick's name: %v", v)
	}
	// Known: another deck's, also with a stick of the same name; an address in the URI alone counts too.
	id := "{" + strings.ToUpper(me) + "}"
	for _, stick := range []string{"USB", "USB (USB 1)", "ELSE"} {
		refused("in another deck", id, file(other, stick))
	}
	refused("in another deck", id, `"uri":"net://`+other+`/USB/Music/One.mp3"`)
	refused("in another deck", id, `"path":"`+root+`/USB/Music/One.mp3","uri":"net://`+other+`/USB/Music/One.mp3"`)
	if v := shown(id, file(other, "USB")); v["known"] != false || v["file"] != nil {
		t.Errorf("another deck's song shown as ours: %v", v)
	}
	// This deck's own loaded song still works, in any spelling of the id.
	if v := shown(id, file(me, "USB (USB 1)")); v["file"] != root+"/USB/Music/One.mp3" {
		t.Errorf("own: %v", v)
	}
	s.refreshSticks(true)
	for _, own := range []string{me, "%7B" + strings.ToUpper(me) + "%7D"} {
		n := len(*posts)
		if code, out := post("/deck/colour", id, `{`+file(own, "USB (USB 1)")+`,"deck":1,"word":"blue"}`); code != 200 || len(*posts) != n+1 && out["changed"] == true {
			t.Errorf("own %s: %d %v", own, code, out)
		}
	}
	if len(*posts) == 0 || (*posts)[0]["drive"] != "USB" {
		t.Errorf("own song not saved: %v", *posts)
	}
}
