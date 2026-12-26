package bridge

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"golang.org/x/text/unicode/norm"
)

// appleDouble is a harmless 4 KiB AppleDouble sidecar. It must never be
// treated as an audio row or as the target of a case/normalization lookup.
func appleDouble() []byte {
	b := make([]byte, 4096)
	binary.BigEndian.PutUint32(b[0:], 0x00051607)
	binary.BigEndian.PutUint32(b[4:], 0x00020000)
	binary.BigEndian.PutUint16(b[24:], 1)
	binary.BigEndian.PutUint32(b[26:], 9) // FinderInfo entry
	binary.BigEndian.PutUint32(b[30:], 32)
	binary.BigEndian.PutUint32(b[34:], 64)
	copy(b[64:], []byte("EngineX AppleDouble fixture"))
	return b
}

func writeMacRB5Stick(t *testing.T, root string, diskNFD bool) (exportPath, diskPath string) {
	t.Helper()
	const old = "/Contents/Artist000/Album000/Track00001.mp3"
	exportName := "Café.AIFF"
	diskName := exportName
	if diskNFD {
		diskName = norm.NFD.String(exportName)
	}
	pdbName := exportName
	if !diskNFD {
		pdbName = norm.NFD.String(exportName)
	}
	raw := testfixture.LargePDBLists(1, 1)
	patchRB5PDBPath(t, raw, old, "/Contents/RB5/"+pdbName)
	testfixture.Write(t, root, "PIONEER/rekordbox/export.pdb", raw)
	testfixture.Write(t, root, "PIONEER/USBANLZ/P001/ANLZ0000.DAT", testfixture.DAT())
	testfixture.Write(t, root, "PIONEER/USBANLZ/P001/ANLZ0000.EXT", testfixture.EXT())
	testfixture.Write(t, root, filepath.ToSlash(filepath.Join("Contents/RB5", diskName)), rb5AIFF(true))
	testfixture.Write(t, root, filepath.ToSlash(filepath.Join("Contents/RB5", "._"+diskName)), appleDouble())
	return "/Contents/RB5/" + pdbName, filepath.ToSlash(filepath.Join("Contents/RB5", diskName))
}

func TestRB5MacAppleDoubleAndUnicodeNormalization(t *testing.T) {
	for _, tc := range []struct {
		name    string
		diskNFD bool
	}{
		{name: "export-NFC-disk-NFD", diskNFD: true},
		{name: "export-NFD-disk-NFC", diskNFD: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			_, diskRel := writeMacRB5Stick(t, root, tc.diskNFD)
			t.Setenv(rbstate.StageEnv, filepath.Join(root, "stage"))
			res, err := ConvertAtMount(context.Background(), root, MountOptions{StartBackground: func() error { return nil }})
			if err != nil {
				t.Fatal(err)
			}
			if res.Added != 1 || !res.PlaylistsChanged {
				t.Fatalf("mount result=%+v, want one track and one playlist", res)
			}
			rows := query(t, root, `SELECT filename,fileType,isAvailable FROM Track`)
			if len(rows) != 1 || norm.NFC.String(rows[0][0]) != norm.NFC.String(filepath.Base(diskRel)) || rows[0][1] != "aiff" || rows[0][2] != "1" {
				t.Fatalf("mac row=%v, want resolved AIFF row", rows)
			}
			if got := query(t, root, `SELECT count(*) FROM PlaylistEntity`)[0][0]; got != "1" {
				t.Fatalf("playlist memberships=%s, want 1", got)
			}
			if got := query(t, root, `SELECT count(*) FROM Track WHERE lower(filename) LIKE '._%'`)[0][0]; got != "0" {
				t.Fatalf("AppleDouble sidecar became a Track row: %s", got)
			}
			fill, err := FillInBackground(context.Background(), root, FillOptions{})
			if err != nil || fill.Missing != 0 || fill.Degraded != 0 || fill.Staged != 1 {
				t.Fatalf("fill=%+v err=%v, want resolved playable AIFF", fill, err)
			}
		})
	}
}

func TestRB5MacAppleDoubleDoesNotBecomeAPathMatch(t *testing.T) {
	root := t.TempDir()
	_, diskRel := writeMacRB5Stick(t, root, true)
	res, err := compat.NewResolver(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := res.Resolve("/Contents/RB5/._" + filepath.Base(diskRel)); err != nil || !strings.HasPrefix(got, "Contents/RB5/._") {
		t.Fatalf("AppleDouble itself should resolve only when explicitly named: %q %v", got, err)
	}
	if got, err := res.Resolve("/Contents/RB5/" + norm.NFC.String(filepath.Base(diskRel))); err != nil || got != diskRel {
		t.Fatalf("NFC target did not resolve to the NFD disk spelling: %q %v, want %q", got, err, diskRel)
	}
}
