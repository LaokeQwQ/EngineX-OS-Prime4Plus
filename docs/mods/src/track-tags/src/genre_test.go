package main

import (
	"slices"
	"testing"
)

func TestGenresIn(t *testing.T) {
	for g, want := range map[string][]string{
		"":                             nil,
		"  House ":                     {"House"},
		"House; Techno,Disco":          {"House", "Techno", "Disco"},
		"Techno (Peak Time / Driving)": {"Techno (Peak Time / Driving)"},
		"Trance (Main, Floor) | House": {"Trance (Main, Floor)", "House"},
		"Hip-Hop/Rap":                  {"Hip-Hop/Rap"},
	} {
		if got := genresIn(g); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", g, got, want)
		}
	}
}

// A genre group looks only at the genre, the other groups only at the comment.
func TestGenreMatch(t *testing.T) {
	c := Config{Rules: []Rule{{Words: []string{"house"}, Color: "#ff0000"}},
		Sets: []ColourSet{{Name: "Tags"}, {Name: "Style", Sys: sysGenre, Rules: []Rule{{Words: []string{"House"}, Color: "#00ff00"}, {Words: []string{"Folk, World"}, Color: "#0000ff"}}}}}
	c, err := clean(c)
	if err != nil {
		t.Fatal(err) // the tag #house and the genre House aren't the same
	}
	tags, genre := compileRules(c.setView(0)), compileRules(c.setView(1))
	for _, x := range []struct {
		cm, g        string
		tag, inGenre int
	}{{"#house", "Techno", 0, -1}, {"", "house", -1, 0}, {"nice", "Techno; HOUSE", -1, 0}, {"#house", "", 0, -1}, {"", "Tech House", -1, -1}, {"", "Folk, World", -1, 1}, {"", "#house", -1, -1}} {
		text := withGenre(x.cm, x.g)
		a, _ := matchRule(tags, text)
		b, _ := matchRule(genre, text)
		if a != x.tag || b != x.inGenre {
			t.Errorf("%q / %q: tag %d genre %d", x.cm, x.g, a, b)
		}
	}
	if _, _, err := setTags(c, 1, "x", 0, false, false); err != errGenre {
		t.Errorf("a genre was written: %v", err)
	}
	if to, _, err := setTags(c, 0, "nice", 0, false, false); err != nil || to != "#house, nice" {
		t.Errorf("%q %v", to, err)
	}
}

// Switching a group to Genre gives it the genres used most; back to symbols it starts empty.
func TestGenreSwitch(t *testing.T) {
	s, h, _ := deckColourSetup(t, `{"trackMetadata":[]}`)
	_, v := localDo(t, h, "GET", "/deck/edit?target=", "")
	use, _ := v["inUse"].(map[string]any)["genre"].([]any)
	if len(use) != 1 || use[0].(map[string]any)["word"] != "House" {
		t.Fatalf("in use: %v", use)
	}
	use2 := map[string][]deckTag{sysGenre: {{Word: "House", N: 9}, {Word: "Techno", N: 4}, {Word: "Odd", N: 1}}}
	c, _, _, err := switchSys(s.cfg, 0, sysGenre, "")
	if err != nil {
		t.Fatal(err)
	}
	startGenres(&c, 0, use2)
	if len(c.Rules) != 2 || c.Rules[0].Words[0] != "House" || c.Rules[1].Words[0] != "Techno" {
		t.Fatalf("%+v", c.Rules)
	}
	c.Sets = append(c.Sets, ColourSet{Name: "B", Sys: sysGenre})
	startGenres(&c, 1, use2)
	if len(c.Sets[1].Rules) != 0 {
		t.Fatalf("a genre in two groups: %+v", c.Sets[1].Rules)
	}
	if code, o := localDo(t, h, "GET", "/deck/sys?target=&set=0&sys=genre", ""); code != 200 || o["sys"] != "genre" {
		t.Fatalf("%d %v", code, o)
	}
	code, o := localDo(t, h, "POST", "/deck/edit?target=", `{"op":"sys","set":0,"sys":"genre"}`)
	if code != 200 || s.cfg.sysOf(0) != sysGenre || len(s.cfg.Rules) != 0 { // one track with a genre: too few to start with
		t.Fatalf("%d %v %+v", code, o["error"], s.cfg.Rules)
	}
	if code, o := localDo(t, h, "POST", "/deck/edit?target=", `{"op":"sys","set":0,"sys":""}`); code != 200 || s.cfg.sysOf(0) != sysSymbol {
		t.Fatalf("%d %v", code, o["error"])
	}
}
