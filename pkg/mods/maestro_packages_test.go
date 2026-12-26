package mods

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestOfficialDMXStudioPackageInstallsAndUpgrades120(t *testing.T) {
	dir := filepath.Join("..", "..", "docs", "mods", "packages")
	newer, err := os.ReadFile(filepath.Join(dir, "dmx-studio-1.2.1.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	usb, err := os.ReadFile(filepath.Join(dir, "usb-4ch-mixer-1.2.1.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	old := withVersion(t, newer, "1.2.0")
	// The optional upstream artifact also tests replacement of the actual previous files.
	if path := os.Getenv("ENGINEX_DMX_STUDIO_120"); path != "" {
		old, err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, upgrade := range []bool{false, true} {
		root := t.TempDir()
		manager := NewManager("", filepath.Join(root, "ui"))
		manager.runScript = func(Mod, string) error { return nil }
		if _, err := manager.InstallArchive(bytes.NewReader(usb)); err != nil {
			t.Fatalf("USB mixer: %v", err)
		}
		const id = "dmx-studio"
		if upgrade {
			if _, err := manager.InstallArchive(bytes.NewReader(old)); err != nil {
				t.Fatalf("install 1.2.0: %v", err)
			}
			if err := manager.SetModEnabled(id, true); err != nil {
				t.Fatal(err)
			}
		}
		installed, err := manager.InstallArchive(bytes.NewReader(newer))
		if err != nil {
			t.Fatal(err)
		}
		if installed.Version != "1.2.1" || !installed.Valid || installed.Enabled != upgrade {
			t.Fatalf("unexpected result: %+v", installed)
		}
	}
}

func TestMaestroDistributionArchiveInstalls(t *testing.T) {
	path := os.Getenv("ENGINEX_MAESTRO_ARCHIVE")
	if path == "" {
		t.Skip("set ENGINEX_MAESTRO_ARCHIVE to the built archive")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	root := t.TempDir()
	manager := NewManager("", filepath.Join(root, "ui"))
	manager.runScript = func(Mod, string) error { return nil }
	maestro, err := manager.InstallArchive(f)
	if err != nil {
		t.Fatal(err)
	}
	if maestro.ID != "maestro-dmx-studio" || maestro.Enabled || !maestro.Valid {
		t.Fatalf("unexpected fresh install: %+v", maestro)
	}
	for _, enabled := range []bool{true, false} {
		if err := manager.SetModEnabled(maestro.ID, enabled); err != nil {
			t.Fatal(err)
		}
	}
}
