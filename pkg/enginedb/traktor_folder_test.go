package enginedb

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// #505: a folder picked from the drive's own listing must take the songs whose rows spell it
// another way. HFS+ lists an umlaut as one character while a library made on a Mac holds it as
// two; HFS+, exFAT and FAT also ignore capitals. A link stands in for that here.
func TestTraktorImportFolderSpelledOtherwiseInTheLibrary(t *testing.T) {
	f := newTraktorFixture(t, sampleTree(), true)
	const listed, stored = "M\u00fcller", "Mu\u0308ller"
	if err := os.MkdirAll(filepath.Join(f.root, listed, "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f.file, filepath.Join(f.root, listed, "deeper", "b.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(listed, filepath.Join(f.root, stored)); err != nil {
		t.Skip("the file system has no links:", err)
	}
	f.exec(`UPDATE Track SET path=? WHERE id=1`, "../"+stored+"/deeper/b.mp3")
	for folder, want := range map[string]int{listed: 1, stored: 1, listed + "/deeper": 1, "Music": 0, "nothing": 0} {
		rep, err := ImportTraktor(context.Background(), f.root, TraktorOptions{Folder: filepath.Join(f.root, folder), DryRun: true})
		if err != nil || rep.Checked != want {
			t.Errorf("folder %q: checked %d, want %d (%v)", folder, rep.Checked, want, err)
		}
	}
}
