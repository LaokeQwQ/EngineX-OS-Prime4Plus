package mods

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

// #514: on a deck the console and Engine start together. Engine reads mods-overlay once while it starts, so the
// console's own boot reconciliation must not take the overlay away under it.

func enabledOverlayDeck(t *testing.T) (*Manager, string) {
	t.Helper()
	mediaRoot, uiDir := t.TempDir(), t.TempDir()
	modsDir := filepath.Join(mediaRoot, "DRIVE", "mods")
	createTestMod(t, modsDir, "mod-a", "Skins/Views/A.qml", "Item { objectName: \"A\" }\n")
	createTestMod(t, modsDir, "mod-b", "Skins/Views/B.qml", "Item { objectName: \"B\" }\n")
	m := NewManager(mediaRoot, uiDir)
	if err := m.SetModEnabled("mod-a", true); err != nil {
		t.Fatal(err)
	}
	return m, filepath.Join(uiDir, "mods-overlay")
}

func TestBootLeavesAnUnchangedOverlayAlone(t *testing.T) {
	m, overlay := enabledOverlayDeck(t)
	files := []string{overlay, filepath.Join(overlay, "Skins/Views/A.qml"), filepath.Join(overlay, "manifest.json")}
	before := make([]os.FileInfo, len(files))
	for i, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		before[i] = st
	}
	m.StartEnabled()
	for i, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			t.Fatalf("boot took %s away: %v", f, err)
		}
		if !os.SameFile(before[i], st) {
			t.Errorf("boot replaced %s although nothing changed; an Engine that starts now can miss it", f)
		}
	}
}

func TestBootStillRepairsAnOverlayThatDiffers(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, m *Manager, overlay string){
		"edited file": func(t *testing.T, _ *Manager, o string) {
			writeOverlayFile(t, filepath.Join(o, "Skins/Views/A.qml"), "Item { objectName: \"other\" }\n")
		},
		"empty file": func(t *testing.T, _ *Manager, o string) {
			writeOverlayFile(t, filepath.Join(o, "Skins/Views/A.qml"), "")
		},
		"lost file": func(t *testing.T, _ *Manager, o string) { _ = os.Remove(filepath.Join(o, "Skins/Views/A.qml")) },
		"extra file": func(t *testing.T, _ *Manager, o string) {
			writeOverlayFile(t, filepath.Join(o, "Skins/Views/Old.qml"), "Item {}\n")
		},
		"no manifest": func(t *testing.T, _ *Manager, o string) { _ = os.Remove(filepath.Join(o, "manifest.json")) },
		"other mod recorded": func(t *testing.T, _ *Manager, o string) {
			b, _ := json.Marshal(OverlayManifest{Mods: []string{"mod-z"}, Files: []string{"Skins/Views/A.qml"}, Sources: map[string]string{"Skins/Views/A.qml": "mod-z"}})
			writeOverlayFile(t, filepath.Join(o, "manifest.json"), string(b))
		},
		"mod updated in place": func(t *testing.T, m *Manager, _ string) {
			// The source moved on (a drive edited on a computer is off until approved again; an internal upgrade keeps its state).
			state := m.loadStateLocked()
			list, err := m.discoverLocked()
			if err != nil {
				t.Fatal(err)
			}
			for _, mod := range list {
				if mod.ID == "mod-a" {
					writeOverlayFile(t, filepath.Join(mod.Dir, "view.qml"), "Item { objectName: \"A2\" }\n")
					d, err := modDigest(mod.Dir)
					if err != nil {
						t.Fatal(err)
					}
					ms := state.Mods["mod-a"]
					ms.Digest = d
					state.Mods["mod-a"] = ms
				}
			}
			if err := m.saveStateLocked(state); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, overlay := enabledOverlayDeck(t)
			damage(t, m, overlay)
			m.StartEnabled()
			want := "Item { objectName: \"A\" }\n"
			if name == "mod updated in place" {
				want = "Item { objectName: \"A2\" }\n"
			}
			if b, err := os.ReadFile(filepath.Join(overlay, "Skins/Views/A.qml")); err != nil || string(b) != want {
				t.Errorf("A.qml = %q, %v", b, err)
			}
			if fileExists(filepath.Join(overlay, "Skins/Views/Old.qml")) {
				t.Error("the stale file is still in the overlay")
			}
			if got, _ := os.ReadFile(filepath.Join(overlay, "manifest.json")); !json.Valid(got) {
				t.Errorf("manifest = %q", got)
			}
		})
	}
}

// #499: a power cut while a theme is copied leaves the staging folder on /data. The next start removes it, also when the
// overlay itself is fine, and also after the last mod was switched off.
func TestStartRemovesAnUnfinishedOverlayCopy(t *testing.T) {
	m, overlay := enabledOverlayDeck(t)
	stage := filepath.Join(m.uiDir, ".mods-overlay-stage-410017199")
	for _, on := range []bool{true, false} {
		writeOverlayFile(t, filepath.Join(stage, "Skins/Views/A.qml.modtmp"), "Item {")
		if !on {
			if err := m.SetModEnabled("mod-a", false); err != nil {
				t.Fatal(err)
			}
		}
		m.StartEnabled()
		if fileExists(stage) {
			t.Errorf("mod on=%v: the unfinished copy is still on /data", on)
		}
		if fileExists(overlay) != on {
			t.Errorf("mod on=%v: overlay present=%v", on, fileExists(overlay))
		}
	}
}

func writeOverlayFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Switching one mod must never take another mod's file out of sight, not even for a moment. The mod that stays on has
// many files, as a theme has, so that removing and re-creating the overlay cannot slip past the readers.
func TestOverlayChangeIsNeverSeenMissing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the one-step exchange is Linux only")
	}
	mediaRoot, uiDir := t.TempDir(), t.TempDir()
	modsDir := filepath.Join(mediaRoot, "DRIVE", "mods")
	createTestMod(t, modsDir, "mod-b", "Skins/Views/B.qml", "Item {}\n")
	theme := Manifest{ID: "theme", Name: "theme", Version: "1.0.0", QMLFiles: map[string]string{}}
	var files []string
	for i := range 80 {
		name := fmt.Sprintf("F%02d.qml", i)
		theme.QMLFiles[name] = "Skins/Views/" + name
		files = append(files, filepath.Join(uiDir, "mods-overlay/Skins/Views", name))
		writeOverlayFile(t, filepath.Join(modsDir, "theme", name), "Item {}\n")
	}
	b, err := json.Marshal(theme)
	if err != nil {
		t.Fatal(err)
	}
	writeOverlayFile(t, filepath.Join(modsDir, "theme", "manifest.json"), string(b))
	m := NewManager(mediaRoot, uiDir)
	if err := m.SetModEnabled("theme", true); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	var missing, looks atomic.Int64
	var readers sync.WaitGroup
	for range 3 {
		readers.Go(func() {
			for i := 0; !stop.Load(); i++ {
				looks.Add(1)
				if _, err := os.Stat(files[i%len(files)]); err != nil {
					missing.Add(1)
				}
			}
		})
	}
	for i := range 20 {
		if err := m.SetModEnabled("mod-b", i%2 == 0); err != nil {
			t.Fatal(err)
		}
	}
	stop.Store(true)
	readers.Wait()
	if n := missing.Load(); n != 0 {
		t.Fatalf("readers found a file of the theme missing %d times in %d looks", n, looks.Load())
	}
}
