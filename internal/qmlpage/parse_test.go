package qmlpage

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func keys(n *node) string {
	var out []string
	for _, m := range n.members {
		if m.kind == mObject {
			out = append(out, "<"+m.obj.typ+">")
			continue
		}
		out = append(out, m.key)
	}
	return strings.Join(out, ", ")
}

// Every way a page of Engine or of ours writes an entry, and where the code of one ends when no ";" says so.
func TestParseFindsWhereEachEntryEnds(t *testing.T) {
	const src = `pragma ComponentBehavior: Bound
import QtQuick 2.12
import "Base" as Own; import "a.js" as Js
/* a page */
Item {
	id: page
	property int count: 1; property var map: ({a: 1, b: "}"})
	default property alias rows: list.data
	readonly property list<Item> many: [ Item { width: 1 }, Item {} ]
	required property int index
	required modelData
	signal done
	signal moved(real x, var y)
	enum Mode { One, Two = 5 }
	component Dot: Rectangle { radius: 2 }
	width: parent
		? parent.width
		: 0
	height: count +
		1
	property: "opacity"
	anchors { left: parent.left; leftMargin: 3 }
	anchors.right: parent.right
	font.pixelSize: a / b / c
	NumberAnimation on opacity { to: 1 }
	Behavior on x { enabled: false }
	delegate: Own.Row { text: /[/"]+/.test(modelData) ? "a//b" : ` + "`${x ? `}` : \"`\"}`" + ` }
	onClicked: if (a) { b() } else if (c) d()
	else e()
	onPressed: for (let i = 0; i < 3; i++)
		go(i)
	onMoved: function(x, y) { page.count = x }
	Component.onCompleted: {
		const f = v => { return v }
		f(1)
	}
	onDone: () => {
		page.count++
	}
	function plain(a, b) { return a / b }
	function typed(a: int): string { return "" + a }
	Text { text: "x" } Text { text: "y" }
	value: cond && !other ||
		(third)
	list: [1, 2,
		3]
	model: Planck.x.y[0]
		.filter(v => v > 1)
	last: -1
	-1
}
`
	p, err := parse(src)
	if err != nil {
		t.Fatal(err)
	}
	want := "id, property count, property map, property rows, property many, property index, required modelData, signal done, signal moved, enum Mode, component Dot, width, height, property, anchors {}, " +
		"anchors.right, font.pixelSize, <NumberAnimation on opacity>, <Behavior on x>, delegate, onClicked, onPressed, onMoved, Component.onCompleted, onDone, function plain, function typed, <Text>, <Text>, value, list, model, last"
	if got := keys(p.root); got != want {
		t.Errorf("entries:\n%s\nwant:\n%s", got, want)
	}
	if len(p.header) != 4 || p.root.id != "page" || len(p.root.members[4].list) != 2 {
		t.Errorf("%d lines before the object, id %q, %d objects in the list", len(p.header), p.root.id, len(p.root.members[4].list))
	}
	if m := p.root.members[len(p.root.members)-1]; p.src[p.toks[m.first].start:p.toks[m.last].end] != "last: -1\n\t-1" {
		t.Errorf("a line that begins with an operator goes on: %q", p.src[p.toks[m.first].start:p.toks[m.last].end])
	}
}

// What is not certain is refused, never guessed.
func TestParseRefusesWhatItCannotRead(t *testing.T) {
	for _, src := range []string{"", "import QtQuick", "Item {", "Item { width: }", "Item { width: 1 } Item {}", "Item { a: \"x }", "Item { a: (1] }",
		"Item { 1: 2 }", "Item { function () {} }", "Item { width 3 }", "Item { a: /* }", "Item { a: `${b }", "<<<<<<< a\nItem {}", "Item { a: b # c }", "Item { readonly width: 3 }", "Item { width: = 3 }", "Item { width: * 3 }"} {
		if _, err := parse(src); err == nil {
			t.Errorf("%q was read", src)
		}
	}
}

// What stands in ${…} is code: its texts, patterns and comments may hold any sign.
func TestCodeInATextIsReadAsCode(t *testing.T) {
	for _, value := range []string{"`${/`/.test(v) ? \"tick\" : 'no'}`", "`${/* } */ v}`", "`${/}/.exec(v)}`", "`a${ [1, {b: \"}\"}].map(x => { return `${x}}` }) }b`",
		"`${v // }\n}`", "`\\`${v}`", "`${/[`}/]/g.test(v)}$`"} {
		p, err := parse("Item {\n    text: " + value + "\n    other: 1\n}")
		if err != nil {
			t.Errorf("%s: %v", value, err)
		} else if got := keys(p.root); got != "text, other" {
			t.Errorf("%s: read as %s", value, got)
		}
	}
}

// Each level costs stack: a page that never ends going deeper is refused instead of ending the program.
func TestWhatGoesTooDeepIsRefused(t *testing.T) {
	const n = 100000
	for what, src := range map[string]string{
		"objects":    strings.Repeat("Item{", n) + strings.Repeat("}", n),
		"groups":     "Item{" + strings.Repeat("a{", n) + strings.Repeat("}", n) + "}",
		"values":     strings.Repeat("Item{a:", n) + "1" + strings.Repeat("}", n),
		"components": strings.Repeat("Item{component A:", n) + "Item{}" + strings.Repeat("}", n),
		"statements": "Item{a:" + strings.Repeat("if(a)", n) + "a}",
		"others":     "Item{a:" + strings.Repeat("if(a)a;else ", n) + "a}",
		"loops":      "Item{a:" + strings.Repeat("do ", n) + "a}",
		"texts":      "Item{a:" + strings.Repeat("`${", n) + strings.Repeat("}`", n) + "}",
	} {
		if _, err := parse(src); err == nil {
			t.Errorf("%s: %d of them inside of each other were read", what, n)
		}
	}
	// Lists that hold something else at their end are code; they are not read again and again on the way back.
	src := strings.Repeat("Item{a:[", 300) + "1" + strings.Repeat(",1]}", 300)
	if _, err := parse(src); err != nil {
		t.Error(err)
	}
	if _, err := parse(strings.Repeat("Item{", 300) + strings.Repeat("}", 300)); err != nil {
		t.Error(err)
	}
}

// Every page there is: the Mods of the Hub, our own ones, and, where QMLPAGE_CORPUS names folders, the official ones and those of
// every version. Reading must also be complete: each word belongs to exactly one entry.
func TestParseReadsEveryPage(t *testing.T) {
	roots := append(filepath.SplitList(os.Getenv("QMLPAGE_CORPUS")), "../../tools/ui-mod", "../../docs/mods/src")
	n := 0
	for _, root := range roots {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".qml") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch filepath.Base(path) {
			// These are members injected into existing objects by build_packs.py.
			// Parse the whole fragment and check coverage, just like a normal page.
			case "settings_copy.qml", "auto_mix.qml",
				"performance_settings.qml", "performance_controller.qml",
				"performance_guide.qml", "performance_mix.qml",
				"performance_key_controller.qml", "performance_key_screen.qml",
				"performance_relay.qml", "performance_relay_main.qml":
				data = []byte("import QtQuick\nItem {\n" + string(data) + "\n}\n")
			}
			n++
			p, err := parse(string(data))
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}
			checkComplete(t, path, p, p.root)
			return nil
		})
	}
	t.Logf("%d pages", n)
	if n < 20 {
		t.Errorf("only %d pages found", n)
	}
}

func checkComplete(t *testing.T, path string, p *page, n *node) {
	next := n.open + 1
	seen := map[string]bool{}
	for _, m := range n.members {
		for next < m.first && p.word(next) == ";" {
			next++
		}
		if m.first != next {
			t.Errorf("%s: between two entries of %s: %v", path, n.typ, p.fail(next, p.word(next)))
		}
		next = m.last + 1
		if m.key != "" {
			if seen[m.key] {
				t.Logf("%s: %s twice in %s", path, m.key, n.typ)
			}
			seen[m.key] = true
		}
		if m.obj != nil {
			checkComplete(t, path, p, m.obj)
		}
		for _, l := range m.list {
			checkComplete(t, path, p, l)
		}
	}
	for next < n.close && p.word(next) == ";" {
		next++
	}
	if next != n.close {
		t.Errorf("%s: before the end of %s: %v", path, n.typ, p.fail(next, p.word(next)))
	}
}

// Every page of every Mod that we offer: Engine does not load a page with a mistake in it, and the Mod says nothing about it.
func TestEveryPageOfOurModsIsReadable(t *testing.T) {
	mods, pages := "../../docs/mods", 0
	read := func(where, src string) {
		pages++
		if _, err := parse(src); err != nil {
			t.Errorf("%s: %v", where, err)
		}
	}
	if err := filepath.WalkDir(filepath.Join(mods, "src"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".qml") {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			read(path, string(raw))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	packages, err := filepath.Glob(filepath.Join(mods, "packages", "*.tar.gz"))
	if err != nil || len(packages) == 0 {
		t.Fatal("no packages", err)
	}
	for _, path := range packages {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(path, err)
		}
		for in := tar.NewReader(gz); ; {
			h, err := in.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(path, err)
			}
			if strings.HasSuffix(h.Name, ".qml") {
				raw, err := io.ReadAll(in)
				if err != nil {
					t.Fatal(path, err)
				}
				read(filepath.Base(path)+" "+h.Name, string(raw))
			}
		}
	}
	if pages < 50 {
		t.Errorf("only %d pages found", pages)
	}
}
