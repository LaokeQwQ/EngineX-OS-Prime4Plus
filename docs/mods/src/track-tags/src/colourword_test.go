package main

import "testing"

// The colour buttons on a one-group setup: tags go first (0.22.0), what was there stays.
func TestSetColourWord(t *testing.T) {
	c := tagDefaults()
	green, red := 4, 1
	for _, tc := range []struct {
		in   string
		rule int
		want string
		chg  bool
	}{
		{"banger, #red", green, "#green, banger", true},
		{"", green, "#green", true},
		{"banger", red, "#red, banger", true},
		{"#red", -1, "", true},
		{"banger, #red, vocal", green, "#green, banger, vocal", true},
		{"banger - #red - vocal", -1, "banger - vocal", true},
		{"peak\n#red\nwarm", -1, "peak\nwarm", true},
		{"banger, #green", green, "banger, #green", false},
		{"banger, red", -1, "banger, red", false},
		{"credited", red, "#red, credited", true},
		{"(#red) tune", -1, "tune", true},
		{"(#red) tune", green, "(#green) tune", true},
		{"#Red, #BLUE", green, "#green", true},
		{"banger, #red;", green, "#green, banger", true},
	} {
		got, chg, err := setSetWord(c, 0, tc.in, tc.rule)
		if err != nil || got != tc.want || chg != tc.chg {
			t.Errorf("setSetWord(%q, %d) = %q, %v, %v; want %q, %v", tc.in, tc.rule, got, chg, err, tc.want, tc.chg)
		}
	}
	if _, _, err := setSetWord(c, 0, "x", 99); err == nil {
		t.Error("rule out of range: want an error")
	}
}

// plainDefaults: the default settings with plain colour words (before 0.13.0's #tags), which the
// older tests are written for.
func plainDefaults() Config {
	c := defaults()
	c.Tags = ptr(false)
	return c
}
