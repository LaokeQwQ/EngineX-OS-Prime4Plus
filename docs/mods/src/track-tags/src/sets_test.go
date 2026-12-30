package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// Three colour sets (0.14.0): Energy (set 1, in Rules), Genre, Vibe.
func setsConfig() Config {
	c := plainDefaults()
	c.Rules = []Rule{{Words: []string{"peak"}, Color: "#ff3b30"}, {Words: []string{"warmup"}, Color: "#ffd60a"}}
	c.Sets = []ColourSet{{Name: "Energy", Opacity: 1},
		{Name: "Genre", Opacity: 0.7, Rules: []Rule{{Words: []string{"house"}, Color: "#0a84ff"}, {Words: []string{"deep house"}, Color: "#123456"}}},
		{Name: "Vibe", Rules: []Rule{{Words: []string{"vocal"}, Color: "#ff4fd8"}}}}
	return c
}

func TestSetsMatching(t *testing.T) {
	c := setsConfig()
	for _, tc := range []struct {
		set     int
		comment string
		want    string
	}{
		{0, "great intro #peak", "#ff3b30"},
		{0, "peak, house, vocal", ""}, // 0.14.2: plain words never count with sets
		{1, "peak, house, vocal", ""},
		{2, "#peak, #house, #vocal", "#ff4fd8"},
		{1, "#peak, #house, #vocal", "#0a84ff"},
		{0, "peak time banger", ""},
		{1, "deep house", ""},
		{1, "#deep house", "#123456"},
		{1, "#Deep  House ", "#123456"},
		{0, "Peak\nhouse", ""},
		{1, "#Peak\n#house", "#0a84ff"},
		{0, "#peak+x", ""},
	} {
		_, got := matchRule(compileRules(c.setView(tc.set)), tc.comment)
		if got != tc.want {
			t.Errorf("set %d %q: got %q want %q", tc.set, tc.comment, got, tc.want)
		}
	}
	// One set: the matching of before (plain words here).
	one := plainDefaults()
	if _, got := matchRule(compileRules(one.setView(0)), "banger, red"); got != "#ff3b30" {
		t.Errorf("single set: %q", got)
	}
}

func TestSetSetWord(t *testing.T) {
	c := setsConfig()
	for _, tc := range []struct {
		set, rule int
		in, want  string
	}{
		{0, 0, "", "#peak"},
		{0, 0, "banger", "#peak, banger"},
		{0, 1, "banger, #peak, #house", "#warmup, #house, banger"},
		{0, 1, "banger, peak, house", "#warmup, banger, peak, house"}, // plain words are notes: kept
		{1, 0, "banger, peak, #deep house", "#house, banger, peak"},
		{1, -1, "banger, peak, #house", "banger, peak"},
		{2, 0, "Purple Rain edit", "#vocal, Purple Rain edit"},
		{0, 0, "#peak", "#peak"}, // already
		{0, 0, "peak, house", "#peak, peak, house"},
	} {
		got, _, err := setSetWord(c, tc.set, tc.in, tc.rule)
		if err != nil || got != tc.want {
			t.Errorf("set %d rule %d %q: got %q %v, want %q", tc.set, tc.rule, tc.in, got, err, tc.want)
		}
	}
}

func TestCleanSets(t *testing.T) {
	c := setsConfig()
	c.TintSet, c.Hidden = 7, []int{2, 2, 5, 1}
	c.Sets[1].Opacity = 3
	out, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	if out.setCount() != 3 || out.Sets[0].Rules != nil || len(out.Sets[1].Rules) != 2 || out.Sets[1].Opacity != 1 || out.Sets[2].Opacity != 1 {
		t.Fatalf("sets %+v", out.Sets)
	}
	if out.TintSet != 0 || len(out.Hidden) != 2 {
		t.Fatalf("tint %d hidden %v", out.TintSet, out.Hidden)
	}
	c = setsConfig()
	c.Sets[2].Rules = append(c.Sets[2].Rules, Rule{Words: []string{"PEAK"}, Color: "#000000"})
	if _, err := clean(c); err == nil || !strings.Contains(err.Error(), "one group only") {
		t.Fatalf("duplicate word across sets: %v", err)
	}
	c = setsConfig()
	c.Sets = append(c.Sets, ColourSet{Name: "4"}, ColourSet{Name: "5"}, ColourSet{Name: "6"}, ColourSet{Name: "7"})
	if _, err := clean(c); err == nil {
		t.Fatal("7 groups accepted") // 0.20.0: up to 6
	}
	// Older settings (no sets) stay one set; JSON without the new fields reads the same.
	var old Config
	json.Unmarshal([]byte(`{"rules":[{"words":["red"],"color":"#ff3b30"}],"tint":0.1,"stripe":6}`), &old)
	if o, err := clean(old); err != nil || o.setCount() != 1 || o.multi() || o.TintSet != 0 {
		t.Fatalf("old settings: %+v %v", o, err)
	}
}

func TestDeckColourSetAndView(t *testing.T) {
	s, _, posts := deckColourSetup(t, "")
	c := setsConfig()
	c.Rules = append(c.Rules, Rule{Words: []string{"red"}, Color: "#ff0000"}) // track One says "banger, red"
	s.cfg = c
	h := wire(s.localMux())
	one := os.Getenv("TRACK_TAGS_MEDIA_ROOT") + "/USB/Music/One.mp3"
	code, o := deckColourPost(t, h, `{"path":"`+one+`","word":"house","set":1}`)
	if code != 200 || o["comment"] != "#red, #house, banger" || len(*posts) != 1 {
		t.Fatalf("set 1 tap: %d %v", code, o)
	}
	// The word alone finds its set.
	code, o = deckColourPost(t, h, `{"path":"`+one+`","word":"vocal"}`)
	if code != 200 || !strings.Contains(o["comment"].(string), "#vocal") {
		t.Fatalf("word only: %d %v", code, o)
	}
	if code, _ = deckColourPost(t, h, `{"path":"`+one+`","word":"house","set":2}`); code != 422 {
		t.Fatalf("word of another set: %d", code)
	}
	_, v := localDo(t, h, "POST", "/deck/view", `{"hidden":[2,1,1,9]}`)
	if hid := v["hidden"].([]any); len(hid) != 2 || hid[0] != float64(1) || hid[1] != float64(2) {
		t.Fatalf("view %v", v)
	}
}

func TestCleanSplit(t *testing.T) {
	base := Config{Rules: []Rule{{Words: []string{"red"}, Color: "#ff0000"}}, Sets: []ColourSet{{Name: "A"}, {Name: "B", Rules: []Rule{{Words: []string{"peak"}, Color: "#00ff00"}}}}}
	for _, tc := range []struct {
		in   []float64
		want []float64
	}{{[]float64{25, 75}, []float64{25, 75}}, {[]float64{37.5, 62.5}, []float64{37.5, 62.5}}, {[]float64{37.4, 62.6}, []float64{37.5, 62.5}}, {[]float64{2, 98}, nil}, {[]float64{50, 25, 25}, nil}, {nil, nil}} {
		c := base
		c.Split = tc.in
		got, err := clean(c)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Split, tc.want) {
			t.Errorf("split %v: got %v, want %v", tc.in, got.Split, tc.want)
		}
	}
	one := Config{Rules: base.Rules, Split: []float64{25, 75}}
	if got, _ := clean(one); got.Split != nil {
		t.Errorf("one set keeps no split: %v", got.Split)
	}
}

// 0.19.8: tint / line orders are kept when valid, follow moved sets, and stripe shares take half percents.
func TestOrdersAndStripeShares(t *testing.T) {
	base := Config{Rules: []Rule{{Words: []string{"red"}, Color: "#ff0000"}}, Sets: []ColourSet{{Name: "A"}, {Name: "B"}, {Name: "C"}}}
	c := base
	c.TintOrder, c.StripeOrder, c.StripeSplit = []int{2, 0, 1}, []int{0, 0, 1}, []float64{20.4, 39.6, 40}
	got, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.TintOrder, []int{2, 0, 1}) || got.StripeOrder != nil || !slices.Equal(got.StripeSplit, []float64{20.5, 39.5, 40}) {
		t.Fatalf("clean: %v %v %v", got.TintOrder, got.StripeOrder, got.StripeSplit)
	}
	moveSet(&got, 0, 1)
	if !slices.Equal(got.TintOrder, []int{2, 1, 0}) {
		t.Fatalf("order after moving set 1 down: %v", got.TintOrder)
	}
}

func TestBlankBlocks(t *testing.T) {
	base := Config{Rules: []Rule{{Words: []string{"red"}, Color: "#ff0000"}}, Sets: []ColourSet{{Name: "A"}, {Name: "B"}}}
	c := base
	c.BlankStart, c.BlankEnd, c.BlankStartSlant, c.BlankEndSlant = 10.3, 1, true, true
	got, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	if got.BlankStart != 10.5 || got.BlankEnd != 0 || !got.BlankStartSlant || got.BlankEndSlant {
		t.Fatalf("clean: %v %v %v %v", got.BlankStart, got.BlankEnd, got.BlankStartSlant, got.BlankEndSlant)
	}
	one := Config{Rules: base.Rules, BlankStart: 10}
	if got, _ := clean(one); got.BlankStart != 0 {
		t.Fatalf("one set keeps no blank: %v", got.BlankStart)
	}
	lk := lookOf(got)
	back, err := withLook(Config{}, lk)
	if err != nil || back.BlankStart != 10.5 || !back.BlankStartSlant {
		t.Fatalf("stick look round trip: %v %v", back.BlankStart, back.BlankStartSlant)
	}
}

// 0.20.0: up to six groups; hideTint / hideLine kept like hidden (in range, once, sorted).
func TestGroupsSixAndHideLists(t *testing.T) {
	c := defaults()
	for k := 0; k < 6; k++ {
		c.Sets = append(c.Sets, ColourSet{Name: "", Opacity: 1})
	}
	c.Sets[1].Name = "Set 2"
	c.HideTint, c.HideLine, c.Hidden = []int{5, 1, 1, 9}, []int{-1, 0}, []int{3}
	out, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	if out.setCount() != 6 || out.Sets[0].Name != "Group 1" || out.Sets[1].Name != "Group 2" {
		t.Fatalf("groups: %+v", out.Sets)
	}
	if !slices.Equal(out.HideTint, []int{1, 5}) || !slices.Equal(out.HideLine, []int{0}) || !slices.Equal(out.Hidden, []int{3}) {
		t.Fatalf("hide lists: %v %v %v", out.HideTint, out.HideLine, out.Hidden)
	}
	c.Sets = append(c.Sets, ColourSet{Name: "x"})
	if _, err := clean(c); err == nil {
		t.Fatal("7 groups accepted")
	}
}

// 0.21.7: deleting a group keeps the bars' order and the other places' shares; View switches follow.
func TestRemoveSetKeepsOrders(t *testing.T) {
	c := Config{Rules: []Rule{{Words: []string{"red"}, Color: "#ff0000"}}, Sets: []ColourSet{{Name: "A"}, {Name: "B"}, {Name: "C"}}}
	c.TintOrder, c.Split = []int{2, 0, 1}, []float64{50, 30, 20}
	c.StripeSplit = []float64{10, 20, 70}
	c.HideTint, c.HideLine, c.Hidden = []int{2}, []int{0, 1}, []int{1}
	removeSet(&c, 1)
	got, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.TintOrder, []int{1, 0}) || !slices.Equal(got.Split, []float64{50, 30}) {
		t.Fatalf("tint: %v %v", got.TintOrder, got.Split)
	}
	if !slices.Equal(got.StripeOrder, []int{0, 1}) || !slices.Equal(got.StripeSplit, []float64{10, 70}) {
		t.Fatalf("line: %v %v", got.StripeOrder, got.StripeSplit)
	}
	if !slices.Equal(got.HideTint, []int{1}) || !slices.Equal(got.HideLine, []int{0}) || got.Hidden != nil {
		t.Fatalf("view: %v %v %v", got.HideTint, got.HideLine, got.Hidden)
	}
	moveSet(&got, 0, 1)
	if !slices.Equal(got.HideTint, []int{0}) || !slices.Equal(got.HideLine, []int{1}) {
		t.Fatalf("view after move: %v %v", got.HideTint, got.HideLine)
	}
}
