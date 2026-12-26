package qmlpage

import (
	"fmt"
	"hash/maphash"
	"strings"
	"unicode"
	"unicode/utf8"
)

// page is a QML file: its words, the lines before the root object (pragma, import) and the root object.
type page struct {
	src    string
	toks   []tok
	header []*member
	root   *node
	deep   int // objects and statements around the one that is being read
}

// node is an object or a group of properties: a type (or a name such as "anchors") and what stands between its braces.
type node struct {
	typ                string
	first, open, close int // words: the first of the type, the braces
	members            []*member
	id, name           string // id and objectName, when they are plain
	in                 *member
	up                 *node
	hash               uint64
	bag                map[uint64]int
}

type memberKind uint8

const (
	mCode   memberKind = iota // a binding, a property, a function, a signal: goes by its key
	mObject                   // a child object: goes by its id, its objectName or its likeness
)

// member is one entry of an object. key is what may stand there only once ("width", "property width", "function f").
type member struct {
	kind        memberKind
	key         string
	first, last int // words, both included; last is the ";" when there is one
	declares    string
	obj         *node   // the object that is its value, the child object itself, or a group
	list        []*node // the objects of a list
	hash        uint64
}

func (p *page) word(i int) string {
	if i < 0 || i >= len(p.toks) {
		return ""
	}
	return p.src[p.toks[i].start:p.toks[i].end]
}

func (p *page) isWord(i int) bool { return i >= 0 && i < len(p.toks) && p.toks[i].kind == tokWord }

// newLine: the word is the first of its line (the end of the page counts as one).
func (p *page) newLine(i int) bool { return i >= len(p.toks) || p.toks[i].nl }

func (p *page) fail(i int, what string) error {
	where := len(p.src)
	if i < len(p.toks) {
		where = p.toks[i].start
	}
	return at(p.src, where, what)
}

// parse reads a page. What it cannot tell for certain is an error: then the page is not touched at all.
func parse(src string) (*page, error) {
	toks, err := scan(src)
	if err != nil {
		return nil, err
	}
	p := &page{src: src, toks: toks}
	i := 0
	for p.word(i) == "import" || p.word(i) == "pragma" {
		m := &member{first: i, last: i}
		for i++; i < len(toks) && !p.newLine(i) && p.word(i) != ";"; i++ {
			m.last = i
		}
		m.key = p.importKey(m)
		if p.word(i) == ";" {
			m.last = i
			i++
		}
		m.hash = p.hashOf(m.first, m.last)
		p.header = append(p.header, m)
	}
	if p.root, i, err = p.object(i); err != nil {
		return nil, err
	}
	if i != len(toks) {
		return nil, p.fail(i, "something stands after the page's object")
	}
	p.finish(p.root, nil, nil)
	return p, nil
}

// Balanced: every text, comment and bracket of a page has its end. It does not say that Engine can use the page.
func Balanced(src string) error {
	toks, err := scan(src)
	p := &page{src: src, toks: toks}
	for i := 0; err == nil && i < len(toks); {
		if toks[i].kind != tokPunct || !strings.Contains("(){}[]", p.word(i)) {
			i++
			continue
		}
		i, err = p.group(i)
	}
	return err
}

// importKey: what is imported and under which name; the version number is what may differ.
func (p *page) importKey(m *member) string {
	key := ""
	for i := m.first; i <= m.last; i++ {
		if p.toks[i].kind != tokNumber {
			key += p.word(i) + " "
		}
	}
	return key
}

func (p *page) finish(n *node, in *member, up *node) {
	n.in, n.up = in, up
	n.hash = p.hashOf(n.first, n.close)
	for _, m := range n.members {
		m.hash = p.hashOf(m.first, m.last)
		if m.obj != nil {
			p.finish(m.obj, m, n)
		}
		for _, l := range m.list {
			p.finish(l, m, n)
		}
	}
}

// hashOf: equal for the same words, whatever white space, comments and closing ";" there are.
func (p *page) hashOf(first, last int) uint64 {
	if last > first && p.word(last) == ";" {
		last--
	}
	var h maphash.Hash
	h.SetSeed(hashSeed)
	for i := first; i <= last; i++ {
		h.WriteString(p.word(i))
		h.WriteByte(0)
	}
	return h.Sum64()
}

func upper(name string) bool {
	r, _ := utf8.DecodeRuneInString(name[strings.LastIndexByte(name, '.')+1:])
	return unicode.IsUpper(r)
}

// dotted reads a.b.c and gives the word after it.
func (p *page) dotted(i int) (string, int) {
	if !p.isWord(i) {
		return "", i
	}
	name := p.word(i)
	for i++; p.word(i) == "." && p.isWord(i+1); i += 2 {
		name += "." + p.word(i+1)
	}
	return name, i
}

func (p *page) object(i int) (*node, int, error) {
	n := &node{first: i}
	n.typ, i = p.dotted(i)
	if n.typ == "" || p.word(i) != "{" {
		return nil, i, p.fail(i, "an object was expected")
	}
	return p.body(n, i)
}

// deeper: another object or statement begins inside of this one; the caller takes it back when it has been read.
func (p *page) deeper(i int) error {
	if p.deep++; p.deep > deepest {
		return p.fail(i, "too much inside of each other")
	}
	return nil
}

func (p *page) body(n *node, i int) (*node, int, error) {
	defer func() { p.deep-- }()
	if err := p.deeper(i); err != nil {
		return nil, i, err
	}
	n.open = i
	for i++; ; {
		if i >= len(p.toks) {
			return nil, i, p.fail(n.open, "a brace without an end")
		}
		switch p.word(i) {
		case "}":
			n.close = i
			return n, i + 1, nil
		case ";":
			i++
			continue
		}
		m, next, err := p.member(n, i)
		if err != nil {
			return nil, i, err
		}
		if p.word(next) == ";" {
			m.last = next
			next++
		}
		n.members = append(n.members, m)
		i = next
	}
}

var modifiers = map[string]bool{"default": true, "readonly": true, "required": true, "final": true, "virtual": true, "override": true}

func (p *page) member(n *node, i int) (*member, int, error) {
	m := &member{first: i}
	done := func(next int) (*member, int, error) {
		m.last = next - 1
		return m, next, nil
	}
	if !p.isWord(i) {
		return nil, i, p.fail(i, fmt.Sprintf("%q is not how an entry begins", p.word(i)))
	}
	j := i
	for modifiers[p.word(j)] && p.isWord(j+1) {
		j++
	}
	switch w := p.word(j); {
	case w == "property" && p.isWord(j+1):
		_, k := p.dotted(j + 1)
		if p.word(k) == "<" {
			for ; k < len(p.toks) && p.word(k) != ">"; k++ {
			}
			k++
		}
		if !p.isWord(k) {
			return nil, k, p.fail(k, "a property without a name")
		}
		m.declares = p.word(k)
		m.key = "property " + m.declares
		if p.word(k+1) != ":" {
			return done(k + 1)
		}
		next, err := p.value(m, k+2)
		if err != nil {
			return nil, k, err
		}
		return done(next)
	case j > i && p.word(j-1) == "required": // a property of the type itself
		m.key = "required " + w
		return done(j + 1)
	case j > i:
		return nil, j, p.fail(j, "not a property")
	case w == "signal" && p.isWord(i+1):
		m.declares = p.word(i + 1)
		m.key = "signal " + m.declares
		if p.word(i+2) == "(" {
			next, err := p.group(i + 2)
			if err != nil {
				return nil, i, err
			}
			return done(next)
		}
		return done(i + 2)
	case w == "function" && (p.isWord(i+1) || p.word(i+1) == "*"):
		k := i + 1
		if p.word(k) == "*" {
			k++
		}
		m.declares = p.word(k)
		m.key = "function " + m.declares
		if p.word(k+1) != "(" {
			return nil, k, p.fail(k, "a function without ()")
		}
		next, err := p.group(k + 1)
		if err != nil {
			return nil, k, err
		}
		if p.word(next) == ":" {
			_, next = p.dotted(next + 1)
		}
		if p.word(next) != "{" {
			return nil, next, p.fail(next, "a function without a body")
		}
		if next, err = p.group(next); err != nil {
			return nil, k, err
		}
		return done(next)
	case w == "component" && p.isWord(i+1) && p.word(i+2) == ":":
		m.declares = p.word(i + 1)
		m.key = "component " + m.declares
		obj, next, err := p.object(i + 3)
		if err != nil {
			return nil, i, err
		}
		m.obj = obj
		return done(next)
	case w == "enum" && p.isWord(i+1) && p.word(i+2) == "{":
		m.declares = p.word(i + 1)
		m.key = "enum " + m.declares
		next, err := p.group(i + 2)
		if err != nil {
			return nil, i, err
		}
		return done(next)
	}
	name, k := p.dotted(i)
	switch {
	case p.word(k) == ":":
		m.key = name
		if name == "id" && p.isWord(k+1) {
			n.id = p.word(k + 1)
			m.declares = n.id
			return done(k + 2)
		}
		next, err := p.value(m, k+1)
		if err != nil {
			return nil, k, err
		}
		if name == "objectName" && next == k+2 && p.toks[k+1].kind == tokText && p.src[p.toks[k+1].start] != '`' {
			n.name = p.word(k + 1)
		}
		return done(next)
	case p.word(k) == "on" && p.isWord(k+1):
		prop, l := p.dotted(k + 1)
		if p.word(l) != "{" {
			return nil, l, p.fail(l, "an object was expected")
		}
		obj, next, err := p.body(&node{first: i, typ: name + " on " + prop}, l)
		if err != nil {
			return nil, i, err
		}
		m.kind, m.obj = mObject, obj
		return done(next)
	case p.word(k) == "{":
		obj, next, err := p.body(&node{first: i, typ: name}, k)
		if err != nil {
			return nil, i, err
		}
		m.obj = obj
		if upper(name) {
			m.kind = mObject
		} else {
			m.key = name + " {}"
		}
		return done(next)
	}
	return nil, k, p.fail(k, fmt.Sprintf("%q after %s", p.word(k), name))
}

// value reads what stands after "name:": an object, a list of objects, or code.
func (p *page) value(m *member, i int) (int, error) {
	if name, k := p.dotted(i); name != "" && upper(name) && p.word(k) == "{" {
		obj, next, err := p.object(i)
		m.obj = obj
		return next, err
	}
	if p.word(i) == "[" {
		if list, next := p.objects(i); list != nil {
			m.list = list
			return next, nil
		}
	}
	return p.statement(i)
}

// objects reads [ A { … }, B { … } ], or gives nothing: then it is code.
func (p *page) objects(i int) ([]*node, int) {
	var list []*node
	for i++; ; {
		if name, k := p.dotted(i); name == "" || !upper(name) || p.word(k) != "{" {
			return nil, i
		}
		obj, next, err := p.object(i)
		if err != nil {
			return nil, i
		}
		list = append(list, obj)
		i = next
		if p.word(i) == "," {
			i++
		}
		if p.word(i) == "]" {
			return list, i + 1
		}
	}
}

// group reads from an opening bracket to the word after its closing one.
func (p *page) group(i int) (int, error) {
	var open []string
	for from := i; i < len(p.toks); i++ {
		if p.toks[i].kind != tokPunct {
			continue
		}
		switch w := p.word(i); w {
		case "(", "[", "{":
			open = append(open, w)
		case ")", "]", "}":
			if len(open) == 0 || open[len(open)-1]+w != "()" && open[len(open)-1]+w != "[]" && open[len(open)-1]+w != "{}" {
				return 0, p.fail(i, fmt.Sprintf("%q closes nothing", w))
			}
			if open = open[:len(open)-1]; len(open) == 0 {
				return i + 1, nil
			}
		}
		if len(open) == 0 {
			return 0, p.fail(from, "a bracket was expected")
		}
	}
	return 0, p.fail(i, "a bracket without an end")
}

// statement reads one statement of code and gives the word after it, a closing ";" not included.
func (p *page) statement(i int) (int, error) {
	defer func() { p.deep-- }()
	if err := p.deeper(i); err != nil {
		return 0, err
	}
	head := func(i int) (int, error) { // the (…) of if, for, while, switch, with
		if p.word(i) != "(" {
			return 0, p.fail(i, "( was expected")
		}
		return p.group(i)
	}
	inner := func(i int) (int, error) { // a statement inside of another one keeps its own ";"
		next, err := p.statement(i)
		if err == nil && p.word(next) == ";" {
			next++
		}
		return next, err
	}
	switch w := p.word(i); {
	case w == "{":
		return p.group(i)
	case w == "if" && p.isWord(i):
		next, err := head(i + 1)
		if err != nil {
			return 0, err
		}
		end, err := p.statement(next)
		if err != nil {
			return 0, err
		}
		k := end
		if p.word(k) == ";" {
			k++
		}
		if p.word(k) == "else" {
			return p.statement(k + 1)
		}
		return end, nil
	case (w == "for" || w == "while" || w == "with") && p.isWord(i):
		next, err := head(i + 1)
		if err != nil {
			return 0, err
		}
		return p.statement(next)
	case w == "do" && p.isWord(i):
		next, err := inner(i + 1)
		if err != nil {
			return 0, err
		}
		if p.word(next) != "while" {
			return 0, p.fail(next, "while was expected")
		}
		return head(next + 1)
	case w == "switch" && p.isWord(i):
		next, err := head(i + 1)
		if err != nil {
			return 0, err
		}
		return p.group(next)
	case w == "try" && p.isWord(i):
		next, err := p.group(i + 1)
		for err == nil && (p.word(next) == "catch" || p.word(next) == "finally") {
			if next++; p.word(next) == "(" {
				if next, err = p.group(next); err != nil {
					break
				}
			}
			next, err = p.group(next)
		}
		return next, err
	}
	return p.expression(i)
}

// Signs that go on with what stands before them, also from a new line on.
func goesOn(p *page, i int) bool {
	switch w := p.word(i); p.toks[i].kind {
	case tokPunct:
		return w != "{" && w != "}" && w != ")" && w != "]" && w != ";" && w != "++" && w != "--" && w != "!" && w != "~" && w != "..." && w != "@"
	case tokWord:
		return w == "instanceof" || w == "in"
	}
	return false
}

// mayEnd: a line may end after this word.
func mayEnd(p *page, i int) bool {
	w := p.word(i)
	switch p.toks[i].kind {
	case tokWord:
		return !openWords[w] || w == "in" && false
	case tokPunct:
		return w == ")" || w == "]" || w == "}" || w == "++" || w == "--"
	}
	return true
}

func (p *page) expression(i int) (int, error) {
	from := i
	if i < len(p.toks) && p.toks[i].kind == tokPunct && !strings.Contains(" ( [ { ! ~ + - ++ -- ", " "+p.word(i)+" ") {
		return 0, p.fail(i, "a value was expected")
	}
	for i < len(p.toks) {
		switch w := p.word(i); {
		case p.toks[i].kind != tokPunct:
			i++
		case w == "(" || w == "[" || w == "{":
			next, err := p.group(i)
			if err != nil {
				return 0, err
			}
			i = next
		case w == "}" || w == ")" || w == "]" || w == ";" || w == ",":
			if i == from {
				return 0, p.fail(i, "a value was expected")
			}
			return i, nil
		default:
			i++
		}
		if i >= len(p.toks) {
			break
		}
		if p.newLine(i) && mayEnd(p, i-1) && !goesOn(p, i) {
			return i, nil
		}
	}
	return 0, p.fail(from, "a value without an end")
}
