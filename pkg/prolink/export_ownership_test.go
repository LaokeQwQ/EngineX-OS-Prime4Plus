package prolink

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

func TestExportOwnership(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "PIONEER/rekordbox")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(dir, 0755))
	pdb := filepath.Join(dir, "export.pdb")
	data := []byte("EngineX")
	must(os.WriteFile(pdb, data, 0644))
	st, err := os.Stat(pdb)
	must(err)
	marker := filepath.Join(root, generatedMarker)
	must(os.WriteFile(marker, []byte(pdbStamp(st)), 0644))
	if !hasNativeRekordboxExport(root) {
		t.Fatal("legacy stamp authorized overwrite")
	}
	sum := sha256.Sum256(data)
	must(os.WriteFile(marker+".sha256", sum[:], 0644))
	if hasNativeRekordboxExport(root) {
		t.Fatal("cannot refresh owned export")
	}
	for _, name := range []string{"PIONEER/rekordbox/exportLibrary.db", "PIONEER/rekordbox/exportOneLibrary.db", "PIONEER/rekordbox/exportLibrary.db-wal", ".PIONEER/Rekordbox/EXPORT.PDB"} {
		path := filepath.Join(root, name)
		must(os.MkdirAll(filepath.Dir(path), 0755))
		must(os.WriteFile(path, []byte("native"), 0644))
		if !hasNativeRekordboxExport(root) {
			t.Fatal(name)
		}
		must(os.Remove(path))
	}
	must(os.WriteFile(pdb, []byte("Pioneer"), 0644))
	must(os.Chtimes(pdb, st.ModTime(), st.ModTime()))
	if !hasNativeRekordboxExport(root) {
		t.Fatal("same stamp but different content")
	}
}
