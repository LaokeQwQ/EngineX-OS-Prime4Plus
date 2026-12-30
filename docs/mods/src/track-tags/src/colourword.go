package main

import (
	"strings"
	"unicode"
)

// Which rule colours a comment (matchRule, the same as the deck's ccMatchHex). Looking for tags is in tagsys.go, and
// so is changing them in a comment.

// colourStuck: punctuation that goes with a tag it stands right against ("(#peak)", "#peak!").
const colourStuck = "()[]{}<>#.:!?*\"'“”‘’«»_~+=&@-–—"

// colourAlnum: a character that is part of a word, as the rules' "whole word" edges see it (lower case).
// "+" and "/" belong to the word (0.11.3): "red+blue" and "red/blue" are words of their own.
func colourAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0xC0 && r <= 0x24F) || r == '+' || r == '/'
}

func lowerRunes(rs []rune) []rune {
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = unicode.ToLower(r)
	}
	return out
}

// colourRule is one rule as the deck matches it: its words (lower case, split at whitespace).
type colourRule struct {
	words []tagPat
	whole bool
	tags  bool // only tags count ("#word", "@word", "[word]": tagsys.go)
	mytag bool // the words are rekordbox My Tags
	genre bool // ... genres (genre.go)
	hex   string
	i     int
}

func compileRules(c Config) []colourRule {
	out := []colourRule{}
	for i, r := range c.Rules {
		ws := []tagPat{}
		for _, w := range r.Words {
			w = colourLower(strings.TrimSpace(w)) // as the comment: "İ" too
			if w == "" {
				continue
			}
			ws = append(ws, tagPatOf(w, c.tagsOn(), c.mytag || c.genre))
		}
		if len(ws) == 0 {
			continue
		}
		out = append(out, colourRule{words: ws, whole: c.WholeWords, tags: c.tagsOn(), mytag: c.mytag, genre: c.genre, hex: strings.ToLower(r.Color), i: i})
	}
	return out
}

// jsSpace is JavaScript's \s (what the deck's and the editor's matching use).
func jsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

type colourFind struct{ s, e, k int }

// colourFinds: every place a rule word is found in lc (lower case), as the deck finds them.
func colourFinds(rules []colourRule, lc []rune) []colourFind {
	if len(rules) == 0 {
		return nil
	}
	if rules[0].tags {
		return tagFinds(rules, lc)
	}
	// Plain words: only for the Tag converter's look at old comments (tagComment).
	n := len(lc)
	out := []colourFind{}
	for k, r := range rules {
		for _, w := range r.words {
			p0 := []rune(w.parts[0])
			for s := 0; s+len(p0) <= n; s++ {
				if !runesAt(lc, s, p0) || (r.whole && s > 0 && colourAlnum(lc[s-1])) {
					continue
				}
				q, ok := s+len(p0), true
				for _, part := range w.parts[1:] {
					q0 := q
					for q < n && jsSpace(lc[q]) {
						q++
					}
					pr := []rune(part)
					if q == q0 || !runesAt(lc, q, pr) {
						ok = false
						break
					}
					q += len(pr)
				}
				if ok && !(r.whole && q < n && colourAlnum(lc[q])) {
					out = append(out, colourFind{s, q, k})
				}
			}
		}
	}
	return out
}

func runesAt(lc []rune, at int, w []rune) bool {
	if at+len(w) > len(lc) {
		return false
	}
	for i, r := range w {
		if lc[at+i] != r {
			return false
		}
	}
	return true
}

// matchRule is the rule that colours this comment on the deck: its index in c.Rules and colour, or -1.
// A find inside a longer find of another rule doesn't count ("red" inside "red+blue"); of the
// rest, the first rule wins.
func matchRule(rules []colourRule, comment string) (int, string) {
	// As JavaScript's toLowerCase, which the deck uses: "İ" becomes "i" + a combining dot (an edge).
	lc := []rune(strings.ToLower(strings.ReplaceAll(comment, "İ", "i\u0307")))
	f, ok := matchFind(rules, lc)
	if !ok {
		return -1, ""
	}
	return rules[f.k].i, rules[f.k].hex
}

// matchFind is the find that colours the lower-case comment lc (see matchRule); f.k is its index in rules.
func matchFind(rules []colourRule, lc []rune) (colourFind, bool) {
	if len(lc) == 0 {
		return colourFind{}, false
	}
	f := colourFinds(rules, lc)
	for k := range rules {
	next:
		for _, a := range f {
			if a.k != k {
				continue
			}
			for _, b := range f {
				if b.k != k && b.s <= a.s && a.e <= b.e && (b.s != a.s || b.e != a.e) {
					continue next
				}
			}
			return a, true
		}
	}
	return colourFind{}, false
}

// colourWordOf is the word a rule's chip writes: its first word.
func colourWordOf(c Config, rule int) string {
	if rule < 0 || rule >= len(c.Rules) || len(c.Rules[rule].Words) == 0 {
		return ""
	}
	return strings.TrimSpace(c.Rules[rule].Words[0])
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 48 {
		return string(r[:47]) + "…"
	}
	return s
}

// colourLower lower-cases as JavaScript's toLowerCase does (the deck and the editor use it).
func colourLower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "İ", "i\u0307"))
}

// itemKey: a comma-separated item or a rule word as items compare: lower case, single spaces.
func itemKey(s string) string {
	return strings.Join(strings.FieldsFunc(colourLower(s), jsSpace), " ")
}
