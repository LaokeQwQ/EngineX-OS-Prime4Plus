package main

// The text of song pairs in comments (0.24.0). A song's pairs are one part of its comment, after the tags and
// before the notes:
//
//	#chill, into Copper Sky Original Mix: Bass swap / Low Tide: Cut; from Glass Harbour; good intro /* my tags */
//
// One word per direction, " / " between songs, ": " before the details, "; " between directions and before the notes.
// A song is named by its whole title. Only characters that could read as a separator or a tag are left out of names.

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// pairMax: what a comment holds, in characters. Pairs that don't fit are only in the file; text is never cut.
const pairMax = 255

// pairLong: an artist line over this many characters is long (the long artist names option).
const pairLong = 25

var pairDrop = strings.NewReplacer("/*", " ", "*/", " ", "(", " ", ")", " ", "[", " ", "]", " ", ",", " ", ";", " ", "|", " ", ">", " ")

func oneSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// dropSymbols takes the tag symbols in front of a word out of s: "#1 hit" is written "1 hit". Inside a word ("A$AP")
// or before a space ("Salt & Pepper") they stay.
func dropSymbols(s string) string {
	cs := []rune(s)
	var b strings.Builder
	for i := 0; i < len(cs); {
		if !strings.ContainsRune(tagSymbols, cs[i]) || (i > 0 && colourAlnum(unicode.ToLower(cs[i-1]))) {
			b.WriteRune(cs[i])
			i++
			continue
		}
		j := i
		for j < len(cs) && strings.ContainsRune(tagSymbols, cs[j]) {
			j++
		}
		if j == len(cs) || unicode.IsSpace(cs[j]) {
			b.WriteString(string(cs[i:j]))
		}
		i = j
	}
	return b.String()
}

// pairPlain: a title as it stands in comments (also names of ways and notes, so none can read as a tag or separator).
func pairPlain(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", " ")
	return noTags(pairDrop.Replace(s))
}

// noTags takes out what could read as a tag or as " / " between songs.
func noTags(s string) string {
	for {
		t := noSlash(oneSpace(dropSymbols(s)))
		if t == s {
			return s
		}
		s = t
	}
}

// noSlash: " / " separates songs, so a name's own becomes a comma.
func noSlash(s string) string {
	for strings.Contains(s, " / ") {
		s = strings.ReplaceAll(s, " / ", ", ")
	}
	return strings.TrimSpace(strings.Trim(s, " /"))
}

// pairTitle: a song's name in comments: its whole title, or its file's name when it has none.
func pairTitle(title, file string) string {
	if n := pairPlain(title); n != "" {
		return n
	}
	b := path.Base(file)
	if n := pairPlain(strings.TrimSuffix(b, path.Ext(b))); n != "" {
		return n
	}
	return "song"
}

// ---- artists ----
//
// Files list several artists in many ways. A long line is split at the clearest sign it has, and further only while
// its first part is still too long, so the names of bands ("Earth, Wind & Fire") stay whole.

var (
	artTiers = []*regexp.Regexp{
		regexp.MustCompile(`\s*(?:[;；|•\n\x00]|\s·\s)\s*`),
		regexp.MustCompile(`(?i)[\s(\[]+(?:feat|ft|featuring|vs|versus|pres|presents|b2b|w/)\.?\s+`),
		nil, // "/": splitSlash
		regexp.MustCompile(`\s*(?:,\s+|,(?:[^\W\d]|[^\x00-\x7F])|[，、]\s*)`), // not in "10,000 Maniacs"
		regexp.MustCompile(`(?i)\s+(?:&|\+|x|×|and|with)\s+`),
	}
	artThe = regexp.MustCompile(`(?i)^(?:the|his|her)\s`)
)

func splitTier(s string, tier int) []string {
	var out []string
	last := 0
	if tier == 2 { // a slash with spaces around it, or between words of four letters or more: not in "AC/DC"
		for i := 0; i < len(s); i++ {
			if s[i] != '/' {
				continue
			}
			l, r := strings.TrimRight(s[:i], " \t"), strings.TrimLeft(s[i+1:], " \t")
			spaced := len(l) < i && len(r) < len(s)-i-1
			if spaced || wordEnd(l, true) >= 4 || wordEnd(r, false) >= 4 {
				out = append(out, s[last:i])
				last = i + 1
			}
		}
		return append(out, s[last:])
	}
	for _, m := range artTiers[tier].FindAllStringIndex(s, -1) {
		a, b := m[0], m[1]
		switch tier {
		case 3: // ",Name": the letter belongs to the name
			if s[b-1] != ' ' && !strings.ContainsAny(s[b-1:b], "\t") {
				if i := strings.IndexByte(s[a:b], ','); i >= 0 {
					b = a + i + 1
				}
			}
		case 4: // "Tom Petty and the Heartbreakers" is one name
			if artThe.MatchString(s[b:]) {
				continue
			}
		}
		out = append(out, s[last:a])
		last = b
	}
	return append(out, s[last:])
}

// wordEnd counts the letters and digits at the end (or start) of s, up to 4.
func wordEnd(s string, end bool) int {
	n := 0
	for n < 4 && s != "" {
		r, w := utf8.DecodeRuneInString(s)
		if end {
			r, w = utf8.DecodeLastRuneInString(s)
		}
		if !isWordRune(r) && r != '_' {
			break
		}
		if n++; end {
			s = s[:len(s)-w]
		} else {
			s = s[w:]
		}
	}
	return n
}

var artDrop = strings.NewReplacer("/*", " ", "*/", " ", "(", " ", ")", " ", "[", " ", "]", " ", ";", ", ", "|", ", ", ">", " ", "\n", " ", "\x00", " ")

// artClean: an artist's name as written in comments. A colon at the end of a word would read as the start of the details.
func artClean(s string) string {
	f := strings.Fields(artDrop.Replace(strings.ToValidUTF8(s, "")))
	for i := range f {
		f[i] = strings.TrimRight(f[i], ":")
	}
	s = noTags(strings.Join(f, " "))
	for strings.Contains(s, " ,") || strings.Contains(s, ",,") {
		s = strings.ReplaceAll(strings.ReplaceAll(s, " ,", ","), ",,", ",")
	}
	return noTags(strings.Trim(s, " ,"))
}

func filled(parts []string) []string {
	return slices.DeleteFunc(slices.Clone(parts), func(p string) bool { return strings.TrimSpace(p) == "" })
}

// artFull: the whole artist line, its separators as commas.
func artFull(a string) string { return artClean(strings.Join(filled(splitTier(a, 0)), ", ")) }

func artLong(a string) bool { return utf8.RuneCountInString(artFull(a)) > pairLong }

// artFirst: the first artist of a long line; a line that isn't long stays whole.
func artFirst(a string) string {
	x := strings.TrimSpace(a)
	for t := range artTiers {
		if !artLong(x) {
			break
		}
		if p := filled(splitTier(x, t)); len(p) > 0 {
			x = p[0]
		}
	}
	return artFull(x)
}

// artPeople: the names to tap. In a list with ";", commas and "&" belong to the names.
func artPeople(a string) []string {
	n := len(artTiers)
	if len(filled(splitTier(a, 0))) > 1 {
		n = 2
	}
	ps := []string{a}
	for t := 0; t < n; t++ {
		var next []string
		for _, p := range ps {
			next = append(next, splitTier(p, t)...)
		}
		ps = next
	}
	out := []string{}
	for _, p := range ps {
		if c := artClean(p); c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// ---- the pairs in a comment ----

// pairItem is one pair as a song's comment tells it.
type pairItem struct {
	n      int
	word   string   // into, from or with (or the DJ's own word)
	names  []string // the other song, the best form first; a later one is used when the first doesn't fit
	detail string
	own    string // the DJ's own text for this pair in this comment, instead of all that
}

type pairSpan struct{ s, e int }

// pairBlock writes items as one text. at tells where each pair stands in it, with its word when it's the first of it.
func pairBlock(items []pairItem) (text string, at map[int]pairSpan) {
	at = map[int]pairSpan{}
	var words []string
	for _, it := range items {
		if it.own == "" && !slices.Contains(words, it.word) {
			words = append(words, it.word)
		}
	}
	for _, w := range words {
		first := true
		for _, it := range items {
			if it.word != w || it.own != "" {
				continue
			}
			s := len(text)
			switch {
			case !first:
				text += " / "
				s += 3
			case text != "":
				text += "; "
				s += 2
				fallthrough
			default:
				text += w + " "
			}
			first = false
			text += it.names[0]
			if it.detail != "" {
				text += ": " + it.detail
			}
			at[it.n] = pairSpan{s, len(text)}
		}
	}
	for _, it := range items { // own texts are parts of their own
		if it.own == "" {
			continue
		}
		if text != "" {
			text += "; "
		}
		at[it.n] = pairSpan{len(text), len(text) + len(it.own)}
		text += it.own
	}
	return text, at
}

// pairOwn: a text the DJ typed for one comment. Commas and dashes stay; nothing in it may read as a tag or as two parts.
func pairOwn(s string) string {
	s = strings.NewReplacer("/*", " ", "*/", " ", ";", ",", "|", ",", "\n", " ", "\r", " ", "\x00", " ", "(", " ", ")", " ", "[", " ", "]", " ").Replace(strings.ToValidUTF8(s, ""))
	s = noTags(s)
	for strings.Contains(s, " ,") || strings.Contains(s, ",,") {
		s = strings.ReplaceAll(strings.ReplaceAll(s, " ,", ","), ",,", ",")
	}
	return noTags(strings.Trim(s, " ,"))
}

// pairSpot: where a song's pair text goes in a comment: after the tags it starts with. lead is the comment up to
// there, gap what stood between, rest the notes and what follows.
func pairSpot(comment string, rules []colourRule) (lead, gap, rest string) {
	all := []rune(comment)
	finds := tagFinds(rules, lowerRunes(all))
	cs := tagMask(all, tagBlocks(all)) // the My Tags aren't tags of ours: the pairs go before them
	i, end := 0, 0
	for {
		for i < len(cs) && (jsSpace(cs[i]) && cs[i] != '\n' || strings.ContainsRune(",;|", cs[i])) {
			i++
		}
		e := i
		for _, f := range finds {
			if f.s == i && f.e > e {
				e = f.e
			}
		}
		if e == i && i < len(cs) {
			if e = i + tagLen(cs[i:]); e == i {
				break
			}
			// "#deep house, ...": perhaps one tag of two words, so nothing is put between them
			j := e
			for j < len(cs) && !strings.ContainsRune(",;|\n\x00", cs[j]) {
				j++
			}
			if more := strings.TrimSpace(string(cs[e:j])); more != "" && !strings.Contains(more, " ") && !strings.ContainsAny(more[:1], tagSymbols+"[(/") {
				e = e + len([]rune(strings.TrimRight(string(cs[e:j]), " ")))
			}
		}
		if e == i {
			break
		}
		i, end = e, e
	}
	j := end
	for j < len(cs) && (jsSpace(cs[j]) || strings.ContainsRune(",;|", cs[j])) {
		if j++; cs[j-1] == '\n' {
			break
		}
	}
	return string(all[:end]), string(all[end:j]), string(all[j:])
}

// tagLen: how many characters something written like a tag takes at the start of cs (0: none).
func tagLen(cs []rune) int {
	s := string(cs)
	m := anyTag.FindStringIndex(s)
	if m == nil || m[0] != 0 {
		return 0
	}
	return utf8.RuneCountInString(s[:m[1]])
}

// pairInsert puts a pair text in a comment that has none. gap is what stood at that place: pairCut puts it back.
func pairInsert(comment, text string, rules []colourRule) (out, gap string) {
	if text == "" {
		return comment, ""
	}
	lead, gap, rest := pairSpot(comment, rules)
	if lead != "" {
		text = lead + ", " + text
	}
	switch {
	case rest == "":
		return text, gap
	case strings.HasSuffix(gap, "\n"):
		return text + "\n" + rest, gap
	case strings.HasPrefix(rest, "/*"):
		return text + " " + rest, gap
	}
	return text + "; " + rest, gap
}

// pairFind: the pair text exactly as it was written last time, as a part of its own.
func pairFind(comment, text string) (pairSpan, bool) {
	if text == "" {
		return pairSpan{}, false
	}
	for from := 0; ; {
		i := strings.Index(comment[from:], text)
		if i < 0 {
			return pairSpan{}, false
		}
		s := from + i
		e := s + len(text)
		before, after := strings.TrimRight(comment[:s], " \t"), strings.TrimLeft(comment[e:], " \t")
		okBefore := s == 0 || comment[s-1] == '\n' || (len(before) < s && (before == "" || strings.ContainsAny(before[len(before)-1:], ",;|/")) || strings.ContainsAny(comment[s-1:s], ",;|"))
		okAfter := after == "" || strings.ContainsAny(after[:1], ";|\n\r") || strings.HasPrefix(after, "/*")
		if okBefore && okAfter {
			return pairSpan{s, e}, true
		}
		from = s + 1
	}
}

// pairCut takes a pair text out of a comment and puts back the gap that was there (pairInsert).
func pairCut(comment string, at pairSpan, gap string) string {
	lead := strings.TrimRight(comment[:at.s], " \t,;|")
	rest := strings.TrimLeft(comment[at.e:], " \t;|")
	nl := strings.HasPrefix(rest, "\n")
	if nl {
		rest = rest[1:]
	}
	blank := strings.TrimSpace(gap) == ""
	switch {
	case lead == "" && blank:
		return gap + rest
	case lead == "":
		return rest
	case rest == "" && blank:
		return lead + gap
	case rest == "":
		return lead
	case nl && strings.HasSuffix(gap, "\n"):
		return lead + gap + rest
	case nl:
		return lead + "\n" + rest
	case gap != "" && !strings.HasSuffix(gap, "\n"):
		return lead + gap + rest
	case strings.HasPrefix(rest, "/*"):
		return lead + " " + rest
	}
	return lead + ", " + rest
}
