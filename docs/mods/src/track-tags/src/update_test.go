package main

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// Settings saved by 0.21.20 load unchanged: every group is a # group and no rule is lost.
func TestSettingsOf02120(t *testing.T) {
	old := `{"rules":[{"words":["red"],"color":"#ff3b30"},{"words":["warm up"],"color":"#0a84ff"},{"words":["red+blue"],"color":"#34c759"}],
	"wholeWords":true,"tint":0.16,"stripe":6,"sets":[{"name":"Energy","opacity":1},{"name":"Mood","opacity":0.5,"rules":[{"words":["r&b"],"color":"#ffcc00"}]},
	{"name":"Icons","kind":"icon","opacity":1,"rules":[{"words":["banger"],"color":"#ffffff","icon":"flame"}]}]}`
	s := &state{dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.dir, "config.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	s.load()
	if s.cfg.setCount() != 3 {
		t.Fatalf("groups: %+v", s.cfg.Sets)
	}
	for k, want := range [][]string{{"red", "warm up", "red+blue"}, {"r&b"}, {"banger"}} {
		rs := s.cfg.setRules(k)
		if len(rs) != len(want) || s.cfg.sysOf(k) != sysSymbol || s.cfg.symOf(k) != "#" {
			t.Fatalf("group %d: %+v", k, rs)
		}
		for i, w := range want {
			if rs[i].Words[0] != w {
				t.Errorf("group %d rule %d: %q, want %q", k, i, rs[i].Words[0], w)
			}
			if _, hex := matchRule(compileRules(s.cfg.setView(k)), "nice, #"+w); hex != rs[i].Color {
				t.Errorf("#%s shows %q", w, hex)
			}
		}
	}
}

// Any word 0.21.20 could keep (it took "#" off the front) still loads: a refused word would lose all the settings.
func TestOddWordsOf02120Load(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	abc := []rune("ab1 @!$%^&[]()#/*+-.,'é")
	for n := 0; n < 50000; n++ {
		words := [2]string{}
		for i := range words {
			w := []rune{}
			for j := 0; j < 1+r.Intn(6); j++ {
				w = append(w, abc[r.Intn(len(abc))])
			}
			for len(w) > 0 && (w[0] == '#' || w[0] == ' ') {
				w = w[1:]
			}
			words[i] = string(w)
		}
		c := defaults()
		c.Rules = []Rule{{Words: []string{words[0]}, Color: "#ff0000"}}
		c.Sets = []ColourSet{{Name: "A", Opacity: 1}, {Name: "B", Opacity: 1, Rules: []Rule{{Words: []string{words[1]}, Color: "#00ff00"}}}}
		if itemKey(words[0]) == itemKey(words[1]) {
			continue // 0.21.20 refused these too
		}
		b, _ := json.Marshal(c)
		var in Config
		_ = json.Unmarshal(b, &in)
		if _, err := clean(in); err != nil {
			t.Fatalf("%q and %q: %v", words[0], words[1], err)
		}
	}
}
