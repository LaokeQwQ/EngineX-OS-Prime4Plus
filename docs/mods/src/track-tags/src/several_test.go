package main

import "testing"

// 0.44.0: several tags of a Colours group on one song; the look's tintTop / lineTop.
func TestSeveralTags(t *testing.T) {
	c := defaults()
	c.Rules = []Rule{{Words: []string{"deep"}, Color: "#0a84ff"}, {Words: []string{"dark"}, Color: "#af52de"}, {Words: []string{"peak"}, Color: "#ff3b30"}}
	c, err := clean(c)
	if err != nil {
		t.Fatal(err)
	}
	cm := "nice /* Warm up */"
	for _, x := range []struct {
		rule int
		on   bool
		want string
	}{
		{2, true, "#peak, nice /* Warm up */"},
		{0, true, "#deep, #peak, nice /* Warm up */"},
		{1, true, "#deep, #dark, #peak, nice /* Warm up */"},
		{0, false, "#dark, #peak, nice /* Warm up */"},
		{2, false, "#dark, nice /* Warm up */"},
		{1, false, "nice /* Warm up */"},
	} {
		if cm, _, err = toggleIconWord(c, 0, cm, x.rule, x.on); err != nil || cm != x.want {
			t.Fatalf("rule %d %v: %q %v, want %q", x.rule, x.on, cm, err, x.want)
		}
	}
	if c.TintTop || c.LineTop {
		t.Fatal("both start on split")
	}
	c.TintTop, c.LineTop = true, true
	if got, err := withLook(defaults(), lookOf(c)); err != nil || !got.TintTop || !got.LineTop {
		t.Fatalf("a stick keeps them: %v %v %v", got.TintTop, got.LineTop, err)
	}
	if p := partOf(c); !p.TintTop || !p.LineTop {
		t.Fatal("Undo keeps them")
	}
	if d := deckLookOf(c); !d.TintTop || !d.LineTop {
		t.Fatal("the deck gets them")
	}
}
