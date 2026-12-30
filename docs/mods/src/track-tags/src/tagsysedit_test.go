package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// A group's tag system on the deck: the question (GET /deck/sys), the switch, its Undo, the usual symbol, the tags in use.
func TestDeckTagSystems(t *testing.T) {
	const cm = "#red, @club, [peak] banger /* Warm up / Vocal */"
	s, h, posts := deckSetupWith(t, "", cm)
	get := func(url string) map[string]any {
		t.Helper()
		code, o := localDo(t, h, "GET", url, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", url, code, o)
		}
		return o
	}
	edit := func(want int, body string) map[string]any {
		t.Helper()
		code, o := localDo(t, h, "POST", "/deck/edit?target=", body)
		if code != want {
			t.Fatalf("%s: %d %v", body, code, o)
		}
		return o
	}
	setOf := func(v map[string]any, k int) map[string]any { return v["sets"].([]any)[k].(map[string]any) }

	v := get("/deck/edit?target=")
	if u := fmt.Sprint(v["inUse"]); !strings.Contains(u, "word:@club") || !strings.Contains(u, "word:[peak]") || !strings.Contains(u, "word:Warm up") {
		t.Fatalf("in use %v", u)
	}
	if u := fmt.Sprint(v["tags"]); strings.Contains(u, "club") {
		t.Fatalf("tags %v", u)
	}
	edit(200, `{"op":"rules","set":0,"rules":[{"words":["red","@club"],"color":"#ff0000"},{"words":["@red"],"color":"#00ff00"}]}`)
	edit(422, `{"op":"rules","set":0,"rules":[{"words":["[peak]"],"color":"#ff0000"}]}`)

	q := get("/deck/sys?target=&set=0&sys=bracket")
	if fmt.Sprint(q["dropped"]) != "[@red]" || q["had"] != 1.0 || q["has"] != 0.0 || q["lose"] != 1.0 {
		t.Fatalf("question %v", q)
	}
	if p := fmt.Sprint(q["pairs"]); !strings.Contains(p, "from:#red to:[red]") || !strings.Contains(p, "from:@club to:[club]") {
		t.Fatalf("pairs %v", p)
	}
	if v := get("/deck/edit?target="); fmt.Sprint(v["rules"]) == "" || len(v["rules"].([]any)) != 2 {
		t.Fatalf("the question changed something: %v", v["rules"])
	}
	v = edit(200, `{"op":"sys","set":0,"sys":"bracket"}`)
	if setOf(v, 0)["sys"] != "bracket" || !strings.Contains(fmt.Sprint(v["rules"]), "[red] [club]") || len(v["rules"].([]any)) != 1 {
		t.Fatalf("switched %v %v", v["sets"], v["rules"])
	}
	prev, _ := jsonOf(v["prev"])
	edit(422, `{"op":"rules","set":0,"rules":[{"words":["@peak"],"color":"#ff0000"}]}`)
	if v = edit(200, `{"op":"sym","set":0,"sym":"("}`); setOf(v, 0)["sym"] != "(" {
		t.Fatalf("sym %v", v["sets"])
	}
	edit(422, `{"op":"sym","set":0,"sym":"@"}`)
	// A second group: the first keeps its system.
	if v = edit(200, `{"op":"addSet"}`); setOf(v, 0)["sys"] != "bracket" || setOf(v, 0)["sym"] != "(" || setOf(v, 1)["sys"] != nil {
		t.Fatalf("addSet %v", v["sets"])
	}
	edit(200, `{"op":"rules","set":1,"rules":[{"words":["Warm up"],"color":"#0000ff"}]}`)
	v = edit(200, `{"op":"sys","set":1,"sys":"mytag"}`)
	if c := fmt.Sprint(v["counts"]); setOf(v, 1)["sys"] != "mytag" || !strings.HasSuffix(c, "[1]]") {
		t.Fatalf("mytag %v %v", v["sets"], c)
	}
	// My Tags are never written; the answer says why.
	one := os.Getenv("TRACK_TAGS_MEDIA_ROOT") + "/USB/Music/One.mp3"
	if code, o := deckColourPost(t, h, `{"path":"`+one+`","word":"Warm up","set":1}`); code != 422 || !strings.Contains(fmt.Sprint(o["error"]), "read-only") || len(*posts) != 0 {
		t.Fatalf("mytag tap %d %v", code, o)
	}
	// Undo of the switch.
	v = edit(200, `{"op":"restore","restore":`+prev+`}`)
	if len(v["rules"].([]any)) != 2 || !strings.Contains(fmt.Sprint(v["rules"]), "@club") {
		t.Fatalf("undo %v %v", v["sets"], v["rules"])
	}
	if code, _ := localDo(t, h, "GET", "/deck/sys?target=&set=7&sys=bracket", ""); code != 422 {
		t.Fatalf("no such group: %d", code)
	}
	if code, _ := localDo(t, h, "GET", "/deck/sys?target=&set=0&sys=x", ""); code != 422 {
		t.Fatalf("no such system: %d", code)
	}
	// Tapping writes the group's own way, the rest stays.
	s.mu.Lock()
	n := s.cfg.setCount()
	s.mu.Unlock()
	if code, o := deckColourPost(t, h, `{"path":"`+one+`","word":"@red","set":0}`); n != 1 || code != 200 || o["comment"] != "@red, [peak] banger /* Warm up / Vocal */" {
		t.Fatalf("tap: %d %v", code, o)
	}
}

// The word list and the change of the tag converter leave the other systems alone.
func TestConverterTagSystems(t *testing.T) {
	s, h, _ := deckSetupWith(t, "", "peak, @peak, (peak) deep /* peak / Deep */")
	c := s.cfg
	c.Rules = []Rule{{Words: []string{"peak"}, Color: "#ff0000"}, {Words: []string{"@deep"}, Color: "#00ff00"}}
	c.Sets = []ColourSet{{Name: "A", Opacity: 1}, {Name: "B", Opacity: 1, Sys: "mytag", Rules: []Rule{{Words: []string{"Deep"}, Color: "#0000ff"}}}}
	s.cfg, s.deck = c, c
	_, o := localDo(t, h, "GET", "/deck/convert?target=&mode=word&find=peak", "")
	if w := fmt.Sprint(o["words"]); strings.Contains(w, "deep") || !strings.Contains(w, "peak") {
		t.Fatalf("words %v", w)
	}
	if ex := fmt.Sprint(o["examples"]); !strings.Contains(ex, "to:#peak, @peak, (#peak) deep /* peak / Deep */") {
		t.Fatalf("examples %v", ex)
	}
	c.Sets = append(c.Sets, ColourSet{Name: "C", Opacity: 1, Sys: "bracket", Rules: []Rule{{Words: []string{"(peak)"}, Color: "#0000ff"}}})
	s.cfg, s.deck = c, c
	if _, o = localDo(t, h, "GET", "/deck/convert?target=&mode=word&find=peak", ""); o["n"] != 0.0 {
		t.Fatalf("a bracket tag of a group was taken: %v", o)
	}
}

func jsonOf(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
