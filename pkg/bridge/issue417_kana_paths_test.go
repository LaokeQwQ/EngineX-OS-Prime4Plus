package bridge_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/bridge/bridgetest"
	"golang.org/x/text/unicode/norm"
)

// #417: Japanese (dakuten kana) and Korean (Hangul) track names must come out of the bridge as
// Engine rows whose path is a file on the stick, whichever Unicode form the export and the disk use.
func TestIssue417KanaHangulPathsResolve(t *testing.T) {
	names := [5]string{
		"真夜中のドア Stay With Me.wav", "ボクが傍にいるから.wav", "각 한글 노래.wav", "plain.wav", "Café.wav",
	}
	for _, tc := range []struct {
		name         string
		export, disk func(string) string
	}{
		{"export NFC, disk NFD", norm.NFC.String, norm.NFD.String},
		{"export NFD, disk NFC", norm.NFD.String, norm.NFC.String},
		{"both NFC", norm.NFC.String, norm.NFC.String},
		{"both NFD", norm.NFD.String, norm.NFD.String},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var ex [5]string
			for i, n := range names {
				ex[i] = tc.export(n)
			}
			testfixture.Write(t, root, "PIONEER/rekordbox/export.pdb", testfixture.PDBNamed(ex, "citypop"))
			base := "PIONEER/USBANLZ/P001/ANLZ0000"
			testfixture.Write(t, root, base+".DAT", testfixture.DAT())
			testfixture.Write(t, root, base+".EXT", testfixture.EXT())
			testfixture.Write(t, root, base+".2EX", testfixture.EX2())
			for i, n := range names {
				if i == 0 {
					// track 1's path in the fixture is UnicodeName (a fixture quirk): put that file on disk too
					testfixture.Write(t, root, "MUSIC/"+tc.disk(testfixture.UnicodeName), testfixture.WAV(true))
				}
				testfixture.Write(t, root, "MUSIC/"+tc.disk(n), testfixture.WAV(false))
			}
			bridgetest.Import(t, root)
			db, err := sql.Open("sqlite", "file:"+filepath.Join(root, "Engine Library/Database2/m.db")+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			rows, err := db.Query(`SELECT path FROM Track`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			n := 0
			for rows.Next() {
				var p string
				if err := rows.Scan(&p); err != nil {
					t.Fatal(err)
				}
				n++
				if _, err := os.Lstat(filepath.Join(root, "Engine Library", filepath.FromSlash(p))); err != nil {
					t.Errorf("Engine track path %q is not a file on the stick: %v", p, err)
				}
			}
			if n != 5 {
				t.Errorf("only %d Engine tracks", n)
			}
		})
	}
}

// A ":" inside a name (macOS shows a "/" in a title that way) is part of the file name. It used to
// make the export's track unresolvable and aborted the import of every track: no Engine rows.
func TestIssue417ColonInNameImportsEveryTrack(t *testing.T) {
	root := t.TempDir()
	names := [5]string{"x.wav", "真夜中のドア:Stay With Me.wav", "ボクが傍にいるから.wav", "four.wav", "five.wav"}
	testfixture.Write(t, root, "PIONEER/rekordbox/export.pdb", testfixture.PDBNamed(names, "citypop"))
	base := "PIONEER/USBANLZ/P001/ANLZ0000"
	testfixture.Write(t, root, base+".DAT", testfixture.DAT())
	testfixture.Write(t, root, base+".EXT", testfixture.EXT())
	testfixture.Write(t, root, base+".2EX", testfixture.EX2())
	testfixture.Write(t, root, "MUSIC/"+testfixture.UnicodeName, testfixture.WAV(true))
	for _, n := range names[1:] {
		testfixture.Write(t, root, "MUSIC/"+norm.NFD.String(n), testfixture.WAV(false))
	}
	bridgetest.Import(t, root)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(root, "Engine Library/Database2/m.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT path FROM Track`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		n++
		if _, err := os.Lstat(filepath.Join(root, "Engine Library", filepath.FromSlash(p))); err != nil {
			t.Errorf("Engine track path %q is not a file on the stick: %v", p, err)
		}
	}
	if n != 5 {
		t.Errorf("%d Engine tracks, want 5", n)
	}
}
