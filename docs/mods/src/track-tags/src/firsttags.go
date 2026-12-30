package main

// "How do you tag your tracks?" (0.23.0): asked once, on a deck where the colours were never changed. The deck
// suggests the tag system most tracks have. The answer gives the one group that system, with a colour for each of the
// tags used most; without any, the eight colour words it starts with.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const askedFile = "asked.json"

// askTags: whether the question is still to be asked.
func (s *state) askTags() bool {
	for _, f := range []string{"config.json", askedFile} {
		if _, err := os.Stat(filepath.Join(s.dir, f)); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

// asked.json: when the question was answered, and (0.46.0) whether the Tags page still shows how a song gets a tag. Decks
// that were set up before 0.46.0 never show it.
type askedAt struct {
	At  int64 `json:"at"`
	How bool  `json:"how,omitempty"`
}

func (s *state) askedTags(how bool) error {
	return writeJSON(filepath.Join(s.dir, askedFile), askedAt{time.Now().Unix(), how})
}

func (s *state) howTags() bool {
	var a askedAt
	b, err := os.ReadFile(filepath.Join(s.dir, askedFile))
	return err == nil && json.Unmarshal(b, &a) == nil && a.How
}

// howDone: "Got it", or a song got its first tag.
func (s *state) howDone() error {
	if !s.howTags() {
		return nil
	}
	return s.askedTags(false)
}

// energyTags: the tags offered to a DJ whose songs have none (0.46.0).
func energyTags(c *Config) {
	c.Sets = []ColourSet{{Name: "Energy", Opacity: 1}}
	c.Rules = nil
	for _, p := range [][2]string{{"warmup", "#32d6e8"}, {"groove", "#34c759"}, {"peak", "#ff9500"}, {"closing", "#af52de"}} {
		c.Rules = append(c.Rules, Rule{Words: []string{p[0]}, Color: p[1]})
	}
}

func askView(inUse map[string][]deckTag, tagged map[string]int) map[string]any {
	best, v := "sym", map[string]any{}
	for _, sys := range []string{"sym", "bracket", "mytag", sysGenre} {
		// Genre is offered, never suggested: nearly every track has one, and it can't be set on the deck.
		if tagged[sys] > tagged[best] && sys != sysGenre {
			best = sys
		}
		top := []string{}
		for _, t := range startWords(inUse[sys]) {
			top = append(top, tagText(t, plainSys(sys)))
		}
		v[sys] = map[string]any{"n": tagged[sys], "top": top}
	}
	v["best"] = best
	return v
}

// startWords: the tags used most, at most one per starting colour. One that is on a single track is more likely a note.
func startWords(tags []deckTag) []string {
	var out []string
	for _, t := range tags {
		if t.N > 1 && len(out) < len(defaults().Rules) {
			out = append(out, t.Word)
		}
	}
	return out
}

func (s *state) readStartUse(target string) {
	v := map[string]any{}
	s.mu.Lock()
	c, err := s.targetCfgLocked(target)
	s.mu.Unlock()
	if err != nil {
		return
	}
	tagged := s.addScan(v, target, c)
	s.mu.Lock()
	s.startUse, _ = v["inUse"].(map[string][]deckTag)
	s.startBest, _ = askView(s.startUse, tagged)["best"].(string)
	s.mu.Unlock()
}

func startTags(c *Config, sys string, inUse map[string][]deckTag) {
	sys = cleanSys(sys)
	use := sys
	if use == sysSymbol {
		use = "sym"
	}
	c.Sets = []ColourSet{{Name: "Group 1", Opacity: 1, Sys: sys}}
	c.Rules = defaults().Rules
	words := startWords(inUse[use])
	if len(words) > 0 {
		c.Rules = c.Rules[:len(words)]
	}
	for i := range c.Rules {
		w := c.Rules[i].Words[0]
		switch {
		case i < len(words):
			w = words[i]
		case sys == sysBracket:
			w = "[" + w + "]"
		}
		c.Rules[i].Words = []string{w}
	}
	if plainSys(sys) && len(words) == 0 {
		c.Rules = []Rule{} // these can't be written, so made-up ones would never show
	}
	if plainSys(sys) {
		return
	}
	// The usual symbol is the one most of these tags have.
	n := map[string]int{}
	for _, w := range words {
		if m := w[:1]; strings.Contains(tagSymbols+"(", m) {
			if n[m]++; n[m]*2 > len(words) {
				c.Sets[0].Sym = cleanSym(sys, m)
			}
		}
	}
}
