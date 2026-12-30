package qmlpage

import (
	"strings"
	"testing"
)

func carry(t *testing.T, old, theirs, ours string, versions ...string) (string, Report) {
	t.Helper()
	got, r, err := Carry(old, theirs, ours, versions...)
	if err != nil {
		t.Fatalf("%v", err)
	}
	return got, r
}

const oldPage = `import QtQuick 2.0

Item {
    id: page
    property int gap: 8
    width: 100
    height: 40

    Row {
        id: line
        spacing: page.gap

        Text {
            id: title
            text: deck.title
            color: "white"
        }

        Item {
            objectName: "Badge"
            width: 20
        }

        Text {
            text: deck.artist
            color: "grey"
        }
    }

    function show(what) {
        title.text = what
        return true
    }
}
`

func change(t *testing.T, src string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if strings.Count(src, pairs[i]) != 1 {
			t.Fatalf("%q stands %d times in the page", pairs[i], strings.Count(src, pairs[i]))
		}
		src = strings.Replace(src, pairs[i], pairs[i+1], 1)
	}
	return src
}

func same(a, b string) bool {
	return strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ")
}

// A page of a Mod for this very version, and one whose page we have not touched since, stays byte for byte what its author wrote.
func TestCarryLeavesAPageAloneThatNothingHasChangedUnder(t *testing.T) {
	theirs := change(t, oldPage, "width: 100", "width:   120 // wide", `color: "grey"`, `color: "red"`)
	if got, r := carry(t, oldPage, theirs, oldPage); got != theirs || r.Carried != 0 || len(r.Left) != 0 {
		t.Errorf("changed: %+v\n%s", r, got)
	}
	reflowed := strings.ReplaceAll(oldPage, "\n\n", "\n// ours\n")
	if got, r := carry(t, oldPage, theirs, reflowed); got != theirs || r.Carried != 0 {
		t.Errorf("a comment of ours is no change: %+v\n%s", r, got)
	}
	if got, r := carry(t, oldPage, oldPage, change(t, oldPage, "width: 100", "width: 5")); !strings.Contains(got, "width: 5\n") || r.Carried != 1 {
		t.Errorf("a page the Mod has not touched becomes ours: %+v\n%s", r, got)
	}
}

// The heart of it: what the Mod changed and what we changed since are both there.
func TestCarryBringsBothSidesTogether(t *testing.T) {
	theirChanges := []string{
		"width: 100", "width: 300",
		"            color: \"white\"\n", "            color: \"gold\"\n            font.bold: true\n",
		"        return true\n", "        beep()\n        return true\n",
	}
	ourChanges := []string{
		"import QtQuick 2.0\n", "import QtQuick 2.0\nimport Planck 1.0\n",
		"    height: 40\n", "    height: 44\n    // shown while a song is measured\n    property bool scBusy: false\n",
		"            width: 20\n", "            width: page.scBusy ? 30 : 20\n            Rectangle { id: dot; anchors.fill: parent }\n",
		"            text: deck.artist\n", "            text: deck.artist\n            visible: !page.scBusy\n",
		"    function show(what) {\n", "    function show(what) {\n        if (!what) return false\n",
		"\n}\n", "\n    Timer {\n        id: tick\n        onTriggered: page.show(\"x\")\n    }\n}\n",
	}
	theirs, ours := change(t, oldPage, theirChanges...), change(t, oldPage, ourChanges...)
	// A new object comes beside the object it stands behind in ours; a function between the two does not count.
	timer := "    Timer {\n        id: tick\n        onTriggered: page.show(\"x\")\n    }\n"
	want := change(t, change(t, theirs, ourChanges...), timer, "", "    function show(what) {\n", timer+"    function show(what) {\n")
	got, r := carry(t, oldPage, theirs, ours)
	if !same(got, want) || len(r.Left) != 0 || r.Carried != 7 {
		t.Errorf("%+v\n%s\nwant\n%s", r, got, want)
	}
	if !strings.Contains(got, "    // shown while a song is measured\n    property bool scBusy: false\n") {
		t.Errorf("the comment and the indentation of a line of ours come along:\n%s", got)
	}
	again, r := carry(t, ours, got, ours)
	if again != got || r.Carried != 0 {
		t.Errorf("carried over once more nothing changes: %+v\n%s", r, again)
	}
}

// What the Mod has replaced or taken away stays the Mod's, and so does what both have changed.
func TestCarryLeavesTheModWhatItHasMadeItsOwn(t *testing.T) {
	theirs := change(t, oldPage,
		"        Item {\n            objectName: \"Badge\"\n            width: 20\n        }\n\n", "",
		"    height: 40\n", "    height: 60\n",
		"        title.text = what\n        return true\n", "        return shout(what)\n")
	ours := change(t, oldPage,
		"            width: 20\n", "            width: 24\n            Text { text: page.gap }\n",
		"    height: 40\n", "    height: 44\n",
		"        title.text = what\n        return true\n", "        title.text = what || \"\"\n        return !!what\n",
		"    property int gap: 8\n", "    property int gap: 6\n")
	got, r := carry(t, oldPage, theirs, ours)
	if want := change(t, theirs, "gap: 8", "gap: 6"); got != want {
		t.Errorf("%+v\n%s\nwant\n%s", r, got, want)
	}
	if len(r.Left) != 2 || r.Carried != 1 {
		t.Errorf("%+v", r)
	}
}

// Both have changed one line, but not the same words of it.
func TestCarryMixesWordsOfOneLine(t *testing.T) {
	old := "Item {\n    function q(rgb, low) {\n        query = \"rgb=\" + (rgb ? \"1\" : \"0\") + \"&low=\" + low + suffix\n        return query\n    }\n    visible: a && b.c && d\n}\n"
	theirs := change(t, old, "(rgb ? \"1\"", "((rgb || blue) ? \"1\"", "visible: a && b.c && d", "visible: a && d")
	ours := change(t, old, "+ low + suffix", "+ low + fade + suffix", "function q(rgb, low) {\n", "function q(rgb, low) {\n        const fade = low ? \"&f\" : \"\"\n", "&& d\n", "&& d(1)\n")
	got, r := carry(t, old, theirs, ours)
	for _, want := range []string{"((rgb || blue) ? \"1\" : \"0\")", "+ low + fade + suffix", "const fade = low ? \"&f\" : \"\"", "visible: a && d(1)"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing: %+v\n%s", want, r, got)
		}
	}
}

// A line of ours that needs something the Mod has taken away goes with it, and one that takes away what the Mod needs does not happen.
func TestCarryLeavesNoNameWithoutADeclaration(t *testing.T) {
	theirs := change(t, oldPage,
		"        Item {\n            objectName: \"Badge\"\n            width: 20\n        }\n\n", "",
		"            color: \"grey\"\n", "            color: \"grey\"\n            opacity: page.gap / 8\n")
	ours := change(t, oldPage,
		"            width: 20\n", "            id: badge\n            property bool holds: true\n            width: 20\n",
		"            color: \"white\"\n", "            color: \"white\"\n            visible: !badge.holds\n",
		"    property int gap: 8\n", "", "spacing: page.gap", "spacing: 8")
	got, r := carry(t, oldPage, theirs, ours)
	if strings.Contains(got, "badge") || !strings.Contains(got, "property int gap: 8") || !strings.Contains(got, "opacity: page.gap / 8") {
		t.Errorf("%+v\n%s", r, got)
	}
}

// Ours has put an old object into a new one: it must not be there twice, and what the Mod has changed in it must not be lost.
func TestCarryMovesWhatOursHasWrapped(t *testing.T) {
	wrap := []string{
		"        Text {\n            id: title\n            text: deck.title\n            color: \"white\"\n        }\n",
		"        Column {\n            id: scStack\n            Text {\n                id: title\n                text: deck.title\n                color: \"white\"\n            }\n            Text { text: \"2\" }\n        }\n",
	}
	ours := change(t, oldPage, wrap...)
	theirs := change(t, oldPage, "width: 100", "width: 300")
	got, r := carry(t, oldPage, theirs, ours)
	if strings.Count(got, "id: title") != 1 || !strings.Contains(got, "id: scStack") || !strings.Contains(got, "width: 300") {
		t.Errorf("%+v\n%s", r, got)
	}
	theirs = change(t, oldPage, `color: "white"`, `color: "gold"`)
	if got, r = carry(t, oldPage, theirs, ours); !same(got, strings.Replace(ours, `"white"`, `"gold"`, 1)) || len(r.Left) != 0 {
		t.Errorf("what the Mod has changed in it goes along: %+v\n%s", r, got)
	}
	theirs = change(t, oldPage, wrap[0], "") // the Mod does without it: it does not come back in something new
	if got, r = carry(t, oldPage, theirs, ours); strings.Contains(got, "id: scStack") || len(r.Left) != 1 {
		t.Errorf("%+v\n%s", r, got)
	}
	// The Mod has wrapped it, and ours has changed what is in it.
	theirs = change(t, oldPage, wrap[0], strings.ReplaceAll(wrap[1], "scStack", "own"))
	ours = change(t, oldPage, "            color: \"white\"\n", "            color: \"white\"\n            elide: Text.ElideRight\n")
	if got, r = carry(t, oldPage, theirs, ours); strings.Count(got, "elide: Text.ElideRight") != 1 || strings.Count(got, "id: title") != 1 || !strings.Contains(got, "id: own") {
		t.Errorf("%+v\n%s", r, got)
	}
}

// A Mod page that was made of one version and has copied a function of a later one: the copy is ours, so the newest one takes its place.
func TestCarryTakesACopyOfAnotherVersionForOurs(t *testing.T) {
	put := func(body string) string {
		return change(t, oldPage, "    function show(what) {\n", "    function scPick(decks) {\n        "+body+"\n    }\n\n    function show(what) {\n")
	}
	between, ours := put("return decks[0]"), put("return decks.find(d => !d.plays) || 0")
	theirs := change(t, between, "width: 100", "width: 300")
	got, r := carry(t, oldPage, theirs, ours, between)
	if !strings.Contains(got, "decks.find") || strings.Count(got, "function scPick") != 1 {
		t.Errorf("%+v\n%s", r, got)
	}
	theirs = change(t, theirs, "return decks[0]", "return decks[1]") // the Mod's own way
	if got, r = carry(t, oldPage, theirs, ours, between); got != theirs {
		t.Errorf("%+v\n%s", r, got)
	}
}

// The same thing in two ways of writing is one thing.
func TestCarryDoesNotSayAThingTwice(t *testing.T) {
	theirs := change(t, oldPage, "            width: 20\n", "            width: 20\n            anchors { left: parent.left; top: parent.top }\n")
	ours := change(t, oldPage, "            width: 20\n", "            width: 20\n            anchors.left: line.left\n")
	if got, r := carry(t, oldPage, theirs, ours); got != theirs || len(r.Left) != 1 {
		t.Errorf("%+v\n%s", r, got)
	}
}

// One line, several entries: what is put in or taken out keeps the rest readable.
func TestCarryInOneLine(t *testing.T) {
	old := "Item { Rectangle { width: 3; height: 14; color: a } }\n"
	theirs := "Item { Rectangle { width: 5; height: 14; color: a } }\n"
	got, r := carry(t, old, theirs, "Item { Rectangle { width: 3; height: 15; radius: 2 ; opacity: 1 } }\n")
	p, err := parse(got)
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if k := keys(p.root.children()[0]); k != "width, height, radius, opacity" || !strings.Contains(got, "width: 5;") || !strings.Contains(got, "height: 15") {
		t.Errorf("%s %+v\n%s", k, r, got)
	}
}

func TestCarryRefusesAPageItCannotRead(t *testing.T) {
	for _, theirs := range []string{"Item { width: }", "<<<<<<< x", ""} {
		if _, _, err := Carry(oldPage, theirs, oldPage); err == nil {
			t.Errorf("%q was carried over", theirs)
		}
	}
}

func TestNearestFindsTheVersionAPageWasMadeOf(t *testing.T) {
	v2 := change(t, oldPage, "height: 40", "height: 41")
	v3 := change(t, v2, "gap: 8", "gap: 9")
	for want, v := range []string{oldPage, v2, v3} {
		if got := Nearest(change(t, v, `color: "grey"`, "\tcolor:   \"red\""), []string{oldPage, v2, v3}); got != want {
			t.Errorf("a page made of version %d was taken for one of %d", want, got)
		}
	}
	if got := Nearest(oldPage, []string{oldPage, oldPage}); got != 1 {
		t.Errorf("of two equal versions the later one counts, not %d", got)
	}
	if Nearest(oldPage, nil) != -1 {
		t.Error("no version, no answer")
	}
}

// Two statements that theirs has in one line and ours in two (the XDJ-AZ theme 3.1.3 on 5.4.0.5: Engine refused the whole page), and
// the other way round. Between two words the line break is ours' where the words are.
func TestLineBreaksAreOursAtOurWords(t *testing.T) {
	page := func(code string) string { return "Item {\n\tfunction draw() {" + code + "}\n}\n" }
	for name, c := range map[string]struct{ old, theirs, ours, want string }{
		"new statement before one in the same line": {
			page(" query = low + mid\n\t\tlast = 1 "), page(" query = low + mid + blue\n\t\tlast = 1 "),
			page("\n\t\tconst fade = wave ? low : \"\"\n\t\tquery = low + mid + fade\n\t\tlast = 1 "), ""},
		"new statement before a line that theirs changed": {
			page(" query = low; last = 1 "), page(" query = blue; last = 1 "),
			page("\n\t\tconst fade = wave ? low : \"\"\n\t\tquery = low; last = 1 "), page("\n const fade = wave ? low : \"\"\n query = blue; last = 1 ")},
		"new line before a line that theirs changed": {
			page("\n\t\tlow = 1\n\t\tquery = low + 1\n\t"), page("\n\t\tlow = 1\n\t\tquery = (low || blue) + 1\n\t"),
			page("\n\t\tlow = 1\n\t\tconst fade = wave ? low : \"\"\n\t\tquery = low + 1 + fade\n\t"),
			page("\n low = 1\n const fade = wave ? low : \"\"\n query = (low || blue) + 1 + fade\n")},
		"a statement less": {
			page(" a = 1\n\t\tb = 2; c = 3; d = 4 "), page(" a = 1\n\t\tb = 2; c = 3; d = 5 "),
			page("\n\t\ta = 1\n\t\tc = 3; d = 4 "), page(" a = 1\n c = 3; d = 5 ")},
		"a word in the place of a statement": {
			page(" go()\n\t\tmove(1); x = 1 "), page(" go()\n\t\tmove(1); x = 2 "),
			page(" return move(1); x = 1 "), page(" return move(1); x = 2 ")},
	} {
		got, r, err := Carry(c.old, c.theirs, c.ours)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if c.want == "" { // both changed the same words: theirs stays
			if len(r.Left) != 1 || strings.Contains(got, "fade") {
				t.Errorf("%s: left %q\n%s", name, r.Left, got)
			}
			continue
		}
		if squeeze(got) != squeeze(c.want) {
			t.Errorf("%s:\n%s\nwanted\n%s", name, got, c.want)
		}
	}
}

// squeeze takes white space together, a line break is still one.
func squeeze(s string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// Two Mods that change the same screen each start and stop something of their own with it (#603: Track Tags dropped Automix DJ's
// loading of its settings and Open Decks Manager's hands on the Control Center). Both run; neither a "return" nor an error in one ends the other.
func TestCarryRunsBothStartHandlers(t *testing.T) {
	theirs := change(t, oldPage,
		"    property int gap: 8\n", "    property int gap: 8\n    function boot() {}\n    Component.onCompleted: boot()\n    Component.onDestruction: {\n        if (!line) return\n        line.visible = false\n    }\n")
	ours := change(t, oldPage,
		"    height: 40\n", "    height: 40\n    function load() {}\n    function drop() {}\n    Component.onCompleted: { if (!page.gap) return; load() }\n    Component.onDestruction: function() { drop() }\n")
	said := func(step string) string {
		return "catch (e) { console.warn(\"EngineX Mods: a " + step + " step failed: \" + e + (e && e.fileName ? \" (\" + e.fileName + \":\" + e.lineNumber + \")\" : \"\")) }"
	}
	got, r := carry(t, oldPage, theirs, ours)
	if len(r.Left) != 0 {
		t.Fatalf("left out: %q\n%s", r.Left, got)
	}
	for _, want := range []string{
		"Component.onCompleted: {\ntry { (() => {\n{ if (!page.gap) return; load() }\n})(); } " + said("start") + "\ntry { (() => {\nboot()\n})(); } " + said("start") + "\n}",
		"Component.onDestruction: {\ntry { (function() { drop() })(); } " + said("stop") + "\ntry { (() => {\n{\n        if (!line) return\n        line.visible = false\n    }\n})(); } " + said("stop") + "\n}",
		"function boot() {}", "function load() {}", "function drop() {}",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("%q stands %d times:\n%s", want, strings.Count(got, want), got)
		}
	}
	for _, key := range []string{"Component.onCompleted", "Component.onDestruction"} {
		if n := strings.Count(got, key); n != 1 {
			t.Errorf("%s stands %d times:\n%s", key, n, got)
		}
	}
	// A third Mod on top of the two keeps all of them.
	third := change(t, oldPage, "    property int gap: 8\n", "    property int gap: 8\n    Component.onCompleted: arrowed()\n    function arrowed() {}\n")
	all, r := carry(t, oldPage, third, got)
	if len(r.Left) != 0 {
		t.Fatalf("left out: %q\n%s", r.Left, all)
	}
	for _, want := range []string{"load()", "boot()", "arrowed()", "drop()", "line.visible = false"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is missing:\n%s", want, all)
		}
	}
	// What the official page had before both changed it is not run twice.
	old := change(t, oldPage, "    height: 40\n", "    height: 40\n    Component.onCompleted: show(1)\n")
	got, r = carry(t, old, change(t, old, "show(1)", "show(2)"), change(t, old, "show(1)", "show(3)"))
	if len(r.Left) != 1 || strings.Contains(got, "show(3)") || !strings.Contains(got, "show(2)") {
		t.Errorf("%q\n%s", r.Left, got)
	}
}

func TestCarryLifecycleNullThrowHasSafeDiagnosticGuard(t *testing.T) {
	theirs := change(t, oldPage, "    height: 40\n", "    height: 40\n    Component.onCompleted: { ran = true }\n")
	ours := change(t, oldPage, "    height: 40\n", "    height: 40\n    Component.onCompleted: { throw null }\n")
	got, _ := carry(t, oldPage, theirs, ours)
	if !strings.Contains(got, "e && e.fileName ?") {
		t.Fatalf("null lifecycle throws still use unsafe diagnostic formatting:\n%s", got)
	}
}
