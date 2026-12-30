package main

// A group that colours by genre (0.29.0): its words are genres as the songs have them ("Drum & Bass"), looked up
// in the track's genre field instead of its comment. Read-only, like My Tags: the mod never changes a genre.
//
// Matching gets one text per track (withGenre): the comment and, after genreSep, the genre. Rules of a genre group look
// only behind it, all others only before it.

import (
	"errors"
	"slices"
	"strings"
)

const (
	sysGenre = "genre"
	genreSep = '\x02'
)

var errGenre = errors.New("this group shows the genre, and the genre can't be changed here")

// plainSys: the systems whose words are kept as they are, without a symbol or brackets, and are never written.
func plainSys(sys string) bool { return sys == sysMyTag || sys == sysGenre }

func readOnlySys(sys string) error {
	switch sys {
	case sysMyTag:
		return errMyTag
	case sysGenre:
		return errGenre
	}
	return nil
}

func withGenre(comment, genre string) string {
	if strings.TrimSpace(genre) == "" {
		return comment
	}
	return comment + string(genreSep) + genre
}

// cutGenre splits a text from withGenre; at is where the genre starts.
func cutGenre(lc []rune) (comment, genre []rune, at int) {
	for i := len(lc) - 1; i >= 0; i-- {
		if lc[i] == genreSep {
			return lc[:i], lc[i+1:], i + 1
		}
	}
	return lc, nil, len(lc)
}

// genreItems: the genres in a genre field: its parts between "," ";" and "|" (not inside brackets), and the whole of it.
// "/" doesn't split: "Hip-Hop/Rap" and "Minimal / Deep Tech" are one genre each. The same as the deck's ccGenreItems.
func genreItems(g []rune) []span {
	var out []span
	add := func(a, b int) {
		for a < b && jsSpace(g[a]) {
			a++
		}
		for b > a && jsSpace(g[b-1]) {
			b--
		}
		if a < b && !slices.Contains(out, span{a, b}) {
			out = append(out, span{a, b})
		}
	}
	at, deep := 0, 0
	for i, r := range g {
		switch r {
		case '(', '[':
			deep++
		case ')', ']':
			deep = max(0, deep-1)
		case ',', ';', '|':
			if deep == 0 {
				add(at, i)
				at = i + 1
			}
		}
	}
	add(at, len(g))
	add(0, len(g))
	return out
}

// genresIn: the genres of a track to choose from: the parts, or the one it has.
func genresIn(genre string) []string {
	g := []rune(genre)
	it := genreItems(g)
	if len(it) > 1 {
		it = it[:len(it)-1] // the last one is the whole field
	}
	var out []string
	for _, x := range it {
		if w := strings.Join(strings.FieldsFunc(string(g[x.s:x.e]), jsSpace), " "); len([]rune(w)) <= 64 {
			out = append(out, w)
		}
	}
	return out
}

// startGenres gives a genre group its first colours: the genres used most, one per starting colour, without the ones
// another group has. An icon group stays empty, as each of its rules needs an icon.
func startGenres(c *Config, k int, inUse map[string][]deckTag) {
	if len(c.setRules(k)) > 0 || c.Sets[k].Kind == "icon" {
		return
	}
	had := map[string]bool{}
	for g := range c.Sets {
		if g != k && c.sysOf(g) == sysGenre {
			for _, r := range c.setRules(g) {
				for _, w := range r.Words {
					had[itemKey(w)] = true
				}
			}
		}
	}
	free := slices.DeleteFunc(slices.Clone(inUse[sysGenre]), func(t deckTag) bool { return had[itemKey(t.Word)] })
	rules := defaults().Rules
	words := startWords(free)
	rules = rules[:len(words)]
	for i := range rules {
		rules[i].Words = []string{words[i]}
	}
	if k == 0 {
		c.Rules = rules
	} else {
		c.Sets[k].Rules = rules
	}
}
