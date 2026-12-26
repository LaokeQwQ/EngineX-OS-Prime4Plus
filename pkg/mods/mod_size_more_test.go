package mods

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bigMod() (files, qml map[string]string) {
	files, qml = map[string]string{}, map[string]string{}
	for i := range 15 {
		files[fmt.Sprintf("f%d", i)] = "Item{}" + strings.Repeat(" ", 500<<10)
		qml[fmt.Sprintf("f%d", i)] = fmt.Sprintf("Big/B%d.qml", i)
	}
	return files, qml
}

func allValid(t *testing.T, m *Manager, want int) {
	t.Helper()
	list, err := m.Discover()
	if err != nil || len(list) != want {
		t.Fatalf("%d Mods, %v", len(list), err)
	}
	for _, mod := range list {
		if !mod.Valid {
			t.Errorf("%s on %s: %s", mod.ID, mod.Drive, mod.Error)
		}
	}
}

// What is installed on the deck has no common limit: 6 Mods of 7.3 MiB.
func TestInstalledModsHaveNoCommonLimit(t *testing.T) {
	root := t.TempDir()
	files, qml := bigMod()
	for i := range 6 {
		stickMod(t, root, fmt.Sprintf("big%d", i), files, qml, nil)
	}
	if err := os.Rename(filepath.Join(root, "STICK", "mods"), filepath.Join(root, "mods")); err != nil {
		t.Fatal(err)
	}
	allValid(t, NewManager("", filepath.Join(root, "ui")), 6)
}

// Each drive has its own: 3 such Mods on each of two.
func TestEachDriveHasItsOwnLimit(t *testing.T) {
	media := t.TempDir()
	files, qml := bigMod()
	for _, drive := range []string{"ONE", "TWO"} {
		for i := range 3 {
			stickMod(t, media, fmt.Sprintf("%s%d", drive, i), files, qml, nil)
		}
		if err := os.Rename(filepath.Join(media, "STICK"), filepath.Join(media, drive)); err != nil {
			t.Fatal(err)
		}
	}
	allValid(t, NewManager(media, filepath.Join(t.TempDir(), "ui")), 6)
}

func TestAssetsOfAModHaveALimit(t *testing.T) {
	dir := t.TempDir()
	m := &Manifest{ID: "m", Assets: map[string]string{}}
	for i := range 5 {
		name := fmt.Sprintf("a%d", i)
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 4<<20), 0o644); err != nil {
			t.Fatal(err)
		}
		m.Assets[name] = "keyboard_layouts/xx_XX/" + name
		err := ValidateMod(dir, m)
		if refused := err != nil && strings.Contains(err.Error(), "assets exceed 16 MiB"); refused != (i == 4) {
			t.Fatalf("%d assets of 4 MiB: %v", i+1, err)
		}
	}
}
