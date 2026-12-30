package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Three things real rekordbox sticks have that the made-up ones hadn't (found 2026-12-26 with public exports taken
// through EngineX's own importer, r10).
func TestRekordboxRealSticks(t *testing.T) {
	dir := t.TempDir()
	mk := func(folder string) string {
		d := filepath.Join(dir, folder)
		b := rbtestPDB(4096, []rbtestTable{{typ: 0, rows: [][]byte{rbtestTrackRow(rbtestTrack{id: 1, colour: 2, path: "/Contents/Beyonc\u00e9/One.mp3", title: "One"})}}}, nil)
		rbtestWriteDrive(t, d, b)
		return d
	}

	// Accents as a Mac stores them, and as one letter.
	d := mk("ACCENTS")
	for _, rel := range []string{"Contents/Beyonc\u00e9/One.mp3", "Contents/Beyonce\u0301/One.mp3", "CONTENTS/BEYONCE\u0301/ONE.MP3"} {
		cols, err := rbColours(d)
		if err != nil || cols[rbNormPath(rel)] != 2 || !rbInExport(d, rel) {
			t.Errorf("%q: colour %d, in export %v, %v", rel, cols[rbNormPath(rel)], rbInExport(d, rel), err)
		}
	}
	if rbInExport(d, "Contents/Beyonce/One.mp3") {
		t.Error("a name without the accent is another file")
	}

	// The hidden folder rekordbox makes on a Mac-format stick.
	d = mk("HIDDEN")
	if err := os.Rename(filepath.Join(d, "PIONEER"), filepath.Join(d, ".PIONEER")); err != nil {
		t.Fatal(err)
	}
	if cols, err := rbColours(d); err != nil || len(cols) != 1 || !rbOnStick(d) || !rbReadable(d) {
		t.Errorf("hidden folder: %v %v %v %v", cols, err, rbOnStick(d), rbReadable(d))
	}

	// EngineX's own export of an Engine stick, for CDJs: not rekordbox, until rekordbox exports to the stick.
	d = mk("LINK")
	p := filepath.Join(d, "PIONEER", "rekordbox", "export.pdb")
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(d, "PIONEER", "rekordbox", ".enginex-generated")
	os.WriteFile(mark, []byte(fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano())), 0o644)
	if cols, err := rbColours(d); err != nil || len(cols) != 0 || rbOnStick(d) || rbHasExport(d) || rbInExport(d, "Contents/Beyonc\u00e9/One.mp3") {
		t.Errorf("EngineX's own export counts as rekordbox: %v %v %v", cols, err, rbOnStick(d))
	}
	os.WriteFile(mark, []byte("1:1"), 0o644)
	if cols, err := rbColours(d); err != nil || len(cols) != 1 || !rbOnStick(d) {
		t.Errorf("a real export after it doesn't count: %v %v", cols, err)
	}
}
