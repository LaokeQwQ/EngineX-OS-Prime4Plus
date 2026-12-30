// Package qmlpage reads a screen page (QML) as what it is made of, objects, properties and functions, and carries what changed
// between two versions of a page over to a third one that somebody else has changed (Carry). pkg/mods uses it to lay the changes of a
// Mod that was made for an older EngineX onto the pages of this one, so its author does not have to build it anew for every version.
package qmlpage

import (
	"errors"
	"fmt"
	"hash/maphash"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

type tokKind uint8

const (
	tokWord tokKind = iota + 1 // a name or a keyword
	tokNumber
	tokText // "…", '…', `…` and /…/ : one token each
	tokPunct
)

// tok is one word or sign of a page. White space and comments are what lies between two of them.
type tok struct {
	kind       tokKind
	nl         bool // the first of its line
	start, end int
}

var puncts = func() (by [5][]string) {
	for _, p := range strings.Fields(`>>>= === !== **= <<= >>= >>> ... &&= ||= ??= => == != <= >= && || ?? ?. ++ -- += -= *= /= %= &= |= ^= << >> **`) {
		by[len(p)] = append(by[len(p)], p)
	}
	return by
}()

// Words after which a "/" begins a pattern and a line cannot end.
var openWords = map[string]bool{"return": true, "typeof": true, "case": true, "in": true, "of": true, "delete": true, "void": true,
	"instanceof": true, "new": true, "else": true, "do": true, "throw": true, "await": true, "yield": true}

var escape = lazyre.New(`^\\u(?:[0-9a-fA-F]{4}|\{[0-9a-fA-F]+\})`)

// escaped: how long the sign \uXXXX is that a name may be written with; 0 when there is none.
func escaped(src string) int {
	if src[0] != '\\' {
		return 0
	}
	return len(escape.FindString(src))
}

func isWordStart(r rune) bool { return r == '_' || r == '$' || unicode.IsLetter(r) }
func isWordPart(r rune) bool {
	return isWordStart(r) || unicode.IsDigit(r) || r == '\u200c' || r == '\u200d'
}

// deepest: how many objects, statements or texts may stand inside of each other. Each costs stack, and no page needs this many.
const deepest = 400

func scan(src string) ([]tok, error) {
	out, _, err := words(src, 0, 0)
	return out, err
}

// words reads the words from i on: those of a whole page, or (deep > 0) of a ${…} in a text, up to the "}" that ends it.
func words(src string, i, deep int) (out []tok, end int, err error) {
	nl, open := true, 0
	add := func(k tokKind, from, to int) int {
		out = append(out, tok{k, nl, from, to})
		nl = false
		return to
	}
	pattern := func() bool { // may a "/" begin a pattern here?
		if len(out) == 0 {
			return true
		}
		last := out[len(out)-1]
		switch text := src[last.start:last.end]; last.kind {
		case tokWord:
			return openWords[text]
		case tokPunct:
			return text != ")" && text != "]" && text != "}" && text != "++" && text != "--"
		}
		return false
	}
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\n':
			nl = true
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "//"):
			if n := strings.IndexByte(src[i:], '\n'); n >= 0 {
				i += n
			} else {
				i = len(src)
			}
		case strings.HasPrefix(src[i:], "/*"):
			n := strings.Index(src[i+2:], "*/")
			if n < 0 {
				return nil, i, at(src, i, "a comment without an end")
			}
			nl = nl || strings.Contains(src[i:i+n+4], "\n")
			i += n + 4
		case c == '"' || c == '\'':
			end, err := skipText(src, i)
			if err != nil {
				return nil, i, err
			}
			i = add(tokText, i, end)
		case c == '`':
			end, err := skipTemplate(src, i, deep)
			if err != nil {
				return nil, i, err
			}
			i = add(tokText, i, end)
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9':
			j := i + 1
			for j < len(src) && (src[j] == '.' || src[j] == '_' || src[j] >= '0' && src[j] <= '9' || src[j] >= 'a' && src[j] <= 'z' || src[j] >= 'A' && src[j] <= 'Z' ||
				(src[j] == '+' || src[j] == '-') && (src[j-1] == 'e' || src[j-1] == 'E') && !strings.HasPrefix(src[i:], "0x")) {
				j++
			}
			i = add(tokNumber, i, j)
		case c == '/' && pattern():
			end, err := skipPattern(src, i)
			if err != nil {
				return nil, i, err
			}
			i = add(tokText, i, end)
		default:
			r, size := utf8.DecodeRuneInString(src[i:])
			if r == utf8.RuneError && size <= 1 {
				return nil, i, at(src, i, "not UTF-8")
			}
			if n := escaped(src[i:]); n > 0 || isWordStart(r) {
				j := i + max(n, size)
				for j < len(src) {
					r, size := utf8.DecodeRuneInString(src[j:])
					if n := escaped(src[j:]); n > 0 {
						size = n
					} else if !isWordPart(r) {
						break
					}
					j += size
				}
				i = add(tokWord, i, j)
				continue
			}
			if r == '\ufeff' || unicode.IsSpace(r) {
				i += size
				continue
			}
			if r >= utf8.RuneSelf || !strings.ContainsRune("{}()[];,<>+-*/%&|^!~?:=.@", r) {
				return nil, i, at(src, i, fmt.Sprintf("%q does not belong here", r))
			}
			n := 1
			for l := 4; l > 1 && n == 1; l-- {
				for _, p := range puncts[l] {
					if strings.HasPrefix(src[i:], p) && !(p == "?." && i+2 < len(src) && src[i+2] >= '0' && src[i+2] <= '9') {
						n = l
						break
					}
				}
			}
			if deep > 0 && n == 1 {
				if r == '{' {
					open++
				} else if r == '}' {
					if open--; open < 0 {
						return out, i + 1, nil
					}
				}
			}
			i = add(tokPunct, i, i+n)
		}
	}
	if deep > 0 {
		return nil, i, at(src, i, "a text without an end")
	}
	return out, i, nil
}

func at(src string, i int, what string) error {
	return fmt.Errorf("line %d: %s", 1+strings.Count(src[:min(i, len(src))], "\n"), what)
}

// skipText: a text in QML may go on over several lines.
func skipText(src string, i int) (int, error) {
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case src[i]:
			return j + 1, nil
		}
	}
	return 0, at(src, i, "a text without an end")
}

func skipPattern(src string, i int) (int, error) {
	class := false
	for j := i + 1; j < len(src); j++ {
		switch c := src[j]; {
		case c == '\\':
			j++
		case c == '\n':
			return 0, at(src, i, "a pattern without an end")
		case c == '[':
			class = true
		case c == ']':
			class = false
		case c == '/' && !class:
			for j++; j < len(src) && src[j] >= 'a' && src[j] <= 'z'; j++ {
			}
			return j, nil
		}
	}
	return 0, at(src, i, "a pattern without an end")
}

// skipTemplate: what stands in ${…} is code like any other, with texts, patterns and comments of its own.
func skipTemplate(src string, i, deep int) (int, error) {
	if deep >= deepest {
		return 0, at(src, i, "too many texts inside of each other")
	}
	for j := i + 1; j < len(src); {
		switch {
		case src[j] == '\\':
			j += 2
		case src[j] == '`':
			return j + 1, nil
		case strings.HasPrefix(src[j:], "${"):
			_, end, err := words(src, j+2, deep+1)
			if err != nil {
				return 0, err
			}
			j = end
		default:
			j++
		}
	}
	return 0, at(src, i, "a text without an end")
}

var hashSeed = maphash.MakeSeed()

var errPage = errors.New("not a page this can read")
