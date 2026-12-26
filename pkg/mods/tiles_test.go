package mods

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The same cases run through the browser's inspector (docs/mods/test_inspector_parity.cjs).
func TestTileEntryParity(t *testing.T) {
	data, err := os.ReadFile("../../docs/mods/testdata/tile-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Case, Reason string
			Accept       bool
			Pad          int
			Files        map[string]string
			Manifest     json.RawMessage
			Raw          string
			More         struct{ Count, Bytes int }
		}
	}
	if err := json.Unmarshal(data, &corpus); err != nil || len(corpus.Cases) < 100 {
		t.Fatalf("corpus: %d cases, %v", len(corpus.Cases), err)
	}
	for _, tc := range corpus.Cases {
		t.Run(tc.Case, func(t *testing.T) {
			if tc.Pad > 0 {
				tc.Files["Tile.qml"] += strings.Repeat(" ", tc.Pad-len(tc.Files["Tile.qml"]))
			}
			manifest := tc.Raw
			if manifest == "" {
				manifest = string(tc.Manifest)
			}
			for i := range tc.More.Count {
				name := fmt.Sprintf("m%d.qml", i)
				tc.Files[name] = "Item{}" + strings.Repeat(" ", tc.More.Bytes-6)
				manifest = strings.Replace(manifest, `"qmlFiles":{`, fmt.Sprintf(`"qmlFiles":{%q:"More/M%d.qml",`, name, i), 1)
			}
			m := NewManager("", filepath.Join(t.TempDir(), "ui"))
			mod, err := m.InstallArchive(bytes.NewReader(tileArchive(t, manifest, tc.Files)))
			if (err == nil) != tc.Accept {
				t.Fatalf("want accept %t, got %+v, %v", tc.Accept, mod, err)
			}
			if err != nil && !strings.Contains(err.Error(), tc.Reason) {
				t.Fatalf("refused for another reason than %q: %v", tc.Reason, err)
			}
		})
	}
}

func tileArchive(t *testing.T, manifest string, files map[string]string) []byte {
	t.Helper()
	all := map[string]string{"mod.json": manifest}
	for name, text := range files {
		all[name] = text
	}
	return testArchive(t, all, "")
}

// tileMod installs and enables a Mod with the given tile files, all of them listed with this order.
func tileMod(t *testing.T, m *Manager, id, version string, order int, files map[string]string) {
	t.Helper()
	qml, tiles := map[string]string{}, []map[string]any{}
	for _, f := range sortedKeys(files) {
		qml[f] = "EngineXMods/" + id + "/" + f
		tiles = append(tiles, map[string]any{"file": f, "order": order})
	}
	manifest, err := json.Marshal(map[string]any{"id": id, "name": id, "version": version, "qmlFiles": qml, "controlCenterTiles": tiles})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallArchive(bytes.NewReader(tileArchive(t, string(manifest), files))); err != nil {
		t.Fatal(err)
	}
	if err := m.SetModEnabled(id, true); err != nil {
		t.Fatal(err)
	}
}

func sortedKeys(m map[string]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func tileNames(tiles []Tile) string {
	var names []string
	for _, t := range tiles {
		names = append(names, t.Mod+"/"+t.File)
	}
	return strings.Join(names, " ")
}

func TestTilesOfTheEnabledModsInOrder(t *testing.T) {
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	want := func(when, names string) {
		t.Helper()
		if got := tileNames(m.ControlCenterTiles()); got != names {
			t.Fatalf("%s: %q, want %q", when, got, names)
		}
	}
	want("no Mod", "")
	tileMod(t, m, "zeta", "1.0.0", 10, map[string]string{"A.qml": "Item {}"})
	tileMod(t, m, "alpha", "1.0.0", 50, map[string]string{"B.qml": "Item {}", "A.qml": "Item {}"})
	tileMod(t, m, "beta", "1.0.0", 50, map[string]string{"A.qml": "Item {}"})
	want("by order, then Mod, then as listed", "zeta/A.qml alpha/A.qml alpha/B.qml beta/A.qml")
	if err := m.SetModEnabled("alpha", false); err != nil {
		t.Fatal(err)
	}
	want("one off", "zeta/A.qml beta/A.qml")
	if err := m.UninstallMod("zeta"); err != nil {
		t.Fatal(err)
	}
	want("one removed", "beta/A.qml")
	if err := os.WriteFile(filepath.Join(m.uiDir, "safe-mode"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	want("safe mode", "")
	_ = os.Remove(filepath.Join(m.uiDir, "safe-mode"))
	want("after safe mode", "beta/A.qml")
	if err := m.QuarantineAll(); err != nil {
		t.Fatal(err)
	}
	want("quarantine", "")
	if err := m.ResetQuarantine(); err != nil {
		t.Fatal(err)
	}
	want("quarantine lifted", "beta/A.qml")
}

func TestAtMostEightTiles(t *testing.T) {
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	for i := range 3 {
		files := map[string]string{}
		for k := range 4 {
			files[fmt.Sprintf("T%d.qml", k)] = "Item {}"
		}
		tileMod(t, m, fmt.Sprintf("mod%d", i), "1.0.0", 30-i, files)
	}
	if got := m.ControlCenterTiles(); len(got) != maxTiles || got[0].Mod != "mod2" || got[7].Mod != "mod1" {
		t.Fatalf("%d tiles: %s", len(got), tileNames(got))
	}
}

// The interface keeps a QML file it has read until it restarts, so new content needs a new address.
func TestAChangedTileHasAnotherAddress(t *testing.T) {
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	tileMod(t, m, "one", "1.0.0", 1, map[string]string{"A.qml": "Item { x: 1 }"})
	first := m.ControlCenterTiles()
	m.StartEnabled()
	if got := m.ControlCenterTiles(); len(first) != 1 || first[0].Sum == "" || !slices.Equal(got, first) {
		t.Fatalf("the same file: %v, then %v", first, got)
	}
	tileMod(t, m, "one", "1.0.1", 1, map[string]string{"A.qml": "Item { x: 2 }"})
	if got := m.ControlCenterTiles(); len(got) != 1 || got[0].Sum == first[0].Sum {
		t.Fatalf("after an update: %v, before %v", got, first)
	}
}

// An overlay written by an EngineX that knew no tiles has the right files but no list: the first start makes it anew.
func TestAnOverlayFromBeforeTilesIsMadeAnew(t *testing.T) {
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	tileMod(t, m, "one", "1.0.0", 1, map[string]string{"A.qml": "Item {}"})
	path := filepath.Join(m.uiDir, "mods-overlay", "manifest.json")
	var have map[string]any
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &have) != nil {
		t.Fatal(err)
	}
	delete(have, "tiles")
	data, _ = json.Marshal(have)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := m.ControlCenterTiles(); got != nil {
		t.Fatalf("tiles without a list: %v", got)
	}
	m.StartEnabled()
	if got := tileNames(m.ControlCenterTiles()); got != "one/A.qml" {
		t.Fatalf("after the start: %q", got)
	}
}

func TestATileAnotherModWroteOverIsLeftOut(t *testing.T) {
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	tileMod(t, m, "one", "1.0.0", 1, map[string]string{"A.qml": "Item {}", "B.qml": "Item {}"})
	other := `{"id":"two","version":"1.0.0","qmlFiles":{"x.qml":"EngineXMods/one//A.qml"}}`
	if _, err := m.InstallArchive(bytes.NewReader(tileArchive(t, other, map[string]string{"x.qml": "Item { y: 1 }"}))); err != nil {
		t.Fatal(err)
	}
	if err := m.SetModEnabled("two", true); err != nil {
		t.Fatal(err)
	}
	if got := tileNames(m.ControlCenterTiles()); got != "one/B.qml" {
		t.Fatalf("tiles: %q", got)
	}
}

// The other way round: the owner of the tile comes later, so its own file is the one in the overlay.
func TestATileWhoseOwnFileIsInPlaceStays(t *testing.T) {
	for _, dst := range []string{"EngineXMods/one/A.qml", "EngineXMods/one//A.qml", "./EngineXMods/one/A.qml"} {
		m := NewManager("", filepath.Join(t.TempDir(), "ui"))
		other := fmt.Sprintf(`{"id":"aaa","version":"1.0.0","qmlFiles":{"x.qml":%q}}`, dst)
		if _, err := m.InstallArchive(bytes.NewReader(tileArchive(t, other, map[string]string{"x.qml": "Item { y: 1 }"}))); err != nil {
			t.Fatal(err)
		}
		if err := m.SetModEnabled("aaa", true); err != nil {
			t.Fatal(err)
		}
		tileMod(t, m, "one", "1.0.0", 1, map[string]string{"A.qml": "Item { x: 7 }"})
		if got, err := os.ReadFile(filepath.Join(m.uiDir, "mods-overlay/EngineXMods/one/A.qml")); err != nil || string(got) != "Item { x: 7 }" {
			t.Fatalf("%s: in the overlay is %q, %v", dst, got, err)
		}
		if got := tileNames(m.ControlCenterTiles()); got != "one/A.qml" {
			t.Fatalf("%s: the owner's file is in place, tiles: %q", dst, got)
		}
	}
}

func TestExampleTileMod(t *testing.T) {
	files := map[string]string{}
	for _, name := range []string{"mod.json", "Tile.qml"} {
		data, err := os.ReadFile(filepath.Join("testdata/example-tile", name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(data)
	}
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	if _, err := m.InstallArchive(bytes.NewReader(testArchive(t, files, ""))); err != nil {
		t.Fatal(err)
	}
	if got := m.ControlCenterTiles(); got != nil {
		t.Fatalf("a Mod that is installed but off shows %v", got)
	}
	if err := m.SetModEnabled("example-tile", true); err != nil {
		t.Fatal(err)
	}
	if got := tileNames(m.ControlCenterTiles()); got != "example-tile/Tile.qml" {
		t.Fatalf("tiles: %q", got)
	}
}

// The interface asked for the tile while its Mod was off and keeps "no such file" for that address until it restarts
// (real SC5000 Engine: mod-tiles-review-sandbox.sh). Switched on again, the same file has to have another address.
func TestATileSwitchedOffAndOnHasAnotherAddress(t *testing.T) {
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	tileMod(t, m, "one", "1.0.0", 1, map[string]string{"A.qml": "Item {}"})
	seen := map[string]bool{}
	for i := range 20 {
		got := m.ControlCenterTiles()
		if len(got) != 1 || seen[got[0].Sum] {
			t.Fatalf("round %d: %v, addresses so far %v", i, got, seen)
		}
		seen[got[0].Sum] = true
		if err := m.SetModEnabled("one", false); err != nil {
			t.Fatal(err)
		}
		if got := m.ControlCenterTiles(); got != nil {
			t.Fatalf("switched off: %v", got)
		}
		if err := m.SetModEnabled("one", true); err != nil {
			t.Fatal(err)
		}
	}
	on := m.ControlCenterTiles()
	m.StartEnabled()
	if got := m.ControlCenterTiles(); !slices.Equal(got, on) {
		t.Fatalf("a start of the service with nothing changed: %v, then %v", on, got)
	}
}

// Two Mods that change the same screen: the later ID is the one Engine shows (applyActiveOverlayLocked), and the other one's card
// has to say so. A Mod that is off, broken or paused hides nobody.
func TestAModSaysWhichOtherOneHidesIt(t *testing.T) {
	media, uiDir := t.TempDir(), t.TempDir()
	dir := filepath.Join(media, "DRIVE", "mods")
	createTestMod(t, dir, "a-clock", "Skins/Views/Header.qml", "Item { }\n")
	createTestMod(t, dir, "b-other", "Skins/Views/Footer.qml", "Item { }\n")
	createTestMod(t, dir, "c-monitor", "Skins/Views/./Header.qml", "Item { }\n")
	mgr := NewManager(media, uiDir)
	hidden := func(when string, want map[string]string) {
		t.Helper()
		list, err := mgr.Discover()
		if err != nil || len(list) != 3 {
			t.Fatalf("%s: %d Mods, %v", when, len(list), err)
		}
		for _, m := range list {
			if got := strings.Join(m.HiddenBy, "|"); got != want[m.ID] {
				t.Errorf("%s: %s is hidden by %q, want %q (valid %v %s)", when, m.ID, got, want[m.ID], m.Valid, m.Error)
			}
		}
	}
	on := func(id string, yes bool) {
		t.Helper()
		if err := mgr.SetModEnabled(id, yes); err != nil {
			t.Fatal(err)
		}
	}
	hidden("all off", nil)
	on("a-clock", true)
	on("b-other", true)
	hidden("the other one is off", nil)
	on("c-monitor", true)
	hidden("both on", map[string]string{"a-clock": "Test Mod c-monitor"})
	// What it says is what the screen has.
	if err := mgr.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	var have OverlayManifest
	if data, err := os.ReadFile(filepath.Join(uiDir, "mods-overlay", "manifest.json")); err != nil || json.Unmarshal(data, &have) != nil {
		t.Fatal("no overlay", err)
	}
	for file, id := range have.Sources {
		if filepath.Clean(file) == "Skins/Views/Header.qml" && have.Sources["Skins/Views/./Header.qml"] != "c-monitor" {
			t.Errorf("%s belongs to %s", file, id)
		}
	}
	on("a-clock", false)
	hidden("the hidden one is off", nil)
}
