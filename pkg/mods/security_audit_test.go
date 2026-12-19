package mods

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// An ordinary incomplete delivery must not alter the previous generation or
// run lifecycle hooks. In particular the reader must finish the gzip trailer
// before it publishes an otherwise valid replacement mod.
func TestSecurityAuditInterruptedArchiveKeepsInstalledMod(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(filepath.Join(root, "media"), filepath.Join(root, "ui"))
	mgr.runScript = func(Mod, string) error { t.Fatal("unexpected lifecycle execution"); return nil }
	pack := func(version, qml string) []byte {
		return testArchive(t, map[string]string{"mod.json": `{"id":"audit-fixture","version":"` + version + `","qmlFiles":{"view.qml":"Skins/Views/Example.qml"}}`, "view.qml": qml}, "")
	}
	const original = "Item {}\n"
	mod, err := mgr.InstallArchive(bytes.NewReader(pack("1.0.0", original)))
	if err != nil {
		t.Fatal(err)
	}
	if mod.Enabled || !mod.Valid {
		t.Fatal("newly installed mod should be valid but inactive")
	}
	next := pack("1.1.0", "Item { visible: false }\n")
	if _, err = mgr.InstallArchive(bytes.NewReader(next[:len(next)-1])); err == nil {
		t.Fatal("incomplete archive accepted")
	}
	content, err := os.ReadFile(filepath.Join(mod.Dir, "view.qml"))
	if err != nil || string(content) != original {
		t.Fatalf("previous content changed (read error: %v)", err)
	}
	list, err := mgr.Discover()
	if err != nil || len(list) != 1 || !list[0].Valid || list[0].Enabled || list[0].Version != "1.0.0" {
		t.Fatalf("installed generation changed (discovery error: %v)", err)
	}
	entries, err := os.ReadDir(filepath.Dir(mod.Dir))
	if err != nil || len(entries) != 1 || entries[0].Name() != mod.ID {
		t.Fatalf("staging not cleaned (directory error: %v)", err)
	}
}
