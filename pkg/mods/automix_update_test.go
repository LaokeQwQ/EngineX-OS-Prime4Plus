package mods

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	modregistry "github.com/Cd1s/EngineX-OS/docs/mods"
)

// #517: a PRIME GO with Automix DJ 3.0.2 switched on takes the listed version over it. It stays on, its helper is stopped and
// started again, the new panel is the one the deck gets, and what the DJ has set stays.
func TestAutomixListedVersionReplaces302(t *testing.T) {
	var registry struct {
		Mods []struct{ ID, Version, DownloadURL string }
	}
	if err := json.Unmarshal([]byte(modregistry.JSON), &registry); err != nil {
		t.Fatal(err)
	}
	version, listed := "", ""
	for _, m := range registry.Mods {
		if m.ID == "automix-go" {
			version, listed = m.Version, filepath.Base(m.DownloadURL)
		}
	}
	if version != "3.3.2" {
		t.Fatalf("listed version %q", version)
	}
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join("../../docs/mods/packages", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	d := testCompatibilityDeck(t)
	d.host = modHost{"5.4.0", "jp11"}
	if _, err := d.manager.InstallArchive(bytes.NewReader(read("automix-go-3.0.2.tar.gz"))); err != nil {
		t.Fatal(err)
	}
	if err := d.manager.SetModEnabled("automix-go", true); err != nil {
		t.Fatal(err)
	}
	// start.sh keeps the panel's settings beside the Mods, not in the Mod's own folder.
	saved := filepath.Join(filepath.Dir(d.manager.uiDir), "mods-state", "automix-go", "db", "settings.sqlite")
	if err := os.MkdirAll(filepath.Dir(saved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(saved, []byte("the DJ's settings"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.actions = nil

	mod, err := d.manager.InstallArchive(bytes.NewReader(read(listed)))
	if err != nil {
		t.Fatal(err)
	}
	if mod.Version != version || !mod.Enabled || !mod.Valid || !d.manager.IsModEnabled("automix-go") {
		t.Fatalf("after the update: %+v", mod)
	}
	if !slices.Equal(d.actions, []string{"automix-go:stop", "automix-go:start"}) {
		t.Fatalf("helper: %v", d.actions)
	}
	if got, err := os.ReadFile(saved); err != nil || string(got) != "the DJ's settings" {
		t.Fatalf("settings: %q %v", got, err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(read(listed)))
	if err != nil {
		t.Fatal(err)
	}
	var panel []byte
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err != nil {
			t.Fatal("no panel in the package: ", err)
		}
		if h.Name == "TimeIndicator.qml" {
			if panel, err = io.ReadAll(tr); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	applied, err := os.ReadFile(filepath.Join(d.manager.uiDir, "mods-overlay", "Skins/Embedded/Views/StatusBar/Indicators/TimeIndicator.qml"))
	if err != nil || !bytes.Equal(applied, panel) {
		t.Fatalf("the deck's panel is not the new one: %v", err)
	}
}
