package mods

import (
	"compress/gzip"
	"encoding/json"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// testdata/pages is the interface of three versions in small: en is the pack of today, official Engine's own pages, versions what we
// released before. pages.json.gz is what tools/ui-mod/page_history.py makes of them (test_page_history.py makes it again).
func carryUI(t *testing.T) (ui string, m *Manager) {
	t.Helper()
	ui = filepath.Join(t.TempDir(), "ui")
	if err := copyDir(filepath.Join("testdata", "pages", "en"), filepath.Join(ui, "packs", "en")); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(filepath.Join("testdata", "pages", "pages.json.gz"), filepath.Join(ui, "packs", "pages.json.gz")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ui, ".pack-id"), "pack-of-today\n")
	return ui, NewManager("", ui)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := writeStaged(path, text); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func page(t *testing.T, version string, changes ...string) string {
	t.Helper()
	return edited(t, read(t, "testdata", "pages", version, "Skins/View/Bar.qml"), changes...)
}

func edited(t *testing.T, text string, changes ...string) string {
	t.Helper()
	for i := 0; i < len(changes); i += 2 {
		if strings.Count(text, changes[i]) != 1 {
			t.Fatalf("%q stands %d times in the page", changes[i], strings.Count(text, changes[i]))
		}
		text = strings.Replace(text, changes[i], changes[i+1], 1)
	}
	return text
}

func addMod(t *testing.T, ui, id string, files map[string]string) {
	t.Helper()
	man := Manifest{ID: id, Name: "The " + id, Version: "1", QMLFiles: map[string]string{}}
	for dst, text := range files {
		src := strings.ReplaceAll(dst, "/", "_")
		write(t, filepath.Join(filepath.Dir(ui), "mods", id, src), text)
		man.QMLFiles[src] = dst
	}
	data, err := json.Marshal(man)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(filepath.Dir(ui), "mods", id, "mod.json"), string(data))
}

func enable(t *testing.T, m *Manager, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := m.SetModEnabled(id, true); err != nil {
			t.Fatal(err)
		}
	}
}

// writeHistory: pages.json.gz of a pack whose page is now, with whole pages for the older versions.
func writeHistory(t *testing.T, ui, page, now string, older map[string]string) {
	t.Helper()
	var entry pageEntry
	for v, text := range older {
		var e []json.RawMessage
		for _, part := range []any{0, strings.Count(now, "\n"), text} {
			raw, err := json.Marshal(part)
			if err != nil {
				t.Fatal(err)
			}
			e = append(e, raw)
		}
		entry.Old = append(entry.Old, pageVersion{V: v, Sum: crc32.ChecksumIEEE([]byte(text)), E: [][]json.RawMessage{e}})
	}
	data, err := json.Marshal(map[string]any{"v": 1, "pages": map[string]pageEntry{page: entry}})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	z := gzip.NewWriter(&b)
	if _, err := z.Write(data); err != nil || z.Close() != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ui, "packs", "pages.json.gz"), b.String())
}

func theMod(t *testing.T, m *Manager, id string) Mod {
	t.Helper()
	list, err := m.Discover()
	if err != nil {
		t.Fatal(err)
	}
	for _, mod := range list {
		if mod.ID == id {
			return mod
		}
	}
	t.Fatalf("no Mod %s", id)
	return Mod{}
}

const bar = "Skins/View/Bar.qml"

func contains(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if strings.Count(text, w) != 1 {
			t.Errorf("%q stands %d times in\n%s", w, strings.Count(text, w), text)
		}
	}
}

// A Mod made for 5.4.0.1 in the version of today: its own change is there, and so is everything the page has got since. Before, its
// copy of the old page took the place of the new one, and Track Gain, the translation and the small layout were gone until its
// author had built it anew.
func TestAModOfAnOlderVersionHasWhatIsNewInThisOne(t *testing.T) {
	ui, m := carryUI(t)
	theirs := page(t, "versions/v5.4.0.1", `color: "white"`, `color: "gold"`, "width: 100", "width: 300")
	addMod(t, ui, "theme", map[string]string{bar: theirs, "EngineXMods/theme/Panel.qml": "Item { }\n"})
	enable(t, m, "theme")
	got := read(t, ui, "mods-overlay", bar)
	contains(t, got, `color: "gold"`, "width: 300", "root.scT(deck.title)", "root.scUIScale < 0.9", "property int scGain: 0 // Track Gain", `objectName: "EngineX_Gain"`, "visible: !bar.scSmall")
	if panel := read(t, ui, "mods-overlay", "EngineXMods/theme/Panel.qml"); panel != "Item { }\n" {
		t.Errorf("a page of the Mod itself is not touched: %q", panel)
	}
	if c := theMod(t, m, "theme").Carried; c == nil || c.Pages != 1 || c.Since != "5.4.0.1" || c.Left != 0 || len(c.AsIs) != 0 {
		t.Errorf("the console is told %+v", c)
	}
}

// Made of the page of today, and for a unit whose pack knows nothing of older versions: the copy is used as its author wrote it.
func TestAModOfThisVersionStaysAsItsAuthorWroteIt(t *testing.T) {
	ui, m := carryUI(t)
	theirs := page(t, "en", `color: "white"`, `color:   "gold" // mine`)
	addMod(t, ui, "theme", map[string]string{bar: theirs, "Skins/View/Other.qml": "Item { width: 3 }\n"})
	enable(t, m, "theme")
	if got := read(t, ui, "mods-overlay", bar); got != theirs {
		t.Errorf("changed:\n%s", got)
	}
	if got := read(t, ui, "mods-overlay", "Skins/View/Other.qml"); got != "Item { width: 3 }\n" {
		t.Errorf("a page of Engine's own that nobody has changed: %q", got)
	}
	if c := theMod(t, m, "theme").Carried; c != nil {
		t.Errorf("nothing was carried over, but the console is told %+v", c)
	}
	for _, broken := range []string{"", "not a gzip file"} {
		ui, m := carryUI(t)
		if write(t, filepath.Join(ui, "packs", "pages.json.gz"), broken); broken == "" {
			os.Remove(filepath.Join(ui, "packs", "pages.json.gz"))
		}
		old := page(t, "versions/v5.4.0.1", `color: "white"`, `color: "gold"`)
		addMod(t, ui, "theme", map[string]string{bar: old})
		enable(t, m, "theme")
		if got := read(t, ui, "mods-overlay", bar); got != old {
			t.Errorf("without the older versions (%q) the copy is all there is:\n%s", broken, got)
		}
	}
}

// Engine's own page was changed by us once and is not any more: the pack has none, but the Mod's copy of ours still gets Engine's.
func TestAModOfAPageThatIsEnginesOwnAgain(t *testing.T) {
	ui, m := carryUI(t)
	const clock = "Skins/View/Clock.qml"
	addMod(t, ui, "clock", map[string]string{clock: edited(t, read(t, "testdata/pages/versions/v5.4.0.1", clock), "id: clock\n", "id: clock\n        color: \"red\"\n")})
	enable(t, m, "clock")
	contains(t, read(t, ui, "mods-overlay", clock), `text: "12:00"`, `color: "red"`)
}

// A page this cannot read is used as it is, and the console says so.
func TestAPageThatCannotBeReadIsUsedAsItIs(t *testing.T) {
	ui, m := carryUI(t)
	theirs := page(t, "versions/v5.4.0.1", "width: 100", "width: = 100")
	addMod(t, ui, "odd", map[string]string{bar: theirs})
	enable(t, m, "odd")
	if got := read(t, ui, "mods-overlay", bar); got != theirs {
		t.Errorf("changed:\n%s", got)
	}
	if c := theMod(t, m, "odd").Carried; c == nil || c.Pages != 0 || !slices.Equal(c.AsIs, []string{"Bar.qml"}) {
		t.Errorf("the console is told %+v", c)
	}
}

// Two Mods on one screen work together, whichever versions they are made of. Before, the last one by its ID hid the other.
func TestTwoModsShareAScreen(t *testing.T) {
	ui, m := carryUI(t)
	addMod(t, ui, "colours", map[string]string{bar: page(t, "versions/v5.4.0.1", `color: "white"`, `color: "gold"`)})
	addMod(t, ui, "load", map[string]string{bar: page(t, "en", "    Row {\n", "    Text { id: load; text: \"7 %\" }\n    Row {\n")})
	addMod(t, ui, "wide", map[string]string{bar: page(t, "official", "width: 100", "width: 300", `color: "white"`, `color: "blue"`)})
	enable(t, m, "colours", "load")
	contains(t, read(t, ui, "mods-overlay", bar), `color: "gold"`, `text: "7 %"`, "property int scGain: 0", "root.scT(deck.title)")
	for _, id := range []string{"colours", "load"} {
		if h := theMod(t, m, id).HiddenBy; len(h) != 0 {
			t.Errorf("%s is said to be hidden by %v", id, h)
		}
	}
	enable(t, m, "wide") // both change the colour: the last one by ID has the word, as before
	contains(t, read(t, ui, "mods-overlay", bar), `color: "blue"`, "width: 300", `text: "7 %"`, "property int scGain: 0")
	if err := m.SetModEnabled("load", false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, ui, "mods-overlay", bar); strings.Contains(got, "7 %") || !strings.Contains(got, `color: "blue"`) {
		t.Errorf("a Mod that is off is still there:\n%s", got)
	}
	// Engine's own page, and no text of it in the pack: there is nothing to put the two together on, the last one hides the first.
	ui, m = carryUI(t)
	addMod(t, ui, "a", map[string]string{"Skins/View/Time.qml": "Item { width: 1 }\n"})
	addMod(t, ui, "b", map[string]string{"Skins/View/Time.qml": "Item { width: 2 }\n"})
	enable(t, m, "a", "b")
	if got := read(t, ui, "mods-overlay", "Skins/View/Time.qml"); got != "Item { width: 2 }\n" {
		t.Errorf("%q", got)
	}
	if h := theMod(t, m, "a").HiddenBy; !slices.Equal(h, []string{"The b"}) {
		t.Errorf("hidden by %v", h)
	}
}

// An ordinary start writes nothing (#514); after an update of the interface the pages are made anew, by themselves, before Engine reads
// them (engine-ui-guard asks for it with the pack's name).
func TestTheScreensAreMadeAnewForANewInterface(t *testing.T) {
	ui, m := carryUI(t)
	addMod(t, ui, "theme", map[string]string{bar: page(t, "versions/v5.4.0.1", `color: "white"`, `color: "gold"`)})
	enable(t, m, "theme")
	file := filepath.Join(ui, "mods-overlay", bar)
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	again := func() bool {
		t.Helper()
		if err := NewManager("", ui).ApplyActiveOverlay(""); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		same := os.SameFile(before, st)
		before = st
		return !same
	}
	if again() {
		t.Error("nothing has changed, but the overlay was written again")
	}
	if have, _ := readOverlayManifest(filepath.Join(ui, "mods-overlay")); have.PackID != "pack-of-today" || read(t, ui, ".mods-pack-id") != "pack-of-today\n" {
		t.Errorf("the overlay is said to be made for %q, %q", have.PackID, read(t, ui, ".mods-pack-id"))
	}
	tomorrow := page(t, "en", "height: 40", "height: 48")
	write(t, filepath.Join(ui, "packs", "en", bar), tomorrow)
	writeHistory(t, ui, bar, tomorrow, map[string]string{"5.4.0.1": page(t, "versions/v5.4.0.1")})
	write(t, filepath.Join(ui, ".pack-id"), "pack-of-tomorrow\n")
	if !again() {
		t.Error("a new interface, and the overlay is still that of the old one")
	}
	contains(t, read(t, file), "height: 48", `color: "gold"`)
	if again() || read(t, ui, ".mods-pack-id") != "pack-of-tomorrow\n" {
		t.Error("written twice for one update, or the guard is not told")
	}
	write(t, file, "Item { }\n")
	if !again() || !strings.Contains(read(t, file), "gold") {
		t.Error("a damaged screen was left as it is")
	}
}

// engine-ui-guard and the console's service build the overlay at the same moment of a start. One must not take away what the other is
// just writing.
func TestTwoProcessesMakeTheScreensAtTheSameTime(t *testing.T) {
	ui, m := carryUI(t)
	addMod(t, ui, "theme", map[string]string{bar: page(t, "versions/v5.4.0.1", `color: "white"`, `color: "gold"`)})
	enable(t, m, "theme")
	var all sync.WaitGroup
	for range 4 {
		all.Add(1)
		go func() {
			defer all.Done()
			for range 15 {
				one := NewManager("", ui)
				one.mu = new(sync.Mutex) // as in a process of its own
				os.RemoveAll(filepath.Join(ui, "mods-overlay"))
				if err := one.ApplyActiveOverlay(""); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	all.Wait()
	if err := m.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	contains(t, read(t, ui, "mods-overlay", bar), `color: "gold"`)
	if left, _ := filepath.Glob(filepath.Join(ui, overlayStagePrefix+"*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestOlderPage(t *testing.T) {
	in := []string{"5.4.0.5 r2", "official", "5.4.0.5", "5.4.0.4 r5", "5.4.0.10", "5.4.0.1"}
	slices.SortFunc(in, func(a, b string) int {
		if olderPage(a, b) {
			return -1
		}
		return 1
	})
	if got := strings.Join(in, ", "); got != "official, 5.4.0.1, 5.4.0.4 r5, 5.4.0.5, 5.4.0.5 r2, 5.4.0.10" {
		t.Error(got)
	}
}
