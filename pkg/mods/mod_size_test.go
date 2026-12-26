package mods

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stickMod writes a Mod with these files to a drive, not switched on. Every name of qml is mapped into the Mod's own folder.
func stickMod(t *testing.T, media, id string, files map[string]string, qml map[string]string, tiles []TileEntry) {
	t.Helper()
	dir := filepath.Join(media, "STICK", "mods", id)
	data, err := json.Marshal(map[string]any{"id": id, "version": "1.0.0", "qmlFiles": qml, "controlCenterTiles": tiles})
	if err != nil || len(data) > maxManifestBytes {
		t.Fatalf("manifest of %d bytes, %v", len(data), err)
	}
	put := func(name string, text []byte) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), text, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("mod.json", data)
	for name, text := range files {
		put(name, []byte(text))
	}
}

// fourTiles are the largest tiles a Mod may have, full of names, and n more files that each could be a type in them.
func fourTiles(n int) (files, qml map[string]string, tiles []TileEntry) {
	files, qml = map[string]string{}, map[string]string{}
	for i := range 4 {
		name := fmt.Sprintf("T%d", i)
		files[name] = "import QtQuick\nItem {}\n" + strings.Repeat("A ", 32700)
		qml[name] = "EngineXMods/m/t" + fmt.Sprint(i) + ".qml"
		tiles = append(tiles, TileEntry{File: name})
	}
	for i := range n {
		name := fmt.Sprintf("f%d", i)
		files[name] = "Item{}"
		qml[name] = fmt.Sprintf("EngineXMods/m/B%d.qml", i)
	}
	return files, qml, tiles
}

// The list of Mods reads every Mod on every drive, also one nobody switched on, and holds the manager's lock meanwhile: a 52 KB manifest
// kept it for 17 s on the x86 build host (0.05 s without its tiles).
func TestAModCannotHoldUpTheListOfMods(t *testing.T) {
	quick := func(t *testing.T, media, problem string) {
		t.Helper()
		m := NewManager(media, filepath.Join(t.TempDir(), "ui"))
		from := time.Now()
		list, err := m.Discover()
		took := time.Since(from)
		if err != nil || len(list) != 1 || list[0].Valid != (problem == "") || !strings.Contains(list[0].Error, problem) {
			t.Fatalf("%+v, %v", list, err)
		}
		if took > 10*time.Second { // it took 17 s before; with the race detector on a busy host the largest Mod that is allowed takes 3 s
			t.Fatalf("read in %v", took)
		}
	}
	t.Run("the largest that is allowed", func(t *testing.T) {
		media := t.TempDir()
		files, qml, tiles := fourTiles(maxModFiles - 4)
		stickMod(t, media, "m", files, qml, tiles)
		quick(t, media, "")
	})
	t.Run("one file more", func(t *testing.T) {
		media := t.TempDir()
		files, qml, tiles := fourTiles(maxModFiles - 3)
		stickMod(t, media, "m", files, qml, tiles)
		quick(t, media, "too many files")
	})
	t.Run("as many as the manifest holds", func(t *testing.T) {
		media := t.TempDir()
		files, qml, tiles := fourTiles(1500)
		stickMod(t, media, "m", files, qml, tiles)
		quick(t, media, "too many files")
	})
	t.Run("one large file under many names", func(t *testing.T) {
		media := t.TempDir()
		qml := map[string]string{}
		for i := range 100 {
			qml[strings.Repeat("./", i)+"x"] = fmt.Sprintf("B%d.qml", i)
		}
		stickMod(t, media, "m", map[string]string{"x": "Item{}" + strings.Repeat(" ", 512<<10-6)}, qml, nil)
		quick(t, media, "QML files exceed 8 MiB")
	})
}

// Many Mods that are each within the limits: the rest of the drive is listed, not read, and what is installed on the deck is not affected.
func TestAStickFullOfModsIsReadUpToALimit(t *testing.T) {
	media := t.TempDir()
	big := map[string]string{}
	qml := map[string]string{}
	for i := range 15 {
		big[fmt.Sprintf("f%d", i)] = "Item{}" + strings.Repeat(" ", 500<<10)
		qml[fmt.Sprintf("f%d", i)] = fmt.Sprintf("Big/B%d.qml", i)
	}
	for i := range 12 {
		stickMod(t, media, fmt.Sprintf("big%02d", i), big, qml, nil)
	}
	stickMod(t, media, "small", map[string]string{"a": "Item{}"}, map[string]string{"a": "Small.qml"}, nil)
	m := NewManager(media, filepath.Join(t.TempDir(), "ui"))
	tileMod(t, m, "installed", "1.0.0", 1, map[string]string{"A.qml": "Item {}"})
	list, err := m.Discover()
	if err != nil || len(list) != 14 {
		t.Fatalf("%d Mods, %v", len(list), err)
	}
	read := 0
	for _, mod := range list {
		if strings.HasPrefix(mod.ID, "big") && mod.Valid {
			read++
		} else if strings.HasPrefix(mod.ID, "big") && !strings.Contains(mod.Error, "Mods on this drive exceed 32 MiB") {
			t.Fatalf("%s: %q", mod.ID, mod.Error)
		} else if !strings.HasPrefix(mod.ID, "big") && !mod.Valid {
			t.Fatalf("%s: %q", mod.ID, mod.Error)
		}
	}
	if read != 4 {
		t.Fatalf("%d large Mods read, want 4 of 7.3 MiB", read)
	}
}

// The Mods that are published are the measure: each stays far below what is refused.
func TestThePublishedModsAreFarBelowTheLimits(t *testing.T) {
	packages, err := filepath.Glob("../../docs/mods/packages/*.tar.gz")
	if err != nil || len(packages) < 10 {
		t.Fatalf("%d packages, %v", len(packages), err)
	}
	for _, p := range packages {
		if strings.HasPrefix(filepath.Base(p), "tailscale-remote-") { // built in, not installed from its package
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		board := "jc11"
		if strings.HasPrefix(filepath.Base(p), "automix-go-") { // for the PRIME GO alone
			board = "jp11"
		}
		m := NewManager("", filepath.Join(t.TempDir(), "ui"))
		m.host = func() modHost { return modHost{version: "5.4.0", board: board} }
		mod, err := m.InstallArchive(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(p), err)
		}
		man := &Manifest{QMLFiles: mod.QMLFiles, Assets: mod.Assets}
		qml, assets := mappedBytes(mod.Dir, man)
		if man.fileCount()*8 > maxModFiles || qml*8 > maxModQMLBytes || assets*8 > maxModAssetBytes { // the largest: the theme 3.1.3, a tenth
			t.Errorf("%s: %d files, %d bytes QML, %d bytes assets", filepath.Base(p), man.fileCount(), qml, assets)
		}
	}
}
