package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestIconIDs(t *testing.T) {
	if len(iconDefs) != 203 || len(iconCats) != 8 {
		t.Fatalf("%d icons, %d sections", len(iconDefs), len(iconCats))
	}
	for in, want := range map[string]string{"fire": "fire", "rain": "rain", "n3": "n3", "n6": "n6", "l:a": "l:A", "l:7": "l:7", "l:ab": "", "l:#": "", "nope": "nope", "Bad Id!": "", "": ""} {
		if got := cleanIcon(in); got != want {
			t.Errorf("cleanIcon(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanRecent([]string{"fire", "bad", "fire", "n1", "l:x", "rain", "drop", "star", "heart", "gem", "vinyl", "loop"}); !slices.Equal(got, []string{"fire", "n1", "l:X", "rain", "drop", "star", "heart", "gem"}) {
		t.Fatalf("recent: %v", got)
	}
}

func TestIconGroupKeptByClean(t *testing.T) {
	c := defaults()
	c.Sets = []ColourSet{{Name: "Colours", Opacity: 1}, {Name: "Moods", Opacity: 1, Kind: "icon", Rules: []Rule{
		{Words: []string{"rainy"}, Color: "#0a84ff", Icon: "rain"},
		{Words: []string{"hot"}, Color: "#ff9500", Icon: "zzz-not-an-icon"},
	}}, {Name: "x", Kind: "weird"}}
	out, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	if out.Sets[1].Kind != "icon" || out.Sets[2].Kind != "" || out.Sets[1].Rules[0].Icon != "rain" || out.Sets[1].Rules[1].Icon != "zzz-not-an-icon" {
		t.Fatalf("kept: %+v", out.Sets)
	}
}

func TestToggleIconWord(t *testing.T) {
	c := defaults()
	c.Sets = []ColourSet{{Name: "Colours", Opacity: 1}, {Name: "Moods", Opacity: 1, Kind: "icon", Rules: []Rule{
		{Words: []string{"rainy"}, Color: "#0a84ff", Icon: "rain"},
		{Words: []string{"party"}, Color: "#ff4fd8", Icon: "party"},
	}}}
	c, _ = clean(c)
	got, ch, err := toggleIconWord(c, 1, "nice, #party", 0, true)
	if err != nil || !ch || got != "#rainy, #party, nice" {
		t.Fatalf("on: %q %v %v", got, ch, err)
	}
	got, ch, err = toggleIconWord(c, 1, got, 1, false)
	if err != nil || !ch || strings.Contains(got, "party") || !strings.Contains(got, "#rainy") {
		t.Fatalf("off: %q %v %v", got, ch, err)
	}
	if _, ch, _ = toggleIconWord(c, 1, got, 0, true); ch {
		t.Fatal("already on: changed")
	}
}

// 0.21.5: an icon group's rule keeps its own row tint colour; blank blocks up to 90 %, 95 % together.
func TestIconTintAndWideBlanks(t *testing.T) {
	r, err := cleanRules([]Rule{{Words: []string{"x"}, Color: "#FF0000", Icon: "fire", Tint: "00FF00"}, {Words: []string{"y"}, Color: "#0000ff"}}, false)
	if err != nil || r[0].Tint != "#00ff00" || r[1].Tint != "" {
		t.Fatalf("tint: %v %+v", err, r)
	}
	if _, err := cleanRules([]Rule{{Words: []string{"x"}, Color: "#ff0000", Tint: "zz"}}, false); err == nil {
		t.Fatal("bad tint accepted")
	}
	c := defaults()
	c.Sets = []ColourSet{{Name: "A", Opacity: 1}, {Name: "B", Opacity: 1}}
	c.TintSplit, c.BlankStart, c.BlankEnd = true, 70, 25
	got, _ := clean(c)
	if got.BlankStart != 70 || got.BlankEnd != 25 {
		t.Fatalf("blanks: %v %v", got.BlankStart, got.BlankEnd)
	}
	c.BlankEnd = 30
	if got, _ = clean(c); got.BlankStart != 0 || got.BlankEnd != 0 {
		t.Fatalf("blanks over 95: %v %v", got.BlankStart, got.BlankEnd)
	}
}

// 0.21.6: an icon id once shipped never disappears (else rules would lose their icon). iconids.txt is
// every id ever shipped: add new ids to it, never remove one; a renamed icon needs an iconAliases entry.
func TestIconIDsPermanent(t *testing.T) {
	b, err := os.ReadFile("iconids.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range strings.Fields(string(b)) {
		if a, ok := iconAliases[id]; ok {
			id = a
		}
		if iconRemoved[id] {
			if iconByID[id] {
				t.Errorf("icon id %q was removed: don't use it for another drawing", id)
			}
			continue
		}
		if !iconByID[id] {
			t.Errorf("icon id %q was shipped before and is gone: keep it, add an alias or list it in iconRemoved", id)
		}
	}
	for _, d := range iconDefs {
		if !strings.Contains("\n"+string(b), "\n"+d.ID+"\n") {
			t.Errorf("new icon %q: add its id to iconids.txt", d.ID)
		}
	}
	if iconByID["timeless"] != true {
		t.Fatal("timeless kept (now drawn as the new hourglass)")
	}
}
